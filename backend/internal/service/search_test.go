package service_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
	"jira/backend/internal/auth"
	"jira/backend/internal/db"
	"jira/backend/internal/service"
)

// fakeIndex stands in for Discovery Engine: it records writes and returns canned search results.
type fakeIndex struct {
	mu      sync.Mutex
	results []string // document ids returned by :search, in order
	upserts map[string]bool
	deletes map[string]bool
	filters []string
	docs    [][2]string // {id, project_id} listed by GET .../documents
}

func (f *fakeIndex) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, ":search"):
		var body struct{ Filter string }
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		f.filters = append(f.filters, body.Filter)
		var res []map[string]any
		for _, id := range f.results {
			res = append(res, map[string]any{"id": id, "document": map[string]any{"id": id}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": res})
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/documents"):
		var docs []map[string]any
		for _, d := range f.docs {
			docs = append(docs, map[string]any{"id": d[0], "structData": map[string]any{"project_id": d[1]}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"documents": docs})
	case r.Method == http.MethodPatch:
		f.upserts[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]] = true
		_, _ = w.Write([]byte("{}"))
	case r.Method == http.MethodDelete:
		f.deletes[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]] = true
		_, _ = w.Write([]byte("{}"))
	}
}

func (f *fakeIndex) wait(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		f.mu.Lock()
		ok := cond()
		f.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out waiting for index update")
}

func searchSetup(t *testing.T, withSearch bool) (*env, *fakeIndex) {
	t.Helper()
	ctx := context.Background()
	store, err := db.Open("file::memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := db.SeedIfEmpty(ctx, store); err != nil {
		t.Fatal(err)
	}
	fake := &fakeIndex{upserts: map[string]bool{}, deletes: map[string]bool{}}
	deps := &service.Deps{Store: store}
	if withSearch {
		idx := httptest.NewServer(fake)
		t.Cleanup(idx.Close)
		deps.Search = service.NewSearchWithClient(idx.URL, idx.Client())
	}
	srv := httptest.NewServer(service.NewMux(deps))
	t.Cleanup(srv.Close)
	e := &env{url: srv.URL, ctx: ctx, store: store}
	var uid string
	if err := store.QueryRow(ctx, `SELECT id FROM users WHERE email = ?`, "demo@example.com").Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if e.token, _, err = auth.CreateSession(ctx, store, uid); err != nil {
		t.Fatal(err)
	}
	return e, fake
}

func TestSearchNotConfigured(t *testing.T) {
	e, _ := searchSetup(t, false)
	issues := jirav1connect.NewIssueServiceClient(e.authed(), e.url)
	_, err := issues.SearchIssues(e.ctx, connect.NewRequest(&jirav1.SearchIssuesRequest{ProjectId: "p", Query: "x"}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("want FailedPrecondition, got %v", err)
	}
	ai := jirav1connect.NewAiServiceClient(e.authed(), e.url)
	st, err := ai.GetAiStatus(e.ctx, connect.NewRequest(&jirav1.GetAiStatusRequest{}))
	if err != nil || st.Msg.SearchEnabled {
		t.Fatalf("search should be reported disabled: %v %v", st, err)
	}
}

func TestSearchRanksAndScopesToProject(t *testing.T) {
	e, fake := searchSetup(t, true)
	issues := jirav1connect.NewIssueServiceClient(e.authed(), e.url)
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	list, err := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid}))
	if err != nil || len(list.Msg.Issues) < 3 {
		t.Fatalf("seed issues: %v", err)
	}
	a, b := list.Msg.Issues[0].Id, list.Msg.Issues[1].Id
	// The index returns b before a, plus an id from another project / deleted issue that must be dropped.
	fake.results = []string{b, "foreign-id", a}

	res, err := issues.SearchIssues(e.ctx, connect.NewRequest(&jirav1.SearchIssuesRequest{ProjectId: pid, Query: "login"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Msg.Issues; len(got) != 2 || got[0].Id != b || got[1].Id != a {
		t.Fatalf("want [b a] in index order, got %v", got)
	}
	if len(fake.filters) == 0 || !strings.Contains(fake.filters[0], pid) {
		t.Fatalf("search should be filtered to the project, filters=%v", fake.filters)
	}
}

func TestSearchIndexSync(t *testing.T) {
	e, fake := searchSetup(t, true)
	issues := jirav1connect.NewIssueServiceClient(e.authed(), e.url)
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id

	created, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{
		ProjectId: pid, Title: "Index me", Type: jirav1.IssueType_ISSUE_TYPE_TASK}))
	if err != nil {
		t.Fatal(err)
	}
	id := created.Msg.Issue.Id
	fake.wait(t, func() bool { return fake.upserts[id] })

	if _, err := issues.DeleteIssue(e.ctx, connect.NewRequest(&jirav1.DeleteIssueRequest{Id: id})); err != nil {
		t.Fatal(err)
	}
	fake.wait(t, func() bool { return fake.deletes[id] })
}

func TestDeleteProjectRemovesIssuesFromIndex(t *testing.T) {
	e, fake := searchSetup(t, true)
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	issues := jirav1connect.NewIssueServiceClient(e.authed(), e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	list, _ := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid}))
	if len(list.Msg.Issues) == 0 {
		t.Fatal("seed has no issues")
	}
	done := make(chan error, 1)
	go func() {
		_, err := projects.DeleteProject(e.ctx, connect.NewRequest(&jirav1.DeleteProjectRequest{Id: pid}))
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DeleteProject hung (connection held by the open transaction?)")
	}
	last := list.Msg.Issues[len(list.Msg.Issues)-1].Id
	fake.wait(t, func() bool { return fake.deletes[last] })
}

func TestDeleteIssueDeindexesSubtasks(t *testing.T) {
	e, fake := searchSetup(t, true)
	issues := jirav1connect.NewIssueServiceClient(e.authed(), e.url)
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	parent, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{
		ProjectId: pid, Title: "Parent", Type: jirav1.IssueType_ISSUE_TYPE_STORY}))
	if err != nil {
		t.Fatal(err)
	}
	child, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{
		ProjectId: pid, Title: "Child", Type: jirav1.IssueType_ISSUE_TYPE_SUBTASK, ParentId: parent.Msg.Issue.Id}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := issues.DeleteIssue(e.ctx, connect.NewRequest(&jirav1.DeleteIssueRequest{Id: parent.Msg.Issue.Id})); err != nil {
		t.Fatal(err)
	}
	fake.wait(t, func() bool { return fake.deletes[parent.Msg.Issue.Id] && fake.deletes[child.Msg.Issue.Id] })
}

// Documents whose issue no longer exists are removed at reindex instead of lingering forever, but only
// for projects this database holds: another deployment sharing the data store keeps its documents.
func TestReindexRemovesOrphanedDocuments(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open("file::memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := db.SeedIfEmpty(ctx, store); err != nil {
		t.Fatal(err)
	}
	var live, pid string
	if err := store.QueryRow(ctx, `SELECT id, project_id FROM issues LIMIT 1`).Scan(&live, &pid); err != nil {
		t.Fatal(err)
	}
	fake := &fakeIndex{upserts: map[string]bool{}, deletes: map[string]bool{},
		docs: [][2]string{{live, pid}, {"gone-issue", pid}, {"other-db-issue", "other-db-project"}}}
	idx := httptest.NewServer(fake)
	t.Cleanup(idx.Close)
	deps := &service.Deps{Store: store, Search: service.NewSearchWithClient(idx.URL, idx.Client())}

	deps.ReindexAll(ctx)
	fake.wait(t, func() bool { return fake.deletes["gone-issue"] && fake.upserts[live] })
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.deletes[live] {
		t.Fatal("a live issue's document was deleted")
	}
	if fake.deletes["other-db-issue"] || fake.upserts["other-db-issue"] {
		t.Fatal("a document of a project outside this database was touched")
	}
}

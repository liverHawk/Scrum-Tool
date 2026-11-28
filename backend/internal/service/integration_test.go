package service_test

import (
	"context"
	"database/sql"
	"os"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
	"jira/backend/internal/auth"
	"jira/backend/internal/db"
	"jira/backend/internal/service"
)

type env struct {
	url   string
	token string
	ctx   context.Context
	store *db.Store
}

// openTestDB returns a fresh in-memory SQLite store, or, when TEST_DATABASE_URL is set (a postgres://
// URL of a throwaway database), that database with its public schema wiped first. The SQL must stay
// portable, and this is how to check the Postgres side:
//
//	TEST_DATABASE_URL=postgres://... go test -p 1 ./internal/service/
func openTestDB(t *testing.T) *db.Store {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		url = "file::memory:"
	} else {
		raw, err := sql.Open("pgx", url)
		if err != nil {
			t.Fatal(err)
		}
		_, err = raw.Exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
		raw.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	store, err := db.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	store := openTestDB(t)
	t.Cleanup(func() { store.Close() })
	if err := db.SeedIfEmpty(ctx, store); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(service.NewMux(&service.Deps{Store: store}))
	t.Cleanup(srv.Close)
	e := &env{url: srv.URL, ctx: ctx}
	// Sign-in is Google-only, so tests start a session for the seeded demo user directly.
	var uid string
	if err := store.QueryRow(ctx, `SELECT id FROM users WHERE email = ?`, "demo@example.com").Scan(&uid); err != nil {
		t.Fatal(err)
	}
	var err error
	if e.token, _, err = auth.CreateSession(ctx, store, uid); err != nil {
		t.Fatal(err)
	}
	e.store = store
	return e
}

// authed returns an HTTP client that sends the session as a Bearer token.
func (e *env) authed() *http.Client {
	return &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		r.Header.Set("Authorization", "Bearer "+e.token)
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAuthRequired(t *testing.T) {
	e := setup(t)
	_, err := jirav1connect.NewProjectServiceClient(http.DefaultClient, e.url).ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("want Unauthenticated, got %v", err)
	}
	_, err = jirav1connect.NewAuthServiceClient(http.DefaultClient, e.url).GetMe(e.ctx, connect.NewRequest(&jirav1.GetMeRequest{}))
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("GetMe without a session: want Unauthenticated, got %v", err)
	}
	cfg, err := jirav1connect.NewAuthServiceClient(http.DefaultClient, e.url).GetAuthConfig(e.ctx, connect.NewRequest(&jirav1.GetAuthConfigRequest{}))
	if err != nil || cfg.Msg.GoogleOauthEnabled {
		t.Fatalf("GetAuthConfig must be public (and Google off in tests): %v %v", err, cfg)
	}
}

func TestScrumFlow(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	sprints := jirav1connect.NewSprintServiceClient(hc, e.url)
	reports := jirav1connect.NewReportServiceClient(hc, e.url)

	pl, err := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	if err != nil || len(pl.Msg.Projects) == 0 {
		t.Fatalf("list projects: %v", err)
	}
	pid := pl.Msg.Projects[0].Id

	// Seeded active sprint has a burndown with history-derived values.
	sl, err := sprints.ListSprints(e.ctx, connect.NewRequest(&jirav1.ListSprintsRequest{ProjectId: pid}))
	if err != nil {
		t.Fatal(err)
	}
	var active, future *jirav1.Sprint
	for _, s := range sl.Msg.Sprints {
		switch s.Status {
		case jirav1.SprintStatus_SPRINT_STATUS_ACTIVE:
			active = s
		case jirav1.SprintStatus_SPRINT_STATUS_FUTURE:
			future = s
		}
	}
	if active == nil || future == nil {
		t.Fatalf("seed should have an active and a future sprint: %v", sl.Msg.Sprints)
	}
	bd, err := reports.GetBurndownReport(e.ctx, connect.NewRequest(&jirav1.GetBurndownReportRequest{SprintId: active.Id}))
	if err != nil {
		t.Fatal(err)
	}
	if bd.Msg.TotalPoints == 0 || len(bd.Msg.Points) == 0 {
		t.Fatalf("burndown empty: %+v", bd.Msg)
	}
	last := bd.Msg.Points[len(bd.Msg.Points)-1]
	if last.IdealRemaining != 0 {
		t.Errorf("ideal line must end at 0, got %v", last.IdealRemaining)
	}
	if first := bd.Msg.Points[0]; first.IdealRemaining != float64(bd.Msg.TotalPoints) {
		t.Errorf("ideal line must start at total %d, got %v", bd.Msg.TotalPoints, first.IdealRemaining)
	}

	// Create issue: key sequence, default status, rank.
	ci, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{
		ProjectId: pid, Type: jirav1.IssueType_ISSUE_TYPE_STORY, Title: "  New story ", StoryPoints: 3,
	}))
	if err != nil {
		t.Fatal(err)
	}
	is := ci.Msg.Issue
	if is.Title != "New story" || is.Key != "SCRUM-15" || is.SprintId != "" {
		t.Errorf("unexpected issue: %+v", is)
	}

	// Move into the future sprint and onto another status; history must record both.
	sts, _ := projects.ListStatuses(e.ctx, connect.NewRequest(&jirav1.ListStatusesRequest{ProjectId: pid}))
	mv, err := issues.MoveIssue(e.ctx, connect.NewRequest(&jirav1.MoveIssueRequest{
		Id: is.Id, StatusId: sts.Msg.Statuses[1].Id, SprintId: future.Id, UpdateSprint: true, Rank: 5,
	}))
	if err != nil || mv.Msg.Issue.SprintId != future.Id || mv.Msg.Issue.Rank != 5 {
		t.Fatalf("move: %v %+v", err, mv)
	}
	gi, _ := issues.GetIssue(e.ctx, connect.NewRequest(&jirav1.GetIssueRequest{Id: is.Id}))
	fields := map[string]bool{}
	for _, h := range gi.Msg.History {
		fields[h.Field] = true
	}
	if !fields["status_id"] || !fields["sprint_id"] || !fields["created"] {
		t.Errorf("history missing entries: %v", fields)
	}

	// Cross-project references are rejected.
	_, err = issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: is.Id, StatusId: ptr("nope")}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad status: want InvalidArgument, got %v", err)
	}

	// Start the future sprint must fail while another is active.
	_, err = sprints.StartSprint(e.ctx, connect.NewRequest(&jirav1.StartSprintRequest{Id: future.Id}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("start with active sprint: want FailedPrecondition, got %v", err)
	}

	// Complete the active sprint, moving unfinished issues to the future sprint.
	cs, err := sprints.CompleteSprint(e.ctx, connect.NewRequest(&jirav1.CompleteSprintRequest{Id: active.Id, MoveUnfinishedToSprintId: future.Id}))
	if err != nil {
		t.Fatal(err)
	}
	if cs.Msg.MovedIssuesCount == 0 || cs.Msg.Sprint.Status != jirav1.SprintStatus_SPRINT_STATUS_CLOSED || cs.Msg.Sprint.CompletedPoints == 0 {
		t.Errorf("complete: %+v", cs.Msg)
	}
	// Now the future sprint can be started and commits its points.
	st, err := sprints.StartSprint(e.ctx, connect.NewRequest(&jirav1.StartSprintRequest{Id: future.Id}))
	if err != nil {
		t.Fatal(err)
	}
	if st.Msg.Sprint.CommittedPoints < 3 || st.Msg.Sprint.StartDate == "" || st.Msg.Sprint.EndDate == "" {
		t.Errorf("start: %+v", st.Msg.Sprint)
	}
	if _, err := time.Parse("2006-01-02", st.Msg.Sprint.EndDate); err != nil {
		t.Error(err)
	}
}

func TestLinksAndRetro(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	retro := jirav1connect.NewRetroServiceClient(hc, e.url)
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	pid := func() string {
		r, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
		return r.Msg.Projects[0].Id
	}()
	mk := func(title string) *jirav1.Issue {
		r, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: title}))
		if err != nil {
			t.Fatal(err)
		}
		return r.Msg.Issue
	}
	a, b := mk("A"), mk("B")
	// "A is blocked by B" is stored as B BLOCKS A and reads back as BLOCKED_BY from A.
	l, err := issues.CreateIssueLink(e.ctx, connect.NewRequest(&jirav1.CreateIssueLinkRequest{
		SourceIssueId: a.Id, TargetIssueId: b.Id, LinkType: jirav1.LinkType_LINK_TYPE_BLOCKED_BY}))
	if err != nil || l.Msg.Link.LinkType != jirav1.LinkType_LINK_TYPE_BLOCKED_BY || l.Msg.Link.LinkedIssueKey != b.Key {
		t.Fatalf("link: %v %+v", err, l)
	}
	gb, _ := issues.GetIssue(e.ctx, connect.NewRequest(&jirav1.GetIssueRequest{Id: b.Id}))
	if len(gb.Msg.Links) != 1 || gb.Msg.Links[0].LinkType != jirav1.LinkType_LINK_TYPE_BLOCKS {
		t.Errorf("from B the link should be BLOCKS: %+v", gb.Msg.Links)
	}
	if _, err := issues.CreateIssueLink(e.ctx, connect.NewRequest(&jirav1.CreateIssueLinkRequest{
		SourceIssueId: b.Id, TargetIssueId: a.Id, LinkType: jirav1.LinkType_LINK_TYPE_BLOCKS})); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("duplicate link: want AlreadyExists, got %v", err)
	}

	// Votes never go negative.
	items, _ := retro.ListRetroItems(e.ctx, connect.NewRequest(&jirav1.ListRetroItemsRequest{SprintId: sprintWithRetro(t, e)}))
	if len(items.Msg.Items) == 0 {
		t.Skip("no retro items in seed")
	}
	it := items.Msg.Items[0]
	for i := 0; i < int(it.Votes)+2; i++ {
		r, err := retro.VoteRetroItem(e.ctx, connect.NewRequest(&jirav1.VoteRetroItemRequest{Id: it.Id, Delta: -1}))
		if err != nil {
			t.Fatal(err)
		}
		if r.Msg.Item.Votes < 0 {
			t.Fatalf("negative votes: %d", r.Msg.Item.Votes)
		}
	}
}

func sprintWithRetro(t *testing.T, e *env) string {
	t.Helper()
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	sprints := jirav1connect.NewSprintServiceClient(e.authed(), e.url)
	retro := jirav1connect.NewRetroServiceClient(e.authed(), e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	sl, _ := sprints.ListSprints(e.ctx, connect.NewRequest(&jirav1.ListSprintsRequest{ProjectId: pl.Msg.Projects[0].Id}))
	for _, s := range sl.Msg.Sprints {
		r, _ := retro.ListRetroItems(e.ctx, connect.NewRequest(&jirav1.ListRetroItemsRequest{SprintId: s.Id}))
		if len(r.Msg.Items) > 0 {
			return s.Id
		}
	}
	return ""
}

func ptr[T any](v T) *T { return &v }

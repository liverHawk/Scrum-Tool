package service_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
	"jira/backend/internal/auth"
	"jira/backend/internal/db"
	"jira/backend/internal/service"
)

// setupFile is setup on a file-backed SQLite database, whose pool has several connections (the
// in-memory one has a single connection, which hides per-connection and lock-upgrade problems).
func setupFile(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	store, err := db.Open("file:" + filepath.Join(t.TempDir(), "jira.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := db.SeedIfEmpty(ctx, store); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(service.NewMux(&service.Deps{Store: store}))
	t.Cleanup(srv.Close)
	e := &env{url: srv.URL, ctx: ctx, store: store}
	var uid string
	if err := store.QueryRow(ctx, `SELECT id FROM users WHERE email = ?`, "demo@example.com").Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if e.token, _, err = auth.CreateSession(ctx, store, uid); err != nil {
		t.Fatal(err)
	}
	return e
}

// Every pooled connection must enforce foreign keys, or ON DELETE CASCADE silently does nothing on most.
func TestForeignKeysOnEveryConnection(t *testing.T) {
	e := setupFile(t)
	var conns []interface{ Close() error }
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	for i := 0; i < 4; i++ { // the SQLite pool size
		c, err := e.store.DB.Conn(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
		var on int
		if err := c.QueryRowContext(e.ctx, `PRAGMA foreign_keys`).Scan(&on); err != nil {
			t.Fatal(err)
		}
		if on != 1 {
			t.Fatalf("connection %d has foreign_keys = %d", i, on)
		}
	}
}

// Simultaneous votes must queue for the write lock, not fail with SQLITE_BUSY.
func TestConcurrentVotes(t *testing.T) {
	e := setupFile(t)
	hc := e.authed()
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	sprints := jirav1connect.NewSprintServiceClient(hc, e.url)
	retro := jirav1connect.NewRetroServiceClient(hc, e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	sl, _ := sprints.ListSprints(e.ctx, connect.NewRequest(&jirav1.ListSprintsRequest{ProjectId: pl.Msg.Projects[0].Id}))
	const n = 16
	var ids []string
	for i := 0; i < n; i++ {
		it, err := retro.CreateRetroItem(e.ctx, connect.NewRequest(&jirav1.CreateRetroItemRequest{
			SprintId: sl.Msg.Sprints[0].Id, Category: jirav1.RetroCategory_RETRO_CATEGORY_TRY, Content: fmt.Sprintf("idea %d", i)}))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, it.Msg.Item.Id)
	}
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, err := retro.VoteRetroItem(e.ctx, connect.NewRequest(&jirav1.VoteRetroItemRequest{Id: id, Delta: 1}))
			errs <- err
		}(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent vote failed: %v", err)
		}
	}
}

// Moves that each trigger a rebalance must not deadlock one another (they would on Postgres if each
// locked its own issue and then every other issue of the project).
func TestConcurrentRebalancingMoves(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	anchor, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "anchor"}))
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	var movers []string
	for i := 0; i < n; i++ {
		r, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: fmt.Sprintf("m%d", i)}))
		if err != nil {
			t.Fatal(err)
		}
		movers = append(movers, r.Msg.Issue.Id)
	}
	base := anchor.Msg.Issue.Rank
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i, id := range movers {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			// Each drop lands right next to the anchor, so every move rebalances the whole project.
			_, err := issues.MoveIssue(e.ctx, connect.NewRequest(&jirav1.MoveIssueRequest{Id: id, Rank: base + float64(i+1)*1e-8}))
			errs <- err
		}(i, id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent rebalancing move failed: %v", err)
		}
	}
}

// Deleting the last two statuses at once must leave one: the "at least one status" check runs under the
// project lock.
func TestConcurrentStatusDeletesKeepOne(t *testing.T) {
	e := setup(t)
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	for round := 0; round < 5; round++ {
		p, err := projects.CreateProject(e.ctx, connect.NewRequest(&jirav1.CreateProjectRequest{Key: fmt.Sprintf("ST%d", round), Name: "statuses"}))
		if err != nil {
			t.Fatal(err)
		}
		sts, err := projects.ListStatuses(e.ctx, connect.NewRequest(&jirav1.ListStatusesRequest{ProjectId: p.Msg.Project.Id}))
		if err != nil {
			t.Fatal(err)
		}
		list := sts.Msg.Statuses
		for len(list) > 2 {
			if _, err := projects.DeleteStatus(e.ctx, connect.NewRequest(&jirav1.DeleteStatusRequest{Id: list[0].Id})); err != nil {
				t.Fatal(err)
			}
			list = list[1:]
		}
		var wg sync.WaitGroup
		for _, st := range list {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				_, _ = projects.DeleteStatus(e.ctx, connect.NewRequest(&jirav1.DeleteStatusRequest{Id: id}))
			}(st.Id)
		}
		wg.Wait()
		left, err := projects.ListStatuses(e.ctx, connect.NewRequest(&jirav1.ListStatusesRequest{ProjectId: p.Msg.Project.Id}))
		if err != nil {
			t.Fatal(err)
		}
		if len(left.Msg.Statuses) != 1 {
			t.Fatalf("round %d: %d statuses left, want 1", round, len(left.Msg.Statuses))
		}
	}
}

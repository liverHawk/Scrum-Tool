package service_test

import (
	"strconv"
	"sync"
	"testing"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
)

// Issues moved by DeleteStatus / DeleteSprint must get history rows, or burndown replays a stale state.
func TestBulkMovesRecordHistory(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	sprints := jirav1connect.NewSprintServiceClient(hc, e.url)

	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	sts, _ := projects.ListStatuses(e.ctx, connect.NewRequest(&jirav1.ListStatusesRequest{ProjectId: pid}))
	from, to := sts.Msg.Statuses[1], sts.Msg.Statuses[0]

	is, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "moved by status delete", StatusId: from.Id}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projects.DeleteStatus(e.ctx, connect.NewRequest(&jirav1.DeleteStatusRequest{Id: from.Id, FallbackStatusId: to.Id})); err != nil {
		t.Fatal(err)
	}
	gi, _ := issues.GetIssue(e.ctx, connect.NewRequest(&jirav1.GetIssueRequest{Id: is.Msg.Issue.Id}))
	found := false
	for _, h := range gi.Msg.History {
		if h.Field == "status_id" && h.OldValue == from.Id && h.NewValue == to.Id {
			found = true
		}
	}
	if !found {
		t.Fatalf("DeleteStatus left no status_id history: %+v", gi.Msg.History)
	}

	sp, err := sprints.CreateSprint(e.ctx, connect.NewRequest(&jirav1.CreateSprintRequest{ProjectId: pid, Name: "Temp"}))
	if err != nil {
		t.Fatal(err)
	}
	in, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "in doomed sprint", SprintId: sp.Msg.Sprint.Id}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sprints.DeleteSprint(e.ctx, connect.NewRequest(&jirav1.DeleteSprintRequest{Id: sp.Msg.Sprint.Id})); err != nil {
		t.Fatal(err)
	}
	gi, _ = issues.GetIssue(e.ctx, connect.NewRequest(&jirav1.GetIssueRequest{Id: in.Msg.Issue.Id}))
	found = false
	for _, h := range gi.Msg.History {
		if h.Field == "sprint_id" && h.OldValue == sp.Msg.Sprint.Id && h.NewValue == "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("DeleteSprint left no sprint_id history: %+v", gi.Msg.History)
	}
}

// Concurrent edits to one issue must leave a consistent history chain (each old_value is the previous
// new_value): burndown replays it. Reading the issue outside the write transaction broke this.
func TestConcurrentEditsKeepHistoryChain(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	is, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pl.Msg.Projects[0].Id, Title: "contended"}))
	if err != nil {
		t.Fatal(err)
	}
	id := is.Msg.Issue.Id
	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 1; i <= n; i++ {
		wg.Add(1)
		go func(p int32) {
			defer wg.Done()
			_, err := issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: id, StoryPoints: &p}))
			errs <- err
		}(int32(i))
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	rows, err := e.store.Query(e.ctx, `SELECT old_value, new_value FROM issue_history WHERE issue_id = ? AND field = 'story_points' ORDER BY created_at`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	prev, count := "0", 0
	for rows.Next() {
		var o, nv string
		if err := rows.Scan(&o, &nv); err != nil {
			t.Fatal(err)
		}
		if o != prev {
			t.Fatalf("history chain broken at row %d: old_value %s, previous new_value %s", count, o, prev)
		}
		prev = nv
		count++
	}
	got, _ := issues.GetIssue(e.ctx, connect.NewRequest(&jirav1.GetIssueRequest{Id: id}))
	if prev != strconv.Itoa(int(got.Msg.Issue.StoryPoints)) {
		t.Fatalf("last history value %s != current points %d", prev, got.Msg.Issue.StoryPoints)
	}
}

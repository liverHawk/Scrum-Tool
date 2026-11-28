package service_test

import (
	"testing"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
)

// Dropping into the same gap over and over halves it each time; the server renumbers before ranks collide.
func TestRankRebalance(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	mk := func(title string) *jirav1.Issue {
		r, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: title}))
		if err != nil {
			t.Fatal(err)
		}
		return r.Msg.Issue
	}
	lo, hi, mover := mk("lo"), mk("hi"), mk("mover")
	left, right := lo.Rank, hi.Rank
	rebalanced := false
	for n := 0; n < 60 && !rebalanced; n++ {
		mid := (left + right) / 2
		r, err := issues.MoveIssue(e.ctx, connect.NewRequest(&jirav1.MoveIssueRequest{Id: mover.Id, Rank: mid}))
		if err != nil {
			t.Fatal(err)
		}
		rebalanced = r.Msg.Rebalanced
		right = mid // next drop lands between lo and the mover's old spot
	}
	if !rebalanced {
		t.Fatal("ranks were never rebalanced")
	}
	// The movers live in the backlog, so that list was renumbered; other sprints keep their ranks.
	got := map[string]float64{}
	list, _ := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid, BacklogOnly: true}))
	for i, is := range list.Msg.Issues {
		got[is.Id] = is.Rank
		if i > 0 && is.Rank-list.Msg.Issues[i-1].Rank < 1 {
			t.Fatalf("ranks still crowded after rebalance: %v vs %v", list.Msg.Issues[i-1].Rank, is.Rank)
		}
	}
	if !(got[lo.Id] < got[mover.Id] && got[mover.Id] < got[hi.Id]) {
		t.Fatalf("rebalance changed the order: lo=%v mover=%v hi=%v", got[lo.Id], got[mover.Id], got[hi.Id])
	}
}

// A rank that merely equals one in another list (another sprint) is not crowding and must not renumber.
func TestNoRebalanceAcrossLists(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	sprints := jirav1connect.NewSprintServiceClient(hc, e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	sp, err := sprints.CreateSprint(e.ctx, connect.NewRequest(&jirav1.CreateSprintRequest{ProjectId: pid, Name: "Later"}))
	if err != nil {
		t.Fatal(err)
	}
	inSprint, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "planned", SprintId: sp.Msg.Sprint.Id}))
	if err != nil {
		t.Fatal(err)
	}
	backlog, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "loose"}))
	if err != nil {
		t.Fatal(err)
	}
	// Same rank as the sprint issue, but in the backlog list (where no other issue is near it).
	r, err := issues.MoveIssue(e.ctx, connect.NewRequest(&jirav1.MoveIssueRequest{Id: backlog.Msg.Issue.Id, UpdateSprint: true, Rank: inSprint.Msg.Issue.Rank}))
	if err != nil {
		t.Fatal(err)
	}
	if r.Msg.Rebalanced {
		t.Fatal("a cross-list rank collision triggered a rebalance")
	}
}

// An issue changing sprint outside MoveIssue (dialog, CompleteSprint, DeleteSprint) gets a fresh rank at
// the end of its new list, so it can't tie with an issue already there.
func TestSprintChangeGetsFreshRank(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	sprints := jirav1connect.NewSprintServiceClient(hc, e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	sp, err := sprints.CreateSprint(e.ctx, connect.NewRequest(&jirav1.CreateSprintRequest{ProjectId: pid, Name: "Next"}))
	if err != nil {
		t.Fatal(err)
	}
	spID := sp.Msg.Sprint.Id
	x, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "x", SprintId: spID}))
	if err != nil {
		t.Fatal(err)
	}
	// Give x the exact rank of a backlog issue, as two separately rebalanced lists would.
	bl, _ := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid, BacklogOnly: true}))
	if len(bl.Msg.Issues) == 0 {
		t.Fatal("seed has no backlog issues")
	}
	if _, err := e.store.Exec(e.ctx, `UPDATE issues SET rank = ? WHERE id = ?`, bl.Msg.Issues[0].Rank, x.Msg.Issue.Id); err != nil {
		t.Fatal(err)
	}
	unique := func(what string) {
		t.Helper()
		list, _ := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid, BacklogOnly: true}))
		seen := map[float64]string{}
		for _, is := range list.Msg.Issues {
			if other, dup := seen[is.Rank]; dup {
				t.Fatalf("%s: %s and %s tie at rank %v", what, other, is.Key, is.Rank)
			}
			seen[is.Rank] = is.Key
		}
		if last := list.Msg.Issues[len(list.Msg.Issues)-1]; last.Id != x.Msg.Issue.Id {
			t.Fatalf("%s: moved issue should be last in the backlog, last is %s", what, last.Key)
		}
	}
	empty := ""
	if _, err := issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: x.Msg.Issue.Id, SprintId: &empty})); err != nil {
		t.Fatal(err)
	}
	unique("UpdateIssue to backlog")

	// Back into the sprint with a colliding rank, then delete the sprint: it returns to the backlog's end.
	if _, err := issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: x.Msg.Issue.Id, SprintId: &spID})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Exec(e.ctx, `UPDATE issues SET rank = ? WHERE id = ?`, bl.Msg.Issues[0].Rank, x.Msg.Issue.Id); err != nil {
		t.Fatal(err)
	}
	if _, err := sprints.DeleteSprint(e.ctx, connect.NewRequest(&jirav1.DeleteSprintRequest{Id: spID})); err != nil {
		t.Fatal(err)
	}
	unique("DeleteSprint to backlog")
}

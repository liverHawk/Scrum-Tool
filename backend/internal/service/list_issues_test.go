package service_test

import (
	"testing"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
)

func TestListIssuesOpenSprintsAndLimit(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	sprints := jirav1connect.NewSprintServiceClient(hc, e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	sl, _ := sprints.ListSprints(e.ctx, connect.NewRequest(&jirav1.ListSprintsRequest{ProjectId: pid}))
	closed := map[string]bool{}
	for _, sp := range sl.Msg.Sprints {
		if sp.Status == jirav1.SprintStatus_SPRINT_STATUS_CLOSED {
			closed[sp.Id] = true
		}
	}
	all, _ := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid}))
	open, err := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid, OpenSprintsOnly: true}))
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, is := range all.Msg.Issues {
		if is.Type == jirav1.IssueType_ISSUE_TYPE_EPIC || !closed[is.SprintId] {
			want++
		}
	}
	if len(open.Msg.Issues) != want || want == len(all.Msg.Issues) {
		t.Fatalf("open_sprints_only: got %d, want %d (of %d)", len(open.Msg.Issues), want, len(all.Msg.Issues))
	}

	// Make sure several keys share a prefix, then check the exact one wins a 1-item page.
	for len(all.Msg.Issues) < 12 {
		if _, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "filler"})); err != nil {
			t.Fatal(err)
		}
		all, _ = issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid}))
	}
	key := pl.Msg.Projects[0].Key + "-1"
	page, err := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid, Search: key, PageSize: 1}))
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Msg.Issues) != 1 || page.Msg.Issues[0].Key != key {
		t.Fatalf("limit 1 search %q: got %+v", key, page.Msg.Issues)
	}
}

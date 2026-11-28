package service_test

import (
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

func TestIssueRefValidation(t *testing.T) {
	e := setup(t)
	issues := jirav1connect.NewIssueServiceClient(e.authed(), e.url)
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id

	_, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "x", AssigneeId: "no-such-user"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown assignee: want InvalidArgument, got %v", err)
	}
	task, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "plain task", Type: jirav1.IssueType_ISSUE_TYPE_TASK}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "x", EpicId: task.Msg.Issue.Id}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("non-epic as epic: want InvalidArgument, got %v", err)
	}
}

// The issue tree is one level deep, so parent cycles (which used to hang DeleteIssue's walk) cannot form.
func TestIssueHierarchy(t *testing.T) {
	e := setup(t)
	issues := jirav1connect.NewIssueServiceClient(e.authed(), e.url)
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	create := func(title string, typ jirav1.IssueType, parent, epic string) (*jirav1.Issue, error) {
		r, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{
			ProjectId: pid, Title: title, Type: typ, ParentId: parent, EpicId: epic}))
		if err != nil {
			return nil, err
		}
		return r.Msg.Issue, nil
	}
	update := func(req *jirav1.UpdateIssueRequest) (*jirav1.Issue, error) {
		r, err := issues.UpdateIssue(e.ctx, connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		return r.Msg.Issue, nil
	}
	wantInvalid := func(what string, err error) {
		t.Helper()
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s: want InvalidArgument, got %v", what, err)
		}
	}
	ptr := func(s string) *string { return &s }
	typ := func(t jirav1.IssueType) *jirav1.IssueType { return &t }

	epic, err := create("epic", jirav1.IssueType_ISSUE_TYPE_EPIC, "", "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := create("a", jirav1.IssueType_ISSUE_TYPE_TASK, "", epic.Id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := create("b", jirav1.IssueType_ISSUE_TYPE_TASK, "", "")
	if err != nil {
		t.Fatal(err)
	}
	sub, err := create("sub", jirav1.IssueType_ISSUE_TYPE_SUBTASK, a.Id, "")
	if err != nil {
		t.Fatal(err)
	}

	_, err = create("x", jirav1.IssueType_ISSUE_TYPE_SUBTASK, sub.Id, "")
	wantInvalid("subtask under a subtask", err)
	_, err = create("x", jirav1.IssueType_ISSUE_TYPE_SUBTASK, epic.Id, "")
	wantInvalid("subtask under an epic", err)
	_, err = create("x", jirav1.IssueType_ISSUE_TYPE_TASK, a.Id, "")
	wantInvalid("parent on a non-subtask", err)

	// The old cycle: a under b, then b under a.
	_, err = update(&jirav1.UpdateIssueRequest{Id: a.Id, ParentId: ptr(b.Id)})
	wantInvalid("parent on a task", err)
	_, err = update(&jirav1.UpdateIssueRequest{Id: a.Id, Type: typ(jirav1.IssueType_ISSUE_TYPE_SUBTASK), ParentId: ptr(b.Id)})
	wantInvalid("issue with subtasks becoming a subtask", err)
	_, err = update(&jirav1.UpdateIssueRequest{Id: b.Id, Type: typ(jirav1.IssueType_ISSUE_TYPE_SUBTASK)})
	wantInvalid("subtask without parent", err)
	_, err = update(&jirav1.UpdateIssueRequest{Id: epic.Id, Type: typ(jirav1.IssueType_ISSUE_TYPE_STORY)})
	wantInvalid("epic with issues changing type", err)
	_, err = update(&jirav1.UpdateIssueRequest{Id: sub.Id, ParentId: ptr("")})
	wantInvalid("clearing a subtask's parent", err)

	// Leaving Sub-task detaches it; becoming an Epic drops its epic.
	got, err := update(&jirav1.UpdateIssueRequest{Id: sub.Id, Type: typ(jirav1.IssueType_ISSUE_TYPE_TASK)})
	if err != nil {
		t.Fatal(err)
	}
	if got.ParentId != "" {
		t.Fatalf("subtask turned task kept parent %q", got.ParentId)
	}
	c, err := create("c", jirav1.IssueType_ISSUE_TYPE_STORY, "", epic.Id)
	if err != nil {
		t.Fatal(err)
	}
	got, err = update(&jirav1.UpdateIssueRequest{Id: c.Id, Type: typ(jirav1.IssueType_ISSUE_TYPE_EPIC)})
	if err != nil {
		t.Fatal(err)
	}
	if got.EpicId != "" {
		t.Fatalf("story turned epic kept epic %q", got.EpicId)
	}
}

func TestClosedSprintRejectsIssues(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	sprints := jirav1connect.NewSprintServiceClient(hc, e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	sl, err := sprints.ListSprints(e.ctx, connect.NewRequest(&jirav1.ListSprintsRequest{ProjectId: pid}))
	if err != nil {
		t.Fatal(err)
	}
	var closed string
	for _, sp := range sl.Msg.Sprints {
		if sp.Status == jirav1.SprintStatus_SPRINT_STATUS_CLOSED {
			closed = sp.Id
		}
	}
	if closed == "" {
		t.Fatal("seed has no closed sprint")
	}

	_, err = issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "late", SprintId: closed}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("create in closed sprint: want InvalidArgument, got %v", err)
	}
	is, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: "backlog"}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: is.Msg.Issue.Id, SprintId: &closed}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("update into closed sprint: want InvalidArgument, got %v", err)
	}
	_, err = issues.MoveIssue(e.ctx, connect.NewRequest(&jirav1.MoveIssueRequest{Id: is.Msg.Issue.Id, UpdateSprint: true, SprintId: closed}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("move into closed sprint: want InvalidArgument, got %v", err)
	}

	// Issues already in a closed sprint stay editable, and can be moved back out.
	il, err := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid, SprintId: closed}))
	if err != nil || len(il.Msg.Issues) == 0 {
		t.Fatalf("closed sprint issues: %v (%d)", err, len(il.Msg.Issues))
	}
	old := il.Msg.Issues[0]
	title := old.Title + " (edited)"
	if _, err := issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: old.Id, Title: &title, SprintId: &closed})); err != nil {
		t.Fatalf("edit issue in closed sprint: %v", err)
	}
	if _, err := issues.MoveIssue(e.ctx, connect.NewRequest(&jirav1.MoveIssueRequest{Id: old.Id, StatusId: old.StatusId})); err != nil {
		t.Fatalf("move within closed sprint: %v", err)
	}
	if _, err := issues.MoveIssue(e.ctx, connect.NewRequest(&jirav1.MoveIssueRequest{Id: old.Id, UpdateSprint: true})); err != nil {
		t.Fatalf("move out of closed sprint: %v", err)
	}
}

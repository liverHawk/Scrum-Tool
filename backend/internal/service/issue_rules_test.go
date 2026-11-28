package service_test

import (
	"sync"
	"testing"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
)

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

// Two concurrent edits that are each valid alone must not together build a sub-task under a sub-task
// (on Postgres they could both pass their checks before either committed).
func TestConcurrentHierarchyEdits(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	issues := jirav1connect.NewIssueServiceClient(hc, e.url)
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	mk := func(title string) string {
		r, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: title, Type: jirav1.IssueType_ISSUE_TYPE_TASK}))
		if err != nil {
			t.Fatal(err)
		}
		return r.Msg.Issue.Id
	}
	sub := jirav1.IssueType_ISSUE_TYPE_SUBTASK
	for round := 0; round < 10; round++ {
		q, p, c := mk("q"), mk("p"), mk("c")
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { // c becomes a sub-task of p
			defer wg.Done()
			_, _ = issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: c, Type: &sub, ParentId: &p}))
		}()
		go func() { // p becomes a sub-task of q
			defer wg.Done()
			_, _ = issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: p, Type: &sub, ParentId: &q}))
		}()
		wg.Wait()
		var bad int
		if err := e.store.QueryRow(e.ctx, `SELECT COUNT(*) FROM issues c JOIN issues p ON p.id = c.parent_id WHERE p.type = 'SUBTASK'`).Scan(&bad); err != nil {
			t.Fatal(err)
		}
		if bad > 0 {
			t.Fatalf("round %d: a sub-task ended up under a sub-task", round)
		}
	}
}

// Rows written before the one-level rule (a Task with a parent, a sub-task under a sub-task) must stay
// editable: changing their epic must not trip the parent rule, and a type change repairs the parent.
func TestLegacyHierarchyStaysEditable(t *testing.T) {
	e := setup(t)
	issues := jirav1connect.NewIssueServiceClient(e.authed(), e.url)
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id
	mk := func(title string, typ jirav1.IssueType, parent string) string {
		r, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pid, Title: title, Type: typ, ParentId: parent}))
		if err != nil {
			t.Fatal(err)
		}
		return r.Msg.Issue.Id
	}
	epic := mk("epic", jirav1.IssueType_ISSUE_TYPE_EPIC, "")
	story := mk("story", jirav1.IssueType_ISSUE_TYPE_STORY, "")
	legacyTask := mk("legacy task", jirav1.IssueType_ISSUE_TYPE_TASK, "")
	sub := mk("sub", jirav1.IssueType_ISSUE_TYPE_SUBTASK, story)
	nested := mk("nested", jirav1.IssueType_ISSUE_TYPE_SUBTASK, story)
	// Write the shapes the old code allowed directly.
	if _, err := e.store.Exec(e.ctx, `UPDATE issues SET parent_id = ? WHERE id = ?`, story, legacyTask); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Exec(e.ctx, `UPDATE issues SET parent_id = ? WHERE id = ?`, sub, nested); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{legacyTask, nested} {
		if _, err := issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: id, EpicId: &epic})); err != nil {
			t.Fatalf("set epic on legacy row: %v", err)
		}
	}
	bug := jirav1.IssueType_ISSUE_TYPE_BUG
	got, err := issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: legacyTask, Type: &bug}))
	if err != nil {
		t.Fatalf("retype legacy task: %v", err)
	}
	if got.Msg.Issue.ParentId != "" {
		t.Fatal("a type change should drop the parent a non-subtask still had")
	}
}

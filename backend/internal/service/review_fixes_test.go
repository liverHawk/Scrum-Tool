package service_test

import (
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
)

// A display-name style address must be normalised, otherwise the user could never log in with the bare email.
func TestRegisterNormalisesEmail(t *testing.T) {
	e := setup(t)
	auth := jirav1connect.NewAuthServiceClient(http.DefaultClient, e.url)
	if _, err := auth.Register(e.ctx, connect.NewRequest(&jirav1.RegisterRequest{Email: "Bob <Bob@X.com>", Password: "password123"})); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := auth.Login(e.ctx, connect.NewRequest(&jirav1.LoginRequest{Email: "bob@x.com", Password: "password123"})); err != nil {
		t.Fatalf("login with bare email: %v", err)
	}
	_, err := auth.Register(e.ctx, connect.NewRequest(&jirav1.RegisterRequest{Email: "Other <bob@x.com>", Password: "password123"}))
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("duplicate via display name: want AlreadyExists, got %v", err)
	}
	_, err = auth.Register(e.ctx, connect.NewRequest(&jirav1.RegisterRequest{Email: "long@x.com", Password: strings.Repeat("a", 73)}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("73-byte password: want InvalidArgument, got %v", err)
	}
}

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

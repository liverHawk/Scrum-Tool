package service_test

import (
	"fmt"
	"testing"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
)

func TestListIssuesPages(t *testing.T) {
	e := setup(t)
	issues := jirav1connect.NewIssueServiceClient(e.authed(), e.url)
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	pid := pl.Msg.Projects[0].Id

	all, err := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid}))
	if err != nil {
		t.Fatal(err)
	}
	if all.Msg.NextPageToken != "" {
		t.Fatal("page_size 0 must return everything with no token")
	}
	var paged []string
	tok := ""
	for pages := 0; ; pages++ {
		if pages > len(all.Msg.Issues) {
			t.Fatal("paging never ended")
		}
		r, err := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid, PageSize: 4, PageToken: tok}))
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Msg.Issues) > 4 {
			t.Fatalf("page of %d > page_size", len(r.Msg.Issues))
		}
		for _, is := range r.Msg.Issues {
			paged = append(paged, is.Id)
		}
		if tok = r.Msg.NextPageToken; tok == "" {
			break
		}
	}
	if len(paged) != len(all.Msg.Issues) {
		t.Fatalf("paged %d issues, want %d", len(paged), len(all.Msg.Issues))
	}
	for i, is := range all.Msg.Issues {
		if paged[i] != is.Id {
			t.Fatalf("page order differs at %d", i)
		}
	}
	_, err = issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid, PageSize: 4, PageToken: "garbage"}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad token: want InvalidArgument, got %v", err)
	}
	first, err := issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid, PageSize: 2}))
	if err != nil || first.Msg.NextPageToken == "" {
		t.Fatalf("first page: %v", err)
	}
	_, err = issues.ListIssues(e.ctx, connect.NewRequest(&jirav1.ListIssuesRequest{ProjectId: pid, PageSize: 2, Search: "x", PageToken: first.Msg.NextPageToken}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("token reused with another query: want InvalidArgument, got %v", err)
	}
}

// GetIssue returns only the latest comments/history; the rest is reachable page by page, with no gaps.
func TestCommentAndHistoryPages(t *testing.T) {
	e := setup(t)
	issues := jirav1connect.NewIssueServiceClient(e.authed(), e.url)
	projects := jirav1connect.NewProjectServiceClient(e.authed(), e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	is, err := issues.CreateIssue(e.ctx, connect.NewRequest(&jirav1.CreateIssueRequest{ProjectId: pl.Msg.Projects[0].Id, Title: "busy"}))
	if err != nil {
		t.Fatal(err)
	}
	id := is.Msg.Issue.Id
	const n = 57 // more than one default page (50)
	for i := 0; i < n; i++ {
		if _, err := issues.AddComment(e.ctx, connect.NewRequest(&jirav1.AddCommentRequest{IssueId: id, Body: fmt.Sprintf("c%d", i)})); err != nil {
			t.Fatal(err)
		}
		title := fmt.Sprintf("busy %d", i)
		if _, err := issues.UpdateIssue(e.ctx, connect.NewRequest(&jirav1.UpdateIssueRequest{Id: id, Title: &title})); err != nil {
			t.Fatal(err)
		}
	}

	gi, err := issues.GetIssue(e.ctx, connect.NewRequest(&jirav1.GetIssueRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	if len(gi.Msg.Comments) != 50 || gi.Msg.CommentsPageToken == "" {
		t.Fatalf("GetIssue comments: %d, token %q", len(gi.Msg.Comments), gi.Msg.CommentsPageToken)
	}
	if gi.Msg.Comments[49].Body != fmt.Sprintf("c%d", n-1) {
		t.Fatalf("latest comment should come last, got %q", gi.Msg.Comments[49].Body)
	}
	if len(gi.Msg.History) != 50 || gi.Msg.HistoryPageToken == "" {
		t.Fatalf("GetIssue history: %d, token %q", len(gi.Msg.History), gi.Msg.HistoryPageToken)
	}

	// Walk older comments 3 at a time; prepending pages must rebuild c0..c56 in order.
	comments := gi.Msg.Comments
	for tok := gi.Msg.CommentsPageToken; tok != ""; {
		r, err := issues.ListComments(e.ctx, connect.NewRequest(&jirav1.ListCommentsRequest{IssueId: id, PageSize: 3, PageToken: tok}))
		if err != nil {
			t.Fatal(err)
		}
		comments = append(append([]*jirav1.Comment{}, r.Msg.Comments...), comments...)
		tok = r.Msg.NextPageToken
	}
	if len(comments) != n {
		t.Fatalf("got %d comments, want %d", len(comments), n)
	}
	for i, c := range comments {
		if c.Body != fmt.Sprintf("c%d", i) {
			t.Fatalf("comment %d is %q", i, c.Body)
		}
	}

	history := gi.Msg.History
	for tok := gi.Msg.HistoryPageToken; tok != ""; {
		r, err := issues.ListIssueHistory(e.ctx, connect.NewRequest(&jirav1.ListIssueHistoryRequest{IssueId: id, PageSize: 4, PageToken: tok}))
		if err != nil {
			t.Fatal(err)
		}
		history = append(history, r.Msg.History...)
		tok = r.Msg.NextPageToken
	}
	if len(history) != n+1 { // n title changes + "created"
		t.Fatalf("got %d history rows, want %d", len(history), n+1)
	}
	seen := map[string]bool{}
	for _, h := range history {
		if seen[h.Id] {
			t.Fatalf("history row %s returned twice", h.Id)
		}
		seen[h.Id] = true
	}
	if history[len(history)-1].Field != "created" {
		t.Fatalf("oldest history row should be 'created', got %q", history[len(history)-1].Field)
	}

	// A token only works for the list it came from.
	_, err = issues.ListIssueHistory(e.ctx, connect.NewRequest(&jirav1.ListIssueHistoryRequest{IssueId: id, PageToken: gi.Msg.CommentsPageToken}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("comments token on history: want InvalidArgument, got %v", err)
	}
	_, err = issues.ListComments(e.ctx, connect.NewRequest(&jirav1.ListCommentsRequest{IssueId: "nope"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("unknown issue: want NotFound, got %v", err)
	}
}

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

func TestRetroVoteOncePerUser(t *testing.T) {
	e := setup(t)
	hc := e.authed()
	projects := jirav1connect.NewProjectServiceClient(hc, e.url)
	sprints := jirav1connect.NewSprintServiceClient(hc, e.url)
	retro := jirav1connect.NewRetroServiceClient(hc, e.url)
	pl, _ := projects.ListProjects(e.ctx, connect.NewRequest(&jirav1.ListProjectsRequest{}))
	sl, err := sprints.ListSprints(e.ctx, connect.NewRequest(&jirav1.ListSprintsRequest{ProjectId: pl.Msg.Projects[0].Id}))
	if err != nil || len(sl.Msg.Sprints) == 0 {
		t.Fatalf("sprints: %v", err)
	}
	it, err := retro.CreateRetroItem(e.ctx, connect.NewRequest(&jirav1.CreateRetroItemRequest{
		SprintId: sl.Msg.Sprints[0].Id, Category: jirav1.RetroCategory_RETRO_CATEGORY_KEEP, Content: "pairing"}))
	if err != nil {
		t.Fatal(err)
	}
	vote := func(delta int32) *jirav1.RetroItem {
		t.Helper()
		r, err := retro.VoteRetroItem(e.ctx, connect.NewRequest(&jirav1.VoteRetroItemRequest{Id: it.Msg.Item.Id, Delta: delta}))
		if err != nil {
			t.Fatal(err)
		}
		return r.Msg.Item
	}
	for _, step := range []struct {
		delta int32
		votes int32
		mine  bool
	}{{1, 1, true}, {1, 1, true}, {-1, 0, false}, {-1, 0, false}, {1, 1, true}} {
		got := vote(step.delta)
		if got.Votes != step.votes || got.VotedByMe != step.mine {
			t.Fatalf("after vote %+d: votes=%d mine=%v, want %d %v", step.delta, got.Votes, got.VotedByMe, step.votes, step.mine)
		}
	}
	ls, err := retro.ListRetroItems(e.ctx, connect.NewRequest(&jirav1.ListRetroItemsRequest{SprintId: sl.Msg.Sprints[0].Id}))
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range ls.Msg.Items {
		if i.Id == it.Msg.Item.Id && !i.VotedByMe {
			t.Fatal("ListRetroItems lost voted_by_me")
		}
	}
	if _, err := retro.VoteRetroItem(e.ctx, connect.NewRequest(&jirav1.VoteRetroItemRequest{Id: "nope", Delta: 1})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("vote on missing item: want NotFound, got %v", err)
	}
}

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

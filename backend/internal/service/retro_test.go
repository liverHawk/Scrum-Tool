package service_test

import (
	"testing"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
)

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

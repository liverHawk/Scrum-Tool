package service

import (
	"context"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	jirav1 "jira/backend/gen/jira/v1"
)

type RetroService struct{ *Deps }

const retroSelect = `SELECT r.id, r.sprint_id, r.category, r.content, COALESCE(r.author_id, ''), COALESCE(u.name, ''), r.votes, r.created_at
	FROM retro_items r LEFT JOIN users u ON u.id = r.author_id`

func scanRetro(r scanner) (*jirav1.RetroItem, error) {
	var it jirav1.RetroItem
	var cat string
	err := r.Scan(&it.Id, &it.SprintId, &cat, &it.Content, &it.AuthorId, &it.AuthorName, &it.Votes, &it.CreatedAt)
	it.Category = retroCategoryFromDB(cat)
	return &it, err
}

func (s *RetroService) getItem(ctx context.Context, id string) (*jirav1.RetroItem, error) {
	it, err := scanRetro(s.Store.QueryRow(ctx, retroSelect+` WHERE r.id = ?`, id))
	if err != nil {
		if isNoRows(err) {
			return nil, errNotFound("retro item")
		}
		return nil, errInternal(err)
	}
	return it, nil
}

func (s *RetroService) ListRetroItems(ctx context.Context, req *connect.Request[jirav1.ListRetroItemsRequest]) (*connect.Response[jirav1.ListRetroItemsResponse], error) {
	rows, err := s.Store.Query(ctx, retroSelect+` WHERE r.sprint_id = ? ORDER BY r.votes DESC, r.created_at`, req.Msg.SprintId)
	if err != nil {
		return nil, errInternal(err)
	}
	defer rows.Close()
	out := &jirav1.ListRetroItemsResponse{}
	for rows.Next() {
		it, err := scanRetro(rows)
		if err != nil {
			return nil, errInternal(err)
		}
		out.Items = append(out.Items, it)
	}
	return connect.NewResponse(out), rows.Err()
}

func (s *RetroService) CreateRetroItem(ctx context.Context, req *connect.Request[jirav1.CreateRetroItemRequest]) (*connect.Response[jirav1.CreateRetroItemResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	content := strings.TrimSpace(req.Msg.Content)
	if content == "" {
		return nil, errInvalid("content is required")
	}
	var n int
	if err := s.Store.QueryRow(ctx, `SELECT COUNT(*) FROM sprints WHERE id = ?`, req.Msg.SprintId).Scan(&n); err != nil {
		return nil, errInternal(err)
	}
	if n == 0 {
		return nil, errNotFound("sprint")
	}
	id := uuid.NewString()
	if _, err := s.Store.Exec(ctx, `INSERT INTO retro_items (id, sprint_id, category, content, author_id, votes, created_at) VALUES (?, ?, ?, ?, ?, 0, ?)`,
		id, req.Msg.SprintId, retroCategoryToDB(req.Msg.Category), content, user.Id, now()); err != nil {
		return nil, errInternal(err)
	}
	it, err := s.getItem(ctx, id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.CreateRetroItemResponse{Item: it}), nil
}

func (s *RetroService) UpdateRetroItem(ctx context.Context, req *connect.Request[jirav1.UpdateRetroItemRequest]) (*connect.Response[jirav1.UpdateRetroItemResponse], error) {
	content := strings.TrimSpace(req.Msg.Content)
	if content == "" {
		return nil, errInvalid("content is required")
	}
	res, err := s.Store.Exec(ctx, `UPDATE retro_items SET category = ?, content = ? WHERE id = ?`,
		retroCategoryToDB(req.Msg.Category), content, req.Msg.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound("retro item")
	}
	it, err := s.getItem(ctx, req.Msg.Id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.UpdateRetroItemResponse{Item: it}), nil
}

func (s *RetroService) DeleteRetroItem(ctx context.Context, req *connect.Request[jirav1.DeleteRetroItemRequest]) (*connect.Response[jirav1.DeleteRetroItemResponse], error) {
	res, err := s.Store.Exec(ctx, `DELETE FROM retro_items WHERE id = ?`, req.Msg.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound("retro item")
	}
	return connect.NewResponse(&jirav1.DeleteRetroItemResponse{}), nil
}

// VoteRetroItem adds or removes one vote. The count never goes below zero.
func (s *RetroService) VoteRetroItem(ctx context.Context, req *connect.Request[jirav1.VoteRetroItemRequest]) (*connect.Response[jirav1.VoteRetroItemResponse], error) {
	delta := 1
	if req.Msg.Delta < 0 {
		delta = -1
	}
	// CASE instead of MAX/GREATEST keeps the statement portable across SQLite and Postgres.
	res, err := s.Store.Exec(ctx, `UPDATE retro_items SET votes = CASE WHEN votes + ? < 0 THEN 0 ELSE votes + ? END WHERE id = ?`,
		delta, delta, req.Msg.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound("retro item")
	}
	it, err := s.getItem(ctx, req.Msg.Id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.VoteRetroItemResponse{Item: it}), nil
}

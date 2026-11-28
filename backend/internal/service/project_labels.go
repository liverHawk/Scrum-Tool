package service

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	"github.com/google/uuid"
	jirav1 "jira/backend/gen/jira/v1"
	"strings"
)

// ---- labels -----------------------------------------------------------------------

func (s *ProjectService) ListLabels(ctx context.Context, req *connect.Request[jirav1.ListLabelsRequest]) (*connect.Response[jirav1.ListLabelsResponse], error) {
	rows, err := s.Store.Query(ctx, `SELECT id, project_id, name, color FROM labels WHERE project_id = ? ORDER BY name`, req.Msg.ProjectId)
	if err != nil {
		return nil, errInternal(err)
	}
	defer rows.Close()
	out := &jirav1.ListLabelsResponse{}
	for rows.Next() {
		var l jirav1.Label
		if err := rows.Scan(&l.Id, &l.ProjectId, &l.Name, &l.Color); err != nil {
			return nil, errInternal(err)
		}
		out.Labels = append(out.Labels, &l)
	}
	return connect.NewResponse(out), rows.Err()
}

func (s *ProjectService) CreateLabel(ctx context.Context, req *connect.Request[jirav1.CreateLabelRequest]) (*connect.Response[jirav1.CreateLabelResponse], error) {
	name := strings.TrimSpace(req.Msg.Name)
	if name == "" {
		return nil, errInvalid("name is required")
	}
	if err := s.requireProject(ctx, req.Msg.ProjectId); err != nil {
		return nil, err
	}
	color := req.Msg.Color
	if color == "" {
		color = "#3b82f6"
	}
	l := &jirav1.Label{Id: uuid.NewString(), ProjectId: req.Msg.ProjectId, Name: name, Color: color}
	if _, err := s.Store.Exec(ctx, `INSERT INTO labels (id, project_id, name, color) VALUES (?, ?, ?, ?)`, l.Id, l.ProjectId, l.Name, l.Color); err != nil {
		var n int
		if s.Store.QueryRow(ctx, `SELECT COUNT(*) FROM labels WHERE project_id = ? AND name = ?`, l.ProjectId, name).Scan(&n) == nil && n > 0 {
			return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("label already exists"))
		}
		return nil, errInternal(err)
	}
	return connect.NewResponse(&jirav1.CreateLabelResponse{Label: l}), nil
}

func (s *ProjectService) DeleteLabel(ctx context.Context, req *connect.Request[jirav1.DeleteLabelRequest]) (*connect.Response[jirav1.DeleteLabelResponse], error) {
	res, err := s.Store.Exec(ctx, `DELETE FROM labels WHERE id = ?`, req.Msg.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound("label")
	}
	return connect.NewResponse(&jirav1.DeleteLabelResponse{}), nil
}

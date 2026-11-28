package service

import (
	"connectrpc.com/connect"
	"context"
	"github.com/google/uuid"
	jirav1 "jira/backend/gen/jira/v1"
	"strings"
)

func scanStatus(r scanner) (*jirav1.WorkflowStatus, error) {
	var st jirav1.WorkflowStatus
	var cat string
	err := r.Scan(&st.Id, &st.ProjectId, &st.Name, &cat, &st.Color, &st.Position)
	st.Category = categoryFromDB(cat)
	return &st, err
}

const statusCols = `id, project_id, name, category, color, position`

// ---- statuses ---------------------------------------------------------------------

func (s *ProjectService) listStatuses(ctx context.Context, projectID string) ([]*jirav1.WorkflowStatus, error) {
	rows, err := s.Store.Query(ctx, `SELECT `+statusCols+` FROM workflow_statuses WHERE project_id = ? ORDER BY position`, projectID)
	if err != nil {
		return nil, errInternal(err)
	}
	defer rows.Close()
	var out []*jirav1.WorkflowStatus
	for rows.Next() {
		st, err := scanStatus(rows)
		if err != nil {
			return nil, errInternal(err)
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *ProjectService) ListStatuses(ctx context.Context, req *connect.Request[jirav1.ListStatusesRequest]) (*connect.Response[jirav1.ListStatusesResponse], error) {
	sts, err := s.listStatuses(ctx, req.Msg.ProjectId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.ListStatusesResponse{Statuses: sts}), nil
}

func (s *ProjectService) CreateStatus(ctx context.Context, req *connect.Request[jirav1.CreateStatusRequest]) (*connect.Response[jirav1.CreateStatusResponse], error) {
	name := strings.TrimSpace(req.Msg.Name)
	if name == "" {
		return nil, errInvalid("name is required")
	}
	if err := s.requireProject(ctx, req.Msg.ProjectId); err != nil {
		return nil, err
	}
	color := req.Msg.Color
	if color == "" {
		color = "#64748b"
	}
	var maxPos int
	if err := s.Store.QueryRow(ctx, `SELECT COALESCE(MAX(position), -1) FROM workflow_statuses WHERE project_id = ?`, req.Msg.ProjectId).Scan(&maxPos); err != nil {
		return nil, errInternal(err)
	}
	st := &jirav1.WorkflowStatus{Id: uuid.NewString(), ProjectId: req.Msg.ProjectId, Name: name, Category: req.Msg.Category, Color: color, Position: int32(maxPos + 1)}
	if _, err := s.Store.Exec(ctx,
		`INSERT INTO workflow_statuses (id, project_id, name, category, color, position) VALUES (?, ?, ?, ?, ?, ?)`,
		st.Id, st.ProjectId, st.Name, categoryToDB(st.Category), st.Color, st.Position); err != nil {
		return nil, errInternal(err)
	}
	st.Category = categoryFromDB(categoryToDB(st.Category))
	return connect.NewResponse(&jirav1.CreateStatusResponse{Status: st}), nil
}

func (s *ProjectService) UpdateStatus(ctx context.Context, req *connect.Request[jirav1.UpdateStatusRequest]) (*connect.Response[jirav1.UpdateStatusResponse], error) {
	name := strings.TrimSpace(req.Msg.Name)
	if name == "" {
		return nil, errInvalid("name is required")
	}
	res, err := s.Store.Exec(ctx, `UPDATE workflow_statuses SET name = ?, category = ?, color = ? WHERE id = ?`,
		name, categoryToDB(req.Msg.Category), req.Msg.Color, req.Msg.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound("status")
	}
	st, err := scanStatus(s.Store.QueryRow(ctx, `SELECT `+statusCols+` FROM workflow_statuses WHERE id = ?`, req.Msg.Id))
	if err != nil {
		return nil, errInternal(err)
	}
	return connect.NewResponse(&jirav1.UpdateStatusResponse{Status: st}), nil
}

func (s *ProjectService) ReorderStatuses(ctx context.Context, req *connect.Request[jirav1.ReorderStatusesRequest]) (*connect.Response[jirav1.ReorderStatusesResponse], error) {
	existing, err := s.listStatuses(ctx, req.Msg.ProjectId)
	if err != nil {
		return nil, err
	}
	if len(existing) != len(req.Msg.StatusIds) {
		return nil, errInvalid("status_ids must list every status of the project exactly once")
	}
	known := map[string]bool{}
	for _, st := range existing {
		known[st.Id] = true
	}
	for _, id := range req.Msg.StatusIds {
		if !known[id] {
			return nil, errInvalid("unknown or duplicate status id: " + id)
		}
		delete(known, id)
	}
	tx, err := s.Store.BeginTx(ctx)
	if err != nil {
		return nil, errInternal(err)
	}
	defer tx.Rollback()
	for i, id := range req.Msg.StatusIds {
		if _, err := tx.Exec(ctx, `UPDATE workflow_statuses SET position = ? WHERE id = ? AND project_id = ?`, i, id, req.Msg.ProjectId); err != nil {
			return nil, errInternal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, errInternal(err)
	}
	sts, err := s.listStatuses(ctx, req.Msg.ProjectId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.ReorderStatusesResponse{Statuses: sts}), nil
}

func (s *ProjectService) DeleteStatus(ctx context.Context, req *connect.Request[jirav1.DeleteStatusRequest]) (*connect.Response[jirav1.DeleteStatusResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	st, err := scanStatus(s.Store.QueryRow(ctx, `SELECT `+statusCols+` FROM workflow_statuses WHERE id = ?`, req.Msg.Id))
	if err != nil {
		if isNoRows(err) {
			return nil, errNotFound("status")
		}
		return nil, errInternal(err)
	}
	tx, err := s.Store.BeginTx(ctx)
	if err != nil {
		return nil, errInternal(err)
	}
	defer tx.Rollback()
	if err := lockProject(ctx, tx, st.ProjectId); err != nil {
		return nil, err
	}
	// Count under the lock: two deletes racing on the last two statuses, or a move into this status,
	// must see each other.
	var exists, used, total int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM workflow_statuses WHERE id = ?`, st.Id).Scan(&exists); err != nil {
		return nil, errInternal(err)
	}
	if exists == 0 {
		return nil, errNotFound("status")
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM issues WHERE status_id = ?`, st.Id).Scan(&used); err != nil {
		return nil, errInternal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM workflow_statuses WHERE project_id = ?`, st.ProjectId).Scan(&total); err != nil {
		return nil, errInternal(err)
	}
	if total <= 1 {
		return nil, errInvalid("a project needs at least one status")
	}
	if used > 0 {
		fb := req.Msg.FallbackStatusId
		if fb == "" || fb == st.Id {
			return nil, errInvalid("fallback_status_id is required when issues use this status")
		}
		var ok int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM workflow_statuses WHERE id = ? AND project_id = ?`, fb, st.ProjectId).Scan(&ok); err != nil {
			return nil, errInternal(err)
		}
		if ok == 0 {
			return nil, errInvalid("fallback status must belong to the same project")
		}
		// Moved issues need status history, or burndown keeps replaying their old status.
		ids, err := collectIDs(ctx, tx, `SELECT id FROM issues WHERE status_id = ?`, st.Id)
		if err != nil {
			return nil, errInternal(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE issues SET status_id = ?, updated_at = ? WHERE status_id = ?`, fb, now(), st.Id); err != nil {
			return nil, errInternal(err)
		}
		for _, id := range ids {
			if err := recordHistory(ctx, tx, id, user.Id, "status_id", st.Id, fb); err != nil {
				return nil, errInternal(err)
			}
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workflow_statuses WHERE id = ?`, st.Id); err != nil {
		return nil, errInternal(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, errInternal(err)
	}
	return connect.NewResponse(&jirav1.DeleteStatusResponse{}), nil
}

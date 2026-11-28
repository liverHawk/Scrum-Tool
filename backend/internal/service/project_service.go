package service

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	jirav1 "jira/backend/gen/jira/v1"
)

type ProjectService struct{ *Deps }

var projectKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

const projectCols = `id, key, name, description, owner_id, issue_seq, created_at`

func scanProject(r scanner) (*jirav1.Project, error) {
	var p jirav1.Project
	err := r.Scan(&p.Id, &p.Key, &p.Name, &p.Description, &p.OwnerId, &p.IssueSeq, &p.CreatedAt)
	return &p, err
}

func scanStatus(r scanner) (*jirav1.WorkflowStatus, error) {
	var st jirav1.WorkflowStatus
	var cat string
	err := r.Scan(&st.Id, &st.ProjectId, &st.Name, &cat, &st.Color, &st.Position)
	st.Category = categoryFromDB(cat)
	return &st, err
}

const statusCols = `id, project_id, name, category, color, position`

func (s *ProjectService) getProject(ctx context.Context, id string) (*jirav1.Project, error) {
	p, err := scanProject(s.Store.QueryRow(ctx, `SELECT `+projectCols+` FROM projects WHERE id = ?`, id))
	if err != nil {
		if isNoRows(err) {
			return nil, errNotFound("project")
		}
		return nil, errInternal(err)
	}
	return p, nil
}

func (s *ProjectService) ListProjects(ctx context.Context, _ *connect.Request[jirav1.ListProjectsRequest]) (*connect.Response[jirav1.ListProjectsResponse], error) {
	rows, err := s.Store.Query(ctx, `SELECT `+projectCols+` FROM projects ORDER BY name`)
	if err != nil {
		return nil, errInternal(err)
	}
	defer rows.Close()
	out := &jirav1.ListProjectsResponse{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, errInternal(err)
		}
		out.Projects = append(out.Projects, p)
	}
	return connect.NewResponse(out), rows.Err()
}

func (s *ProjectService) GetProject(ctx context.Context, req *connect.Request[jirav1.GetProjectRequest]) (*connect.Response[jirav1.GetProjectResponse], error) {
	p, err := s.getProject(ctx, req.Msg.Id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.GetProjectResponse{Project: p}), nil
}

func (s *ProjectService) CreateProject(ctx context.Context, req *connect.Request[jirav1.CreateProjectRequest]) (*connect.Response[jirav1.CreateProjectResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	key := strings.ToUpper(strings.TrimSpace(req.Msg.Key))
	name := strings.TrimSpace(req.Msg.Name)
	if !projectKeyRe.MatchString(key) {
		return nil, errInvalid("key must be 2-10 uppercase letters/digits starting with a letter")
	}
	if name == "" {
		return nil, errInvalid("name is required")
	}
	var n int
	if err := s.Store.QueryRow(ctx, `SELECT COUNT(*) FROM projects WHERE key = ?`, key).Scan(&n); err != nil {
		return nil, errInternal(err)
	}
	if n > 0 {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("project key already in use"))
	}

	p := &jirav1.Project{Id: uuid.NewString(), Key: key, Name: name, Description: req.Msg.Description, OwnerId: user.Id, CreatedAt: now()}
	tx, err := s.Store.BeginTx(ctx)
	if err != nil {
		return nil, errInternal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ctx,
		`INSERT INTO projects (id, key, name, description, owner_id, issue_seq, created_at) VALUES (?, ?, ?, ?, ?, 0, ?)`,
		p.Id, p.Key, p.Name, p.Description, p.OwnerId, p.CreatedAt); err != nil {
		return nil, errInternal(err)
	}
	defaults := []struct{ name, cat, color string }{
		{"To Do", "TODO", "#64748b"},
		{"In Progress", "IN_PROGRESS", "#2563eb"},
		{"Done", "DONE", "#16a34a"},
	}
	for i, d := range defaults {
		if _, err := tx.Exec(ctx,
			`INSERT INTO workflow_statuses (id, project_id, name, category, color, position) VALUES (?, ?, ?, ?, ?, ?)`,
			uuid.NewString(), p.Id, d.name, d.cat, d.color, i); err != nil {
			return nil, errInternal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, errInternal(err)
	}
	return connect.NewResponse(&jirav1.CreateProjectResponse{Project: p}), nil
}

func (s *ProjectService) UpdateProject(ctx context.Context, req *connect.Request[jirav1.UpdateProjectRequest]) (*connect.Response[jirav1.UpdateProjectResponse], error) {
	name := strings.TrimSpace(req.Msg.Name)
	if name == "" {
		return nil, errInvalid("name is required")
	}
	res, err := s.Store.Exec(ctx, `UPDATE projects SET name = ?, description = ? WHERE id = ?`, name, req.Msg.Description, req.Msg.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound("project")
	}
	p, err := s.getProject(ctx, req.Msg.Id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.UpdateProjectResponse{Project: p}), nil
}

func (s *ProjectService) DeleteProject(ctx context.Context, req *connect.Request[jirav1.DeleteProjectRequest]) (*connect.Response[jirav1.DeleteProjectResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.getProject(ctx, req.Msg.Id)
	if err != nil {
		return nil, err
	}
	if p.OwnerId != user.Id {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the project owner can delete it"))
	}
	// issues.status_id has no ON DELETE action, so remove issues before statuses.
	// Deleting the project cascades to everything else; delete issues first explicitly.
	tx, err := s.Store.BeginTx(ctx)
	if err != nil {
		return nil, errInternal(err)
	}
	defer tx.Rollback()
	if err := lockProject(ctx, tx, p.Id); err != nil {
		return nil, err
	}
	// Read inside the transaction so an issue created concurrently can't be deleted without being de-indexed.
	var issueIDs []string
	if s.Search != nil {
		rows, err := tx.Query(ctx, `SELECT id FROM issues WHERE project_id = ?`, p.Id)
		if err != nil {
			return nil, errInternal(err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, errInternal(err)
			}
			issueIDs = append(issueIDs, id)
		}
		err = rows.Err()
		rows.Close() // release the connection before the next statement
		if err != nil {
			return nil, errInternal(err)
		}
	}
	// Break self-references so the issue delete is order-independent.
	if _, err := tx.Exec(ctx, `UPDATE issues SET epic_id = NULL, parent_id = NULL WHERE project_id = ?`, p.Id); err != nil {
		return nil, errInternal(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM issues WHERE project_id = ?`, p.Id); err != nil {
		return nil, errInternal(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM projects WHERE id = ?`, p.Id); err != nil {
		return nil, errInternal(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, errInternal(err)
	}
	for _, id := range issueIDs {
		s.SyncIssue(id)
	}
	return connect.NewResponse(&jirav1.DeleteProjectResponse{}), nil
}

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
		moved, err := tx.Query(ctx, `SELECT id FROM issues WHERE status_id = ?`, st.Id)
		if err != nil {
			return nil, errInternal(err)
		}
		var ids []string
		for moved.Next() {
			var id string
			if err := moved.Scan(&id); err != nil {
				moved.Close()
				return nil, errInternal(err)
			}
			ids = append(ids, id)
		}
		moved.Close()
		if err := moved.Err(); err != nil {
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

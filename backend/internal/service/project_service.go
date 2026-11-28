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

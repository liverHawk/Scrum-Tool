package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	jirav1 "jira/backend/gen/jira/v1"
)

type SprintService struct{ *Deps }

const (
	dateLayout        = "2006-01-02"
	sprintCols        = `id, project_id, name, goal, status, start_date, end_date, committed_points, completed_points, created_at`
	defaultSprintDays = 14
)

func scanSprint(r scanner) (*jirav1.Sprint, error) {
	var sp jirav1.Sprint
	var status string
	err := r.Scan(&sp.Id, &sp.ProjectId, &sp.Name, &sp.Goal, &status, &sp.StartDate, &sp.EndDate,
		&sp.CommittedPoints, &sp.CompletedPoints, &sp.CreatedAt)
	sp.Status = sprintStatusFromDB(status)
	return &sp, err
}

func (s *SprintService) getSprint(ctx context.Context, id string) (*jirav1.Sprint, error) {
	sp, err := scanSprint(s.Store.QueryRow(ctx, `SELECT `+sprintCols+` FROM sprints WHERE id = ?`, id))
	if err != nil {
		if isNoRows(err) {
			return nil, errNotFound("sprint")
		}
		return nil, errInternal(err)
	}
	return sp, nil
}

func validDate(s string) bool {
	if s == "" {
		return true
	}
	_, err := time.Parse(dateLayout, s)
	return err == nil
}

func checkDates(start, end string) error {
	if !validDate(start) || !validDate(end) {
		return errInvalid("dates must be formatted YYYY-MM-DD")
	}
	if start != "" && end != "" && end < start {
		return errInvalid("end_date must not be before start_date")
	}
	return nil
}

func (s *SprintService) ListSprints(ctx context.Context, req *connect.Request[jirav1.ListSprintsRequest]) (*connect.Response[jirav1.ListSprintsResponse], error) {
	rows, err := s.Store.Query(ctx, `SELECT `+sprintCols+` FROM sprints WHERE project_id = ? ORDER BY CASE WHEN start_date = '' THEN 1 ELSE 0 END, start_date, created_at, id`, req.Msg.ProjectId)
	if err != nil {
		return nil, errInternal(err)
	}
	defer rows.Close()
	out := &jirav1.ListSprintsResponse{}
	for rows.Next() {
		sp, err := scanSprint(rows)
		if err != nil {
			return nil, errInternal(err)
		}
		out.Sprints = append(out.Sprints, sp)
	}
	return connect.NewResponse(out), rows.Err()
}

func (s *SprintService) CreateSprint(ctx context.Context, req *connect.Request[jirav1.CreateSprintRequest]) (*connect.Response[jirav1.CreateSprintResponse], error) {
	m := req.Msg
	name := strings.TrimSpace(m.Name)
	if name == "" {
		return nil, errInvalid("name is required")
	}
	if err := checkDates(m.StartDate, m.EndDate); err != nil {
		return nil, err
	}
	if err := s.requireProject(ctx, m.ProjectId); err != nil {
		return nil, err
	}
	id := uuid.NewString()
	if _, err := s.Store.Exec(ctx,
		`INSERT INTO sprints (id, project_id, name, goal, status, start_date, end_date, created_at) VALUES (?, ?, ?, ?, 'FUTURE', ?, ?, ?)`,
		id, m.ProjectId, name, m.Goal, m.StartDate, m.EndDate, now()); err != nil {
		return nil, errInternal(err)
	}
	sp, err := s.getSprint(ctx, id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.CreateSprintResponse{Sprint: sp}), nil
}

func (s *SprintService) UpdateSprint(ctx context.Context, req *connect.Request[jirav1.UpdateSprintRequest]) (*connect.Response[jirav1.UpdateSprintResponse], error) {
	m := req.Msg
	cur, err := s.getSprint(ctx, m.Id)
	if err != nil {
		return nil, err
	}
	if cur.Status == jirav1.SprintStatus_SPRINT_STATUS_CLOSED {
		return nil, failedPrecondition("a closed sprint cannot be edited")
	}
	name := strings.TrimSpace(m.Name)
	if name == "" {
		return nil, errInvalid("name is required")
	}
	if err := checkDates(m.StartDate, m.EndDate); err != nil {
		return nil, err
	}
	if _, err := s.Store.Exec(ctx, `UPDATE sprints SET name = ?, goal = ?, start_date = ?, end_date = ? WHERE id = ?`,
		name, m.Goal, m.StartDate, m.EndDate, m.Id); err != nil {
		return nil, errInternal(err)
	}
	sp, err := s.getSprint(ctx, m.Id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.UpdateSprintResponse{Sprint: sp}), nil
}

func failedPrecondition(msg string) error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New(msg))
}

// sprintPoints sums story points of non-epic issues in a sprint, optionally only those in DONE statuses.
func (d *Deps) sprintPoints(ctx context.Context, sprintID string, doneOnly bool) (int32, error) {
	q := `SELECT COALESCE(SUM(i.story_points), 0) FROM issues i JOIN workflow_statuses st ON st.id = i.status_id
		WHERE i.sprint_id = ? AND i.type <> 'EPIC'`
	if doneOnly {
		q += ` AND st.category = 'DONE'`
	}
	var n int32
	err := d.Store.QueryRow(ctx, q, sprintID).Scan(&n)
	return n, err
}

func (s *SprintService) StartSprint(ctx context.Context, req *connect.Request[jirav1.StartSprintRequest]) (*connect.Response[jirav1.StartSprintResponse], error) {
	m := req.Msg
	cur, err := s.getSprint(ctx, m.Id)
	if err != nil {
		return nil, err
	}
	if cur.Status != jirav1.SprintStatus_SPRINT_STATUS_FUTURE {
		return nil, failedPrecondition("only a planned sprint can be started")
	}
	var active int
	if err := s.Store.QueryRow(ctx, `SELECT COUNT(*) FROM sprints WHERE project_id = ? AND status = 'ACTIVE'`, cur.ProjectId).Scan(&active); err != nil {
		return nil, errInternal(err)
	}
	if active > 0 {
		return nil, failedPrecondition("another sprint is already active")
	}
	start, end := firstNonEmpty(m.StartDate, cur.StartDate), firstNonEmpty(m.EndDate, cur.EndDate)
	if start == "" {
		start = time.Now().UTC().Format(dateLayout)
	}
	if end == "" {
		t, _ := time.Parse(dateLayout, start)
		end = t.AddDate(0, 0, defaultSprintDays-1).Format(dateLayout)
	}
	if err := checkDates(start, end); err != nil {
		return nil, err
	}
	goal := cur.Goal
	if m.Goal != "" {
		goal = m.Goal
	}
	committed, err := s.sprintPoints(ctx, cur.Id, false)
	if err != nil {
		return nil, errInternal(err)
	}
	// The guards live in the UPDATE itself so two concurrent starts cannot both activate a sprint.
	res, err := s.Store.Exec(ctx,
		`UPDATE sprints SET status = 'ACTIVE', start_date = ?, end_date = ?, goal = ?, committed_points = ?
		 WHERE id = ? AND status = 'FUTURE'
		   AND NOT EXISTS (SELECT 1 FROM sprints WHERE project_id = ? AND status = 'ACTIVE')`,
		start, end, goal, committed, cur.Id, cur.ProjectId)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, failedPrecondition("another sprint is already active")
	}
	sp, err := s.getSprint(ctx, cur.Id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.StartSprintResponse{Sprint: sp}), nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *SprintService) CompleteSprint(ctx context.Context, req *connect.Request[jirav1.CompleteSprintRequest]) (*connect.Response[jirav1.CompleteSprintResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	cur, err := s.getSprint(ctx, m.Id)
	if err != nil {
		return nil, err
	}
	if cur.Status != jirav1.SprintStatus_SPRINT_STATUS_ACTIVE {
		return nil, failedPrecondition("only an active sprint can be completed")
	}
	target := m.MoveUnfinishedToSprintId
	if target != "" {
		t, err := s.getSprint(ctx, target)
		if err != nil {
			return nil, err
		}
		if t.ProjectId != cur.ProjectId || t.Status != jirav1.SprintStatus_SPRINT_STATUS_FUTURE {
			return nil, errInvalid("target must be a planned sprint of the same project")
		}
	}
	tx, err := s.Store.BeginTx(ctx)
	if err != nil {
		return nil, errInternal(err)
	}
	defer tx.Rollback()
	if err := lockProject(ctx, tx, cur.ProjectId); err != nil {
		return nil, err
	}

	// Close first: the status guard makes a concurrent second completion fail instead of double-moving issues.
	res, err := tx.Exec(ctx, `UPDATE sprints SET status = 'CLOSED' WHERE id = ? AND status = 'ACTIVE'`, cur.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, failedPrecondition("only an active sprint can be completed")
	}
	if target != "" {
		var ok int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM sprints WHERE id = ? AND project_id = ? AND status = 'FUTURE'`, target, cur.ProjectId).Scan(&ok); err != nil {
			return nil, errInternal(err)
		}
		if ok == 0 {
			return nil, errInvalid("target must be a planned sprint of the same project")
		}
	}
	var completed int32
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(i.story_points), 0) FROM issues i JOIN workflow_statuses st ON st.id = i.status_id
		WHERE i.sprint_id = ? AND i.type <> 'EPIC' AND st.category = 'DONE'`, cur.Id).Scan(&completed); err != nil {
		return nil, errInternal(err)
	}

	// Unfinished = not in a DONE-category status. Epics stay put; they are not sprint work.
	rows, err := tx.Query(ctx, `SELECT i.id FROM issues i JOIN workflow_statuses st ON st.id = i.status_id
		WHERE i.sprint_id = ? AND st.category <> 'DONE' AND i.type <> 'EPIC'`, cur.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	var unfinished []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, errInternal(err)
		}
		unfinished = append(unfinished, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, errInternal(err)
	}
	for _, id := range unfinished {
		if _, err := tx.Exec(ctx, `UPDATE issues SET sprint_id = ?, updated_at = ? WHERE id = ?`, nullStr(target), now(), id); err != nil {
			return nil, errInternal(err)
		}
		if err := recordHistory(ctx, tx, id, user.Id, "sprint_id", cur.Id, target); err != nil {
			return nil, errInternal(err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE sprints SET completed_points = ? WHERE id = ?`, completed, cur.Id); err != nil {
		return nil, errInternal(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, errInternal(err)
	}
	sp, err := s.getSprint(ctx, cur.Id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.CompleteSprintResponse{Sprint: sp, MovedIssuesCount: int32(len(unfinished))}), nil
}

func (s *SprintService) DeleteSprint(ctx context.Context, req *connect.Request[jirav1.DeleteSprintRequest]) (*connect.Response[jirav1.DeleteSprintResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	cur, err := s.getSprint(ctx, req.Msg.Id)
	if err != nil {
		return nil, err
	}
	if cur.Status == jirav1.SprintStatus_SPRINT_STATUS_ACTIVE {
		return nil, failedPrecondition("complete the active sprint before deleting it")
	}
	tx, err := s.Store.BeginTx(ctx)
	if err != nil {
		return nil, errInternal(err)
	}
	defer tx.Rollback()
	if err := lockProject(ctx, tx, cur.ProjectId); err != nil {
		return nil, err
	}
	// issues.sprint_id is ON DELETE SET NULL, so contents return to the backlog; record that move first.
	rows, err := tx.Query(ctx, `SELECT id FROM issues WHERE sprint_id = ?`, cur.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, errInternal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, errInternal(err)
	}
	for _, id := range ids {
		if err := recordHistory(ctx, tx, id, user.Id, "sprint_id", cur.Id, ""); err != nil {
			return nil, errInternal(err)
		}
	}
	// Re-check inside the tx: a concurrent StartSprint must not get its sprint deleted (rollback undoes the history rows).
	res, err := tx.Exec(ctx, `DELETE FROM sprints WHERE id = ? AND status <> 'ACTIVE'`, cur.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, failedPrecondition("complete the active sprint before deleting it")
	}
	if err := tx.Commit(); err != nil {
		return nil, errInternal(err)
	}
	return connect.NewResponse(&jirav1.DeleteSprintResponse{}), nil
}

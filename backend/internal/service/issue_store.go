package service

import (
	"context"
	"database/sql"

	"github.com/google/uuid"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/internal/db"
)

// issueSelect lists issue columns plus subtask counters. Keep in sync with scanIssue.
const issueSelect = `
	SELECT i.id, i.project_id, i.key, i.type, i.title, i.description, i.status_id, i.priority,
	       i.story_points, i.rank, i.epic_id, i.parent_id, i.sprint_id, i.assignee_id, i.reporter_id,
	       i.start_date, i.due_date, i.created_at, i.updated_at,
	       (SELECT COUNT(*) FROM issues c WHERE c.parent_id = i.id),
	       (SELECT COUNT(*) FROM issues c JOIN workflow_statuses cs ON cs.id = c.status_id
	         WHERE c.parent_id = i.id AND cs.category = 'DONE')
	FROM issues i`

func scanIssue(r scanner) (*jirav1.Issue, error) {
	var is jirav1.Issue
	var typ, prio string
	var epic, parent, sprint, assignee, reporter sql.NullString
	var sub, subDone int
	err := r.Scan(&is.Id, &is.ProjectId, &is.Key, &typ, &is.Title, &is.Description, &is.StatusId, &prio,
		&is.StoryPoints, &is.Rank, &epic, &parent, &sprint, &assignee, &reporter,
		&is.StartDate, &is.DueDate, &is.CreatedAt, &is.UpdatedAt, &sub, &subDone)
	if err != nil {
		return nil, err
	}
	is.Type = issueTypeFromDB(typ)
	is.Priority = priorityFromDB(prio)
	is.EpicId, is.ParentId, is.SprintId = epic.String, parent.String, sprint.String
	is.AssigneeId, is.ReporterId = assignee.String, reporter.String
	is.SubtaskCount, is.SubtaskDoneCount = int32(sub), int32(subDone)
	return &is, nil
}

// querier is what *db.Store and *db.Tx have in common, so reads can run inside a transaction.
type querier interface {
	Query(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) *sql.Row
}

// queryIssues runs issueSelect with the given suffix and attaches labels in one extra query.
func queryIssues(ctx context.Context, s querier, suffix string, args ...any) ([]*jirav1.Issue, error) {
	rows, err := s.Query(ctx, issueSelect+" "+suffix, args...)
	if err != nil {
		return nil, err
	}
	var out []*jirav1.Issue
	for rows.Next() {
		is, err := scanIssue(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, is)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, attachLabels(ctx, s, out)
}

func attachLabels(ctx context.Context, s querier, issues []*jirav1.Issue) error {
	if len(issues) == 0 {
		return nil
	}
	byID := make(map[string]*jirav1.Issue, len(issues))
	ids := make([]string, 0, len(issues))
	for _, is := range issues {
		byID[is.Id] = is
		ids = append(ids, is.Id)
	}
	// Chunk to stay below SQLite's bound-variable limit.
	const chunk = 500
	for start := 0; start < len(ids); start += chunk {
		end := min(start+chunk, len(ids))
		part := ids[start:end]
		rows, err := s.Query(ctx, `SELECT il.issue_id, l.id, l.project_id, l.name, l.color
			FROM issue_labels il JOIN labels l ON l.id = il.label_id
			WHERE il.issue_id IN (`+placeholders(len(part))+`) ORDER BY l.name`, strsToAny(part)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var issueID string
			var l jirav1.Label
			if err := rows.Scan(&issueID, &l.Id, &l.ProjectId, &l.Name, &l.Color); err != nil {
				rows.Close()
				return err
			}
			byID[issueID].Labels = append(byID[issueID].Labels, &l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// readIssue reads one issue through the Store or, inside a transaction, the Tx.
func readIssue(ctx context.Context, q querier, id string) (*jirav1.Issue, error) {
	list, err := queryIssues(ctx, q, `WHERE i.id = ?`, id)
	if err != nil {
		return nil, errInternal(err)
	}
	if len(list) == 0 {
		return nil, errNotFound("issue")
	}
	return list[0], nil
}

// lockProject takes the project row's lock. Every transaction that writes issue rows takes it first, so
// they all share one lock order (project, then issues) and cannot deadlock on each other's rows, and the
// per-project rules checked inside them (one-level tree, closed sprints, rank gaps) see each other's
// committed work instead of racing past each other on Postgres. SQLite serializes writers anyway.
func lockProject(ctx context.Context, tx *db.Tx, projectID string) error {
	return lockRow(ctx, tx, "project", `UPDATE projects SET issue_seq = issue_seq WHERE id = ?`, projectID)
}

// lockProjectOfIssue is lockProject for the project an issue belongs to.
func lockProjectOfIssue(ctx context.Context, tx *db.Tx, issueID string) error {
	return lockRow(ctx, tx, "issue", `UPDATE projects SET issue_seq = issue_seq WHERE id = (SELECT project_id FROM issues WHERE id = ?)`, issueID)
}

// lockRow runs a no-op UPDATE as a row lock (Postgres) / write lock (SQLite) and reports NotFound(what)
// when it matched nothing, so it doubles as the existence check.
func lockRow(ctx context.Context, tx *db.Tx, what, update string, args ...any) error {
	res, err := tx.Exec(ctx, update, args...)
	if err != nil {
		return errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound(what)
	}
	return nil
}

// lockIssue write-locks an issue (its row in Postgres, the database in SQLite) and then reads it, all in
// tx; call lockProjectOfIssue first. Edits to one issue therefore serialize, and the old values written to issue_history, which burndown
// replays, are the values actually replaced rather than a stale read from before a concurrent edit.
func lockIssue(ctx context.Context, tx *db.Tx, id string) (*jirav1.Issue, error) {
	if err := lockRow(ctx, tx, "issue", `UPDATE issues SET updated_at = updated_at WHERE id = ?`, id); err != nil {
		return nil, err
	}
	return readIssue(ctx, tx, id)
}

// appendToList gives issues that are about to move into a sprint (or the backlog, for "") fresh ranks
// after that list's last one, keeping the order of ids. Ranks are unique only within a list (rebalancing
// renumbers each sprint from 1000), so an issue keeping its rank across lists could tie with one already
// there; clients cannot split a tie with midpoints, and it would sort by creation time. Call it while
// the issues are still in their old list. MoveIssue doesn't need it: the client sends the rank.
func appendToList(ctx context.Context, tx *db.Tx, projectID, sprintID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	cond, args := sprintCond(sprintID)
	var top float64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(rank), 0) FROM issues WHERE project_id = ? AND `+cond,
		append([]any{projectID}, args...)...).Scan(&top); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.Exec(ctx, `UPDATE issues SET rank = ? WHERE id = ?`, top+float64(i+1)*1000, id); err != nil {
			return err
		}
	}
	return nil
}

func recordHistory(ctx context.Context, tx *db.Tx, issueID, actorID, field, oldV, newV string) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO issue_history (id, issue_id, actor_id, field, old_value, new_value, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		uuid.NewString(), issueID, nullStr(actorID), field, oldV, newV, historyNow())
	return err
}

package service

import (
	"connectrpc.com/connect"
	"context"
	"github.com/google/uuid"
	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/internal/db"
	"strconv"
	"strings"
)

func (s *IssueService) CreateIssue(ctx context.Context, req *connect.Request[jirav1.CreateIssueRequest]) (*connect.Response[jirav1.CreateIssueResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	title := strings.TrimSpace(m.Title)
	if title == "" {
		return nil, errInvalid("title is required")
	}
	if m.StoryPoints < 0 {
		return nil, errInvalid("story_points must be >= 0")
	}
	typ := issueTypeToDB(m.Type)
	if err := s.requireProject(ctx, m.ProjectId); err != nil {
		return nil, err
	}
	statusID := m.StatusId
	if statusID == "" {
		if err := s.Store.QueryRow(ctx, `SELECT id FROM workflow_statuses WHERE project_id = ? ORDER BY position LIMIT 1`, m.ProjectId).Scan(&statusID); err != nil {
			return nil, errInternal(err)
		}
	}
	prio := priorityToDB(m.Priority)

	tx, err := s.Store.BeginTx(ctx)
	if err != nil {
		return nil, errInternal(err)
	}
	defer tx.Rollback()

	// Bumping the sequence is this transaction's project lock (see lockProject): it comes first, so the
	// checks below see a settled parent, epic and sprint.
	if _, err := tx.Exec(ctx, `UPDATE projects SET issue_seq = issue_seq + 1 WHERE id = ?`, m.ProjectId); err != nil {
		return nil, errInternal(err)
	}
	if err := validateRefs(ctx, tx, m.ProjectId, statusID, m.SprintId, m.EpicId, m.ParentId, m.AssigneeId); err != nil {
		return nil, err
	}
	if err := checkHierarchy(ctx, tx, "", typ, m.ParentId, m.EpicId); err != nil {
		return nil, err
	}
	if err := checkSprintOpen(ctx, tx, m.SprintId); err != nil {
		return nil, err
	}
	var key string
	var seq int
	if err := tx.QueryRow(ctx, `SELECT key, issue_seq FROM projects WHERE id = ?`, m.ProjectId).Scan(&key, &seq); err != nil {
		return nil, errInternal(err)
	}
	var maxRank float64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(rank), 0) FROM issues WHERE project_id = ?`, m.ProjectId).Scan(&maxRank); err != nil {
		return nil, errInternal(err)
	}

	id, ts := uuid.NewString(), now()
	if _, err := tx.Exec(ctx, `INSERT INTO issues
		(id, project_id, key, type, title, description, status_id, priority, story_points, rank,
		 epic_id, parent_id, sprint_id, assignee_id, reporter_id, start_date, due_date, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, m.ProjectId, key+"-"+strconv.Itoa(seq), typ, title, m.Description, statusID, prio, m.StoryPoints, maxRank+1000,
		nullStr(m.EpicId), nullStr(m.ParentId), nullStr(m.SprintId), nullStr(m.AssigneeId), user.Id,
		m.StartDate, m.DueDate, ts, ts); err != nil {
		return nil, errInternal(err)
	}
	for _, lid := range dedupe(m.LabelIds) {
		if err := insertIssueLabel(ctx, tx, id, lid, m.ProjectId); err != nil {
			return nil, err
		}
	}
	if err := recordHistory(ctx, tx, id, user.Id, "created", "", key+"-"+strconv.Itoa(seq)); err != nil {
		return nil, errInternal(err)
	}
	// Seed sprint history. Status and points baselines are not seeded: burndown takes them from the
	// first later change's old value (or the current value when nothing ever changed).
	if m.SprintId != "" {
		if err := recordHistory(ctx, tx, id, user.Id, "sprint_id", "", m.SprintId); err != nil {
			return nil, errInternal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, errInternal(err)
	}
	is, err := s.getIssue(ctx, id)
	if err != nil {
		return nil, err
	}
	s.SyncIssue(is.Id)
	return connect.NewResponse(&jirav1.CreateIssueResponse{Issue: is}), nil
}

func insertIssueLabel(ctx context.Context, tx *db.Tx, issueID, labelID, projectID string) error {
	var n int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM labels WHERE id = ? AND project_id = ?`, labelID, projectID).Scan(&n); err != nil {
		return errInternal(err)
	}
	if n == 0 {
		return errInvalid("label does not belong to this project")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO issue_labels (issue_id, label_id) VALUES (?, ?)`, issueID, labelID); err != nil {
		return errInternal(err)
	}
	return nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ---- Update -----------------------------------------------------------------------

type change struct {
	col, field, oldV, newV string
	val                    any
}

func (s *IssueService) UpdateIssue(ctx context.Context, req *connect.Request[jirav1.UpdateIssueRequest]) (*connect.Response[jirav1.UpdateIssueResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	m := req.Msg
	tx, err := s.Store.BeginTx(ctx)
	if err != nil {
		return nil, errInternal(err)
	}
	defer tx.Rollback()
	if err := lockProjectOfIssue(ctx, tx, m.Id); err != nil {
		return nil, err
	}
	cur, err := lockIssue(ctx, tx, m.Id)
	if err != nil {
		return nil, err
	}

	// A type change detaches what the new type cannot hold, unless the request sets it explicitly: any
	// type but Sub-task drops the parent (which also repairs older rows, e.g. a Task left with a parent),
	// and becoming an Epic drops the epic.
	if m.Type != nil && *m.Type != cur.Type {
		empty := ""
		if *m.Type != jirav1.IssueType_ISSUE_TYPE_SUBTASK && m.ParentId == nil && cur.ParentId != "" {
			m.ParentId = &empty
		}
		if *m.Type == jirav1.IssueType_ISSUE_TYPE_EPIC && m.EpicId == nil && cur.EpicId != "" {
			m.EpicId = &empty
		}
	}

	var changes []change
	str := func(col, old string, nv *string, nullable bool) {
		if nv == nil || *nv == old {
			return
		}
		var v any = *nv
		if nullable {
			v = nullStr(*nv)
		}
		changes = append(changes, change{col, col, old, *nv, v})
	}
	if m.Title != nil {
		t := strings.TrimSpace(*m.Title)
		if t == "" {
			return nil, errInvalid("title cannot be empty")
		}
		str("title", cur.Title, &t, false)
	}
	str("description", cur.Description, m.Description, false)
	str("status_id", cur.StatusId, m.StatusId, false)
	str("epic_id", cur.EpicId, m.EpicId, true)
	str("parent_id", cur.ParentId, m.ParentId, true)
	str("sprint_id", cur.SprintId, m.SprintId, true)
	str("assignee_id", cur.AssigneeId, m.AssigneeId, true)
	str("start_date", cur.StartDate, m.StartDate, false)
	str("due_date", cur.DueDate, m.DueDate, false)
	if m.Type != nil && *m.Type != cur.Type {
		changes = append(changes, change{"type", "type", issueTypeToDB(cur.Type), issueTypeToDB(*m.Type), issueTypeToDB(*m.Type)})
	}
	if m.Priority != nil && *m.Priority != cur.Priority {
		changes = append(changes, change{"priority", "priority", priorityToDB(cur.Priority), priorityToDB(*m.Priority), priorityToDB(*m.Priority)})
	}
	if m.StoryPoints != nil && *m.StoryPoints != cur.StoryPoints {
		if *m.StoryPoints < 0 {
			return nil, errInvalid("story_points must be >= 0")
		}
		changes = append(changes, change{"story_points", "story_points",
			strconv.Itoa(int(cur.StoryPoints)), strconv.Itoa(int(*m.StoryPoints)), *m.StoryPoints})
	}

	// Validate references that are changing (empty means "clear").
	pick := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	if err := validateRefs(ctx, tx, cur.ProjectId, pick(m.StatusId), pick(m.SprintId), pick(m.EpicId), pick(m.ParentId), pick(m.AssigneeId)); err != nil {
		return nil, err
	}
	if m.StatusId != nil && *m.StatusId == "" {
		return nil, errInvalid("status_id cannot be empty")
	}
	if m.ParentId != nil && *m.ParentId == m.Id || m.EpicId != nil && *m.EpicId == m.Id {
		return nil, errInvalid("an issue cannot reference itself")
	}
	changed := map[string]bool{}
	for _, c := range changes {
		changed[c.field] = true
	}
	typ, parent, epic := issueTypeToDB(cur.Type), cur.ParentId, cur.EpicId
	if m.Type != nil {
		typ = issueTypeToDB(*m.Type)
	}
	if m.ParentId != nil {
		parent = *m.ParentId
	}
	if m.EpicId != nil {
		epic = *m.EpicId
	}
	// Only the rules a change touches, so an older row that breaks an unrelated rule stays editable.
	if changed["type"] || changed["parent_id"] {
		if err := checkTree(ctx, tx, m.Id, typ, parent); err != nil {
			return nil, err
		}
	}
	if changed["type"] || changed["epic_id"] {
		if err := checkEpic(ctx, tx, m.Id, typ, epic, changed["type"]); err != nil {
			return nil, err
		}
	}
	if changed["sprint_id"] {
		if err := checkSprintOpen(ctx, tx, *m.SprintId); err != nil {
			return nil, err
		}
		if err := appendToList(ctx, tx, cur.ProjectId, *m.SprintId, []string{m.Id}); err != nil {
			return nil, errInternal(err)
		}
	}

	if len(changes) > 0 {
		sets := make([]string, 0, len(changes)+1)
		args := make([]any, 0, len(changes)+2)
		for _, c := range changes {
			sets = append(sets, c.col+" = ?")
			args = append(args, c.val)
		}
		sets, args = append(sets, "updated_at = ?"), append(args, now())
		args = append(args, m.Id)
		if _, err := tx.Exec(ctx, `UPDATE issues SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
			return nil, errInternal(err)
		}
		for _, c := range changes {
			if c.field == "description" { // avoid storing huge diffs
				c.oldV, c.newV = "", ""
			}
			if err := recordHistory(ctx, tx, m.Id, user.Id, c.field, c.oldV, c.newV); err != nil {
				return nil, errInternal(err)
			}
		}
	}

	if m.UpdateLabels {
		if _, err := tx.Exec(ctx, `DELETE FROM issue_labels WHERE issue_id = ?`, m.Id); err != nil {
			return nil, errInternal(err)
		}
		for _, lid := range dedupe(m.LabelIds) {
			if err := insertIssueLabel(ctx, tx, m.Id, lid, cur.ProjectId); err != nil {
				return nil, err
			}
		}
		if len(changes) == 0 {
			if _, err := tx.Exec(ctx, `UPDATE issues SET updated_at = ? WHERE id = ?`, now(), m.Id); err != nil {
				return nil, errInternal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, errInternal(err)
	}
	is, err := s.getIssue(ctx, m.Id)
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		if c.field == "title" || c.field == "description" { // the only indexed text
			s.SyncIssue(is.Id)
			break
		}
	}
	return connect.NewResponse(&jirav1.UpdateIssueResponse{Issue: is}), nil
}

func (s *IssueService) DeleteIssue(ctx context.Context, req *connect.Request[jirav1.DeleteIssueRequest]) (*connect.Response[jirav1.DeleteIssueResponse], error) {
	tx, err := s.Store.BeginTx(ctx)
	if err != nil {
		return nil, errInternal(err)
	}
	defer tx.Rollback()
	if err := lockProjectOfIssue(ctx, tx, req.Msg.Id); err != nil {
		return nil, err
	}
	// parent_id cascades, so sub-tasks vanish with the issue. Collect them in the same transaction as the
	// delete so none can slip in between, and de-index them too.
	gone, err := withDescendants(ctx, tx, s.Search != nil, req.Msg.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	res, err := tx.Exec(ctx, `DELETE FROM issues WHERE id = ?`, req.Msg.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound("issue")
	}
	if err := tx.Commit(); err != nil {
		return nil, errInternal(err)
	}
	for _, id := range gone {
		s.SyncIssue(id)
	}
	return connect.NewResponse(&jirav1.DeleteIssueResponse{}), nil
}

// withDescendants returns id plus every issue below it via parent_id. The walk only runs when index is
// true (semantic search on); otherwise just id comes back.
func withDescendants(ctx context.Context, tx *db.Tx, index bool, id string) ([]string, error) {
	out := []string{id}
	if !index {
		return out, nil
	}
	// checkHierarchy keeps new data acyclic, but rows written before it may still loop.
	seen := map[string]bool{id: true}
	for next := 0; next < len(out); next++ {
		rows, err := tx.Query(ctx, `SELECT id FROM issues WHERE parent_id = ?`, out[next])
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				rows.Close()
				return nil, err
			}
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
		err = rows.Err()
		rows.Close() // release the connection before the next statement
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

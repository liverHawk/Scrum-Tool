package service

import (
	"context"
)

// ---- Create -----------------------------------------------------------------------

// validateRefs checks that referenced status/sprint/epic/parent belong to the project.
func validateRefs(ctx context.Context, s querier, projectID, statusID, sprintID, epicID, parentID, assigneeID string) error {
	check := func(table, id, label string) error {
		if id == "" {
			return nil
		}
		var n int
		if err := s.QueryRow(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id = ? AND project_id = ?`, id, projectID).Scan(&n); err != nil {
			return errInternal(err)
		}
		if n == 0 {
			return errInvalid(label + " does not belong to this project")
		}
		return nil
	}
	if err := check("workflow_statuses", statusID, "status"); err != nil {
		return err
	}
	if err := check("sprints", sprintID, "sprint"); err != nil {
		return err
	}
	if err := check("issues", epicID, "epic"); err != nil {
		return err
	}
	if epicID != "" {
		var n int
		if err := s.QueryRow(ctx, `SELECT COUNT(*) FROM issues WHERE id = ? AND type = 'EPIC'`, epicID).Scan(&n); err != nil {
			return errInternal(err)
		}
		if n == 0 {
			return errInvalid("epic must be an issue of type Epic")
		}
	}
	if assigneeID != "" {
		var n int
		if err := s.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE id = ?`, assigneeID).Scan(&n); err != nil {
			return errInternal(err)
		}
		if n == 0 {
			return errInvalid("assignee does not exist")
		}
	}
	return check("issues", parentID, "parent issue")
}

// checkHierarchy enforces a one-level tree on an issue's final type/parent/epic: only sub-tasks have a
// parent, that parent is a Story/Task/Bug, and an Epic belongs to no epic. With a single level, parent
// cycles cannot form. id is empty for a new issue (it has no children yet). An update checks only the
// rules its changes touch (checkTree / checkEpic), so rows written before these rules existed can still
// be edited in other ways.
func checkHierarchy(ctx context.Context, s querier, id, typ, parentID, epicID string) error {
	if err := checkTree(ctx, s, id, typ, parentID); err != nil {
		return err
	}
	return checkEpic(ctx, s, id, typ, epicID, true)
}

// checkTree covers type and parent: run it when either changes.
func checkTree(ctx context.Context, s querier, id, typ, parentID string) error {
	if typ == "SUBTASK" && parentID == "" {
		return errInvalid("a subtask requires parent_id")
	}
	if typ != "SUBTASK" && parentID != "" {
		return errInvalid("only a subtask can have a parent")
	}
	if parentID != "" {
		var pt string
		if err := s.QueryRow(ctx, `SELECT type FROM issues WHERE id = ?`, parentID).Scan(&pt); err != nil {
			if isNoRows(err) {
				return errInvalid("parent issue does not exist")
			}
			return errInternal(err)
		}
		if pt == "SUBTASK" || pt == "EPIC" {
			return errInvalid("a subtask's parent must be a story, task or bug")
		}
	}
	if id != "" && (typ == "SUBTASK" || typ == "EPIC") {
		var n int
		if err := s.QueryRow(ctx, `SELECT COUNT(*) FROM issues WHERE parent_id = ?`, id).Scan(&n); err != nil {
			return errInternal(err)
		}
		if n > 0 {
			return errInvalid("an issue with subtasks cannot become an epic or a subtask")
		}
	}
	return nil
}

// checkEpic covers type and epic: run it when either changes. typeChanged says whether the type is
// changing, since only then can issues pointing at this one as their epic be orphaned.
func checkEpic(ctx context.Context, s querier, id, typ, epicID string, typeChanged bool) error {
	if typ == "EPIC" && epicID != "" {
		return errInvalid("an epic cannot belong to another epic")
	}
	if id != "" && typeChanged && typ != "EPIC" {
		var n int
		if err := s.QueryRow(ctx, `SELECT COUNT(*) FROM issues WHERE epic_id = ?`, id).Scan(&n); err != nil {
			return errInternal(err)
		}
		if n > 0 {
			return errInvalid("move this epic's issues out of it before changing its type")
		}
	}
	return nil
}

// checkSprintOpen rejects putting an issue into a closed sprint: its velocity is final and the backlog
// no longer shows it, so the issue would silently disappear.
func checkSprintOpen(ctx context.Context, s querier, sprintID string) error {
	if sprintID == "" {
		return nil
	}
	var status string
	if err := s.QueryRow(ctx, `SELECT status FROM sprints WHERE id = ?`, sprintID).Scan(&status); err != nil {
		if isNoRows(err) {
			return errInvalid("sprint does not exist")
		}
		return errInternal(err)
	}
	if status == "CLOSED" {
		return errInvalid("cannot add an issue to a closed sprint")
	}
	return nil
}

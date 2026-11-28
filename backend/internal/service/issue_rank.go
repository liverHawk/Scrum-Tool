package service

import (
	"context"
	"math"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/internal/db"
)

// minRankGap is how close two ranks in one list may get before the list is renumbered. Clients drop an
// issue at the midpoint of its neighbours, so each drop in the same spot halves the gap; float64 would run
// out after ~50 halvings, and this leaves a wide margin.
const minRankGap = 1e-6

// sprintCond matches the issues of one sprint, or of the backlog for "".
func sprintCond(sprintID string) (string, []any) {
	if sprintID == "" {
		return "sprint_id IS NULL", nil
	}
	return "sprint_id = ?", []any{sprintID}
}

// rebalanceRanks renumbers the issues of one sprint (or the backlog) to 1000, 2000, ... in their current
// order, in a single statement. Every list a client ranks in (a backlog list, a board column) lies within
// one sprint, so renumbering the sprint keeps every such list's order. Ranks of different sprints may
// then coincide, which is harmless: they are never compared.
func rebalanceRanks(ctx context.Context, tx *db.Tx, projectID, sprintID string) error {
	cond, args := sprintCond(sprintID)
	// UPDATE ... FROM needs SQLite 3.33+; both drivers are well past that.
	_, err := tx.Exec(ctx, `UPDATE issues SET rank = r.n * 1000.0
		FROM (SELECT id, ROW_NUMBER() OVER (ORDER BY rank, created_at, id) AS n FROM issues WHERE project_id = ? AND `+cond+`) r
		WHERE issues.id = r.id`, append([]any{projectID}, args...)...)
	return err
}

// MoveIssue updates status, sprint and rank in one call (board / backlog drag & drop).
func (s *IssueService) MoveIssue(ctx context.Context, req *connect.Request[jirav1.MoveIssueRequest]) (*connect.Response[jirav1.MoveIssueResponse], error) {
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
	// A move may rebalance, which writes every issue of a list; the project lock comes first (lockProject).
	if err := lockProjectOfIssue(ctx, tx, m.Id); err != nil {
		return nil, err
	}
	cur, err := lockIssue(ctx, tx, m.Id)
	if err != nil {
		return nil, err
	}
	newSprint := cur.SprintId
	if m.UpdateSprint {
		newSprint = m.SprintId
	}
	if err := validateRefs(ctx, tx, cur.ProjectId, m.StatusId, newSprint, "", "", ""); err != nil {
		return nil, err
	}
	if newSprint != cur.SprintId {
		if err := checkSprintOpen(ctx, tx, newSprint); err != nil {
			return nil, err
		}
	}
	newStatus := cur.StatusId
	if m.StatusId != "" {
		newStatus = m.StatusId
	}
	newRank := cur.Rank
	if m.Rank > 0 {
		newRank = m.Rank
	}

	if _, err := tx.Exec(ctx, `UPDATE issues SET status_id = ?, sprint_id = ?, rank = ?, updated_at = ? WHERE id = ?`,
		newStatus, nullStr(newSprint), newRank, now(), m.Id); err != nil {
		return nil, errInternal(err)
	}
	if newStatus != cur.StatusId {
		if err := recordHistory(ctx, tx, m.Id, user.Id, "status_id", cur.StatusId, newStatus); err != nil {
			return nil, errInternal(err)
		}
	}
	if newSprint != cur.SprintId {
		if err := recordHistory(ctx, tx, m.Id, user.Id, "sprint_id", cur.SprintId, newSprint); err != nil {
			return nil, errInternal(err)
		}
	}
	// Only the caller learns about a rebalance (via `rebalanced`). Other open screens keep the old scale
	// until they reload; there is no push channel yet to tell them.
	rebalanced := false
	if newRank != cur.Rank {
		// Only neighbours in the list the client ranked in count: the backlog (update_sprint) ranks within a
		// sprint across statuses, the board within one status column of a sprint. Ranks of other lists may
		// sit arbitrarily close without harm.
		cond, args := sprintCond(newSprint)
		q := `SELECT COUNT(*) FROM issues WHERE project_id = ? AND id <> ? AND type <> 'EPIC' AND ` + cond
		args = append([]any{cur.ProjectId, m.Id}, args...)
		if !m.UpdateSprint {
			q += ` AND status_id = ?`
			args = append(args, newStatus)
		}
		// The window grows with the rank: at large magnitudes float64 steps exceed minRankGap, and a fixed
		// window would be empty and miss even exact ties.
		gap := max(minRankGap, math.Abs(newRank)*1e-9)
		q += ` AND rank >= ? AND rank <= ?`
		args = append(args, newRank-gap, newRank+gap)
		var crowded int
		if err := tx.QueryRow(ctx, q, args...).Scan(&crowded); err != nil {
			return nil, errInternal(err)
		}
		if crowded > 0 || newRank < minRankGap {
			if err := rebalanceRanks(ctx, tx, cur.ProjectId, newSprint); err != nil {
				return nil, errInternal(err)
			}
			rebalanced = true
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, errInternal(err)
	}
	is, err := s.getIssue(ctx, m.Id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.MoveIssueResponse{Issue: is, Rebalanced: rebalanced}), nil
}

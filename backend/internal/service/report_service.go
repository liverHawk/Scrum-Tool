package service

import (
	"context"
	"time"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
)

type ReportService struct{ *Deps }

func (s *ReportService) GetBurndownReport(ctx context.Context, req *connect.Request[jirav1.GetBurndownReportRequest]) (*connect.Response[jirav1.GetBurndownReportResponse], error) {
	sp, err := scanSprint(s.Store.QueryRow(ctx, `SELECT `+sprintCols+` FROM sprints WHERE id = ?`, req.Msg.SprintId))
	if err != nil {
		if isNoRows(err) {
			return nil, errNotFound("sprint")
		}
		return nil, errInternal(err)
	}
	out := &jirav1.GetBurndownReportResponse{Sprint: sp}

	// Candidate issues: currently in the sprint, or ever moved into/out of it.
	rows, err := s.Store.Query(ctx, `
		SELECT i.id, COALESCE(i.sprint_id, ''), i.status_id, i.story_points
		FROM issues i
		WHERE i.type <> 'EPIC' AND (i.sprint_id = ? OR i.id IN
			(SELECT issue_id FROM issue_history WHERE field = 'sprint_id' AND (old_value = ? OR new_value = ?)))`,
		sp.Id, sp.Id, sp.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	byID := map[string]*burnIssue{}
	var list []*burnIssue
	var ids []string
	for rows.Next() {
		var id string
		b := &burnIssue{}
		if err := rows.Scan(&id, &b.curSprint, &b.curStatus, &b.curPoints); err != nil {
			rows.Close()
			return nil, errInternal(err)
		}
		byID[id] = b
		list = append(list, b)
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, errInternal(err)
	}

	if len(ids) > 0 {
		for start := 0; start < len(ids); start += 500 {
			part := ids[start:min(start+500, len(ids))]
			hr, err := s.Store.Query(ctx, `SELECT issue_id, field, old_value, new_value, created_at FROM issue_history
				WHERE field IN ('sprint_id', 'status_id', 'story_points') AND issue_id IN (`+placeholders(len(part))+`)
				ORDER BY created_at`, strsToAny(part)...)
			if err != nil {
				return nil, errInternal(err)
			}
			for hr.Next() {
				var id, field, oldV, newV, created string
				if err := hr.Scan(&id, &field, &oldV, &newV, &created); err != nil {
					hr.Close()
					return nil, errInternal(err)
				}
				at, perr := time.Parse(time.RFC3339, created)
				if perr != nil {
					continue
				}
				e := histEvent{at: at, oldV: oldV, newV: newV}
				b := byID[id]
				switch field {
				case "sprint_id":
					b.sprintEv = append(b.sprintEv, e)
				case "status_id":
					b.statusEv = append(b.statusEv, e)
				case "story_points":
					b.pointsEv = append(b.pointsEv, e)
				}
			}
			hr.Close()
		}
		for _, b := range list {
			sortEvents(b.sprintEv)
			sortEvents(b.statusEv)
			sortEvents(b.pointsEv)
		}
	}

	done, err := s.doneStatuses(ctx, sp.ProjectId)
	if err != nil {
		return nil, err
	}

	start, e1 := time.Parse(dateLayout, sp.StartDate)
	end, e2 := time.Parse(dateLayout, sp.EndDate)
	if e1 != nil || e2 != nil {
		// Not scheduled yet: report current total only.
		for _, b := range list {
			if b.curSprint == sp.Id {
				out.TotalPoints += int32(b.curPoints)
			}
		}
		return connect.NewResponse(out), nil
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	total, pts := computeBurndown(sp.Id, start, end, today, list, done)
	out.TotalPoints = int32(total)
	for _, p := range pts {
		// actual_remaining < 0 marks days that have not happened yet.
		out.Points = append(out.Points, &jirav1.BurndownPoint{Date: p.date, IdealRemaining: p.ideal, ActualRemaining: p.actual})
	}
	return connect.NewResponse(out), nil
}

func (s *ReportService) doneStatuses(ctx context.Context, projectID string) (map[string]bool, error) {
	rows, err := s.Store.Query(ctx, `SELECT id FROM workflow_statuses WHERE project_id = ? AND category = 'DONE'`, projectID)
	if err != nil {
		return nil, errInternal(err)
	}
	defer rows.Close()
	done := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, errInternal(err)
		}
		done[id] = true
	}
	return done, rows.Err()
}

func (s *ReportService) GetVelocityReport(ctx context.Context, req *connect.Request[jirav1.GetVelocityReportRequest]) (*connect.Response[jirav1.GetVelocityReportResponse], error) {
	rows, err := s.Store.Query(ctx, `SELECT `+sprintCols+` FROM sprints WHERE project_id = ? AND status <> 'FUTURE' ORDER BY CASE WHEN start_date = '' THEN 1 ELSE 0 END, start_date, created_at, id`, req.Msg.ProjectId)
	if err != nil {
		return nil, errInternal(err)
	}
	var sprints []*jirav1.Sprint
	for rows.Next() {
		sp, err := scanSprint(rows)
		if err != nil {
			rows.Close()
			return nil, errInternal(err)
		}
		sprints = append(sprints, sp)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, errInternal(err)
	}
	out := &jirav1.GetVelocityReportResponse{}
	for _, sp := range sprints {
		bar := &jirav1.VelocityBar{SprintId: sp.Id, SprintName: sp.Name, Status: sp.Status,
			CommittedPoints: sp.CommittedPoints, CompletedPoints: sp.CompletedPoints}
		if sp.Status == jirav1.SprintStatus_SPRINT_STATUS_ACTIVE {
			n, err := s.sprintPoints(ctx, sp.Id, true) // live value while the sprint runs
			if err != nil {
				return nil, errInternal(err)
			}
			bar.CompletedPoints = n
		}
		out.Bars = append(out.Bars, bar)
	}
	return connect.NewResponse(out), nil
}

func (s *ReportService) GetEpicRoadmap(ctx context.Context, req *connect.Request[jirav1.GetEpicRoadmapRequest]) (*connect.Response[jirav1.GetEpicRoadmapResponse], error) {
	epics, err := queryIssues(ctx, s.Store, `WHERE i.project_id = ? AND i.type = 'EPIC' ORDER BY i.start_date, i.rank`, req.Msg.ProjectId)
	if err != nil {
		return nil, errInternal(err)
	}
	children, err := queryIssues(ctx, s.Store, `WHERE i.project_id = ? AND i.epic_id IS NOT NULL AND i.type NOT IN ('EPIC', 'SUBTASK') ORDER BY i.rank`, req.Msg.ProjectId)
	if err != nil {
		return nil, errInternal(err)
	}
	done, err := s.doneStatuses(ctx, req.Msg.ProjectId)
	if err != nil {
		return nil, err
	}
	items := make(map[string]*jirav1.EpicRoadmapItem, len(epics))
	out := &jirav1.GetEpicRoadmapResponse{}
	for _, e := range epics {
		it := &jirav1.EpicRoadmapItem{Epic: e}
		items[e.Id] = it
		out.Epics = append(out.Epics, it)
	}
	for _, c := range children {
		it := items[c.EpicId]
		if it == nil {
			continue
		}
		it.Children = append(it.Children, c)
		it.TotalIssues++
		it.TotalPoints += c.StoryPoints
		if done[c.StatusId] {
			it.DoneIssues++
			it.DonePoints += c.StoryPoints
		}
	}
	return connect.NewResponse(out), nil
}

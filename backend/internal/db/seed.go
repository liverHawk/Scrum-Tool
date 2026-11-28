package db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

func SeedIfEmpty(ctx context.Context, s *Store) error {
	var userCount int
	if err := s.QueryRow(ctx, "SELECT COUNT(*) FROM users").Scan(&userCount); err != nil {
		return fmt.Errorf("check users count: %w", err)
	}
	if userCount > 0 {
		return nil
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)

	demoID := uuid.NewString()
	aliceID := uuid.NewString()

	tx, err := s.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Users
	_, err = tx.Exec(ctx,
		`INSERT INTO users (id, email, password_hash, name, avatar_url, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		demoID, "demo@example.com", "", "Demo Scrum Master", "", nowStr,
	)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO users (id, email, password_hash, name, avatar_url, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		aliceID, "alice@example.com", "", "Alice Engineer", "", nowStr,
	)
	if err != nil {
		return err
	}

	// Project
	projID := uuid.NewString()
	_, err = tx.Exec(ctx,
		`INSERT INTO projects (id, key, name, description, owner_id, issue_seq, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		projID, "SCRUM", "Scrum Platform", "Sample agile workspace for sprint planning, kanban board, and retrospectives.", demoID, 14, nowStr,
	)
	if err != nil {
		return err
	}

	// Workflow Statuses
	stTodo := uuid.NewString()
	stProg := uuid.NewString()
	stRev := uuid.NewString()
	stDone := uuid.NewString()
	statuses := []struct {
		id, name, cat, color string
		pos                  int
	}{
		{stTodo, "To Do", "TODO", "#64748b", 0},
		{stProg, "In Progress", "IN_PROGRESS", "#2563eb", 1},
		{stRev, "In Review", "IN_PROGRESS", "#d97706", 2},
		{stDone, "Done", "DONE", "#16a34a", 3},
	}
	for _, st := range statuses {
		if _, err := tx.Exec(ctx,
			`INSERT INTO workflow_statuses (id, project_id, name, category, color, position) VALUES (?, ?, ?, ?, ?, ?)`,
			st.id, projID, st.name, st.cat, st.color, st.pos,
		); err != nil {
			return err
		}
	}

	// Labels
	lblFrontend := uuid.NewString()
	lblBackend := uuid.NewString()
	lblAI := uuid.NewString()
	lblUrgent := uuid.NewString()
	for _, l := range []struct{ id, name, color string }{
		{lblFrontend, "frontend", "#0ea5e9"},
		{lblBackend, "backend", "#8b5cf6"},
		{lblAI, "ai", "#ec4899"},
		{lblUrgent, "urgent", "#ef4444"},
	} {
		if _, err := tx.Exec(ctx,
			`INSERT INTO labels (id, project_id, name, color) VALUES (?, ?, ?, ?)`,
			l.id, projID, l.name, l.color,
		); err != nil {
			return err
		}
	}

	// Sprints
	day := func(offset int) string {
		return now.AddDate(0, 0, offset).Format("2006-01-02")
	}
	ts := func(offsetDays int) string {
		return now.AddDate(0, 0, offsetDays).Format(time.RFC3339)
	}
	// Comments and history use the services' fixed-width nanosecond format, which keeps their string
	// order chronological (see migration 006).
	tsN := func(offsetDays int) string {
		return now.AddDate(0, 0, offsetDays).Format("2006-01-02T15:04:05.000000000Z")
	}

	sp1 := uuid.NewString()
	sp2 := uuid.NewString()
	sp3 := uuid.NewString()
	sp4 := uuid.NewString()

	sprints := []struct {
		id, name, goal, status, start, end string
		committed, completed               int
	}{
		{sp1, "Sprint 1", "Core authentication & workspace setup", "CLOSED", day(-28), day(-15), 13, 13},
		{sp2, "Sprint 2", "Kanban board drag-and-drop & backlog", "CLOSED", day(-14), day(-1), 16, 13},
		{sp3, "Sprint 3", "Reports, Roadmap & Gemini AI Assistant", "ACTIVE", day(-5), day(9), 18, 5},
		{sp4, "Sprint 4", "Cloud Run deployment & polish", "FUTURE", day(10), day(23), 0, 0},
	}
	for _, sp := range sprints {
		if _, err := tx.Exec(ctx,
			`INSERT INTO sprints (id, project_id, name, goal, status, start_date, end_date, committed_points, completed_points, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sp.id, projID, sp.name, sp.goal, sp.status, sp.start, sp.end, sp.committed, sp.completed, nowStr,
		); err != nil {
			return err
		}
	}

	// Epics
	epic1 := uuid.NewString()
	epic2 := uuid.NewString()
	epic3 := uuid.NewString()
	insertIssue := func(id, key, typ, title, desc, statusID, priority string, pts int, rank float64, epicID, parentID, sprintID, assigneeID, start, due, created string) error {
		var ePtr, pPtr, sPtr, aPtr any
		if epicID != "" {
			ePtr = epicID
		}
		if parentID != "" {
			pPtr = parentID
		}
		if sprintID != "" {
			sPtr = sprintID
		}
		if assigneeID != "" {
			aPtr = assigneeID
		}
		_, err := tx.Exec(ctx,
			`INSERT INTO issues (id, project_id, key, type, title, description, status_id, priority, story_points, rank, epic_id, parent_id, sprint_id, assignee_id, reporter_id, start_date, due_date, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, projID, key, typ, title, desc, statusID, priority, pts, rank, ePtr, pPtr, sPtr, aPtr, demoID, start, due, created, created,
		)
		return err
	}

	if err := insertIssue(epic1, "SCRUM-1", "EPIC", "Auth & Workspace Foundation", "User authentication, Google OAuth, and project setup.", stDone, "HIGH", 0, 100, "", "", "", demoID, day(-28), day(-10), ts(-28)); err != nil {
		return err
	}
	if err := insertIssue(epic2, "SCRUM-2", "EPIC", "Scrum Board & Backlog Planning", "Interactive sprint board, backlog prioritization, and custom workflows.", stProg, "HIGH", 0, 200, "", "", "", demoID, day(-14), day(9), ts(-14)); err != nil {
		return err
	}
	if err := insertIssue(epic3, "SCRUM-3", "EPIC", "Analytics, Retro & Gemini AI", "Burndown, velocity charts, KPT retro, and AI-powered story breakdown.", stProg, "MEDIUM", 0, 300, "", "", "", aliceID, day(-5), day(23), ts(-6)); err != nil {
		return err
	}

	// Sprint 1 & 2 closed issues
	i4 := uuid.NewString()
	i5 := uuid.NewString()
	i6 := uuid.NewString()
	if err := insertIssue(i4, "SCRUM-4", "STORY", "Implement session cookie & bcrypt login", "Support email/password authentication with HTTP-only cookies.", stDone, "HIGH", 5, 100, epic1, "", sp1, demoID, day(-28), day(-20), ts(-28)); err != nil {
		return err
	}
	if err := insertIssue(i5, "SCRUM-5", "TASK", "Configure ConnectRPC server with CORS", "Expose all RPC services over HTTP/2 h2c.", stDone, "MEDIUM", 8, 200, epic1, "", sp1, aliceID, day(-26), day(-16), ts(-26)); err != nil {
		return err
	}
	if err := insertIssue(i6, "SCRUM-6", "STORY", "Build Kanban board with CDK Drag & Drop", "Drag issues across workflow columns with optimistic UI updates.", stDone, "HIGHEST", 8, 100, epic2, "", sp2, demoID, day(-14), day(-4), ts(-14)); err != nil {
		return err
	}
	i7 := uuid.NewString()
	if err := insertIssue(i7, "SCRUM-7", "BUG", "Fix rank ordering when moving to empty column", "Ensure float rank recalculates cleanly on empty target list.", stDone, "HIGH", 5, 200, epic2, "", sp2, aliceID, day(-10), day(-2), ts(-10)); err != nil {
		return err
	}

	// Sprint 3 (ACTIVE) issues
	i8 := uuid.NewString()
	i9 := uuid.NewString()
	i10 := uuid.NewString()
	i11 := uuid.NewString()
	if err := insertIssue(i8, "SCRUM-8", "STORY", "Burndown & Velocity Charts with Chart.js", "## Acceptance Criteria\n- Render ideal vs actual burndown line\n- Display committed vs completed velocity bars", stDone, "HIGH", 5, 100, epic3, "", sp3, demoID, day(-5), day(-1), ts(-5)); err != nil {
		return err
	}
	if err := insertIssue(i9, "SCRUM-9", "STORY", "Gemini AI Story Breakdown & Estimation", "Integrate `google.golang.org/genai` using `gemini-2.5-flash` structured output.", stRev, "HIGH", 5, 200, epic3, "", sp3, aliceID, day(-4), day(3), ts(-5)); err != nil {
		return err
	}
	if err := insertIssue(i10, "SCRUM-10", "TASK", "Epic Roadmap Timeline View", "Render epic progress bars over weekly/monthly timeline.", stProg, "MEDIUM", 5, 300, epic3, "", sp3, demoID, day(-3), day(5), ts(-5)); err != nil {
		return err
	}
	if err := insertIssue(i11, "SCRUM-11", "BUG", "Dark theme contrast on status chips", "Adjust Material 3 chip contrast in dark mode.", stTodo, "LOW", 3, 400, epic2, "", sp3, aliceID, day(-2), day(7), ts(-5)); err != nil {
		return err
	}

	// Subtasks for SCRUM-9
	sub1 := uuid.NewString()
	sub2 := uuid.NewString()
	if err := insertIssue(sub1, "SCRUM-12", "SUBTASK", "Add JSON Schema for BreakdownStory response", "Define structured output schema for Gemini.", stDone, "MEDIUM", 0, 100, epic3, i9, sp3, aliceID, "", "", ts(-4)); err != nil {
		return err
	}
	if err := insertIssue(sub2, "SCRUM-13", "SUBTASK", "Wire AI buttons in Issue Detail drawer", "Show graceful message when GEMINI_API_KEY is missing.", stTodo, "MEDIUM", 0, 200, epic3, i9, sp3, demoID, "", "", ts(-4)); err != nil {
		return err
	}

	// Backlog / Sprint 4 issue
	i14 := uuid.NewString()
	if err := insertIssue(i14, "SCRUM-14", "STORY", "Cloud Run multi-stage Dockerfile & Cloud SQL guide", "Package Angular SPA and Go binary into a single lightweight container.", stTodo, "MEDIUM", 5, 100, epic3, "", sp4, demoID, "", "", ts(-2)); err != nil {
		return err
	}

	// Issue Labels
	for _, il := range [][2]string{
		{i4, lblBackend}, {i5, lblBackend},
		{i6, lblFrontend}, {i7, lblFrontend},
		{i8, lblFrontend}, {i9, lblAI}, {i9, lblBackend},
		{i10, lblFrontend}, {i11, lblFrontend}, {i11, lblUrgent},
	} {
		if _, err := tx.Exec(ctx, `INSERT INTO issue_labels (issue_id, label_id) VALUES (?, ?)`, il[0], il[1]); err != nil {
			return err
		}
	}

	// Issue Link
	if _, err := tx.Exec(ctx,
		`INSERT INTO issue_links (id, source_issue_id, target_issue_id, link_type) VALUES (?, ?, ?, ?)`,
		uuid.NewString(), i9, i14, "BLOCKS",
	); err != nil {
		return err
	}

	// Comment
	if _, err := tx.Exec(ctx,
		`INSERT INTO comments (id, issue_id, author_id, body, created_at) VALUES (?, ?, ?, ?, ?)`,
		uuid.NewString(), i9, demoID, "Let's make sure the UI displays a clear setup hint if `GEMINI_API_KEY` is not configured.", tsN(-2),
	); err != nil {
		return err
	}

	// Issue History for Sprint 3 Burndown
	histories := []struct {
		issueID, actorID, field, oldVal, newVal, created string
	}{
		{i8, demoID, "sprint_id", "", sp3, tsN(-5)},
		{i9, demoID, "sprint_id", "", sp3, tsN(-5)},
		{i10, demoID, "sprint_id", "", sp3, tsN(-5)},
		{i11, demoID, "sprint_id", "", sp3, tsN(-5)},
		{i8, demoID, "status_id", stTodo, stProg, tsN(-4)},
		{i8, demoID, "status_id", stProg, stDone, tsN(-2)},
		{i9, aliceID, "status_id", stTodo, stProg, tsN(-3)},
		{i9, aliceID, "status_id", stProg, stRev, tsN(-1)},
		{i10, demoID, "status_id", stTodo, stProg, tsN(-2)},
	}
	for _, h := range histories {
		if _, err := tx.Exec(ctx,
			`INSERT INTO issue_history (id, issue_id, actor_id, field, old_value, new_value, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			uuid.NewString(), h.issueID, h.actorID, h.field, h.oldVal, h.newVal, h.created,
		); err != nil {
			return err
		}
	}

	// Retro items
	retros := []struct {
		sprintID, cat, content, author string
		votes                          int
	}{
		{sp3, "KEEP", "Protobuf + ConnectRPC kept frontend and backend types 100% aligned.", demoID, 4},
		{sp3, "KEEP", "Daily async standups in issue comments reduced meeting time.", aliceID, 3},
		{sp3, "PROBLEM", "Story point estimation on AI tasks varied widely before spikes.", aliceID, 2},
		{sp3, "TRY", "Run a 15-minute spike before committing unknown third-party SDKs.", demoID, 5},
		{sp2, "KEEP", "CDK Drag & Drop optimistic updates made the board feel snappy.", demoID, 3},
	}
	for _, r := range retros {
		if _, err := tx.Exec(ctx,
			`INSERT INTO retro_items (id, sprint_id, category, content, author_id, votes, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			uuid.NewString(), r.sprintID, r.cat, r.content, r.author, r.votes, nowStr,
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"database/sql"
	"errors"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/internal/db"
)

type IssueService struct{ *Deps }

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

func (s *IssueService) getIssue(ctx context.Context, id string) (*jirav1.Issue, error) {
	return readIssue(ctx, s.Store, id)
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

// ---- List / Get -------------------------------------------------------------------

func (s *IssueService) ListIssues(ctx context.Context, req *connect.Request[jirav1.ListIssuesRequest]) (*connect.Response[jirav1.ListIssuesResponse], error) {
	m := req.Msg
	if m.ProjectId == "" {
		return nil, errInvalid("project_id is required")
	}
	conds := []string{"i.project_id = ?"}
	args := []any{m.ProjectId}
	if m.SprintId != "" {
		conds, args = append(conds, "i.sprint_id = ?"), append(args, m.SprintId)
	}
	if m.BacklogOnly {
		conds = append(conds, "i.sprint_id IS NULL")
	}
	if m.EpicId != "" {
		conds, args = append(conds, "i.epic_id = ?"), append(args, m.EpicId)
	}
	if m.Type != jirav1.IssueType_ISSUE_TYPE_UNSPECIFIED {
		conds, args = append(conds, "i.type = ?"), append(args, issueTypeToDB(m.Type))
	}
	if m.Priority != jirav1.IssuePriority_ISSUE_PRIORITY_UNSPECIFIED {
		conds, args = append(conds, "i.priority = ?"), append(args, priorityToDB(m.Priority))
	}
	if m.StatusId != "" {
		conds, args = append(conds, "i.status_id = ?"), append(args, m.StatusId)
	}
	if m.OpenSprintsOnly {
		conds = append(conds, `(i.type = 'EPIC' OR i.sprint_id IS NULL OR i.sprint_id IN (SELECT id FROM sprints WHERE status <> 'CLOSED'))`)
	}
	order := "i.rank, i.created_at, i.id" // id makes offset pages deterministic: ranks repeat across sprints
	q := strings.TrimSpace(m.Search)
	if q != "" {
		like := "%" + strings.ToLower(escapeLike(q)) + "%"
		conds = append(conds, `(LOWER(i.title) LIKE ? ESCAPE '\' OR LOWER(i.key) LIKE ? ESCAPE '\')`)
		args = append(args, like, like)
	}
	// page_size 0 keeps the old "everything" behaviour; otherwise offset paging (issues move while a
	// client pages, so a keyset on rank would be no more stable).
	size := 0
	if m.PageSize != 0 {
		var err error
		if size, err = pageSize(m.PageSize, maxIssuePageSize); err != nil {
			return nil, err
		}
	}
	// The token carries a fingerprint of the filters, so a token from one query can't page through another.
	fp := listFingerprint(m)
	offset := 0
	if f, err := decodeToken(m.PageToken, "issues", 2); err != nil {
		return nil, err
	} else if f != nil {
		if offset, err = strconv.Atoi(f[0]); err != nil || offset < 0 || size == 0 || f[1] != fp {
			return nil, errInvalid("invalid page_token (it belongs to a different query)")
		}
	}
	suffix := "WHERE " + strings.Join(conds, " AND ")
	if q != "" && size > 0 {
		// Typing DEMO-1 must still find DEMO-1 when DEMO-10..19 would fill the page.
		suffix += " ORDER BY CASE WHEN LOWER(i.key) = ? THEN 0 ELSE 1 END, " + order
		args = append(args, strings.ToLower(q))
	} else {
		suffix += " ORDER BY " + order
	}
	if size > 0 {
		suffix += " LIMIT ? OFFSET ?"
		args = append(args, size+1, offset) // one extra row tells whether another page exists
	}
	list, err := queryIssues(ctx, s.Store, suffix, args...)
	if err != nil {
		return nil, errInternal(err)
	}
	out := &jirav1.ListIssuesResponse{Issues: list}
	if size > 0 && len(list) > size {
		out.Issues = list[:size]
		out.NextPageToken = encodeToken("issues", strconv.Itoa(offset+size), fp)
	}
	return connect.NewResponse(out), nil
}

// listFingerprint hashes a ListIssues request's filters (everything but the paging fields).
func listFingerprint(m *jirav1.ListIssuesRequest) string {
	c := proto.Clone(m).(*jirav1.ListIssuesRequest)
	c.PageSize, c.PageToken = 0, ""
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(c)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (s *IssueService) GetIssue(ctx context.Context, req *connect.Request[jirav1.GetIssueRequest]) (*connect.Response[jirav1.GetIssueResponse], error) {
	is, err := s.getIssue(ctx, req.Msg.Id)
	if err != nil {
		return nil, err
	}
	out := &jirav1.GetIssueResponse{Issue: is}

	if out.Subtasks, err = queryIssues(ctx, s.Store, `WHERE i.parent_id = ? ORDER BY i.rank, i.created_at`, is.Id); err != nil {
		return nil, errInternal(err)
	}

	if out.Comments, out.CommentsPageToken, err = s.listComments(ctx, is.Id, defaultPageSize, nil); err != nil {
		return nil, err
	}

	if out.Links, err = s.listLinks(ctx, is.Id); err != nil {
		return nil, err
	}

	if out.History, out.HistoryPageToken, err = s.listHistory(ctx, is.Id, defaultPageSize, nil); err != nil {
		return nil, err
	}
	return connect.NewResponse(out), nil
}

// requireIssue is a cheap NotFound check for RPCs that don't need the issue itself.
func (s *IssueService) requireIssue(ctx context.Context, id string) error {
	var n int
	if err := s.Store.QueryRow(ctx, `SELECT COUNT(*) FROM issues WHERE id = ?`, id).Scan(&n); err != nil {
		return errInternal(err)
	}
	if n == 0 {
		return errNotFound("issue")
	}
	return nil
}

// keysetPage runs query (which must end in a WHERE clause on table alias a) newest first by
// (a.created_at, a.id), starting strictly before cursor (nil = from the newest), and returns up to size
// rows plus the token for the next, older page.
func keysetPage[T any](ctx context.Context, s querier, query, a, kind string, args []any, size int, cursor []string,
	scan func(scanner) (T, error), key func(T) (createdAt, id string)) ([]T, string, error) {
	if cursor != nil {
		query += ` AND (` + a + `.created_at < ? OR (` + a + `.created_at = ? AND ` + a + `.id < ?))`
		args = append(args, cursor[0], cursor[0], cursor[1])
	}
	query += ` ORDER BY ` + a + `.created_at DESC, ` + a + `.id DESC LIMIT ?`
	args = append(args, size+1) // one extra row tells whether an older page exists
	rows, err := s.Query(ctx, query, args...)
	if err != nil {
		return nil, "", errInternal(err)
	}
	defer rows.Close()
	var list []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, "", errInternal(err)
		}
		list = append(list, v)
	}
	if err := rows.Err(); err != nil {
		return nil, "", errInternal(err)
	}
	next := ""
	if len(list) > size {
		list = list[:size]
		at, id := key(list[size-1])
		next = encodeToken(kind, at, id)
	}
	return list, next, nil
}

// listComments returns up to size comments of an issue older than the cursor, oldest first, plus a token
// for the next older page.
func (s *IssueService) listComments(ctx context.Context, issueID string, size int, cursor []string) ([]*jirav1.Comment, string, error) {
	list, next, err := keysetPage(ctx, s.Store, `SELECT c.id, c.issue_id, c.author_id, u.name, u.avatar_url, c.body, c.created_at
		FROM comments c JOIN users u ON u.id = c.author_id WHERE c.issue_id = ?`, "c", "comments", []any{issueID}, size, cursor,
		func(r scanner) (*jirav1.Comment, error) {
			var c jirav1.Comment
			return &c, r.Scan(&c.Id, &c.IssueId, &c.AuthorId, &c.AuthorName, &c.AuthorAvatarUrl, &c.Body, &c.CreatedAt)
		},
		func(c *jirav1.Comment) (string, string) { return c.CreatedAt, c.Id })
	slices.Reverse(list) // fetched newest first, shown oldest first
	return list, next, err
}

// listHistory returns up to size history rows of an issue older than the cursor, newest first.
func (s *IssueService) listHistory(ctx context.Context, issueID string, size int, cursor []string) ([]*jirav1.IssueHistory, string, error) {
	return keysetPage(ctx, s.Store, `SELECT h.id, h.issue_id, COALESCE(h.actor_id, ''), COALESCE(u.name, ''), h.field, h.old_value, h.new_value, h.created_at
		FROM issue_history h LEFT JOIN users u ON u.id = h.actor_id WHERE h.issue_id = ?`, "h", "history", []any{issueID}, size, cursor,
		func(r scanner) (*jirav1.IssueHistory, error) {
			var h jirav1.IssueHistory
			return &h, r.Scan(&h.Id, &h.IssueId, &h.ActorId, &h.ActorName, &h.Field, &h.OldValue, &h.NewValue, &h.CreatedAt)
		},
		func(h *jirav1.IssueHistory) (string, string) { return h.CreatedAt, h.Id })
}

func (s *IssueService) ListComments(ctx context.Context, req *connect.Request[jirav1.ListCommentsRequest]) (*connect.Response[jirav1.ListCommentsResponse], error) {
	size, err := pageSize(req.Msg.PageSize, maxPageSize)
	if err != nil {
		return nil, err
	}
	cursor, err := decodeToken(req.Msg.PageToken, "comments", 2)
	if err != nil {
		return nil, err
	}
	if err := s.requireIssue(ctx, req.Msg.IssueId); err != nil {
		return nil, err
	}
	list, next, err := s.listComments(ctx, req.Msg.IssueId, size, cursor)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.ListCommentsResponse{Comments: list, NextPageToken: next}), nil
}

func (s *IssueService) ListIssueHistory(ctx context.Context, req *connect.Request[jirav1.ListIssueHistoryRequest]) (*connect.Response[jirav1.ListIssueHistoryResponse], error) {
	size, err := pageSize(req.Msg.PageSize, maxPageSize)
	if err != nil {
		return nil, err
	}
	cursor, err := decodeToken(req.Msg.PageToken, "history", 2)
	if err != nil {
		return nil, err
	}
	if err := s.requireIssue(ctx, req.Msg.IssueId); err != nil {
		return nil, err
	}
	list, next, err := s.listHistory(ctx, req.Msg.IssueId, size, cursor)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.ListIssueHistoryResponse{History: list, NextPageToken: next}), nil
}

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

// ---- Comments ---------------------------------------------------------------------

func (s *IssueService) AddComment(ctx context.Context, req *connect.Request[jirav1.AddCommentRequest]) (*connect.Response[jirav1.AddCommentResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	body := strings.TrimSpace(req.Msg.Body)
	if body == "" {
		return nil, errInvalid("comment body is required")
	}
	if _, err := s.getIssue(ctx, req.Msg.IssueId); err != nil {
		return nil, err
	}
	c := &jirav1.Comment{Id: uuid.NewString(), IssueId: req.Msg.IssueId, AuthorId: user.Id, AuthorName: user.Name,
		AuthorAvatarUrl: user.AvatarUrl, Body: body, CreatedAt: historyNow()} // sub-second, so a page boundary never splits one second's comments arbitrarily
	if _, err := s.Store.Exec(ctx, `INSERT INTO comments (id, issue_id, author_id, body, created_at) VALUES (?, ?, ?, ?, ?)`,
		c.Id, c.IssueId, c.AuthorId, c.Body, c.CreatedAt); err != nil {
		return nil, errInternal(err)
	}
	s.SyncIssue(c.IssueId)
	return connect.NewResponse(&jirav1.AddCommentResponse{Comment: c}), nil
}

func (s *IssueService) DeleteComment(ctx context.Context, req *connect.Request[jirav1.DeleteCommentRequest]) (*connect.Response[jirav1.DeleteCommentResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	var author, issueID string
	if err := s.Store.QueryRow(ctx, `SELECT author_id, issue_id FROM comments WHERE id = ?`, req.Msg.Id).Scan(&author, &issueID); err != nil {
		if isNoRows(err) {
			return nil, errNotFound("comment")
		}
		return nil, errInternal(err)
	}
	if author != user.Id {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the author can delete a comment"))
	}
	if _, err := s.Store.Exec(ctx, `DELETE FROM comments WHERE id = ?`, req.Msg.Id); err != nil {
		return nil, errInternal(err)
	}
	s.SyncIssue(issueID)
	return connect.NewResponse(&jirav1.DeleteCommentResponse{}), nil
}

// ---- Links ------------------------------------------------------------------------
// The DB stores BLOCKS / RELATES_TO / DUPLICATES from source to target. BLOCKED_BY is a
// view of a BLOCKS row seen from the target, and is stored by swapping the endpoints.

func (s *IssueService) listLinks(ctx context.Context, issueID string) ([]*jirav1.IssueLink, error) {
	rows, err := s.Store.Query(ctx, `
		SELECT l.id, l.source_issue_id, l.target_issue_id, l.link_type,
		       o.id, o.key, o.title, o.type, o.status_id
		FROM issue_links l
		JOIN issues o ON o.id = CASE WHEN l.source_issue_id = ? THEN l.target_issue_id ELSE l.source_issue_id END
		WHERE l.source_issue_id = ? OR l.target_issue_id = ?
		ORDER BY o.key`, issueID, issueID, issueID)
	if err != nil {
		return nil, errInternal(err)
	}
	defer rows.Close()
	var out []*jirav1.IssueLink
	for rows.Next() {
		var l jirav1.IssueLink
		var lt, ot string
		if err := rows.Scan(&l.Id, &l.SourceIssueId, &l.TargetIssueId, &lt,
			&l.LinkedIssueId, &l.LinkedIssueKey, &l.LinkedIssueTitle, &ot, &l.LinkedIssueStatusId); err != nil {
			return nil, errInternal(err)
		}
		l.LinkedIssueType = issueTypeFromDB(ot)
		incoming := l.TargetIssueId == issueID
		switch lt {
		case "BLOCKS":
			l.LinkType = jirav1.LinkType_LINK_TYPE_BLOCKS
			if incoming {
				l.LinkType = jirav1.LinkType_LINK_TYPE_BLOCKED_BY
			}
		case "DUPLICATES":
			l.LinkType = jirav1.LinkType_LINK_TYPE_DUPLICATES
		default:
			l.LinkType = jirav1.LinkType_LINK_TYPE_RELATES_TO
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

func (s *IssueService) CreateIssueLink(ctx context.Context, req *connect.Request[jirav1.CreateIssueLinkRequest]) (*connect.Response[jirav1.CreateIssueLinkResponse], error) {
	m := req.Msg
	if m.SourceIssueId == m.TargetIssueId {
		return nil, errInvalid("cannot link an issue to itself")
	}
	src, err := s.getIssue(ctx, m.SourceIssueId)
	if err != nil {
		return nil, err
	}
	dst, err := s.getIssue(ctx, m.TargetIssueId)
	if err != nil {
		return nil, err
	}
	if src.ProjectId != dst.ProjectId {
		return nil, errInvalid("linked issues must belong to the same project")
	}
	from, to := m.SourceIssueId, m.TargetIssueId
	var dbType string
	switch m.LinkType {
	case jirav1.LinkType_LINK_TYPE_BLOCKS:
		dbType = "BLOCKS"
	case jirav1.LinkType_LINK_TYPE_BLOCKED_BY:
		dbType, from, to = "BLOCKS", to, from
	case jirav1.LinkType_LINK_TYPE_DUPLICATES:
		dbType = "DUPLICATES"
	case jirav1.LinkType_LINK_TYPE_RELATES_TO:
		dbType = "RELATES_TO"
	default:
		return nil, errInvalid("link_type is required")
	}
	var dup int
	if err := s.Store.QueryRow(ctx, `SELECT COUNT(*) FROM issue_links WHERE link_type = ? AND
		((source_issue_id = ? AND target_issue_id = ?) OR (source_issue_id = ? AND target_issue_id = ?))`,
		dbType, from, to, to, from).Scan(&dup); err != nil {
		return nil, errInternal(err)
	}
	if dup > 0 {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("link already exists"))
	}
	id := uuid.NewString()
	if _, err := s.Store.Exec(ctx, `INSERT INTO issue_links (id, source_issue_id, target_issue_id, link_type) VALUES (?, ?, ?, ?)`,
		id, from, to, dbType); err != nil {
		return nil, errInternal(err)
	}
	links, err := s.listLinks(ctx, m.SourceIssueId)
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		if l.Id == id {
			return connect.NewResponse(&jirav1.CreateIssueLinkResponse{Link: l}), nil
		}
	}
	return nil, errInternal(errors.New("created link not found"))
}

func (s *IssueService) DeleteIssueLink(ctx context.Context, req *connect.Request[jirav1.DeleteIssueLinkRequest]) (*connect.Response[jirav1.DeleteIssueLinkResponse], error) {
	res, err := s.Store.Exec(ctx, `DELETE FROM issue_links WHERE id = ?`, req.Msg.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound("link")
	}
	return connect.NewResponse(&jirav1.DeleteIssueLinkResponse{}), nil
}

// SearchIssues runs a semantic query against Vertex AI Search and returns the matching issues of one
// project, best match first. The index only supplies ranking; issue data always comes from the DB.
func (s *IssueService) SearchIssues(ctx context.Context, req *connect.Request[jirav1.SearchIssuesRequest]) (*connect.Response[jirav1.SearchIssuesResponse], error) {
	if s.Search == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("semantic search is not configured: set VERTEX_SEARCH_PROJECT and VERTEX_SEARCH_DATASTORE"))
	}
	q := strings.TrimSpace(req.Msg.Query)
	if utf8.RuneCountInString(q) > 200 {
		return nil, errInvalid("query is too long (max 200 characters)")
	}
	if req.Msg.ProjectId == "" || q == "" {
		return nil, errInvalid("project_id and query are required")
	}
	// Check the project first so a bogus id doesn't cost a paid call.
	if err := s.requireProject(ctx, req.Msg.ProjectId); err != nil {
		return nil, err
	}
	ids, err := s.Search.query(ctx, q, req.Msg.ProjectId)
	if err != nil {
		// The upstream error carries the project and data store ids; keep it in the log, not the response.
		log.Printf("semantic search: %v", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("search is temporarily unavailable"))
	}
	out := &jirav1.SearchIssuesResponse{}
	if len(ids) == 0 {
		return connect.NewResponse(out), nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := []any{req.Msg.ProjectId}
	for _, id := range ids {
		args = append(args, id)
	}
	list, err := queryIssues(ctx, s.Store, `WHERE i.project_id = ? AND i.id IN (`+marks+`)`, args...)
	if err != nil {
		return nil, errInternal(err)
	}
	byID := make(map[string]*jirav1.Issue, len(list))
	for _, is := range list {
		byID[is.Id] = is
	}
	for _, id := range ids {
		if is, ok := byID[id]; ok {
			out.Issues = append(out.Issues, is)
		}
	}
	return connect.NewResponse(out), nil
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

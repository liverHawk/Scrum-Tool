// Package service implements the ConnectRPC handlers.
package service

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/internal/auth"
	"jira/backend/internal/db"
)

// Deps holds shared dependencies for all services.
type Deps struct {
	Store        *db.Store
	GoogleOAuth  bool
	SecureCookie bool
	Gemini       *Gemini // nil when GEMINI_API_KEY is unset
	Search       *Search // nil when VERTEX_SEARCH_* is unset
	// Allowed, when set, is re-checked on every authenticated request (see auth.NewInterceptor).
	Allowed func(email string) bool

	syncOnce    sync.Once
	syncMu      sync.Mutex
	syncPending map[string]struct{} // issue ids waiting for the search index worker (coalesced)
	syncWake    chan struct{}
	syncRetries map[string]int // failed attempts per issue id
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// historyNow is a fixed-width, nanosecond timestamp so rows written in the same second still order
// deterministically among themselves. Rows from before this change (and seed data) are second-precision;
// burndown parses every timestamp and re-sorts by time, so mixed formats only matter for exact ties.
func historyNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") }

func errInvalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}
func errNotFound(what string) error {
	return connect.NewError(connect.CodeNotFound, errors.New(what+" not found"))
}
func errInternal(err error) error { return connect.NewError(connect.CodeInternal, err) }

// nullStr converts an empty string into a SQL NULL.
func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// scanner is satisfied by *sql.Row and *sql.Rows.
type scanner interface{ Scan(dest ...any) error }

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// ---- enum <-> DB string mappings -------------------------------------------------

func categoryToDB(c jirav1.StatusCategory) string {
	switch c {
	case jirav1.StatusCategory_STATUS_CATEGORY_IN_PROGRESS:
		return "IN_PROGRESS"
	case jirav1.StatusCategory_STATUS_CATEGORY_DONE:
		return "DONE"
	default:
		return "TODO"
	}
}

func categoryFromDB(s string) jirav1.StatusCategory {
	switch s {
	case "IN_PROGRESS":
		return jirav1.StatusCategory_STATUS_CATEGORY_IN_PROGRESS
	case "DONE":
		return jirav1.StatusCategory_STATUS_CATEGORY_DONE
	default:
		return jirav1.StatusCategory_STATUS_CATEGORY_TODO
	}
}

func issueTypeToDB(t jirav1.IssueType) string {
	switch t {
	case jirav1.IssueType_ISSUE_TYPE_EPIC:
		return "EPIC"
	case jirav1.IssueType_ISSUE_TYPE_TASK:
		return "TASK"
	case jirav1.IssueType_ISSUE_TYPE_BUG:
		return "BUG"
	case jirav1.IssueType_ISSUE_TYPE_SUBTASK:
		return "SUBTASK"
	default:
		return "STORY"
	}
}

func issueTypeFromDB(s string) jirav1.IssueType {
	switch s {
	case "EPIC":
		return jirav1.IssueType_ISSUE_TYPE_EPIC
	case "TASK":
		return jirav1.IssueType_ISSUE_TYPE_TASK
	case "BUG":
		return jirav1.IssueType_ISSUE_TYPE_BUG
	case "SUBTASK":
		return jirav1.IssueType_ISSUE_TYPE_SUBTASK
	default:
		return jirav1.IssueType_ISSUE_TYPE_STORY
	}
}

var priorityNames = map[jirav1.IssuePriority]string{
	jirav1.IssuePriority_ISSUE_PRIORITY_LOWEST:  "LOWEST",
	jirav1.IssuePriority_ISSUE_PRIORITY_LOW:     "LOW",
	jirav1.IssuePriority_ISSUE_PRIORITY_MEDIUM:  "MEDIUM",
	jirav1.IssuePriority_ISSUE_PRIORITY_HIGH:    "HIGH",
	jirav1.IssuePriority_ISSUE_PRIORITY_HIGHEST: "HIGHEST",
}

func priorityToDB(p jirav1.IssuePriority) string {
	if s, ok := priorityNames[p]; ok {
		return s
	}
	return "MEDIUM"
}

func priorityFromDB(s string) jirav1.IssuePriority {
	for k, v := range priorityNames {
		if v == s {
			return k
		}
	}
	return jirav1.IssuePriority_ISSUE_PRIORITY_MEDIUM
}

func sprintStatusFromDB(s string) jirav1.SprintStatus {
	switch s {
	case "ACTIVE":
		return jirav1.SprintStatus_SPRINT_STATUS_ACTIVE
	case "CLOSED":
		return jirav1.SprintStatus_SPRINT_STATUS_CLOSED
	default:
		return jirav1.SprintStatus_SPRINT_STATUS_FUTURE
	}
}

func retroCategoryToDB(c jirav1.RetroCategory) string {
	switch c {
	case jirav1.RetroCategory_RETRO_CATEGORY_PROBLEM:
		return "PROBLEM"
	case jirav1.RetroCategory_RETRO_CATEGORY_TRY:
		return "TRY"
	default:
		return "KEEP"
	}
}

func retroCategoryFromDB(s string) jirav1.RetroCategory {
	switch s {
	case "PROBLEM":
		return jirav1.RetroCategory_RETRO_CATEGORY_PROBLEM
	case "TRY":
		return jirav1.RetroCategory_RETRO_CATEGORY_TRY
	default:
		return jirav1.RetroCategory_RETRO_CATEGORY_KEEP
	}
}

// placeholders returns "?,?,?" for n items.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func strsToAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// requireProjectAccess verifies the project exists. This app is single-tenant
// (all authenticated users share projects), so existence is the only check.
func (d *Deps) requireProject(ctx context.Context, id string) error {
	var x string
	if err := d.Store.QueryRow(ctx, `SELECT id FROM projects WHERE id = ?`, id).Scan(&x); err != nil {
		if isNoRows(err) {
			return errNotFound("project")
		}
		return errInternal(err)
	}
	return nil
}

var zeroTime time.Time

func mustUser(ctx context.Context) (*jirav1.User, error) { return auth.MustUser(ctx) }

// collectIDs runs a query returning one string column and collects it. Any scan or iteration error
// fails the whole call, so callers never act on a partial list.
func collectIDs(ctx context.Context, q querier, query string, args ...any) ([]string, error) {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

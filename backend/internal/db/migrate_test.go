package db

import (
	"context"
	"testing"
)

// Migration 006 rewrites second-precision timestamps to the fixed-width nanosecond format and leaves
// rows already in that format alone.
func TestSubsecondTimestampMigration(t *testing.T) {
	ctx := context.Background()
	s, err := Open("file::memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, q := range []string{
		`INSERT INTO users (id, email, name, created_at) VALUES ('u', 'u@example.com', 'U', '2026-01-01T00:00:00Z')`,
		`INSERT INTO projects (id, key, name, owner_id, created_at) VALUES ('p', 'P', 'P', 'u', '2026-01-01T00:00:00Z')`,
		`INSERT INTO workflow_statuses (id, project_id, name, category) VALUES ('s', 'p', 'To Do', 'TODO')`,
		`INSERT INTO issues (id, project_id, key, type, title, status_id, created_at, updated_at) VALUES ('i', 'p', 'P-1', 'TASK', 't', 's', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO comments (id, issue_id, author_id, body, created_at) VALUES ('old', 'i', 'u', 'b', '2026-01-01T10:00:05Z')`,
		`INSERT INTO comments (id, issue_id, author_id, body, created_at) VALUES ('new', 'i', 'u', 'b', '2026-01-01T10:00:05.300000000Z')`,
		`INSERT INTO issue_history (id, issue_id, field, created_at) VALUES ('h', 'i', 'created', '2026-01-01T10:00:05Z')`,
	} {
		if _, err := s.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	body, err := migrationsFS.ReadFile("migrations/006_subsecond_timestamps.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.ExecContext(ctx, string(body)); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		`SELECT created_at FROM comments WHERE id = 'old'`:    "2026-01-01T10:00:05.000000000Z",
		`SELECT created_at FROM comments WHERE id = 'new'`:    "2026-01-01T10:00:05.300000000Z",
		`SELECT created_at FROM issue_history WHERE id = 'h'`: "2026-01-01T10:00:05.000000000Z",
	}
	for q, w := range want {
		var got string
		if err := s.QueryRow(ctx, q).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != w {
			t.Fatalf("%s: got %s, want %s", q, got, w)
		}
	}
	var first string
	if err := s.QueryRow(ctx, `SELECT id FROM comments ORDER BY created_at DESC LIMIT 1`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if first != "new" {
		t.Fatalf("newest comment sorts as %q", first)
	}
}

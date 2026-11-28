package service_test

import (
	"testing"
	"time"

	"jira/backend/internal/auth"
)

// Expired sessions are swept whenever a new one is created, so abandoned logins don't pile up.
func TestCreateSessionSweepsExpired(t *testing.T) {
	e := setup(t)
	var uid string
	if err := e.store.QueryRow(e.ctx, `SELECT id FROM users WHERE email = ?`, "demo@example.com").Scan(&uid); err != nil {
		t.Fatal(err)
	}
	past := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	if _, err := e.store.Exec(e.ctx, `INSERT INTO sessions (id, user_id, token, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
		"stale", uid, "stale-token", past, past); err != nil {
		t.Fatal(err)
	}
	if _, _, err := auth.CreateSession(e.ctx, e.store, uid); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.store.QueryRow(e.ctx, `SELECT COUNT(*) FROM sessions WHERE id = 'stale'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("expired session was not swept")
	}
	// The test's own session (created in setup) must survive the sweep.
	if err := e.store.QueryRow(e.ctx, `SELECT COUNT(*) FROM sessions WHERE token = ?`, e.token).Scan(&n); err != nil || n != 1 {
		t.Fatalf("live session swept: n=%d err=%v", n, err)
	}
}

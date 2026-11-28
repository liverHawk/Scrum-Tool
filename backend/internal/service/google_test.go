package service_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"golang.org/x/oauth2"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/gen/jira/v1/jirav1connect"
	"jira/backend/internal/auth"
	"jira/backend/internal/db"
	"jira/backend/internal/service"
)

// fakeGoogle stands in for accounts.google.com: token endpoint + userinfo endpoint.
type fakeGoogle struct {
	*httptest.Server
	user         map[string]any
	sawChallenge bool
	sawVerifier  bool
}

func newFakeGoogle(user map[string]any) *fakeGoogle {
	f := &fakeGoogle{user: user}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.sawVerifier = r.PostForm.Get("code_verifier") != ""
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 3600})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(f.user)
	})
	f.Server = httptest.NewServer(mux)
	return f
}

// googleEnv is the app with Google sign-in wired to a fake provider.
type googleEnv struct {
	app    *httptest.Server
	client *http.Client // keeps cookies, never follows redirects
	store  *db.Store
	g      *fakeGoogle
}

func setupGoogle(t *testing.T, allowed []string, user map[string]any) *googleEnv {
	t.Helper()
	store, err := db.Open("file::memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	g := newFakeGoogle(user)
	t.Cleanup(g.Close)

	gg := auth.NewGoogle(store, auth.GoogleConfig{
		ClientID: "cid", ClientSecret: "secret", RedirectURL: "http://app.test/auth/google/callback", Allowed: allowed,
		Endpoint:    oauth2.Endpoint{AuthURL: g.URL + "/auth", TokenURL: g.URL + "/token"},
		UserInfoURL: g.URL + "/userinfo",
	})
	mux := service.NewMux(&service.Deps{Store: store, GoogleOAuth: true, Allowed: gg.IsAllowed})
	gg.Routes(mux)
	app := httptest.NewServer(mux)
	t.Cleanup(app.Close)

	jar := newJar()
	return &googleEnv{app: app, store: store, g: g, client: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// start performs /auth/google/login and returns the state Google would echo back.
func (e *googleEnv) start(t *testing.T) string {
	t.Helper()
	resp, err := e.client.Get(e.app.URL + "/auth/google/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login: status %d", resp.StatusCode)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	q := loc.Query()
	if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "cid" {
		t.Fatalf("authorize URL lacks PKCE/client id: %s", loc)
	}
	return q.Get("state")
}

func (e *googleEnv) callback(t *testing.T, query string) *http.Response {
	t.Helper()
	resp, err := e.client.Get(e.app.URL + "/auth/google/callback?" + query)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestGoogleSignIn(t *testing.T) {
	e := setupGoogle(t, []string{"@corp.example", "boss@gmail.com"},
		map[string]any{"sub": "sub-1", "email": "Ann@Corp.Example", "email_verified": true, "name": "Ann", "picture": "http://pic"})
	state := e.start(t)
	resp := e.callback(t, "code=abc&state="+url.QueryEscape(state))
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/" {
		t.Fatalf("callback: %d -> %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if !e.g.sawVerifier {
		t.Fatal("token exchange must send the PKCE code_verifier")
	}
	// The session cookie from the callback authenticates API calls.
	me, err := jirav1connect.NewAuthServiceClient(e.client, e.app.URL).GetMe(context.Background(), connect.NewRequest(&jirav1.GetMeRequest{}))
	if err != nil {
		t.Fatalf("GetMe with the new session: %v", err)
	}
	if me.Msg.User.Email != "ann@corp.example" || me.Msg.User.Name != "Ann" {
		t.Fatalf("unexpected user %+v", me.Msg.User)
	}
	// A second sign-in reuses the same user (matched by google_sub).
	e.callback(t, "code=abc&state="+url.QueryEscape(e.start(t)))
	var n int
	_ = e.store.QueryRow(context.Background(), `SELECT COUNT(*) FROM users WHERE google_sub = 'sub-1'`).Scan(&n)
	if n != 1 {
		t.Fatalf("want exactly one user for the subject, got %d", n)
	}
}

func TestGoogleRejections(t *testing.T) {
	cases := []struct {
		name  string
		user  map[string]any
		query func(state string) string
		want  string
	}{
		{"not on allow-list", map[string]any{"sub": "s", "email": "eve@evil.test", "email_verified": true},
			func(s string) string { return "code=c&state=" + s }, "not_allowed"},
		{"unverified email", map[string]any{"sub": "s", "email": "boss@gmail.com", "email_verified": false},
			func(s string) string { return "code=c&state=" + s }, "unverified"},
		{"state mismatch", map[string]any{"sub": "s", "email": "boss@gmail.com", "email_verified": true},
			func(string) string { return "code=c&state=forged" }, "state"},
		{"user denied consent", map[string]any{"sub": "s", "email": "boss@gmail.com", "email_verified": true},
			func(string) string { return "error=access_denied" }, "denied"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := setupGoogle(t, []string{"boss@gmail.com"}, c.user)
			resp := e.callback(t, c.query(url.QueryEscape(e.start(t))))
			if loc := resp.Header.Get("Location"); loc != "/login?error="+c.want {
				t.Fatalf("redirect = %q, want error=%s", loc, c.want)
			}
			if _, err := jirav1connect.NewAuthServiceClient(e.client, e.app.URL).GetMe(context.Background(), connect.NewRequest(&jirav1.GetMeRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
				t.Fatalf("a rejected sign-in must not create a session, got %v", err)
			}
		})
	}
}

func TestGoogleFailsClosedWithoutAllowList(t *testing.T) {
	e := setupGoogle(t, nil, map[string]any{"sub": "s", "email": "anyone@gmail.com", "email_verified": true})
	resp := e.callback(t, "code=c&state="+url.QueryEscape(e.start(t)))
	if !strings.HasSuffix(resp.Header.Get("Location"), "error=not_allowed") {
		t.Fatalf("empty allow-list must reject everyone, got %q", resp.Header.Get("Location"))
	}
}

func TestAllowedEmail(t *testing.T) {
	list := []string{"a@x.com", "@corp.example"}
	for email, want := range map[string]bool{
		"a@x.com": true, "A@X.com": true, "b@x.com": false, "z@corp.example": true,
		"z@evilcorp.example": false, "z@corp.example.evil": false,
	} {
		if got := auth.AllowedEmail(list, email); got != want {
			t.Errorf("AllowedEmail(%q) = %v, want %v", email, got, want)
		}
	}
	if auth.AllowedEmail(nil, "a@x.com") {
		t.Error("an empty list must deny everyone")
	}
}

// A pre-existing (password-era) account must not keep working after the real owner links Google to it.
func TestGoogleLinkRevokesOldSessionsAndPassword(t *testing.T) {
	e := setupGoogle(t, []string{"owner@gmail.com"},
		map[string]any{"sub": "sub-owner", "email": "owner@gmail.com", "email_verified": true, "name": "Owner"})
	ctx := context.Background()
	if _, err := e.store.Exec(ctx, `INSERT INTO users (id, email, password_hash, name, created_at) VALUES ('u1', 'owner@gmail.com', 'old-hash', 'Squatter', 'x')`); err != nil {
		t.Fatal(err)
	}
	stale, _, err := auth.CreateSession(ctx, e.store, "u1")
	if err != nil {
		t.Fatal(err)
	}
	resp := e.callback(t, "code=c&state="+url.QueryEscape(e.start(t)))
	if resp.Header.Get("Location") != "/" {
		t.Fatalf("sign-in failed: %q", resp.Header.Get("Location"))
	}
	var sub, hash string
	_ = e.store.QueryRow(ctx, `SELECT google_sub, password_hash FROM users WHERE id = 'u1'`).Scan(&sub, &hash)
	if sub != "sub-owner" || hash != "" {
		t.Fatalf("link should set google_sub and clear the password, got sub=%q hash=%q", sub, hash)
	}
	u, err := auth.LookupUser(ctx, e.store, stale)
	if err != nil || u != nil {
		t.Fatalf("the pre-link session must be revoked, got %v %v", u, err)
	}
}

// An email already bound to another Google account is never re-bound.
func TestGoogleDoesNotRebindAnotherSubject(t *testing.T) {
	e := setupGoogle(t, []string{"a@gmail.com"},
		map[string]any{"sub": "sub-new", "email": "a@gmail.com", "email_verified": true})
	ctx := context.Background()
	if _, err := e.store.Exec(ctx, `INSERT INTO users (id, email, google_sub, name, created_at) VALUES ('u1', 'a@gmail.com', 'sub-old', 'Old', 'x')`); err != nil {
		t.Fatal(err)
	}
	resp := e.callback(t, "code=c&state="+url.QueryEscape(e.start(t)))
	if resp.Header.Get("Location") != "/login?error=conflict" {
		t.Fatalf("want error=conflict, got %q", resp.Header.Get("Location"))
	}
	var sub string
	_ = e.store.QueryRow(ctx, `SELECT google_sub FROM users WHERE id = 'u1'`).Scan(&sub)
	if sub != "sub-old" {
		t.Fatalf("google_sub was overwritten: %q", sub)
	}
}

// Two tabs starting a sign-in must not invalidate each other.
func TestGoogleConcurrentTabs(t *testing.T) {
	e := setupGoogle(t, []string{"a@gmail.com"},
		map[string]any{"sub": "s", "email": "a@gmail.com", "email_verified": true})
	first := e.start(t)
	_ = e.start(t) // second tab
	resp := e.callback(t, "code=c&state="+url.QueryEscape(first))
	if resp.Header.Get("Location") != "/" {
		t.Fatalf("first tab's callback failed after a second login started: %q", resp.Header.Get("Location"))
	}
}

// Removing someone from ALLOWED_EMAILS must lock them out of an already-open session.
func TestSessionRejectedWhenEmailNoLongerAllowed(t *testing.T) {
	e := setupGoogle(t, []string{"still@gmail.com"}, map[string]any{"sub": "s", "email": "still@gmail.com", "email_verified": true})
	ctx := context.Background()
	for _, u := range []struct{ id, email string }{{"u1", "still@gmail.com"}, {"u2", "removed@gmail.com"}} {
		if _, err := e.store.Exec(ctx, `INSERT INTO users (id, email, name, created_at) VALUES (?, ?, 'n', 'x')`, u.id, u.email); err != nil {
			t.Fatal(err)
		}
	}
	call := func(userID string) error {
		tok, _, err := auth.CreateSession(ctx, e.store, userID)
		if err != nil {
			t.Fatal(err)
		}
		c := jirav1connect.NewAuthServiceClient(&http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
			r.Header.Set("Authorization", "Bearer "+tok)
			return http.DefaultTransport.RoundTrip(r)
		})}, e.app.URL)
		_, err = c.GetMe(ctx, connect.NewRequest(&jirav1.GetMeRequest{}))
		return err
	}
	if err := call("u1"); err != nil {
		t.Fatalf("allowed user should pass: %v", err)
	}
	if err := call("u2"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("removed user must be rejected, got %v", err)
	}
}

// A returning Google user whose primary email changed keeps their account and gets the new email.
func TestGoogleFollowsEmailChange(t *testing.T) {
	e := setupGoogle(t, []string{"new@gmail.com"}, map[string]any{"sub": "sub-x", "email": "new@gmail.com", "email_verified": true})
	ctx := context.Background()
	if _, err := e.store.Exec(ctx, `INSERT INTO users (id, email, google_sub, name, created_at) VALUES ('u1', 'old@gmail.com', 'sub-x', 'X', 'x')`); err != nil {
		t.Fatal(err)
	}
	if loc := e.callback(t, "code=c&state="+url.QueryEscape(e.start(t))).Header.Get("Location"); loc != "/" {
		t.Fatalf("sign-in failed: %q", loc)
	}
	var email string
	_ = e.store.QueryRow(ctx, `SELECT email FROM users WHERE id = 'u1'`).Scan(&email)
	if email != "new@gmail.com" {
		t.Fatalf("email should follow Google, got %q", email)
	}
}

// The unique index on google_sub is what makes concurrent first sign-ins safe.
func TestGoogleSubIsUnique(t *testing.T) {
	e := setupGoogle(t, nil, map[string]any{"sub": "s", "email": "a@gmail.com", "email_verified": true})
	ctx := context.Background()
	if _, err := e.store.Exec(ctx, `INSERT INTO users (id, email, google_sub, name, created_at) VALUES ('u1', 'a@x', 'dup', 'n', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Exec(ctx, `INSERT INTO users (id, email, google_sub, name, created_at) VALUES ('u2', 'b@x', 'dup', 'n', 'x')`); err == nil {
		t.Fatal("two users with the same google_sub must be rejected")
	}
	// Password-era rows (empty google_sub) are exempt.
	for _, id := range []string{"u3", "u4"} {
		if _, err := e.store.Exec(ctx, `INSERT INTO users (id, email, name, created_at) VALUES (?, ?, 'n', 'x')`, id, id+"@x"); err != nil {
			t.Fatalf("empty google_sub must stay allowed: %v", err)
		}
	}
}

// If the account's new email already belongs to another user we can't follow it; refuse rather than leave
// a stale email that the per-request allow-list check would reject.
func TestGoogleEmailChangeIntoTakenAddressIsRefused(t *testing.T) {
	e := setupGoogle(t, []string{"new@gmail.com"}, map[string]any{"sub": "sub-x", "email": "new@gmail.com", "email_verified": true})
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO users (id, email, google_sub, name, created_at) VALUES ('u1', 'old@gmail.com', 'sub-x', 'X', 'x')`,
		`INSERT INTO users (id, email, name, created_at) VALUES ('u2', 'new@gmail.com', 'Y', 'x')`,
	} {
		if _, err := e.store.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if loc := e.callback(t, "code=c&state="+url.QueryEscape(e.start(t))).Header.Get("Location"); loc != "/login?error=conflict" {
		t.Fatalf("want error=conflict, got %q", loc)
	}
}

// Duplicate google_sub rows from before the unique index must not stop the migration from applying.
func TestMigrationDedupesGoogleSub(t *testing.T) {
	ctx := context.Background()
	path := "file:" + t.TempDir() + "/m.db"
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a pre-003 database: drop the index, add duplicates, forget the migration, reopen.
	for _, q := range []string{
		`DROP INDEX idx_users_google_sub`,
		`INSERT INTO users (id, email, google_sub, name, created_at) VALUES ('a', 'a@x', 'dup', 'n', '2024-01-01')`,
		`INSERT INTO users (id, email, google_sub, name, created_at) VALUES ('b', 'b@x', 'dup', 'n', '2024-02-01')`,
		`DELETE FROM schema_migrations WHERE version LIKE '003%'`,
	} {
		if _, err := store.DB.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	store.Close()

	store, err = db.Open(path)
	if err != nil {
		t.Fatalf("migration must cope with duplicates: %v", err)
	}
	defer store.Close()
	var kept, cleared string
	_ = store.QueryRow(ctx, `SELECT google_sub FROM users WHERE id = 'a'`).Scan(&kept)
	_ = store.QueryRow(ctx, `SELECT google_sub FROM users WHERE id = 'b'`).Scan(&cleared)
	if kept != "dup" || cleared != "" {
		t.Fatalf("oldest row keeps google_sub, the rest are cleared: kept=%q cleared=%q", kept, cleared)
	}
}

// A removed user loses every session, not just the one that was used, so re-adding the address later
// can't revive an old device.
func TestRemovedUserLosesAllSessions(t *testing.T) {
	e := setupGoogle(t, []string{"someone-else@gmail.com"}, map[string]any{"sub": "s", "email": "x@gmail.com", "email_verified": true})
	ctx := context.Background()
	if _, err := e.store.Exec(ctx, `INSERT INTO users (id, email, name, created_at) VALUES ('u1', 'gone@gmail.com', 'n', 'x')`); err != nil {
		t.Fatal(err)
	}
	laptop, _, _ := auth.CreateSession(ctx, e.store, "u1")
	phone, _, _ := auth.CreateSession(ctx, e.store, "u1")
	c := jirav1connect.NewAuthServiceClient(&http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		r.Header.Set("Authorization", "Bearer "+laptop)
		return http.DefaultTransport.RoundTrip(r)
	})}, e.app.URL)
	if _, err := c.GetMe(ctx, connect.NewRequest(&jirav1.GetMeRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("want Unauthenticated, got %v", err)
	}
	if u, err := auth.LookupUser(ctx, e.store, phone); err != nil || u != nil {
		t.Fatalf("the other device's session must be gone too: %v %v", u, err)
	}
}

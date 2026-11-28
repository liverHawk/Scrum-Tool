package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"jira/backend/internal/db"
)

const (
	googleUserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
	flowCookie        = "jira_oauth"
	flowTTL           = 10 * time.Minute
	loginPath         = "/auth/google/login"
	callbackPath      = "/auth/google/callback"
)

// GoogleConfig configures the Google sign-in flow.
type GoogleConfig struct {
	ClientID     string
	ClientSecret string
	// RedirectURL must match the "Authorized redirect URI" registered in Google Cloud Console.
	RedirectURL string
	// Allowed lists the accounts that may sign in: exact emails, or "@domain.com" for a whole domain.
	// An empty list denies everyone (fail closed).
	Allowed      []string
	SecureCookie bool

	// Overridable for tests.
	Endpoint    oauth2.Endpoint
	UserInfoURL string
	HTTPClient  *http.Client
}

// Google serves the OAuth 2.0 authorization-code flow (with PKCE) and turns a verified Google identity
// into a local user + session.
type Google struct {
	cfg     oauth2.Config
	store   *db.Store
	allowed []string
	secure  bool
	info    string
	client  *http.Client
}

// NormalizeAllowed lower-cases and trims allow-list entries and drops empty ones.
func NormalizeAllowed(in []string) []string {
	out := make([]string, 0, len(in))
	for _, a := range in {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
			out = append(out, a)
		}
	}
	return out
}

// NewGoogle builds the handler set. It returns nil when no client id/secret is configured.
func NewGoogle(store *db.Store, c GoogleConfig) *Google {
	if c.ClientID == "" || c.ClientSecret == "" {
		return nil
	}
	ep := c.Endpoint
	if ep.AuthURL == "" {
		ep = google.Endpoint
	}
	info := c.UserInfoURL
	if info == "" {
		info = googleUserInfoURL
	}
	allowed := NormalizeAllowed(c.Allowed)
	return &Google{
		cfg: oauth2.Config{
			ClientID: c.ClientID, ClientSecret: c.ClientSecret, RedirectURL: c.RedirectURL,
			Endpoint: ep, Scopes: []string{"openid", "email", "profile"},
		},
		store: store, allowed: allowed, secure: c.SecureCookie, info: info,
		client: c.HTTPClient,
	}
}

// IsAllowed reports whether the address passes this instance's allow-list. An empty list allows nobody.
func (g *Google) IsAllowed(email string) bool { return AllowedEmail(g.allowed, email) }

// AllowedEmail reports whether the address matches the allow-list.
func AllowedEmail(allowed []string, email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	for _, a := range allowed {
		if strings.HasPrefix(a, "@") {
			if strings.HasSuffix(email, a) {
				return true
			}
		} else if email == a {
			return true
		}
	}
	return false
}

// Routes mounts the login and callback endpoints.
func (g *Google) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+loginPath, g.login)
	mux.HandleFunc("GET "+callbackPath, g.callback)
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// flowCookie is named per state, so two tabs signing in at once don't overwrite each other's verifier.
func (g *Google) flowCookie(state, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: flowCookie + "_" + state, Value: value, Path: "/auth/google", MaxAge: maxAge,
		HttpOnly: true, Secure: g.secure, SameSite: http.SameSiteLaxMode,
	}
}

func (g *Google) login(w http.ResponseWriter, r *http.Request) {
	state, err := randomHex(16)
	if err != nil {
		g.fail(w, r, "server", err)
		return
	}
	verifier := oauth2.GenerateVerifier()
	// state and PKCE verifier travel in a short-lived HttpOnly cookie bound to this browser.
	http.SetCookie(w, g.flowCookie(state, state+"."+verifier, int(flowTTL.Seconds())))
	http.Redirect(w, r, g.cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("prompt", "select_account")), http.StatusFound)
}

type userInfo struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	Picture       string `json:"picture"`
}

func (g *Google) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if g.client != nil {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, g.client)
	}
	qstate := r.URL.Query().Get("state")
	if !validState(qstate) { // also keeps arbitrary text out of the cookie name we look up
		if e := r.URL.Query().Get("error"); e != "" { // a refusal may come back without a usable state
			g.fail(w, r, "denied", fmt.Errorf("google returned %q", e))
			return
		}
		g.fail(w, r, "state", errors.New("malformed state"))
		return
	}
	// The flow cookie is single-use.
	cookie, cerr := r.Cookie(flowCookie + "_" + qstate)
	http.SetCookie(w, g.flowCookie(qstate, "", -1))
	if e := r.URL.Query().Get("error"); e != "" {
		g.fail(w, r, "denied", fmt.Errorf("google returned %q", e))
		return
	}
	state, verifier, ok := strings.Cut(cookieValue(cookie, cerr), ".")
	if !ok || state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(qstate)) != 1 {
		g.fail(w, r, "state", errors.New("state mismatch"))
		return
	}
	tok, err := g.cfg.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		g.fail(w, r, "exchange", err)
		return
	}
	ui, err := g.fetchUserInfo(ctx, tok)
	if err != nil {
		g.fail(w, r, "exchange", err)
		return
	}
	if !ui.EmailVerified || ui.Email == "" || ui.Sub == "" {
		g.fail(w, r, "unverified", fmt.Errorf("unverified google identity %q", ui.Email))
		return
	}
	if !AllowedEmail(g.allowed, ui.Email) {
		g.fail(w, r, "not_allowed", fmt.Errorf("%s is not on the allow-list", ui.Email))
		return
	}
	userID, err := g.upsertUser(ctx, ui)
	if errors.Is(err, ErrAccountConflict) {
		g.fail(w, r, "conflict", err)
		return
	}
	if err != nil {
		g.fail(w, r, "server", err)
		return
	}
	token, expires, err := CreateSession(ctx, g.store, userID)
	if err != nil {
		g.fail(w, r, "server", err)
		return
	}
	w.Header().Add("Set-Cookie", CookieHeader(token, expires, g.secure))
	http.Redirect(w, r, "/", http.StatusFound)
}

func validState(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func cookieValue(c *http.Cookie, err error) string {
	if err != nil || c == nil {
		return ""
	}
	return c.Value
}

func (g *Google) fetchUserInfo(ctx context.Context, tok *oauth2.Token) (*userInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.info, nil)
	if err != nil {
		return nil, err
	}
	resp, err := oauth2.NewClient(ctx, oauth2.StaticTokenSource(tok)).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("userinfo: status %d", resp.StatusCode)
	}
	var ui userInfo
	if err := json.NewDecoder(resp.Body).Decode(&ui); err != nil {
		return nil, err
	}
	ui.Email = strings.ToLower(strings.TrimSpace(ui.Email))
	return &ui, nil
}

// upsertUser finds the user by Google subject, then by email (linking the subject), else creates one.
// Two sign-ins racing to create the same user are resolved by the unique index on google_sub: the loser's
// INSERT fails and it looks the winner's row up again.
func (g *Google) upsertUser(ctx context.Context, ui *userInfo) (string, error) {
	id, err := g.findOrLink(ctx, ui)
	if err != nil || id != "" {
		return id, err
	}
	id = uuid.NewString()
	_, err = g.store.Exec(ctx,
		`INSERT INTO users (id, email, password_hash, name, avatar_url, google_sub, created_at) VALUES (?, ?, '', ?, ?, ?, ?)`,
		id, ui.Email, nameOr(ui), ui.Picture, ui.Sub, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		// Probably a concurrent sign-in created the row first. Look it up read-only: re-running the full
		// link path here could revoke sessions or rewrite rows after an unrelated INSERT failure.
		if won, ferr := g.userBySub(ctx, ui.Sub); ferr == nil && won != "" {
			return won, nil
		}
		var otherSub string
		if qerr := g.store.QueryRow(ctx, `SELECT google_sub FROM users WHERE LOWER(email) = LOWER(?)`, ui.Email).Scan(&otherSub); qerr == nil && otherSub != "" && otherSub != ui.Sub {
			return "", ErrAccountConflict // the email was just taken by a different Google account
		}
		return "", err
	}
	return id, nil
}

func (g *Google) userBySub(ctx context.Context, sub string) (string, error) {
	var id string
	err := g.store.QueryRow(ctx, `SELECT id FROM users WHERE google_sub = ?`, sub).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// findOrLink returns the existing user for this Google identity ("" when there is none), linking an
// older account that has the same email.
func (g *Google) findOrLink(ctx context.Context, ui *userInfo) (string, error) {
	var id string
	err := g.store.QueryRow(ctx, `SELECT id FROM users WHERE google_sub = ?`, ui.Sub).Scan(&id)
	if err == nil {
		// Same Google account: follow its current name, avatar and primary email. If another user already
		// holds the new email we can't follow it, and leaving the stored email stale would make the
		// per-request allow-list check disagree with the one done here, so refuse the sign-in instead.
		var taken int
		if err := g.store.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE LOWER(email) = LOWER(?) AND id <> ?`, ui.Email, id).Scan(&taken); err != nil {
			return "", err
		}
		if taken > 0 {
			return "", ErrAccountConflict
		}
		_, err = g.store.Exec(ctx,
			`UPDATE users SET name = ?, avatar_url = COALESCE(NULLIF(?, ''), avatar_url), email = ? WHERE id = ?`,
			nameOr(ui), ui.Picture, ui.Email, id)
		if err != nil {
			// A concurrent writer may have taken the address between the check and the update.
			if e := g.store.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE LOWER(email) = LOWER(?) AND id <> ?`, ui.Email, id).Scan(&taken); e == nil && taken > 0 {
				return "", ErrAccountConflict
			}
		}
		return id, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var existingSub string
	err = g.store.QueryRow(ctx, `SELECT id, google_sub FROM users WHERE LOWER(email) = LOWER(?)`, ui.Email).Scan(&id, &existingSub)
	switch {
	case err == nil:
		// An address already bound to a different Google account must not be taken over (recycled/reassigned emails).
		if existingSub != "" && existingSub != ui.Sub {
			return "", ErrAccountConflict
		}
		return id, g.linkExisting(ctx, id, ui)
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	}
	return "", err
}

// ErrAccountConflict means the email belongs to a user already linked to another Google account.
var ErrAccountConflict = errors.New("email is linked to a different Google account")

// linkExisting binds a pre-existing (e.g. password-era) account to this Google identity. Whoever held that
// account before may not be the Google account's owner, so its sessions are revoked and its password cleared.
func (g *Google) linkExisting(ctx context.Context, id string, ui *userInfo) error {
	tx, err := g.store.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ctx, `UPDATE users SET google_sub = ?, name = ?, avatar_url = COALESCE(NULLIF(?, ''), avatar_url), password_hash = '' WHERE id = ?`, ui.Sub, nameOr(ui), ui.Picture, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func nameOr(ui *userInfo) string {
	if n := strings.TrimSpace(ui.Name); n != "" {
		return n
	}
	return strings.SplitN(ui.Email, "@", 2)[0]
}

// fail logs the cause server-side and sends the browser back to the login page with a short code.
func (g *Google) fail(w http.ResponseWriter, r *http.Request, code string, cause error) {
	log.Printf("google sign-in failed (%s): %v", code, cause)
	http.Redirect(w, r, "/login?error="+url.QueryEscape(code), http.StatusFound)
}

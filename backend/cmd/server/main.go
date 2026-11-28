// Command server runs the Jira-style Scrum API (ConnectRPC) and optionally serves the built Angular app.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"jira/backend/internal/auth"
	"jira/backend/internal/db"
	"jira/backend/internal/service"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	if err := run(); err != nil {
		log.Fatalf("server: %v", err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := db.Open(os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer store.Close()
	if env("SEED_DEMO", "true") != "false" {
		if err := db.SeedIfEmpty(ctx, store); err != nil {
			return err
		}
	}

	secure := env("COOKIE_SECURE", "false") == "true"
	// Parsed once and shared by sign-in and the per-request check so the two can't disagree.
	allowList := auth.NormalizeAllowed(strings.Split(os.Getenv("ALLOWED_EMAILS"), ","))
	googleAuth := auth.NewGoogle(store, auth.GoogleConfig{
		ClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		ClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
		RedirectURL:  env("GOOGLE_REDIRECT_URL", "http://localhost:4200/auth/google/callback"),
		Allowed:      allowList,
		SecureCookie: secure,
	})
	switch {
	case googleAuth == nil:
		log.Printf("WARNING: GOOGLE_CLIENT_ID / GOOGLE_CLIENT_SECRET are not set; nobody can sign in")
	case strings.TrimSpace(os.Getenv("ALLOWED_EMAILS")) == "":
		log.Printf("WARNING: ALLOWED_EMAILS is empty; Google sign-in is on but every account will be rejected, and signed-in users lose their sessions on their next request")
	default:
		redirect := env("GOOGLE_REDIRECT_URL", "http://localhost:4200/auth/google/callback")
		log.Printf("Google sign-in enabled (redirect %s)", redirect)
		if os.Getenv("GOOGLE_REDIRECT_URL") == "" && os.Getenv("STATIC_DIR") != "" {
			log.Printf("WARNING: serving the built app (STATIC_DIR) but GOOGLE_REDIRECT_URL is unset; the default only works behind the local dev proxy")
		}
		if secure && !strings.HasPrefix(redirect, "https://") {
			log.Printf("WARNING: COOKIE_SECURE=true but GOOGLE_REDIRECT_URL is %q; set it to your public https URL or Google will reject the sign-in", redirect)
		}
	}
	deps := &service.Deps{Store: store, GoogleOAuth: googleAuth != nil, SecureCookie: secure}
	// Applies to existing sessions even when the OAuth client is not configured: tightening ALLOWED_EMAILS
	// must not leave older sessions working.
	deps.Allowed = func(email string) bool { return auth.AllowedEmail(allowList, email) }
	if key := os.Getenv("GEMINI_API_KEY"); key != "" {
		g, err := service.NewGemini(ctx, key, os.Getenv("GEMINI_MODEL"))
		if err != nil {
			return err
		}
		deps.Gemini = g
		log.Printf("Gemini enabled (model %s)", g.Model)
	} else {
		log.Printf("Gemini disabled: GEMINI_API_KEY is not set")
	}

	if proj, ds := os.Getenv("VERTEX_SEARCH_PROJECT"), os.Getenv("VERTEX_SEARCH_DATASTORE"); proj != "" && ds != "" {
		se, err := service.NewSearch(ctx, proj, os.Getenv("VERTEX_SEARCH_LOCATION"), ds)
		if err != nil {
			log.Printf("Semantic search disabled: %v", err)
		} else {
			deps.Search = se
			log.Printf("Semantic search enabled (project %s, data store %s)", proj, ds)
			if os.Getenv("VERTEX_SEARCH_REINDEX") != "false" {
				go deps.ReindexAll(ctx)
			} else {
				log.Printf("Semantic search: startup reindex skipped (VERTEX_SEARCH_REINDEX=false)")
			}
		}
	} else {
		log.Printf("Semantic search disabled: VERTEX_SEARCH_PROJECT / VERTEX_SEARCH_DATASTORE are not set")
	}
	mux := service.NewMux(deps)
	if googleAuth != nil {
		googleAuth.Routes(mux)
	}
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	if dir := os.Getenv("STATIC_DIR"); dir != "" {
		mux.Handle("/", spaHandler(dir))
		log.Printf("serving frontend from %s", dir)
	}

	origins := strings.Split(env("CORS_ORIGINS", "http://localhost:4200"), ",")
	srv := &http.Server{
		Addr:              ":" + env("PORT", "8080"),
		Handler:           h2c.NewHandler(withCORS(mux, origins), &http2.Server{}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("listening on %s", srv.Addr)
		errCh <- srv.ListenAndServe()
	}()
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
	return nil
}

// withCORS allows the configured browser origins to call the API with credentials.
func withCORS(next http.Handler, origins []string) http.Handler {
	allowed := map[string]bool{}
	for _, o := range origins {
		allowed[strings.TrimSpace(o)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && allowed[o] {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", o)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Add("Vary", "Origin")
			h.Set("Access-Control-Expose-Headers", "Connect-Protocol-Version, Grpc-Status, Grpc-Message")
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Content-Type, Connect-Protocol-Version, Connect-Timeout-Ms, Authorization, X-User-Agent")
				h.Set("Access-Control-Max-Age", "7200")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// spaHandler serves static files and falls back to index.html for client-side routes.
func spaHandler(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(dir, filepath.Clean("/"+r.URL.Path))
		if info, err := os.Stat(p); err != nil || info.IsDir() {
			if _, ierr := os.Stat(filepath.Join(p, "index.html")); ierr != nil {
				http.ServeFile(w, r, filepath.Join(dir, "index.html"))
				return
			}
		}
		fs.ServeHTTP(w, r)
	})
}

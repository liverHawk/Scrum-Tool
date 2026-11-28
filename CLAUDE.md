# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project

A personal Scrum-oriented Jira clone: Go + ConnectRPC backend, Angular (standalone + Signals, Material 3) frontend, SQLite locally and PostgreSQL (Cloud SQL) in the cloud. `implementation_plan.md` (Japanese) is the full design: services, schema, frontend feature modules, Cloud Run packaging, verification plan. Check it before building a new area. Status: the Go backend is implemented (all 7 services, Google-only sign-in with session cookies, optional Gemini) and covered by tests. The Angular UI is implemented too (sign-in, board, backlog, issue dialog, roadmap, reports, retro, settings) and was smoke-tested in a browser. Not done yet: the Dockerfile/README, and frontend tests beyond `rank.spec.ts`.

## Commands

All from the repo root via `Makefile`:

- `make proto` — regenerate Go (`backend/gen/`) and TypeScript (`frontend/src/gen/`) code from `proto/jira/v1/jira.proto`. Needs `protoc`, `protoc-gen-go`, `protoc-gen-connect-go` on PATH. `protoc-gen-es` comes from `frontend/node_modules`, so run `npm install` in `frontend/` first.
- `make dev-backend` — `cd backend && go run ./cmd/server`
- `make dev-frontend` — `cd frontend && npm start` (`ng serve`, port 4200)
- `make test` — `go test -v ./...` in `backend/`, then `npm run build` in `frontend/`. The build is the only frontend check in this target.

Single Go test: `cd backend && go test -v -run TestScrumFlow ./internal/service/`
Frontend unit tests (vitest via Angular): `cd frontend && npm test`

## Architecture

- **Proto is the single source of truth.** `proto/jira/v1/jira.proto` defines the services (Auth, Project, Issue, Sprint, Report, Retro, Ai). Never hand-edit `backend/gen/` or `frontend/src/gen/`. Edit the proto and run `make proto`. The generated code is checked in.
- **DB layer (`backend/internal/db/`)** wraps `database/sql` in a `Store` that supports two dialects, chosen by the `DATABASE_URL` scheme (`postgres://` → pgx, anything else → pure-Go `modernc.org/sqlite`, default `file:jira.db`).
  - Write SQL with `?` placeholders only. `Store.Exec/Query/QueryRow` and `Tx` methods call `Rebind` to convert to `$1…` for Postgres. Always go through these wrappers, not `Store.DB` directly. The exception is migrations, which run raw.
  - Keep SQL portable across SQLite and Postgres, since a `DATABASE_URL` switch is the migration path.
  - Migrations are embedded `migrations/*.sql` files. `Open` applies them in filename order and tracks them in `schema_migrations`. Add new ones with the next number (`007_*.sql`, …). Never edit an applied one. A `*.postgres.sql` / `*.sqlite.sql` file runs on that dialect only (e.g. `005_rank_double.postgres.sql`: Postgres `REAL` is float4).
  - SQLite connection pragmas (`foreign_keys`, `busy_timeout`) are added to the DSN by `Open` so every pooled connection gets them; never set them with a one-off `Exec`.
  - Comment and history `created_at` use the fixed-width nanosecond format (`historyNow()`), so string order is time order; migration 006 converted older rows. Keep new writers on that format.
  - `seed.go` (`SeedIfEmpty`) loads demo scrum data into an empty DB.
- **Backend** module is `jira/backend`. `cmd/server/main.go` reads env vars (`PORT`, `DATABASE_URL`, `GEMINI_API_KEY`, `GEMINI_MODEL`, `CORS_ORIGINS`, `STATIC_DIR` for serving the built Angular app, `COOKIE_SECURE`, `SEED_DEMO`, plus the Google sign-in vars below), and serves h2c plus CORS. `service.NewMux` mounts every service behind the auth interceptor in `internal/auth`; reuse it in tests.
  - **Auth**: the interceptor accepts a `jira_session` cookie or `Authorization: Bearer`, and rejects everything except `GetAuthConfig` (see `publicProcedures`). Handlers get the user from `auth.MustUser(ctx)`. A new RPC is authenticated by default.
  - **Sign-in is Google only** (no passwords, no register RPC). `internal/auth/google.go` serves `GET /auth/google/login` (state + PKCE verifier in a short-lived `jira_oauth_<state>` cookie, one per attempt so parallel tabs don't clash) and `GET /auth/google/callback` (exchange, userinfo, `email_verified` required, allow-list check, upsert user by `google_sub`, then by email — linking an older account revokes its sessions and clears its password hash, and an email bound to a different Google subject is refused — create session, redirect to `/`; failures redirect to `/login?error=<code>`). Env: `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REDIRECT_URL` (default `http://localhost:4200/auth/google/callback`, must match the Authorized redirect URI in Google Cloud Console), and `ALLOWED_EMAILS` (comma-separated emails or `@domain.com`; empty denies everyone). Without client id/secret nobody can sign in. The allow-list is also re-checked on every authenticated request (`Deps.Allowed`, set from `Google.IsAllowed`): a user whose email is no longer allowed has all their sessions deleted and the request rejected (this applies even when the OAuth client is not configured). `users.google_sub` is unique (partial index, migration 003), so a racing first sign-in falls back to the winner's row; a returning user's email follows their Google account. Tests create sessions directly (`auth.CreateSession`) and exercise the flow against a fake Google (`google_test.go`).
  - **`issue_history` is load-bearing**: burndown (`service/burndown.go`) replays history rows with `field` in `sprint_id`, `status_id`, `story_points`, storing IDs for the first two. Anything that changes an issue's sprint, status or points must call `recordHistory` in the same transaction, or reports go wrong. Seed data follows this format.
  - **Edits lock the issue first**: `UpdateIssue`/`MoveIssue` call `lockIssue` (a no-op `UPDATE`, then a read, inside the tx) so concurrent edits serialize and history `old_value`s are right. Inside that tx, read through the tx (`querier`), never `s.Store`: the in-memory test DB has one connection and would deadlock.
  - **Ranks**: `MoveIssue` locks the project row before the issue (one lock order, so concurrent rebalances can't deadlock on Postgres) and renumbers the whole project (1000, 2000, …) once a drop lands within `minRankGap` of another rank, and returns `rebalanced` so the board/backlog reload.
  - **Pagination** (`pagination.go`): opaque tokens tagged by list kind. `ListIssues` pages by offset when `page_size` > 0; 0 still returns everything, which the board and backlog rely on for rank math. `GetIssue` returns only the latest 50 comments and history rows plus `*_page_token`; older ones come from `ListComments` / `ListIssueHistory` (keyset on `created_at, id`, so comments now get sub-second `historyNow()` timestamps).
  - **Write before reading in a write tx** (SQLite): a deferred transaction that reads first and then writes gets `SQLITE_BUSY` immediately when another writer got in between. Start with the write, or a no-op `UPDATE` as a lock (see `lockIssue`, `VoteRetroItem`).
  - **Retro votes**: one per user per item (`retro_votes`); `retro_items.votes` is the cached count and `voted_by_me` drives the toggle.
  - **Issue tree is one level** (`checkHierarchy`): only a SUBTASK has a `parent_id`, its parent is a Story/Task/Bug, and an Epic has no `epic_id`. That is what keeps parent cycles impossible. Leaving SUBTASK clears the parent and becoming EPIC clears the epic, unless the request sets them. Issues can't be put into a CLOSED sprint (`checkSprintOpen`), but ones already there stay editable and can be moved out.
  - **Links**: the DB stores only `BLOCKS`/`RELATES_TO`/`DUPLICATES` from source to target. `BLOCKED_BY` is stored by swapping the endpoints and derived on read in `listLinks`.
  - `BurndownPoint.actual_remaining < 0` means the day has not happened yet. Map it to `null` in the chart.
  - Gemini (`service/gemini.go`, `ai_service.go`) is enabled only when `GEMINI_API_KEY` is set. Without it AI RPCs return `FailedPrecondition` and the rest of the app still works.
  - **Semantic search** (`service/search.go`): optional Vertex AI Search (Discovery Engine REST, ADC auth). Enabled by `VERTEX_SEARCH_PROJECT` + `VERTEX_SEARCH_DATASTORE` (`VERTEX_SEARCH_LOCATION` defaults to `global`). Issues are upserted best-effort in the background on create/update/delete/comment, and all issues are reindexed at startup unless `VERTEX_SEARCH_REINDEX=false`. `IssueService.SearchIssues` only uses the index for ranking; data comes from the DB. Unset means FailedPrecondition and the board/backlog just keep their plain filter. `core/semantic-search.ts` returns the matched issues; the board and backlog show them in their normal columns/lists, tagged "Related" (`IssueCard.related`) when the plain title/key filter did not match them. The index has no relevance cutoff, so results are capped at 10 and always tagged. The startup reindex also lists the data store and deletes documents whose issue is gone, but only for projects in this DB, so a second deployment sharing the data store can't wipe it. Known limit: each start re-upserts every issue one by one.
  - Tests: `internal/service/integration_test.go` drives the real RPCs over `httptest` against an in-memory seeded DB. To run `setup()`-based tests on Postgres, set `TEST_DATABASE_URL` to a throwaway database (its public schema is wiped) and pass `-p 1`, e.g. against `docker run --rm -e POSTGRES_PASSWORD=test -p 127.0.0.1:55432:5432 postgres:16-alpine`.
- **Frontend** (`frontend/src/app`): standalone components, signals, lazy routes. `core/` holds `Rpc` (all ConnectRPC clients), `AuthStore` (+ `authGuard`), `ProjectStore` (current project, statuses, labels, sprints, users), `rank.ts` (drag-and-drop rank math). `features/<screen>/` holds one screen each. Issue dialogs open through `IssueDialogs`.
  - **Same-origin API**: `Rpc` uses `window.location.origin`. In dev, `proxy.conf.json` forwards the `/jira.v1.` prefix to `localhost:8080`, so the session cookie never crosses origins. Run the backend (`make dev-backend`) before `make dev-frontend`. Production serves the built app from the Go server via `STATIC_DIR`.
  - **Angular gotcha**: `inject()` only works before the first `await`. Guards must grab `Router`/stores first (this bit `authGuard` once).
  - **Theming**: Material 3 tokens use `light-dark()`, so charts resolve colors through a probe element (`reports.ts`). Reading the custom property directly gives an unparseable string.
  - Drag and drop is optimistic: the local signal updates first and rolls back if `moveIssue` fails. CDK needs real pointer movement, so browser automation must move the mouse in steps.
  - Markdown from users always goes through `core/markdown.ts` (`marked` + `dompurify`).

## Workflow notes

- `AGENTS.md` (in the parent directory `~/`) describes Kiro-style spec-driven development (`.kiro/specs`, `.kiro/steering`). Neither directory exists in this repo yet.
- `*.db` files, `node_modules`, and `dist/` are gitignored, so local SQLite data is never committed.

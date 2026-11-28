package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver for postgres:// URLs
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

type Dialect int

const (
	DialectSQLite Dialect = iota
	DialectPostgres
)

type Store struct {
	DB      *sql.DB
	Dialect Dialect
}

func Open(databaseURL string) (*Store, error) {
	if databaseURL == "" {
		databaseURL = "file:jira.db"
	}

	dialect := DialectSQLite
	driverName := "sqlite"
	if strings.HasPrefix(databaseURL, "postgres://") || strings.HasPrefix(databaseURL, "postgresql://") {
		dialect = DialectPostgres
		driverName = "pgx"
	}

	if dialect == DialectSQLite {
		// Connection-level pragmas go in the DSN so every pooled connection gets them; a one-off Exec
		// only reaches whichever connection runs it (foreign keys, and so ON DELETE CASCADE, were off on
		// the rest).
		databaseURL = withPragma(databaseURL, "foreign_keys", "foreign_keys(1)")
		databaseURL = withPragma(databaseURL, "busy_timeout", "busy_timeout(5000)")
		// BEGIN IMMEDIATE takes the write lock up front (waiting via busy_timeout). A deferred transaction
		// that reads before its first write gets SQLITE_BUSY at once if another writer slipped in.
		if !strings.Contains(databaseURL, "_txlock=") {
			if strings.Contains(databaseURL, "?") {
				databaseURL += "&_txlock=immediate"
			} else {
				databaseURL += "?_txlock=immediate"
			}
		}
	}

	sqlDB, err := sql.Open(driverName, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	if dialect == DialectSQLite {
		// SQLite works best with a single writer or bounded pool in WAL mode.
		if strings.Contains(databaseURL, ":memory:") {
			sqlDB.SetMaxOpenConns(1)
		} else {
			sqlDB.SetMaxOpenConns(4)
		}
		if !strings.Contains(databaseURL, ":memory:") {
			if _, err := sqlDB.Exec("PRAGMA journal_mode = WAL;"); err != nil {
				sqlDB.Close()
				return nil, fmt.Errorf("enable wal mode: %w", err)
			}
		}
	}

	s := &Store{DB: sqlDB, Dialect: dialect}
	if err := s.Migrate(context.Background()); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// withPragma adds `_pragma=<value>` to a SQLite DSN unless the DSN already sets that pragma.
func withPragma(dsn, name, value string) string {
	if strings.Contains(dsn, "_pragma="+name) {
		return dsn
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep + "_pragma=" + value
}

func (s *Store) Close() error {
	return s.DB.Close()
}

// Rebind converts `?` placeholders to `$1, $2, ...` when running against Postgres.
func (s *Store) Rebind(query string) string {
	if s.Dialect != DialectPostgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	idx := 1
	inSingleQuote := false
	for i := 0; i < len(query); i++ {
		c := query[i]
		if c == '\'' {
			inSingleQuote = !inSingleQuote
			b.WriteByte(c)
			continue
		}
		if c == '?' && !inSingleQuote {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(idx))
			idx++
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func (s *Store) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return s.DB.ExecContext(ctx, s.Rebind(query), args...)
}

func (s *Store) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return s.DB.QueryContext(ctx, s.Rebind(query), args...)
}

func (s *Store) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return s.DB.QueryRowContext(ctx, s.Rebind(query), args...)
}

type Tx struct {
	tx      *sql.Tx
	dialect Dialect
}

func (s *Store) BeginTx(ctx context.Context) (*Tx, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &Tx{tx: tx, dialect: s.Dialect}, nil
}

func (t *Tx) rebind(query string) string {
	return (&Store{Dialect: t.dialect}).Rebind(query)
}

func (t *Tx) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return t.tx.ExecContext(ctx, t.rebind(query), args...)
}

func (t *Tx) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.tx.QueryContext(ctx, t.rebind(query), args...)
}

func (t *Tx) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(ctx, t.rebind(query), args...)
}

func (t *Tx) Commit() error {
	return t.tx.Commit()
}

func (t *Tx) Rollback() error {
	return t.tx.Rollback()
}

func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TEXT NOT NULL
		)
	`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		version := entry.Name()
		// Most migrations are portable; a `.postgres.sql` / `.sqlite.sql` file runs on that dialect only.
		if strings.HasSuffix(version, ".postgres.sql") && s.Dialect != DialectPostgres ||
			strings.HasSuffix(version, ".sqlite.sql") && s.Dialect != DialectSQLite {
			continue
		}
		var exists int
		err := s.QueryRow(ctx, "SELECT COUNT(*) FROM schema_migrations WHERE version = ?", version).Scan(&exists)
		if err != nil {
			return fmt.Errorf("check migration %s: %w", version, err)
		}
		if exists > 0 {
			continue
		}

		content, err := fs.ReadFile(migrationsFS, "migrations/"+version)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", version, err)
		}

		tx, err := s.BeginTx(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(ctx, string(content)); err != nil {
			tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", version, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)", version, time.Now().UTC().Format(time.RFC3339)); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %s: %w", version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", version, err)
		}
	}

	return nil
}

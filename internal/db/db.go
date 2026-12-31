// Package db manages SQLite connections, embedded migrations, and queries.
package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nav-shubham/mytube-go/internal/db/sqlcdb"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// DB wraps a SQLite database handle and generated sqlc queries.
type DB struct {
	SQL     *sql.DB
	Queries *sqlcdb.Queries
	Path    string
}

// CheckExistingWritable verifies that dataDir and dbPath exist and are writable.
// This is enforced on normal startup so unmounted drives (e.g. D:) fail loudly
// instead of silently creating an empty database.
func CheckExistingWritable(dataDir, dbPath string) error {
	info, err := os.Stat(dataDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("data directory %q does not exist (is D: mounted? Run 'mytube init' to create a new database)", dataDir)
		}
		return fmt.Errorf("cannot access data directory %q: %w", dataDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("data path %q is not a directory", dataDir)
	}

	probe, err := os.CreateTemp(dataDir, ".mytube-write-check-*")
	if err != nil {
		return fmt.Errorf("data directory %q is not writable (read-only mount or permissions issue): %w", dataDir, err)
	}
	probeName := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probeName)

	dbInfo, err := os.Stat(dbPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("database %q does not exist (is D: mounted? Run 'mytube init' or 'mytube import --from <old.db>' first)", dbPath)
		}
		return fmt.Errorf("cannot access database %q: %w", dbPath, err)
	}
	if dbInfo.IsDir() {
		return fmt.Errorf("database path %q is a directory, expected a file", dbPath)
	}

	f, err := os.OpenFile(dbPath, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("database %q is not writable: %w", dbPath, err)
	}
	_ = f.Close()

	return nil
}

// OpenExisting opens an existing writable database and applies any pending migrations.
func OpenExisting(ctx context.Context, dataDir, dbPath string) (*DB, error) {
	if err := CheckExistingWritable(dataDir, dbPath); err != nil {
		return nil, err
	}
	return openWritable(ctx, dbPath)
}

// InitNew explicitly creates dataDir (if needed) and opens/creates dbPath with migrations.
func InitNew(ctx context.Context, dataDir, dbPath string) (*DB, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data directory %q: %w", dataDir, err)
	}
	return openWritable(ctx, dbPath)
}

func openWritable(ctx context.Context, dbPath string) (*DB, error) {
	dsn := buildDSN(dbPath, url.Values{
		"_pragma": []string{
			"journal_mode(WAL)",
			"foreign_keys(1)",
			"busy_timeout(5000)",
			"synchronous(NORMAL)",
		},
	})

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %q: %w", dbPath, err)
	}
	// Single-user app: one connection avoids SQLITE_BUSY on concurrent writers.
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping sqlite %q: %w", dbPath, err)
	}

	if err := migrate(ctx, sqlDB); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("apply migrations: %w", err)
	}

	return &DB{
		SQL:     sqlDB,
		Queries: sqlcdb.New(sqlDB),
		Path:    dbPath,
	}, nil
}

// OpenReadOnly opens an existing SQLite database strictly read-only.
func OpenReadOnly(ctx context.Context, dbPath string) (*sql.DB, error) {
	info, err := os.Stat(dbPath)
	if err != nil {
		return nil, fmt.Errorf("stat source database %q: %w", dbPath, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("source database path %q is a directory", dbPath)
	}

	dsn := buildDSN(dbPath, url.Values{
		"mode":    []string{"ro"},
		"_pragma": []string{"query_only(1)", "busy_timeout(5000)"},
	})

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open read-only sqlite %q: %w", dbPath, err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping read-only sqlite %q: %w", dbPath, err)
	}
	return sqlDB, nil
}

// Close checkpoints the WAL and closes the underlying SQLite connection.
func (d *DB) Close() error {
	if d == nil || d.SQL == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, cpErr := d.SQL.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE);")
	closeErr := d.SQL.Close()
	if cpErr != nil {
		return fmt.Errorf("wal checkpoint: %w (close err: %v)", cpErr, closeErr)
	}
	return closeErr
}

func buildDSN(dbPath string, params url.Values) string {
	abs := dbPath
	if a, err := filepath.Abs(dbPath); err == nil {
		abs = a
	}
	// modernc.org/sqlite expects forward slashes in file: URIs even on Windows.
	uriPath := filepath.ToSlash(abs)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	u := url.URL{
		Scheme:   "file",
		Path:     uriPath,
		RawQuery: params.Encode(),
	}
	return u.String()
}

func migrate(ctx context.Context, sqlDB *sql.DB) error {
	const createTable = `
	CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL
	);`
	if _, err := sqlDB.ExecContext(ctx, createTable); err != nil {
		return err
	}

	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		version := entry.Name()
		var exists int
		err := sqlDB.QueryRowContext(ctx, "SELECT 1 FROM schema_migrations WHERE version = ?", version).Scan(&exists)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		content, err := fs.ReadFile(migrationsFS, "migrations/"+version)
		if err != nil {
			return err
		}

		tx, err := sqlDB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(content)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %s failed: %w", version, err)
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)",
			version, time.Now().UTC().Format(time.RFC3339),
		); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

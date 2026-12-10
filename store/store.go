// Package store keeps the server's data in SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"time"

	_ "modernc.org/sqlite" // pure Go SQLite driver, so the binary needs no C compiler
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Store wraps the database.
type Store struct {
	db *sql.DB
}

// Open opens (and creates or upgrades) the database file at path.
func Open(path string) (*Store, error) {
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	// One connection: SQLite allows one writer at a time anyway, and this rules out "database is locked"
	// errors. Never hold a *sql.Rows open while running another query.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// migrations run in order; PRAGMA user_version records how many have run.
var migrations = []string{
	`
CREATE TABLE users (
  id           INTEGER PRIMARY KEY,
  login        TEXT    NOT NULL UNIQUE,
  name         TEXT    NOT NULL DEFAULT '',
  avatar_url   TEXT    NOT NULL DEFAULT '',
  admin        INTEGER NOT NULL DEFAULT 0,
  github_token BLOB,
  created_at   INTEGER NOT NULL
);
CREATE TABLE tokens (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name         TEXT    NOT NULL,
  hash         TEXT    NOT NULL UNIQUE,
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE repos (
  id              INTEGER PRIMARY KEY,
  forge           TEXT    NOT NULL,
  full_name       TEXT    NOT NULL UNIQUE,
  clone_url       TEXT    NOT NULL,
  html_url        TEXT    NOT NULL DEFAULT '',
  default_branch  TEXT    NOT NULL DEFAULT 'main',
  private         INTEGER NOT NULL DEFAULT 0,
  trusted         INTEGER NOT NULL DEFAULT 0,
  timeout_minutes INTEGER NOT NULL DEFAULT 60,
  webhook_id      INTEGER NOT NULL DEFAULT 0,
  webhook_secret  TEXT    NOT NULL DEFAULT '',
  user_id         INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at      INTEGER NOT NULL
);
CREATE TABLE builds (
  id               INTEGER PRIMARY KEY,
  repo_id          INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  number           INTEGER NOT NULL,
  status           TEXT    NOT NULL,
  event            TEXT    NOT NULL,
  ref              TEXT    NOT NULL DEFAULT '',
  branch           TEXT    NOT NULL DEFAULT '',
  commit_sha       TEXT    NOT NULL DEFAULT '',
  message          TEXT    NOT NULL DEFAULT '',
  author           TEXT    NOT NULL DEFAULT '',
  author_avatar    TEXT    NOT NULL DEFAULT '',
  link             TEXT    NOT NULL DEFAULT '',
  pr_number        INTEGER NOT NULL DEFAULT 0,
  pr_source_branch TEXT    NOT NULL DEFAULT '',
  fork             INTEGER NOT NULL DEFAULT 0,
  error            TEXT    NOT NULL DEFAULT '',
  runner           TEXT    NOT NULL DEFAULT '',
  cancel_requested INTEGER NOT NULL DEFAULT 0,
  created_by       TEXT    NOT NULL DEFAULT '',
  created_at       INTEGER NOT NULL,
  started_at       INTEGER NOT NULL DEFAULT 0,
  finished_at      INTEGER NOT NULL DEFAULT 0,
  heartbeat_at     INTEGER NOT NULL DEFAULT 0,
  UNIQUE (repo_id, number)
);
CREATE INDEX builds_by_status ON builds (status, id);
CREATE TABLE steps (
  build_id    INTEGER NOT NULL REFERENCES builds(id) ON DELETE CASCADE,
  num         INTEGER NOT NULL,
  name        TEXT    NOT NULL,
  image       TEXT    NOT NULL DEFAULT '',
  status      TEXT    NOT NULL,
  exit_code   INTEGER NOT NULL DEFAULT 0,
  error       TEXT    NOT NULL DEFAULT '',
  started_at  INTEGER NOT NULL DEFAULT 0,
  finished_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (build_id, num)
);
CREATE TABLE log_lines (
  build_id INTEGER NOT NULL REFERENCES builds(id) ON DELETE CASCADE,
  step     INTEGER NOT NULL,
  line     INTEGER NOT NULL,
  text     TEXT    NOT NULL,
  time     INTEGER NOT NULL,
  PRIMARY KEY (build_id, step, line)
) WITHOUT ROWID;
CREATE TABLE secrets (
  repo_id    INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  name       TEXT    NOT NULL,
  value      BLOB    NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (repo_id, name)
);
CREATE TABLE runners (
  name             TEXT PRIMARY KEY,
  version          TEXT    NOT NULL DEFAULT '',
  platform         TEXT    NOT NULL DEFAULT '',
  capacity         INTEGER NOT NULL DEFAULT 1,
  last_seen_at     INTEGER NOT NULL
);
`,
	// 2: deployments (environments, approvals, history, rollback).
	`
ALTER TABLE builds ADD COLUMN deploy_to       TEXT    NOT NULL DEFAULT '';
ALTER TABLE builds ADD COLUMN deploy_kind     TEXT    NOT NULL DEFAULT '';
ALTER TABLE builds ADD COLUMN source_build_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE builds ADD COLUMN approved_by     TEXT    NOT NULL DEFAULT '';
ALTER TABLE builds ADD COLUMN approved_at     INTEGER NOT NULL DEFAULT 0;
ALTER TABLE steps  ADD COLUMN environment     TEXT    NOT NULL DEFAULT '';
ALTER TABLE steps  ADD COLUMN note            TEXT    NOT NULL DEFAULT '';
CREATE TABLE environments (
  id                  INTEGER PRIMARY KEY,
  repo_id             INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  name                TEXT    NOT NULL,
  require_approval    INTEGER NOT NULL DEFAULT 0,
  approvers           TEXT    NOT NULL DEFAULT '',
  branches            TEXT    NOT NULL DEFAULT '',
  allow_self_approval INTEGER NOT NULL DEFAULT 1,
  created_at          INTEGER NOT NULL,
  UNIQUE (repo_id, name)
);
CREATE TABLE env_secrets (
  env_id     INTEGER NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
  name       TEXT    NOT NULL,
  value      BLOB    NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (env_id, name)
);
CREATE TABLE deployments (
  id          INTEGER PRIMARY KEY,
  repo_id     INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  environment TEXT    NOT NULL,
  build_id    INTEGER NOT NULL REFERENCES builds(id) ON DELETE CASCADE,
  step_num    INTEGER NOT NULL,
  commit_sha  TEXT    NOT NULL DEFAULT '',
  kind        TEXT    NOT NULL,
  status      TEXT    NOT NULL,
  started_by  TEXT    NOT NULL DEFAULT '',
  approved_by TEXT    NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL,
  finished_at INTEGER NOT NULL DEFAULT 0,
  UNIQUE (build_id, step_num)
);
CREATE INDEX deployments_by_env ON deployments (repo_id, environment, id);
`,
}

func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func now() int64 { return time.Now().Unix() }

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

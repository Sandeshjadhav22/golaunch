package store

import (
	"context"
	"database/sql"

	"github.com/Sandeshjadhav22/golaunch/model"
)

// ---------- users and tokens ----------

// User is someone who can log in.
type User struct {
	ID          int64  `json:"id"`
	Login       string `json:"login"`
	Name        string `json:"name"`
	AvatarURL   string `json:"avatar_url"`
	Admin       bool   `json:"admin"`
	GitHubToken []byte `json:"-"` // encrypted
	CreatedAt   int64  `json:"created_at"`
}

const userCols = `id, login, name, avatar_url, admin, github_token, created_at`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Login, &u.Name, &u.AvatarURL, &u.Admin, &u.GitHubToken, &u.CreatedAt)
	if err != nil {
		return nil, notFound(err)
	}
	return &u, nil
}

// UpsertUser creates the user or updates their details, and returns the stored row.
// A nil token leaves the stored GitHub token as it is.
func (s *Store) UpsertUser(ctx context.Context, login, name, avatar string, admin bool, token []byte) (*User, error) {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO users (login, name, avatar_url, admin, github_token, created_at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (login) DO UPDATE SET
  name = excluded.name, avatar_url = excluded.avatar_url, admin = excluded.admin,
  github_token = COALESCE(excluded.github_token, users.github_token)`,
		login, name, avatar, b2i(admin), token, now())
	if err != nil {
		return nil, err
	}
	return s.UserByLogin(ctx, login)
}

// UserByLogin finds a user by login.
func (s *Store) UserByLogin(ctx context.Context, login string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE login = ?`, login))
}

// User finds a user by ID.
func (s *Store) User(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// Token is a personal API token (only its hash is stored).
type Token struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"`
}

// CreateToken stores a token hash for a user.
func (s *Store) CreateToken(ctx context.Context, userID int64, name, hash string) (*Token, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO tokens (user_id, name, hash, created_at) VALUES (?, ?, ?, ?)`, userID, name, hash, now())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &Token{ID: id, Name: name, CreatedAt: now()}, nil
}

// UserByToken finds the owner of a token hash and records that the token was used.
func (s *Store) UserByToken(ctx context.Context, hash string) (*User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+prefixed("u.", userCols)+` FROM tokens t JOIN users u ON u.id = t.user_id WHERE t.hash = ?`, hash))
	if err != nil {
		return nil, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE tokens SET last_used_at = ? WHERE hash = ?`, now(), hash)
	return u, nil
}

// Tokens lists a user's tokens.
func (s *Store) Tokens(ctx context.Context, userID int64) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, created_at, last_used_at FROM tokens WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteToken removes one of a user's tokens.
func (s *Store) DeleteToken(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tokens WHERE id = ? AND user_id = ?`, id, userID)
	return mustAffect(res, err)
}

// ---------- repos ----------

// Forges a repository can come from.
const (
	ForgeGitHub = "github"
	ForgeGit    = "git" // any git URL, added by an admin; builds are started by hand or through the API
)

// Repo is an activated repository.
type Repo struct {
	ID             int64  `json:"id"`
	Forge          string `json:"forge"`
	FullName       string `json:"full_name"`
	CloneURL       string `json:"clone_url"`
	HTMLURL        string `json:"html_url"`
	DefaultBranch  string `json:"default_branch"`
	Private        bool   `json:"private"`
	Trusted        bool   `json:"trusted"`
	TimeoutMinutes int    `json:"timeout_minutes"`
	WebhookID      int64  `json:"-"`
	WebhookSecret  string `json:"-"`
	UserID         int64  `json:"-"`
	CreatedAt      int64  `json:"created_at"`
}

const repoCols = `id, forge, full_name, clone_url, html_url, default_branch, private, trusted, timeout_minutes, webhook_id, webhook_secret, COALESCE(user_id, 0), created_at`

func scanRepo(row interface{ Scan(...any) error }) (*Repo, error) {
	var r Repo
	err := row.Scan(&r.ID, &r.Forge, &r.FullName, &r.CloneURL, &r.HTMLURL, &r.DefaultBranch, &r.Private, &r.Trusted,
		&r.TimeoutMinutes, &r.WebhookID, &r.WebhookSecret, &r.UserID, &r.CreatedAt)
	if err != nil {
		return nil, notFound(err)
	}
	return &r, nil
}

// CreateRepo stores a newly activated repository.
func (s *Store) CreateRepo(ctx context.Context, r *Repo) error {
	if r.TimeoutMinutes == 0 {
		r.TimeoutMinutes = 60
	}
	if r.DefaultBranch == "" {
		r.DefaultBranch = "main"
	}
	r.CreatedAt = now()
	var userID any
	if r.UserID != 0 {
		userID = r.UserID
	}
	res, err := s.db.ExecContext(ctx, `
INSERT INTO repos (forge, full_name, clone_url, html_url, default_branch, private, trusted, timeout_minutes, webhook_id, webhook_secret, user_id, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Forge, r.FullName, r.CloneURL, r.HTMLURL, r.DefaultBranch, b2i(r.Private), b2i(r.Trusted), r.TimeoutMinutes,
		r.WebhookID, r.WebhookSecret, userID, r.CreatedAt)
	if err != nil {
		return err
	}
	r.ID, _ = res.LastInsertId()
	return nil
}

// RepoByName finds a repository by "owner/name".
func (s *Store) RepoByName(ctx context.Context, fullName string) (*Repo, error) {
	return scanRepo(s.db.QueryRowContext(ctx, `SELECT `+repoCols+` FROM repos WHERE full_name = ? COLLATE NOCASE`, fullName))
}

// Repo finds a repository by ID.
func (s *Store) Repo(ctx context.Context, id int64) (*Repo, error) {
	return scanRepo(s.db.QueryRowContext(ctx, `SELECT `+repoCols+` FROM repos WHERE id = ?`, id))
}

// Repos lists all repositories, sorted by name.
func (s *Store) Repos(ctx context.Context) ([]*Repo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+repoCols+` FROM repos ORDER BY full_name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Repo{}
	for rows.Next() {
		r, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateRepo saves the editable fields of a repository.
func (s *Store) UpdateRepo(ctx context.Context, r *Repo) error {
	res, err := s.db.ExecContext(ctx, `
UPDATE repos SET clone_url = ?, html_url = ?, default_branch = ?, private = ?, trusted = ?, timeout_minutes = ?,
  webhook_id = ?, webhook_secret = ? WHERE id = ?`,
		r.CloneURL, r.HTMLURL, r.DefaultBranch, b2i(r.Private), b2i(r.Trusted), r.TimeoutMinutes, r.WebhookID, r.WebhookSecret, r.ID)
	return mustAffect(res, err)
}

// DeleteRepo removes a repository with all its builds, logs and secrets.
func (s *Store) DeleteRepo(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM repos WHERE id = ?`, id)
	return mustAffect(res, err)
}

// ---------- secrets ----------

// SecretInfo describes a secret without its value.
type SecretInfo struct {
	Name      string `json:"name"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// PutSecret creates or replaces a secret. value must already be encrypted.
func (s *Store) PutSecret(ctx context.Context, repoID int64, name string, value []byte) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO secrets (repo_id, name, value, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (repo_id, name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		repoID, name, value, now(), now())
	return err
}

// Secrets lists a repository's secret names.
func (s *Store) Secrets(ctx context.Context, repoID int64) ([]SecretInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, created_at, updated_at FROM secrets WHERE repo_id = ? ORDER BY name`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SecretInfo{}
	for rows.Next() {
		var si SecretInfo
		if err := rows.Scan(&si.Name, &si.CreatedAt, &si.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, si)
	}
	return out, rows.Err()
}

// SecretValues returns a repository's encrypted secret values by name.
func (s *Store) SecretValues(ctx context.Context, repoID int64) (map[string][]byte, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, value FROM secrets WHERE repo_id = ?`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]byte{}
	for rows.Next() {
		var name string
		var value []byte
		if err := rows.Scan(&name, &value); err != nil {
			return nil, err
		}
		out[name] = value
	}
	return out, rows.Err()
}

// DeleteSecret removes a secret.
func (s *Store) DeleteSecret(ctx context.Context, repoID int64, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM secrets WHERE repo_id = ? AND name = ?`, repoID, name)
	return mustAffect(res, err)
}

// ---------- runners ----------

// Runner is a build machine that has talked to the server.
type Runner struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Platform   string `json:"platform"`
	Capacity   int    `json:"capacity"`
	LastSeenAt int64  `json:"last_seen_at"`
	Busy       int    `json:"busy"` // running builds right now
}

// TouchRunner records that a runner is alive.
func (s *Store) TouchRunner(ctx context.Context, r Runner) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO runners (name, version, platform, capacity, last_seen_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (name) DO UPDATE SET version = excluded.version, platform = excluded.platform,
  capacity = excluded.capacity, last_seen_at = excluded.last_seen_at`,
		r.Name, r.Version, r.Platform, r.Capacity, now())
	return err
}

// Runners lists runners with how many builds each is running.
func (s *Store) Runners(ctx context.Context) ([]Runner, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT r.name, r.version, r.platform, r.capacity, r.last_seen_at,
  (SELECT COUNT(*) FROM builds b WHERE b.runner = r.name AND b.status = ?)
FROM runners r ORDER BY r.name`, model.StatusRunning)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Runner{}
	for rows.Next() {
		var r Runner
		if err := rows.Scan(&r.Name, &r.Version, &r.Platform, &r.Capacity, &r.LastSeenAt, &r.Busy); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---------- helpers ----------

func mustAffect(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func prefixed(prefix, cols string) string {
	var out []byte
	start := true
	for i := 0; i < len(cols); i++ {
		c := cols[i]
		if start && c != ' ' {
			out = append(out, prefix...)
			start = false
		}
		out = append(out, c)
		if c == ',' {
			start = true
		}
	}
	return string(out)
}

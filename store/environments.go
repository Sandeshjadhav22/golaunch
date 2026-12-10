package store

import (
	"context"
	"strings"

	"github.com/Sandeshjadhav22/golaunch/model"
)

// Environment is a place a repository deploys to (staging, production, ...).
type Environment struct {
	ID                int64    `json:"id"`
	RepoID            int64    `json:"-"`
	Name              string   `json:"name"`
	RequireApproval   bool     `json:"require_approval"`
	Approvers         []string `json:"approvers"` // GitHub logins; empty means anyone who can manage the repository
	Branches          []string `json:"branches"`  // branch patterns allowed to deploy here; empty means any
	AllowSelfApproval bool     `json:"allow_self_approval"`
	CreatedAt         int64    `json:"created_at"`
}

// Policy is the part of an environment a runner needs.
func (e *Environment) Policy() model.EnvPolicy {
	return model.EnvPolicy{Protected: e.RequireApproval, Branches: e.Branches}
}

const envCols = `id, repo_id, name, require_approval, approvers, branches, allow_self_approval, created_at`

func scanEnv(row interface{ Scan(...any) error }) (*Environment, error) {
	var e Environment
	var approvers, branches string
	if err := row.Scan(&e.ID, &e.RepoID, &e.Name, &e.RequireApproval, &approvers, &branches, &e.AllowSelfApproval, &e.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	e.Approvers, e.Branches = splitList(approvers), splitList(branches)
	return &e, nil
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// EnsureEnvironment returns the environment, creating it with default rules the first time it's used.
func (s *Store) EnsureEnvironment(ctx context.Context, repoID int64, name string) (*Environment, error) {
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO environments (repo_id, name, require_approval, created_at) VALUES (?, ?, ?, ?)`,
		repoID, name, b2i(model.ProtectedByDefault(name)), now()); err != nil {
		return nil, err
	}
	return s.Environment(ctx, repoID, name)
}

// Environment finds one environment by name.
func (s *Store) Environment(ctx context.Context, repoID int64, name string) (*Environment, error) {
	return scanEnv(s.db.QueryRowContext(ctx, `SELECT `+envCols+` FROM environments WHERE repo_id = ? AND name = ?`, repoID, name))
}

// Environments lists a repository's environments by name.
func (s *Store) Environments(ctx context.Context, repoID int64) ([]*Environment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+envCols+` FROM environments WHERE repo_id = ? ORDER BY name`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Environment{}
	for rows.Next() {
		e, err := scanEnv(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// UpdateEnvironment saves an environment's rules.
func (s *Store) UpdateEnvironment(ctx context.Context, e *Environment) error {
	res, err := s.db.ExecContext(ctx, `UPDATE environments SET require_approval = ?, approvers = ?, branches = ?, allow_self_approval = ? WHERE id = ?`,
		b2i(e.RequireApproval), strings.Join(e.Approvers, ","), strings.Join(e.Branches, ","), b2i(e.AllowSelfApproval), e.ID)
	return mustAffect(res, err)
}

// DeleteEnvironment removes an environment and its secrets. Its deployment history stays.
func (s *Store) DeleteEnvironment(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM environments WHERE id = ?`, id)
	return mustAffect(res, err)
}

// PutEnvSecret creates or replaces an environment secret. value must already be encrypted.
func (s *Store) PutEnvSecret(ctx context.Context, envID int64, name string, value []byte) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO env_secrets (env_id, name, value, created_at, updated_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (env_id, name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		envID, name, value, now(), now())
	return err
}

// EnvSecrets lists an environment's secret names.
func (s *Store) EnvSecrets(ctx context.Context, envID int64) ([]SecretInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, created_at, updated_at FROM env_secrets WHERE env_id = ? ORDER BY name`, envID)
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

// EnvSecretValues returns an environment's encrypted secret values by name.
func (s *Store) EnvSecretValues(ctx context.Context, envID int64) (map[string][]byte, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, value FROM env_secrets WHERE env_id = ?`, envID)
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

// DeleteEnvSecret removes an environment secret.
func (s *Store) DeleteEnvSecret(ctx context.Context, envID int64, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM env_secrets WHERE env_id = ? AND name = ?`, envID, name)
	return mustAffect(res, err)
}

// CountBlocked counts deploys to an environment that are waiting for approval.
func (s *Store) CountBlocked(ctx context.Context, repoID int64, environment string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM builds WHERE repo_id = ? AND deploy_to = ? AND status = ?`,
		repoID, environment, model.StatusBlocked).Scan(&n)
	return n, err
}

// ---------- deployments ----------

// Kinds of deployment.
const (
	DeployAuto     = "auto"     // an unprotected environment's step ran in a normal build
	DeployManual   = "deploy"   // someone deployed a build
	DeployPromote  = "promote"  // someone sent what's on one environment to another
	DeployRollback = "rollback" // someone went back to an earlier deployment
)

// Deployment is one run of an environment's steps.
type Deployment struct {
	ID          int64        `json:"id"`
	RepoID      int64        `json:"-"`
	Environment string       `json:"environment"`
	BuildID     int64        `json:"-"`
	BuildNumber int64        `json:"build_number"`
	StepNum     int          `json:"step"`
	Commit      string       `json:"commit"`
	Message     string       `json:"message"`
	Branch      string       `json:"branch"`
	Kind        string       `json:"kind"`
	Status      model.Status `json:"status"`
	StartedBy   string       `json:"started_by"`
	ApprovedBy  string       `json:"approved_by"`
	CreatedAt   int64        `json:"created_at"`
	FinishedAt  int64        `json:"finished_at"`
}

const deploymentCols = `d.id, d.repo_id, d.environment, d.build_id, b.number, d.step_num, d.commit_sha, b.message, b.branch,
  d.kind, d.status, d.started_by, d.approved_by, d.created_at, d.finished_at`

func scanDeployment(row interface{ Scan(...any) error }) (*Deployment, error) {
	var d Deployment
	err := row.Scan(&d.ID, &d.RepoID, &d.Environment, &d.BuildID, &d.BuildNumber, &d.StepNum, &d.Commit, &d.Message, &d.Branch,
		&d.Kind, &d.Status, &d.StartedBy, &d.ApprovedBy, &d.CreatedAt, &d.FinishedAt)
	if err != nil {
		return nil, notFound(err)
	}
	return &d, nil
}

// StartDeployment records that a build started an environment's step. Reporting the same step twice
// is harmless.
func (s *Store) StartDeployment(ctx context.Context, d *Deployment) error {
	d.CreatedAt = now()
	_, err := s.db.ExecContext(ctx, `
INSERT OR IGNORE INTO deployments (repo_id, environment, build_id, step_num, commit_sha, kind, status, started_by, approved_by, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.RepoID, d.Environment, d.BuildID, d.StepNum, d.Commit, d.Kind, model.StatusRunning, d.StartedBy, d.ApprovedBy, d.CreatedAt)
	return err
}

// FinishDeployment records how a deployment step ended. A step that isn't a deployment is ignored.
func (s *Store) FinishDeployment(ctx context.Context, buildID int64, stepNum int, status model.Status) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deployments SET status = ?, finished_at = ? WHERE build_id = ? AND step_num = ?`,
		status, now(), buildID, stepNum)
	return err
}

// Deployments lists a repository's deployments, newest first, optionally for one environment.
func (s *Store) Deployments(ctx context.Context, repoID int64, environment string, limit, offset int) ([]*Deployment, error) {
	q := `SELECT ` + deploymentCols + ` FROM deployments d JOIN builds b ON b.id = d.build_id WHERE d.repo_id = ?`
	args := []any{repoID}
	if environment != "" {
		q += ` AND d.environment = ?`
		args = append(args, environment)
	}
	q += ` ORDER BY d.id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Deployment{}
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Deployment finds one deployment of a repository.
func (s *Store) Deployment(ctx context.Context, repoID, id int64) (*Deployment, error) {
	return scanDeployment(s.db.QueryRowContext(ctx, `SELECT `+deploymentCols+` FROM deployments d JOIN builds b ON b.id = d.build_id WHERE d.repo_id = ? AND d.id = ?`, repoID, id))
}

// CurrentDeployment is the latest successful deployment of an environment: what's live there now.
func (s *Store) CurrentDeployment(ctx context.Context, repoID int64, environment string) (*Deployment, error) {
	return scanDeployment(s.db.QueryRowContext(ctx, `SELECT `+deploymentCols+` FROM deployments d JOIN builds b ON b.id = d.build_id
WHERE d.repo_id = ? AND d.environment = ? AND d.status = ? ORDER BY d.id DESC LIMIT 1`, repoID, environment, model.StatusSuccess))
}

// DeployedElsewhere reports whether a build's commit already went live on another environment through
// that build, which makes deploying it again a promotion.
func (s *Store) DeployedElsewhere(ctx context.Context, buildID int64, environment string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM deployments WHERE build_id = ? AND environment != ? AND status = ?`,
		buildID, environment, model.StatusSuccess).Scan(&n)
	return n > 0, err
}

// RollbackTarget is the newest successful deployment of an environment with a different commit than
// what's live now: where a rollback goes by default.
func (s *Store) RollbackTarget(ctx context.Context, repoID int64, environment, currentCommit string) (*Deployment, error) {
	return scanDeployment(s.db.QueryRowContext(ctx, `SELECT `+deploymentCols+` FROM deployments d JOIN builds b ON b.id = d.build_id
WHERE d.repo_id = ? AND d.environment = ? AND d.status = ? AND d.commit_sha != ? ORDER BY d.id DESC LIMIT 1`,
		repoID, environment, model.StatusSuccess, currentCommit))
}

package store

import (
	"context"
	"strings"
	"time"

	"github.com/Sandeshjadhav22/golaunch/model"
)

// Build is one pipeline run for one commit.
type Build struct {
	ID              int64        `json:"id"`
	RepoID          int64        `json:"repo_id"`
	Number          int64        `json:"number"`
	Status          model.Status `json:"status"`
	Event           string       `json:"event"`
	Ref             string       `json:"ref"`
	Branch          string       `json:"branch"`
	Commit          string       `json:"commit"`
	Message         string       `json:"message"`
	Author          string       `json:"author"`
	AuthorAvatar    string       `json:"author_avatar"`
	Link            string       `json:"link"`
	PRNumber        int          `json:"pr_number"`
	PRSourceBranch  string       `json:"pr_source_branch"`
	Fork            bool         `json:"fork"`
	Error           string       `json:"error"`
	Runner          string       `json:"runner"`
	CancelRequested bool         `json:"cancel_requested"`
	CreatedBy       string       `json:"created_by"`
	CreatedAt       int64        `json:"created_at"`
	StartedAt       int64        `json:"started_at"`
	FinishedAt      int64        `json:"finished_at"`
	HeartbeatAt     int64        `json:"-"`

	// Deploy builds only run one environment's steps for an already-built commit.
	DeployTo      string `json:"deploy_to"`
	DeployKind    string `json:"deploy_kind"` // deploy, promote or rollback
	SourceBuildID int64  `json:"source_build_id"`
	ApprovedBy    string `json:"approved_by"`
	ApprovedAt    int64  `json:"approved_at"`
}

const buildCols = `id, repo_id, number, status, event, ref, branch, commit_sha, message, author, author_avatar, link,
  pr_number, pr_source_branch, fork, error, runner, cancel_requested, created_by, created_at, started_at, finished_at, heartbeat_at,
  deploy_to, deploy_kind, source_build_id, approved_by, approved_at`

func scanBuild(row interface{ Scan(...any) error }) (*Build, error) {
	var b Build
	err := row.Scan(&b.ID, &b.RepoID, &b.Number, &b.Status, &b.Event, &b.Ref, &b.Branch, &b.Commit, &b.Message,
		&b.Author, &b.AuthorAvatar, &b.Link, &b.PRNumber, &b.PRSourceBranch, &b.Fork, &b.Error, &b.Runner,
		&b.CancelRequested, &b.CreatedBy, &b.CreatedAt, &b.StartedAt, &b.FinishedAt, &b.HeartbeatAt,
		&b.DeployTo, &b.DeployKind, &b.SourceBuildID, &b.ApprovedBy, &b.ApprovedAt)
	if err != nil {
		return nil, notFound(err)
	}
	return &b, nil
}

// CreateBuild queues a new build and gives it the repository's next build number. The status is
// pending unless the caller set it to blocked (a deploy waiting for approval).
func (s *Store) CreateBuild(ctx context.Context, b *Build) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) + 1 FROM builds WHERE repo_id = ?`, b.RepoID).Scan(&b.Number); err != nil {
		return err
	}
	if b.Status != model.StatusBlocked {
		b.Status = model.StatusPending
	}
	b.CreatedAt = now()
	res, err := tx.ExecContext(ctx, `
INSERT INTO builds (repo_id, number, status, event, ref, branch, commit_sha, message, author, author_avatar, link,
  pr_number, pr_source_branch, fork, created_by, created_at, deploy_to, deploy_kind, source_build_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.RepoID, b.Number, b.Status, b.Event, b.Ref, b.Branch, b.Commit, b.Message, b.Author, b.AuthorAvatar, b.Link,
		b.PRNumber, b.PRSourceBranch, b2i(b.Fork), b.CreatedBy, b.CreatedAt, b.DeployTo, b.DeployKind, b.SourceBuildID)
	if err != nil {
		return err
	}
	b.ID, _ = res.LastInsertId()
	return tx.Commit()
}

// Build finds a build by ID.
func (s *Store) Build(ctx context.Context, id int64) (*Build, error) {
	return scanBuild(s.db.QueryRowContext(ctx, `SELECT `+buildCols+` FROM builds WHERE id = ?`, id))
}

// BuildByNumber finds a repository's build by its number.
func (s *Store) BuildByNumber(ctx context.Context, repoID, number int64) (*Build, error) {
	return scanBuild(s.db.QueryRowContext(ctx, `SELECT `+buildCols+` FROM builds WHERE repo_id = ? AND number = ?`, repoID, number))
}

// Builds lists a repository's builds, newest first.
func (s *Store) Builds(ctx context.Context, repoID int64, limit, offset int) ([]*Build, error) {
	return s.queryBuilds(ctx, `SELECT `+buildCols+` FROM builds WHERE repo_id = ? ORDER BY number DESC LIMIT ? OFFSET ?`, repoID, limit, offset)
}

// LatestBuild returns a repository's newest build, or ErrNotFound.
func (s *Store) LatestBuild(ctx context.Context, repoID int64) (*Build, error) {
	return scanBuild(s.db.QueryRowContext(ctx, `SELECT `+buildCols+` FROM builds WHERE repo_id = ? ORDER BY number DESC LIMIT 1`, repoID))
}

// ActiveBuilds lists every pending or running build, oldest first.
func (s *Store) ActiveBuilds(ctx context.Context) ([]*Build, error) {
	return s.queryBuilds(ctx, `SELECT `+buildCols+` FROM builds WHERE status IN (?, ?) ORDER BY id`, model.StatusPending, model.StatusRunning)
}

func (s *Store) queryBuilds(ctx context.Context, query string, args ...any) ([]*Build, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Build{}
	for rows.Next() {
		b, err := scanBuild(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ClaimBuild hands the oldest pending build to a runner. It is a single UPDATE, so two runners can
// never get the same build. Returns ErrNotFound when the queue is empty.
func (s *Store) ClaimBuild(ctx context.Context, runner string) (*Build, error) {
	var id int64
	t := now()
	err := s.db.QueryRowContext(ctx, `
UPDATE builds SET status = ?, runner = ?, started_at = ?, heartbeat_at = ?
WHERE id = (SELECT id FROM builds WHERE status = ? ORDER BY id LIMIT 1)
RETURNING id`, model.StatusRunning, runner, t, t, model.StatusPending).Scan(&id)
	if err != nil {
		return nil, notFound(err)
	}
	return s.Build(ctx, id)
}

// Heartbeat records that the runner is still working on a build and returns whether someone asked
// to cancel it. Returns ErrNotFound if the build is no longer running on this runner.
func (s *Store) Heartbeat(ctx context.Context, buildID int64, runner string) (cancel bool, err error) {
	res, err := s.db.ExecContext(ctx, `UPDATE builds SET heartbeat_at = ? WHERE id = ? AND runner = ? AND status = ?`,
		now(), buildID, runner, model.StatusRunning)
	if err := mustAffect(res, err); err != nil {
		return false, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT cancel_requested FROM builds WHERE id = ?`, buildID).Scan(&cancel)
	return cancel, err
}

// RequestCancel cancels a pending or blocked build at once, or flags a running build so its runner
// stops it. It returns the build after the change.
func (s *Store) RequestCancel(ctx context.Context, buildID int64) (*Build, error) {
	if _, err := s.db.ExecContext(ctx, `UPDATE builds SET status = ?, finished_at = ?, error = 'cancelled before it started' WHERE id = ? AND status IN (?, ?)`,
		model.StatusCancelled, now(), buildID, model.StatusPending, model.StatusBlocked); err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE builds SET cancel_requested = 1 WHERE id = ? AND status = ?`, buildID, model.StatusRunning); err != nil {
		return nil, err
	}
	return s.Build(ctx, buildID)
}

// FinishBuild records a build's final status. Steps still pending become skipped and steps still
// running get the build's status. The commit is only stored if the build did not have one yet.
func (s *Store) FinishBuild(ctx context.Context, buildID int64, status model.Status, errMsg, commit string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := now()
	if _, err := tx.ExecContext(ctx, `
UPDATE builds SET status = ?, error = ?, finished_at = ?, commit_sha = CASE WHEN commit_sha = '' THEN ? ELSE commit_sha END
WHERE id = ?`, status, errMsg, t, commit, buildID); err != nil {
		return err
	}
	stepStatus := status
	if status == model.StatusSuccess {
		stepStatus = model.StatusError // a step left running in a "successful" build means a runner bug
	}
	if _, err := tx.ExecContext(ctx, `UPDATE steps SET status = ?, finished_at = ? WHERE build_id = ? AND status = ?`,
		stepStatus, t, buildID, model.StatusRunning); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE steps SET status = ? WHERE build_id = ? AND status = ?`,
		model.StatusSkipped, buildID, model.StatusPending); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE deployments SET status = ?, finished_at = ? WHERE build_id = ? AND status = ?`,
		stepStatus, t, buildID, model.StatusRunning); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE deployments SET commit_sha = ? WHERE build_id = ? AND commit_sha = ''`, commit, buildID); err != nil {
		return err
	}
	return tx.Commit()
}

// Approve moves a blocked deploy into the queue. Returns ErrNotFound if it isn't blocked any more.
func (s *Store) Approve(ctx context.Context, buildID int64, by string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE builds SET status = ?, approved_by = ?, approved_at = ? WHERE id = ? AND status = ?`,
		model.StatusPending, by, now(), buildID, model.StatusBlocked)
	return mustAffect(res, err)
}

// Decline ends a blocked deploy without running it.
func (s *Store) Decline(ctx context.Context, buildID int64, by string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE builds SET status = ?, finished_at = ?, error = ? WHERE id = ? AND status = ?`,
		model.StatusDeclined, now(), "declined by "+by, buildID, model.StatusBlocked)
	return mustAffect(res, err)
}

// LatestSuccessfulBuild returns the newest successful normal (not deploy) build on a branch, or ErrNotFound.
func (s *Store) LatestSuccessfulBuild(ctx context.Context, repoID int64, branch string) (*Build, error) {
	return scanBuild(s.db.QueryRowContext(ctx, `SELECT `+buildCols+` FROM builds
WHERE repo_id = ? AND branch = ? AND status = ? AND deploy_to = '' AND commit_sha != '' ORDER BY number DESC LIMIT 1`,
		repoID, branch, model.StatusSuccess))
}

// StaleBuilds lists running builds whose runner has not sent a heartbeat since before.
func (s *Store) StaleBuilds(ctx context.Context, before time.Time) ([]*Build, error) {
	return s.queryBuilds(ctx, `SELECT `+buildCols+` FROM builds WHERE status = ? AND heartbeat_at < ?`, model.StatusRunning, before.Unix())
}

// ---------- steps ----------

// Step is one step of a build.
type Step struct {
	BuildID     int64        `json:"-"`
	Num         int          `json:"num"`
	Name        string       `json:"name"`
	Image       string       `json:"image"`
	Environment string       `json:"environment"`
	Note        string       `json:"note"`
	Status      model.Status `json:"status"`
	ExitCode    int          `json:"exit_code"`
	Error       string       `json:"error"`
	StartedAt   int64        `json:"started_at"`
	FinishedAt  int64        `json:"finished_at"`
}

const stepCols = `build_id, num, name, image, environment, note, status, exit_code, error, started_at, finished_at`

func scanStep(row interface{ Scan(...any) error }) (*Step, error) {
	var st Step
	err := row.Scan(&st.BuildID, &st.Num, &st.Name, &st.Image, &st.Environment, &st.Note, &st.Status, &st.ExitCode, &st.Error, &st.StartedAt, &st.FinishedAt)
	if err != nil {
		return nil, notFound(err)
	}
	return &st, nil
}

// PlanSteps adds the steps a runner reported. Steps that already exist are left alone, so a runner
// can report the list again as it grows.
func (s *Store) PlanSteps(ctx context.Context, buildID int64, planned []model.PlannedStep) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, p := range planned {
		status := p.Status
		if status == "" {
			status = model.StatusPending
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO steps (build_id, num, name, image, environment, note, status) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			buildID, i, p.Name, p.Image, p.Environment, p.Note, status); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// StartStep marks a step as running.
func (s *Store) StartStep(ctx context.Context, buildID int64, num int) error {
	res, err := s.db.ExecContext(ctx, `UPDATE steps SET status = ?, started_at = ? WHERE build_id = ? AND num = ?`,
		model.StatusRunning, now(), buildID, num)
	return mustAffect(res, err)
}

// FinishStep records how a step ended.
func (s *Store) FinishStep(ctx context.Context, buildID int64, num int, u model.StepUpdate) error {
	res, err := s.db.ExecContext(ctx, `UPDATE steps SET status = ?, exit_code = ?, error = ?, finished_at = ? WHERE build_id = ? AND num = ?`,
		u.Status, u.ExitCode, u.Error, now(), buildID, num)
	return mustAffect(res, err)
}

// Steps lists a build's steps in order.
func (s *Store) Steps(ctx context.Context, buildID int64) ([]Step, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+stepCols+` FROM steps WHERE build_id = ? ORDER BY num`, buildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		st, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

// Step finds one step.
func (s *Store) Step(ctx context.Context, buildID int64, num int) (*Step, error) {
	return scanStep(s.db.QueryRowContext(ctx, `SELECT `+stepCols+` FROM steps WHERE build_id = ? AND num = ?`, buildID, num))
}

// ---------- logs ----------

// MaxLogLines is the most lines kept per step; anything after is dropped with a note.
const MaxLogLines = 50000

// AppendLogs stores log lines and returns the ones that were kept (lines past MaxLogLines are
// dropped, and one note replaces the first dropped line).
func (s *Store) AppendLogs(ctx context.Context, buildID int64, lines []model.LogLine) ([]model.LogLine, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	kept := make([]model.LogLine, 0, len(lines))
	for _, l := range lines {
		switch {
		case l.Line > MaxLogLines+1:
			continue
		case l.Line == MaxLogLines+1:
			l.Text = "… log truncated: only the first 50,000 lines are kept"
		}
		l.Text = strings.ToValidUTF8(l.Text, "?")
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO log_lines (build_id, step, line, text, time) VALUES (?, ?, ?, ?, ?)`,
			buildID, l.Step, l.Line, l.Text, l.Time.UnixMilli())
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			kept = append(kept, l)
		}
	}
	return kept, tx.Commit()
}

// Logs returns a build's log lines in order. step < 0 returns every step.
func (s *Store) Logs(ctx context.Context, buildID int64, step int) ([]model.LogLine, error) {
	query := `SELECT step, line, text, time FROM log_lines WHERE build_id = ? ORDER BY step, line`
	args := []any{buildID}
	if step >= 0 {
		query = `SELECT step, line, text, time FROM log_lines WHERE build_id = ? AND step = ? ORDER BY line`
		args = append(args, step)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.LogLine{}
	for rows.Next() {
		var l model.LogLine
		var ms int64
		if err := rows.Scan(&l.Step, &l.Line, &l.Text, &ms); err != nil {
			return nil, err
		}
		l.Time = time.UnixMilli(ms)
		out = append(out, l)
	}
	return out, rows.Err()
}

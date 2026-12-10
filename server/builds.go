package server

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Sandeshjadhav22/golaunch/github"
	"github.com/Sandeshjadhav22/golaunch/model"
	"github.com/Sandeshjadhav22/golaunch/runner"
	"github.com/Sandeshjadhav22/golaunch/store"
)

// queueBuild saves a new pending build, wakes a runner and tells GitHub it is pending.
func (s *Server) queueBuild(ctx context.Context, repo *store.Repo, b *store.Build) error {
	b.RepoID = repo.ID
	if err := s.store.CreateBuild(ctx, b); err != nil {
		return err
	}
	s.log.Info("build queued", "repo", repo.FullName, "build", b.Number, "event", b.Event, "branch", b.Branch)
	s.hub.notifyJob()
	s.reportStatus(repo, b)
	return nil
}

// finishBuild records a build's result, updates anyone watching and tells GitHub.
func (s *Server) finishBuild(ctx context.Context, buildID int64, res model.BuildResult) {
	if !res.Status.Done() {
		res.Status = model.StatusError
	}
	if err := s.store.FinishBuild(ctx, buildID, res.Status, res.Error, res.Commit); err != nil {
		s.log.Error("finish build", "build", buildID, "err", err)
		return
	}
	s.hub.publish(buildID, event{changed: true})
	b, err := s.store.Build(ctx, buildID)
	if err != nil {
		return
	}
	repo, err := s.store.Repo(ctx, b.RepoID)
	if err != nil {
		return
	}
	s.log.Info("build finished", "repo", repo.FullName, "build", b.Number, "status", b.Status)
	s.reportStatus(repo, b)
}

// buildURL is the build's page in the web UI.
func (s *Server) buildURL(repo *store.Repo, b *store.Build) string {
	return fmt.Sprintf("%s/repos/%s/builds/%d", s.cfg.Host, repo.FullName, b.Number)
}

// reportStatus sets the commit status on GitHub in the background. Failures are only logged:
// a GitHub hiccup must never break a build.
func (s *Server) reportStatus(repo *store.Repo, b *store.Build) {
	if s.gh == nil || repo.Forge != store.ForgeGitHub || b.Commit == "" {
		return
	}
	// Deploys get their own status line, so they never overwrite the commit's test result.
	statusContext := s.cfg.StatusContext
	if b.DeployTo != "" {
		statusContext += "/deploy-" + b.DeployTo
	}
	state, desc := github.StatePending, "Waiting for a runner"
	switch b.Status {
	case model.StatusBlocked:
		desc = "Waiting for approval to deploy to " + b.DeployTo
	case model.StatusDeclined:
		state, desc = github.StateError, "Deploy declined"
	case model.StatusRunning:
		desc = "Build running"
	case model.StatusSuccess:
		state, desc = github.StateSuccess, "Build passed"
	case model.StatusSkipped:
		state, desc = github.StateSuccess, "Skipped: the pipeline's `when` did not match"
	case model.StatusFailure:
		state, desc = github.StateFailure, "Build failed"
		if b.Error != "" {
			desc = b.Error
		}
	case model.StatusCancelled:
		state, desc = github.StateError, "Build cancelled"
	case model.StatusError:
		state, desc = github.StateError, "Build error"
		if b.Error != "" {
			desc = b.Error
		}
	}
	target := s.buildURL(repo, b)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		token := s.repoToken(ctx, repo)
		if token == "" {
			return
		}
		if err := s.gh.SetStatus(ctx, token, repo.FullName, b.Commit, state, target, desc, statusContext); err != nil {
			s.log.Warn("set commit status", "repo", repo.FullName, "build", b.Number, "err", err)
		}
	}()
}

// jobFor builds what a runner needs to run a build: where to clone, credentials, variables and secrets.
func (s *Server) jobFor(ctx context.Context, b *store.Build) (*model.Job, error) {
	repo, err := s.store.Repo(ctx, b.RepoID)
	if err != nil {
		return nil, err
	}
	ref := b.Ref
	if ref == "" {
		ref = "refs/heads/" + b.Branch
	}
	job := &model.Job{
		BuildID:        b.ID,
		Repo:           repo.FullName,
		CloneURL:       repo.CloneURL,
		Ref:            ref,
		Commit:         b.Commit,
		Branch:         b.Branch,
		Event:          b.Event,
		Trusted:        repo.Trusted,
		TimeoutMinutes: repo.TimeoutMinutes,
		Secrets:        map[string]string{},
	}
	if repo.Forge == store.ForgeGitHub {
		if token := s.repoToken(ctx, repo); token != "" {
			job.GitUsername, job.GitPassword = "x-access-token", token
		}
	}
	// Pull requests from forks never get secrets: anyone can open one and print them.
	if !b.Fork {
		sealed, err := s.store.SecretValues(ctx, repo.ID)
		if err != nil {
			return nil, err
		}
		for name, v := range sealed {
			plain, err := s.box.Decrypt(v)
			if err != nil {
				return nil, fmt.Errorf("decrypt secret %s: %w", name, err)
			}
			job.Secrets[name] = string(plain)
		}
	}
	if err := s.addEnvironments(ctx, repo, b, job); err != nil {
		return nil, err
	}
	job.Env = map[string]string{
		"CI":                  "true",
		"CI_SERVER":           s.cfg.Host,
		"CI_REPO":             repo.FullName,
		"CI_REPO_URL":         repo.HTMLURL,
		"CI_BRANCH":           b.Branch,
		"CI_COMMIT_SHA":       b.Commit,
		"CI_COMMIT_MESSAGE":   b.Message,
		"CI_COMMIT_AUTHOR":    b.Author,
		"CI_EVENT":            b.Event,
		"CI_BUILD_NUMBER":     strconv.FormatInt(b.Number, 10),
		"CI_BUILD_URL":        s.buildURL(repo, b),
		"CI_WORKSPACE":        runner.WorkspacePath,
		"CI_PR_NUMBER":        "",
		"CI_PR_SOURCE_BRANCH": b.PRSourceBranch,
		"CI_TAG":              "",
	}
	if b.PRNumber > 0 {
		job.Env["CI_PR_NUMBER"] = strconv.Itoa(b.PRNumber)
	}
	if tag, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
		job.Env["CI_TAG"] = tag
	}
	if b.DeployTo != "" {
		job.DeployTo = b.DeployTo
		// The build's own message describes the deploy; steps should see the commit's message.
		if src, err := s.store.Build(ctx, b.SourceBuildID); err == nil {
			job.Env["CI_COMMIT_MESSAGE"] = src.Message
			job.Env["CI_COMMIT_AUTHOR"] = src.Author
		}
		job.Env["CI_DEPLOY_TO"] = b.DeployTo
		job.Env["CI_DEPLOY_KIND"] = b.DeployKind
		if b.DeployKind == store.DeployRollback {
			job.Env["CI_ROLLBACK"] = "true"
		}
	}
	return job, nil
}

// addEnvironments tells the runner the environment rules and hands over the secrets of every
// environment this build may deploy to: the target of a deploy build, or the unprotected environments
// whose branch rule matches a normal build. Protected environments' secrets only go to approved deploys.
func (s *Server) addEnvironments(ctx context.Context, repo *store.Repo, b *store.Build, job *model.Job) error {
	if b.Fork {
		job.NoDeploy = true
		return nil
	}
	envs, err := s.store.Environments(ctx, repo.ID)
	if err != nil {
		return err
	}
	job.Environments = map[string]model.EnvPolicy{}
	job.EnvSecrets = map[string]map[string]string{}
	for _, e := range envs {
		job.Environments[e.Name] = e.Policy()
		mayDeploy := e.Name == b.DeployTo ||
			(b.DeployTo == "" && !e.RequireApproval && b.Event != "pull_request" && runner.BranchAllowed(e.Branches, b.Branch))
		if !mayDeploy {
			continue
		}
		sealed, err := s.store.EnvSecretValues(ctx, e.ID)
		if err != nil {
			return err
		}
		secrets := map[string]string{}
		for name, v := range sealed {
			plain, err := s.box.Decrypt(v)
			if err != nil {
				return fmt.Errorf("decrypt %s secret %s: %w", e.Name, name, err)
			}
			secrets[name] = string(plain)
		}
		job.EnvSecrets[e.Name] = secrets
	}
	return nil
}

func urlQueryEscape(s string) string { return url.QueryEscape(s) }

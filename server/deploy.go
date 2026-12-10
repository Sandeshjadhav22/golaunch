package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Sandeshjadhav22/golaunch/model"
	"github.com/Sandeshjadhav22/golaunch/pipeline"
	"github.com/Sandeshjadhav22/golaunch/runner"
	"github.com/Sandeshjadhav22/golaunch/store"
)

// apiError carries an HTTP status for errors the caller should see.
type apiError struct {
	status int
	msg    string
}

func (e *apiError) Error() string { return e.msg }

func (s *Server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		httpError(w, ae.status, ae.msg)
		return
	}
	s.serverError(w, r, err)
}

// ---------- environments ----------

type envSummary struct {
	*store.Environment
	Current *store.Deployment `json:"current"` // what's live now
	Last    *store.Deployment `json:"last"`    // the newest deployment, whatever its status
	Waiting int               `json:"waiting"` // deploys waiting for approval
}

func (s *Server) envSummary(ctx context.Context, repo *store.Repo, e *store.Environment) (envSummary, error) {
	sum := envSummary{Environment: e}
	if d, err := s.store.CurrentDeployment(ctx, repo.ID, e.Name); err == nil {
		sum.Current = d
	} else if !errors.Is(err, store.ErrNotFound) {
		return sum, err
	}
	if list, err := s.store.Deployments(ctx, repo.ID, e.Name, 1, 0); err != nil {
		return sum, err
	} else if len(list) > 0 {
		sum.Last = list[0]
	}
	n, err := s.store.CountBlocked(ctx, repo.ID, e.Name)
	if err != nil {
		return sum, err
	}
	sum.Waiting = n
	return sum, nil
}

func (s *Server) handleListEnvironments(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	envs, err := s.store.Environments(r.Context(), repo.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := make([]envSummary, 0, len(envs))
	for _, e := range envs {
		sum, err := s.envSummary(r.Context(), repo, e)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		out = append(out, sum)
	}
	writeJSON(w, http.StatusOK, out)
}

// withEnv loads the environment named in the URL.
func (s *Server) withEnv(next func(http.ResponseWriter, *http.Request, *store.User, *store.Repo, *store.Environment)) func(http.ResponseWriter, *http.Request, *store.User, *store.Repo) {
	return func(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
		e, err := s.store.Environment(r.Context(), repo.ID, r.PathValue("env"))
		if errors.Is(err, store.ErrNotFound) {
			httpError(w, http.StatusNotFound, "environment not found")
			return
		}
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		next(w, r, u, repo, e)
	}
}

func (s *Server) handleGetEnvironment(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, e *store.Environment) {
	sum, err := s.envSummary(r.Context(), repo, e)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"environment": sum, "can_manage": s.canManage(r.Context(), u, repo)})
}

// handlePutEnvironment creates an environment or changes its rules.
func (s *Server) handlePutEnvironment(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	if !s.canManage(r.Context(), u, repo) {
		httpError(w, http.StatusForbidden, "you can't change this repository's environments")
		return
	}
	name := r.PathValue("env")
	if !pipeline.ValidEnvironmentName(name) {
		httpError(w, http.StatusBadRequest, "environment names use lowercase letters, numbers, '-' and '_'")
		return
	}
	var in struct {
		RequireApproval   *bool     `json:"require_approval"`
		Approvers         *[]string `json:"approvers"`
		Branches          *[]string `json:"branches"`
		AllowSelfApproval *bool     `json:"allow_self_approval"`
	}
	if err := readJSON(r, &in); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	e, err := s.store.EnsureEnvironment(r.Context(), repo.ID, name)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if in.RequireApproval != nil {
		e.RequireApproval = *in.RequireApproval
	}
	if in.Approvers != nil {
		e.Approvers = cleanList(*in.Approvers)
	}
	if in.Branches != nil {
		e.Branches = cleanList(*in.Branches)
	}
	if in.AllowSelfApproval != nil {
		e.AllowSelfApproval = *in.AllowSelfApproval
	}
	if err := s.store.UpdateEnvironment(r.Context(), e); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.log.Info("environment saved", "repo", repo.FullName, "environment", e.Name, "approval", e.RequireApproval, "by", u.Login)
	writeJSON(w, http.StatusOK, e)
}

func cleanList(in []string) []string {
	out := []string{}
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (s *Server) handleDeleteEnvironment(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, e *store.Environment) {
	if !s.canManage(r.Context(), u, repo) {
		httpError(w, http.StatusForbidden, "you can't change this repository's environments")
		return
	}
	if err := s.store.DeleteEnvironment(r.Context(), e.ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListEnvSecrets(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, e *store.Environment) {
	if !s.canManage(r.Context(), u, repo) {
		httpError(w, http.StatusForbidden, "you can't see this environment's secrets")
		return
	}
	list, err := s.store.EnvSecrets(r.Context(), e.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handlePutEnvSecret(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, e *store.Environment) {
	if !s.canManage(r.Context(), u, repo) {
		httpError(w, http.StatusForbidden, "you can't change this environment's secrets")
		return
	}
	name := r.PathValue("secret")
	if !secretNamePattern.MatchString(name) || len(name) > 128 {
		httpError(w, http.StatusBadRequest, "secret names use letters, numbers and _ and can't start with a number")
		return
	}
	var in struct {
		Value string `json:"value"`
	}
	if err := readJSON(r, &in); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Value == "" || len(in.Value) > 64<<10 {
		httpError(w, http.StatusBadRequest, "value must be between 1 byte and 64 KB")
		return
	}
	sealed, err := s.box.Encrypt([]byte(in.Value))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.store.PutEnvSecret(r.Context(), e.ID, name, sealed); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.log.Info("environment secret saved", "repo", repo.FullName, "environment", e.Name, "secret", name, "by", u.Login)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteEnvSecret(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, e *store.Environment) {
	if !s.canManage(r.Context(), u, repo) {
		httpError(w, http.StatusForbidden, "you can't change this environment's secrets")
		return
	}
	if err := s.store.DeleteEnvSecret(r.Context(), e.ID, r.PathValue("secret")); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- deployments ----------

func (s *Server) handleListDeployments(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = max(page, 1)
	list, err := s.store.Deployments(r.Context(), repo.ID, r.URL.Query().Get("environment"), buildsPerPage, (page-1)*buildsPerPage)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// handleDeploy deploys a build's commit to an environment. Deploying the commit of a deploy build
// (what's on staging, say) to another environment is a promotion.
func (s *Server) handleDeploy(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	var in struct {
		Build       int64  `json:"build"`
		Environment string `json:"environment"`
	}
	if err := readJSON(r, &in); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !pipeline.ValidEnvironmentName(in.Environment) {
		httpError(w, http.StatusBadRequest, "say which environment to deploy to")
		return
	}
	ctx := r.Context()
	e, err := s.store.EnsureEnvironment(ctx, repo.ID, in.Environment)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var source *store.Build
	if in.Build > 0 {
		source, err = s.store.BuildByNumber(ctx, repo.ID, in.Build)
		if errors.Is(err, store.ErrNotFound) {
			httpError(w, http.StatusNotFound, fmt.Sprintf("build #%d not found", in.Build))
			return
		}
	} else {
		// Default: the newest green build of the environment's first branch, or the default branch.
		branch := repo.DefaultBranch
		if len(e.Branches) > 0 && !strings.ContainsAny(e.Branches[0], "*?[") {
			branch = e.Branches[0]
		}
		source, err = s.store.LatestSuccessfulBuild(ctx, repo.ID, branch)
		if errors.Is(err, store.ErrNotFound) {
			httpError(w, http.StatusBadRequest, fmt.Sprintf("no successful build on %s yet; pass a build number", branch))
			return
		}
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if source.Status != model.StatusSuccess {
		httpError(w, http.StatusBadRequest, fmt.Sprintf("build #%d is %s; only successful builds can be deployed", source.Number, source.Status))
		return
	}
	kind := store.DeployManual
	if elsewhere, err := s.store.DeployedElsewhere(ctx, source.ID, e.Name); err != nil {
		s.serverError(w, r, err)
		return
	} else if elsewhere {
		kind = store.DeployPromote
	}
	b, err := s.queueDeploy(ctx, repo, e, source, kind, u)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, b)
}

// handleRollback redeploys an earlier successful deployment: by default the newest one whose commit
// differs from what's live now.
func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, e *store.Environment) {
	var in struct {
		Deployment int64 `json:"deployment"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	ctx := r.Context()
	var target *store.Deployment
	var err error
	if in.Deployment > 0 {
		target, err = s.store.Deployment(ctx, repo.ID, in.Deployment)
		if err == nil && (target.Environment != e.Name || target.Status != model.StatusSuccess) {
			httpError(w, http.StatusBadRequest, "you can only roll back to a successful deployment of this environment")
			return
		}
	} else {
		current := ""
		if cur, err := s.store.CurrentDeployment(ctx, repo.ID, e.Name); err == nil {
			current = cur.Commit
		}
		target, err = s.store.RollbackTarget(ctx, repo.ID, e.Name, current)
	}
	if errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusBadRequest, "there is no earlier successful deployment to roll back to")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	source, err := s.store.Build(ctx, target.BuildID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if source.Commit == "" {
		source.Commit = target.Commit
	}
	b, err := s.queueDeploy(ctx, repo, e, source, store.DeployRollback, u)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, b)
}

// queueDeploy creates a deploy build for source's commit. It waits as blocked if the environment
// needs approval.
func (s *Server) queueDeploy(ctx context.Context, repo *store.Repo, e *store.Environment, source *store.Build, kind string, u *store.User) (*store.Build, error) {
	switch {
	case source.Commit == "":
		return nil, &apiError{http.StatusBadRequest, fmt.Sprintf("build #%d has no commit to deploy", source.Number)}
	case source.Fork:
		return nil, &apiError{http.StatusBadRequest, "builds of pull requests from forks can't be deployed"}
	case !runner.BranchAllowed(e.Branches, source.Branch):
		return nil, &apiError{http.StatusBadRequest, fmt.Sprintf("%s only deploys from %s, and build #%d is on %q", e.Name, strings.Join(e.Branches, ", "), source.Number, source.Branch)}
	}
	verb := map[string]string{store.DeployManual: "Deploy", store.DeployPromote: "Promote", store.DeployRollback: "Roll back"}[kind]
	msg := fmt.Sprintf("%s build #%d (%s) to %s", verb, source.Number, shortSHA(source.Commit), e.Name)
	if kind == store.DeployRollback {
		msg = fmt.Sprintf("Roll back %s to %s (build #%d)", e.Name, shortSHA(source.Commit), source.Number)
	}
	b := &store.Build{
		Event: pipeline.EventDeploy, Ref: source.Ref, Branch: source.Branch, Commit: source.Commit, Message: msg,
		Author: u.Login, AuthorAvatar: u.AvatarURL, Link: source.Link, CreatedBy: u.Login,
		DeployTo: e.Name, DeployKind: kind, SourceBuildID: source.ID,
	}
	if e.RequireApproval {
		b.Status = model.StatusBlocked
	}
	if err := s.queueBuild(ctx, repo, b); err != nil {
		return nil, err
	}
	return b, nil
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// canApprove says whether u may approve or decline a deploy, and why not.
func (s *Server) canApprove(ctx context.Context, u *store.User, repo *store.Repo, e *store.Environment, b *store.Build) (bool, string) {
	if !e.AllowSelfApproval && strings.EqualFold(b.CreatedBy, u.Login) {
		return false, "you started this deploy, and " + e.Name + " needs someone else to approve it"
	}
	if len(e.Approvers) > 0 {
		if u.Admin || slices.ContainsFunc(e.Approvers, func(a string) bool { return strings.EqualFold(a, u.Login) }) {
			return true, ""
		}
		return false, "only " + strings.Join(e.Approvers, ", ") + " can approve deploys to " + e.Name
	}
	if s.canManage(ctx, u, repo) {
		return true, ""
	}
	return false, "only people who manage this repository can approve deploys to " + e.Name
}

func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, b *store.Build) {
	s.decide(w, r, u, repo, b, true)
}

func (s *Server) handleDecline(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, b *store.Build) {
	s.decide(w, r, u, repo, b, false)
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, b *store.Build, approve bool) {
	ctx := r.Context()
	if b.Status != model.StatusBlocked {
		httpError(w, http.StatusConflict, "this build isn't waiting for approval")
		return
	}
	e, err := s.store.EnsureEnvironment(ctx, repo.ID, b.DeployTo)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if ok, why := s.canApprove(ctx, u, repo, e, b); !ok {
		httpError(w, http.StatusForbidden, why)
		return
	}
	if approve {
		err = s.store.Approve(ctx, b.ID, u.Login)
	} else {
		err = s.store.Decline(ctx, b.ID, u.Login)
	}
	if errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusConflict, "this build isn't waiting for approval any more")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	verb := map[bool]string{true: "approved", false: "declined"}[approve]
	s.log.Info("deploy "+verb, "repo", repo.FullName, "build", b.Number, "environment", b.DeployTo, "by", u.Login)
	if approve {
		s.hub.notifyJob()
	}
	s.hub.publish(b.ID, event{changed: true})
	nb, err := s.store.Build(ctx, b.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.reportStatus(repo, nb)
	writeJSON(w, http.StatusOK, nb)
}

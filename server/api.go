package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/Sandeshjadhav22/golaunch/model"
	"github.com/Sandeshjadhav22/golaunch/pipeline"
	"github.com/Sandeshjadhav22/golaunch/seal"
	"github.com/Sandeshjadhav22/golaunch/store"
)

// ---------- info and user ----------

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version":        s.version,
		"github_enabled": s.gh != nil,
		"token_login":    true,
	})
}

func (s *Server) handleUser(w http.ResponseWriter, r *http.Request, u *store.User) {
	writeJSON(w, http.StatusOK, map[string]any{
		"user":           u,
		"github_enabled": s.gh != nil,
		"has_github":     len(u.GitHubToken) > 0,
		"version":        s.version,
	})
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request, u *store.User) {
	tokens, err := s.store.Tokens(r.Context(), u.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, tokens)
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		httpError(w, http.StatusBadRequest, "give the token a name (up to 100 characters)")
		return
	}
	token := "gl_" + seal.RandomToken(24)
	t, err := s.store.CreateToken(r.Context(), u.ID, in.Name, seal.HashToken(token))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	// The token is only ever shown here; the server keeps just its hash.
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "info": t})
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request, u *store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, http.StatusBadRequest, "bad token id")
		return
	}
	if err := s.store.DeleteToken(r.Context(), u.ID, id); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunners(w http.ResponseWriter, r *http.Request, u *store.User) {
	runners, err := s.store.Runners(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, runners)
}

func (s *Server) handleAdminSettings(w http.ResponseWriter, r *http.Request, u *store.User) {
	if !u.Admin {
		httpError(w, http.StatusForbidden, "admins only")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host":           s.cfg.Host,
		"runner_secret":  s.cfg.RunnerSecret,
		"github_enabled": s.gh != nil,
		"admins":         s.cfg.Admins,
		"allowed_users":  s.cfg.AllowedUsers,
		"runner_image":   s.cfg.RunnerImage,
	})
}

// ---------- repos ----------

type repoKey struct{}

// withRepo loads the repository named in the URL.
func (s *Server) withRepo(next func(http.ResponseWriter, *http.Request, *store.User, *store.Repo)) func(http.ResponseWriter, *http.Request, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, u *store.User) {
		repo, err := s.store.RepoByName(r.Context(), r.PathValue("owner")+"/"+r.PathValue("name"))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				httpError(w, http.StatusNotFound, "repository not found")
				return
			}
			s.serverError(w, r, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), repoKey{}, repo)), u, repo)
	}
}

type repoWithBuild struct {
	*store.Repo
	LastBuild *store.Build `json:"last_build"`
}

func (s *Server) handleListRepos(w http.ResponseWriter, r *http.Request, u *store.User) {
	repos, err := s.store.Repos(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := make([]repoWithBuild, 0, len(repos))
	for _, repo := range repos {
		rb := repoWithBuild{Repo: repo}
		if b, err := s.store.LatestBuild(r.Context(), repo.ID); err == nil {
			rb.LastBuild = b
		}
		out = append(out, rb)
	}
	writeJSON(w, http.StatusOK, out)
}

var fullNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// handleAddRepo activates a GitHub repository (creating its webhook), or, for admins, adds any git
// repository by URL.
func (s *Server) handleAddRepo(w http.ResponseWriter, r *http.Request, u *store.User) {
	var in struct {
		FullName      string `json:"full_name"`
		CloneURL      string `json:"clone_url"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := readJSON(r, &in); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.FullName = strings.TrimSpace(in.FullName)
	if !fullNamePattern.MatchString(in.FullName) {
		httpError(w, http.StatusBadRequest, "full_name must look like owner/name")
		return
	}
	if _, err := s.store.RepoByName(r.Context(), in.FullName); err == nil {
		httpError(w, http.StatusConflict, "this repository is already active")
		return
	}

	// A plain git repository (no webhook; builds start from the UI, CLI or API).
	if in.CloneURL != "" || s.gh == nil {
		if !u.Admin {
			httpError(w, http.StatusForbidden, "only admins can add repositories by git URL")
			return
		}
		if in.CloneURL == "" {
			httpError(w, http.StatusBadRequest, "clone_url is required when GitHub is not configured")
			return
		}
		repo := &store.Repo{Forge: store.ForgeGit, FullName: in.FullName, CloneURL: in.CloneURL, DefaultBranch: in.DefaultBranch, UserID: u.ID}
		if err := s.store.CreateRepo(r.Context(), repo); err != nil {
			s.serverError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, repo)
		return
	}

	// A GitHub repository.
	token := s.githubToken(u)
	if token == "" {
		httpError(w, http.StatusBadRequest, "log in with GitHub to activate GitHub repositories")
		return
	}
	gr, err := s.gh.Repo(r.Context(), token, in.FullName)
	if err != nil {
		httpError(w, http.StatusBadRequest, "could not find that repository on GitHub: "+err.Error())
		return
	}
	if !gr.Admin {
		httpError(w, http.StatusForbidden, "you need admin rights on the GitHub repository to activate it")
		return
	}
	secret := seal.RandomToken(20)
	hookID, err := s.gh.CreateHook(r.Context(), token, gr.FullName, s.cfg.Host+"/hook/github", secret)
	if err != nil {
		httpError(w, http.StatusBadGateway, "could not create the GitHub webhook: "+err.Error())
		return
	}
	repo := &store.Repo{
		Forge: store.ForgeGitHub, FullName: gr.FullName, CloneURL: gr.CloneURL, HTMLURL: gr.HTMLURL,
		DefaultBranch: gr.DefaultBranch, Private: gr.Private, WebhookID: hookID, WebhookSecret: secret, UserID: u.ID,
	}
	if err := s.store.CreateRepo(r.Context(), repo); err != nil {
		_ = s.gh.DeleteHook(r.Context(), token, gr.FullName, hookID)
		s.serverError(w, r, err)
		return
	}
	s.log.Info("repository activated", "repo", repo.FullName, "by", u.Login)
	writeJSON(w, http.StatusCreated, repo)
}

// handleGitHubRepos lists the user's GitHub repositories and whether each is active here.
func (s *Server) handleGitHubRepos(w http.ResponseWriter, r *http.Request, u *store.User) {
	if s.gh == nil {
		httpError(w, http.StatusNotFound, "GitHub is not configured on this server")
		return
	}
	token := s.githubToken(u)
	if token == "" {
		httpError(w, http.StatusBadRequest, "log in with GitHub to see your repositories")
		return
	}
	repos, err := s.gh.Repos(r.Context(), token)
	if err != nil {
		httpError(w, http.StatusBadGateway, "could not list your GitHub repositories: "+err.Error())
		return
	}
	active, err := s.store.Repos(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	isActive := map[string]bool{}
	for _, a := range active {
		isActive[strings.ToLower(a.FullName)] = true
	}
	type item struct {
		FullName string `json:"full_name"`
		Private  bool   `json:"private"`
		Admin    bool   `json:"admin"`
		Active   bool   `json:"active"`
	}
	out := make([]item, 0, len(repos))
	for _, gr := range repos {
		out = append(out, item{gr.FullName, gr.Private, gr.Admin, isActive[strings.ToLower(gr.FullName)]})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetRepo(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	writeJSON(w, http.StatusOK, map[string]any{"repo": repo, "can_manage": s.canManage(r.Context(), u, repo), "is_admin": u.Admin})
}

func (s *Server) handleUpdateRepo(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	if !s.canManage(r.Context(), u, repo) {
		httpError(w, http.StatusForbidden, "you can't change this repository")
		return
	}
	var in struct {
		Trusted        *bool   `json:"trusted"`
		TimeoutMinutes *int    `json:"timeout_minutes"`
		DefaultBranch  *string `json:"default_branch"`
		CloneURL       *string `json:"clone_url"`
	}
	if err := readJSON(r, &in); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Trusted != nil {
		// Trusted repos can mount the Docker socket, which is root on the build machine.
		if !u.Admin {
			httpError(w, http.StatusForbidden, "only server admins can mark a repository as trusted")
			return
		}
		repo.Trusted = *in.Trusted
	}
	if in.TimeoutMinutes != nil {
		if *in.TimeoutMinutes < 1 || *in.TimeoutMinutes > 24*60 {
			httpError(w, http.StatusBadRequest, "timeout must be between 1 and 1440 minutes")
			return
		}
		repo.TimeoutMinutes = *in.TimeoutMinutes
	}
	if in.DefaultBranch != nil && strings.TrimSpace(*in.DefaultBranch) != "" {
		repo.DefaultBranch = strings.TrimSpace(*in.DefaultBranch)
	}
	if in.CloneURL != nil && repo.Forge == store.ForgeGit {
		if !u.Admin {
			httpError(w, http.StatusForbidden, "only admins can change the clone URL")
			return
		}
		repo.CloneURL = strings.TrimSpace(*in.CloneURL)
	}
	if err := s.store.UpdateRepo(r.Context(), repo); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, repo)
}

func (s *Server) handleDeleteRepo(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	if !s.canManage(r.Context(), u, repo) {
		httpError(w, http.StatusForbidden, "you can't remove this repository")
		return
	}
	if s.gh != nil && repo.Forge == store.ForgeGitHub && repo.WebhookID != 0 {
		token := s.githubToken(u)
		if token == "" {
			token = s.repoToken(r.Context(), repo)
		}
		if err := s.gh.DeleteHook(r.Context(), token, repo.FullName, repo.WebhookID); err != nil {
			s.log.Warn("could not delete webhook; remove it on GitHub by hand", "repo", repo.FullName, "err", err)
		}
	}
	if err := s.store.DeleteRepo(r.Context(), repo.ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.log.Info("repository removed", "repo", repo.FullName, "by", u.Login)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- builds ----------

// withBuild loads the build number in the URL.
func (s *Server) withBuild(next func(http.ResponseWriter, *http.Request, *store.User, *store.Repo, *store.Build)) func(http.ResponseWriter, *http.Request, *store.User, *store.Repo) {
	return func(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
		n, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
		if err != nil {
			httpError(w, http.StatusBadRequest, "bad build number")
			return
		}
		b, err := s.store.BuildByNumber(r.Context(), repo.ID, n)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				httpError(w, http.StatusNotFound, "build not found")
				return
			}
			s.serverError(w, r, err)
			return
		}
		next(w, r, u, repo, b)
	}
}

const buildsPerPage = 25

func (s *Server) handleListBuilds(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = max(page, 1)
	builds, err := s.store.Builds(r.Context(), repo.ID, buildsPerPage, (page-1)*buildsPerPage)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, builds)
}

var branchPattern = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// handleCreateBuild starts a build by hand for a branch's latest commit.
func (s *Server) handleCreateBuild(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	var in struct {
		Branch string `json:"branch"`
	}
	if err := readJSON(r, &in); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Branch == "" {
		in.Branch = repo.DefaultBranch
	}
	if !branchPattern.MatchString(in.Branch) || strings.Contains(in.Branch, "..") {
		httpError(w, http.StatusBadRequest, "bad branch name")
		return
	}
	b := &store.Build{
		Event: pipeline.EventManual, Branch: in.Branch, Ref: "refs/heads/" + in.Branch,
		Author: u.Login, AuthorAvatar: u.AvatarURL, CreatedBy: u.Login, Message: fmt.Sprintf("Started by %s", u.Login),
	}
	if s.gh != nil && repo.Forge == store.ForgeGitHub {
		token := s.repoToken(r.Context(), repo)
		c, err := s.gh.Commit(r.Context(), token, repo.FullName, in.Branch)
		if err != nil {
			httpError(w, http.StatusBadRequest, fmt.Sprintf("could not find branch %q on GitHub: %v", in.Branch, err))
			return
		}
		b.Commit, b.Link = c.SHA, c.HTMLURL
		if msg := firstLine(c.Message); msg != "" {
			b.Message = msg
		}
	}
	if err := s.queueBuild(r.Context(), repo, b); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) handleGetBuild(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, b *store.Build) {
	steps, err := s.store.Steps(r.Context(), b.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"build": b, "steps": steps})
}

func (s *Server) handleRestartBuild(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, old *store.Build) {
	if !old.Status.Done() {
		httpError(w, http.StatusConflict, "this build is still running")
		return
	}
	b := &store.Build{
		Event: old.Event, Ref: old.Ref, Branch: old.Branch, Commit: old.Commit, Message: old.Message,
		Author: old.Author, AuthorAvatar: old.AuthorAvatar, Link: old.Link, PRNumber: old.PRNumber,
		PRSourceBranch: old.PRSourceBranch, Fork: old.Fork, CreatedBy: u.Login,
		DeployTo: old.DeployTo, DeployKind: old.DeployKind, SourceBuildID: old.SourceBuildID,
	}
	// Restarting a deploy needs a fresh approval if the environment asks for one.
	if old.DeployTo != "" {
		e, err := s.store.EnsureEnvironment(r.Context(), repo.ID, old.DeployTo)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		if e.RequireApproval {
			b.Status = model.StatusBlocked
		}
	}
	if err := s.queueBuild(r.Context(), repo, b); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) handleCancelBuild(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, b *store.Build) {
	if b.Status.Done() {
		httpError(w, http.StatusConflict, "this build has already finished")
		return
	}
	nb, err := s.store.RequestCancel(r.Context(), b.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.log.Info("build cancel requested", "repo", repo.FullName, "build", b.Number, "by", u.Login)
	s.hub.publish(b.ID, event{changed: true})
	if nb.Status == model.StatusCancelled {
		s.reportStatus(repo, nb)
	}
	writeJSON(w, http.StatusOK, nb)
}

func (s *Server) handleStepLogs(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo, b *store.Build) {
	step, err := strconv.Atoi(r.PathValue("step"))
	if err != nil || step < 0 {
		httpError(w, http.StatusBadRequest, "bad step number")
		return
	}
	lines, err := s.store.Logs(r.Context(), b.ID, step)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, lines)
}

// ---------- secrets ----------

var secretNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (s *Server) handleListSecrets(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	if !s.canManage(r.Context(), u, repo) {
		httpError(w, http.StatusForbidden, "you can't see this repository's secrets")
		return
	}
	list, err := s.store.Secrets(r.Context(), repo.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handlePutSecret(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	if !s.canManage(r.Context(), u, repo) {
		httpError(w, http.StatusForbidden, "you can't change this repository's secrets")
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
	if err := s.store.PutSecret(r.Context(), repo.ID, name, sealed); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.log.Info("secret saved", "repo", repo.FullName, "secret", name, "by", u.Login)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteSecret(w http.ResponseWriter, r *http.Request, u *store.User, repo *store.Repo) {
	if !s.canManage(r.Context(), u, repo) {
		httpError(w, http.StatusForbidden, "you can't change this repository's secrets")
		return
	}
	if err := s.store.DeleteSecret(r.Context(), repo.ID, r.PathValue("secret")); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.log.Info("secret deleted", "repo", repo.FullName, "secret", r.PathValue("secret"), "by", u.Login)
	w.WriteHeader(http.StatusNoContent)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

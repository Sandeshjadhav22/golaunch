// Package server is the CI server: web UI, REST API, GitHub webhooks and the runner protocol.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/Sandeshjadhav22/golaunch/github"
	"github.com/Sandeshjadhav22/golaunch/model"
	"github.com/Sandeshjadhav22/golaunch/seal"
	"github.com/Sandeshjadhav22/golaunch/store"
)

// Server holds everything the HTTP handlers need.
type Server struct {
	cfg     Config
	store   *store.Store
	box     *seal.Box
	gh      *github.Client // nil when GitHub is not configured
	hub     *hub
	log     *slog.Logger
	version string
}

// New prepares the data folder, opens the database and returns a server ready to Run.
func New(cfg Config, log *slog.Logger, version string) (*Server, error) {
	if err := cfg.prepare(log); err != nil {
		return nil, err
	}
	box, err := seal.New(cfg.SecretKey)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "golaunch.db"))
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, store: st, box: box, hub: newHub(), log: log, version: version}
	if cfg.GitHubEnabled() {
		s.gh = github.New(cfg.GitHubClientID, cfg.GitHubClientSecret)
		s.gh.WebURL, s.gh.APIURL = cfg.GitHubURL, cfg.GitHubAPIURL
	}
	return s, nil
}

// Close closes the database.
func (s *Server) Close() error { return s.store.Close() }

// RunnerSecret is the secret runners need; it may have been generated.
func (s *Server) RunnerSecret() string { return s.cfg.RunnerSecret }

// Run serves HTTP until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	go s.watchStaleBuilds(ctx)
	srv := &http.Server{
		Addr:              s.cfg.Addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// No WriteTimeout: live logs and runner long-polls keep responses open.
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	s.log.Info("server started", "addr", s.cfg.Addr, "url", s.cfg.Host, "github", s.cfg.GitHubEnabled())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

// Handler returns all routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health check for Docker and load balancers.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })

	// Login.
	mux.HandleFunc("GET /login/github", s.handleGitHubLogin)
	mux.HandleFunc("GET /login/github/callback", s.handleGitHubCallback)
	mux.HandleFunc("POST /login/token", s.handleTokenLogin)
	mux.HandleFunc("POST /logout", s.handleLogout)

	// Webhooks.
	mux.HandleFunc("POST /hook/github", s.handleGitHubHook)

	// API for the web UI and the CLI.
	mux.HandleFunc("GET /api/info", s.handleInfo)
	mux.HandleFunc("GET /api/user", s.authed(s.handleUser))
	mux.HandleFunc("GET /api/user/tokens", s.authed(s.handleListTokens))
	mux.HandleFunc("POST /api/user/tokens", s.authed(s.handleCreateToken))
	mux.HandleFunc("DELETE /api/user/tokens/{id}", s.authed(s.handleDeleteToken))
	mux.HandleFunc("GET /api/github/repos", s.authed(s.handleGitHubRepos))
	mux.HandleFunc("GET /api/runners", s.authed(s.handleRunners))
	mux.HandleFunc("GET /api/admin/settings", s.authed(s.handleAdminSettings))

	mux.HandleFunc("GET /api/repos", s.authed(s.handleListRepos))
	mux.HandleFunc("POST /api/repos", s.authed(s.handleAddRepo))
	mux.HandleFunc("GET /api/repos/{owner}/{name}", s.authed(s.withRepo(s.handleGetRepo)))
	mux.HandleFunc("PATCH /api/repos/{owner}/{name}", s.authed(s.withRepo(s.handleUpdateRepo)))
	mux.HandleFunc("DELETE /api/repos/{owner}/{name}", s.authed(s.withRepo(s.handleDeleteRepo)))

	mux.HandleFunc("GET /api/repos/{owner}/{name}/builds", s.authed(s.withRepo(s.handleListBuilds)))
	mux.HandleFunc("POST /api/repos/{owner}/{name}/builds", s.authed(s.withRepo(s.handleCreateBuild)))
	mux.HandleFunc("GET /api/repos/{owner}/{name}/builds/{number}", s.authed(s.withRepo(s.withBuild(s.handleGetBuild))))
	mux.HandleFunc("POST /api/repos/{owner}/{name}/builds/{number}/restart", s.authed(s.withRepo(s.withBuild(s.handleRestartBuild))))
	mux.HandleFunc("POST /api/repos/{owner}/{name}/builds/{number}/cancel", s.authed(s.withRepo(s.withBuild(s.handleCancelBuild))))
	mux.HandleFunc("GET /api/repos/{owner}/{name}/builds/{number}/logs/{step}", s.authed(s.withRepo(s.withBuild(s.handleStepLogs))))
	mux.HandleFunc("GET /api/repos/{owner}/{name}/builds/{number}/stream", s.authed(s.withRepo(s.withBuild(s.handleStream))))

	mux.HandleFunc("POST /api/repos/{owner}/{name}/builds/{number}/approve", s.authed(s.withRepo(s.withBuild(s.handleApprove))))
	mux.HandleFunc("POST /api/repos/{owner}/{name}/builds/{number}/decline", s.authed(s.withRepo(s.withBuild(s.handleDecline))))

	mux.HandleFunc("GET /api/repos/{owner}/{name}/environments", s.authed(s.withRepo(s.handleListEnvironments)))
	mux.HandleFunc("GET /api/repos/{owner}/{name}/environments/{env}", s.authed(s.withRepo(s.withEnv(s.handleGetEnvironment))))
	mux.HandleFunc("PUT /api/repos/{owner}/{name}/environments/{env}", s.authed(s.withRepo(s.handlePutEnvironment)))
	mux.HandleFunc("DELETE /api/repos/{owner}/{name}/environments/{env}", s.authed(s.withRepo(s.withEnv(s.handleDeleteEnvironment))))
	mux.HandleFunc("POST /api/repos/{owner}/{name}/environments/{env}/rollback", s.authed(s.withRepo(s.withEnv(s.handleRollback))))
	mux.HandleFunc("GET /api/repos/{owner}/{name}/environments/{env}/secrets", s.authed(s.withRepo(s.withEnv(s.handleListEnvSecrets))))
	mux.HandleFunc("PUT /api/repos/{owner}/{name}/environments/{env}/secrets/{secret}", s.authed(s.withRepo(s.withEnv(s.handlePutEnvSecret))))
	mux.HandleFunc("DELETE /api/repos/{owner}/{name}/environments/{env}/secrets/{secret}", s.authed(s.withRepo(s.withEnv(s.handleDeleteEnvSecret))))
	mux.HandleFunc("GET /api/repos/{owner}/{name}/deployments", s.authed(s.withRepo(s.handleListDeployments)))
	mux.HandleFunc("POST /api/repos/{owner}/{name}/deployments", s.authed(s.withRepo(s.handleDeploy)))

	mux.HandleFunc("GET /api/repos/{owner}/{name}/secrets", s.authed(s.withRepo(s.handleListSecrets)))
	mux.HandleFunc("PUT /api/repos/{owner}/{name}/secrets/{secret}", s.authed(s.withRepo(s.handlePutSecret)))
	mux.HandleFunc("DELETE /api/repos/{owner}/{name}/secrets/{secret}", s.authed(s.withRepo(s.handleDeleteSecret)))

	// Runner protocol.
	mux.HandleFunc("POST /api/runner/next", s.runnerAuthed(s.handleRunnerNext))
	mux.HandleFunc("POST /api/runner/builds/{id}/plan", s.runnerAuthed(s.handleRunnerPlan))
	mux.HandleFunc("POST /api/runner/builds/{id}/steps/{num}/start", s.runnerAuthed(s.handleRunnerStepStart))
	mux.HandleFunc("POST /api/runner/builds/{id}/steps/{num}/done", s.runnerAuthed(s.handleRunnerStepDone))
	mux.HandleFunc("POST /api/runner/builds/{id}/logs", s.runnerAuthed(s.handleRunnerLogs))
	mux.HandleFunc("POST /api/runner/builds/{id}/heartbeat", s.runnerAuthed(s.handleRunnerHeartbeat))
	mux.HandleFunc("POST /api/runner/builds/{id}/done", s.runnerAuthed(s.handleRunnerDone))

	// Unknown API paths get JSON, every other GET gets the web UI.
	ui := s.uiHandler()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/"):
			httpError(w, http.StatusNotFound, "no such API endpoint")
		case r.Method != http.MethodGet && r.Method != http.MethodHead:
			httpError(w, http.StatusMethodNotAllowed, "method not allowed")
		default:
			ui.ServeHTTP(w, r)
		}
	})

	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' https: data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// RunnerTimeout is how long a runner may go without a heartbeat before its build is marked as errored.
const RunnerTimeout = 90 * time.Second

// watchStaleBuilds ends builds whose runner disappeared (crashed, lost network, machine turned off).
func (s *Server) watchStaleBuilds(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		stale, err := s.store.StaleBuilds(ctx, time.Now().Add(-RunnerTimeout))
		if err != nil {
			s.log.Error("check stale builds", "err", err)
			continue
		}
		for _, b := range stale {
			s.log.Warn("runner stopped responding", "build", b.ID, "runner", b.Runner)
			s.finishBuild(ctx, b.ID, model.BuildResult{Status: model.StatusError, Error: "the runner stopped responding"})
		}
	}
}

// ---------- JSON helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 8<<20))
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("request body is empty")
		}
		return errors.New("invalid JSON: " + err.Error())
	}
	return nil
}

// serverError logs the real error and tells the client something went wrong.
func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		httpError(w, http.StatusNotFound, "not found")
		return
	}
	s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	httpError(w, http.StatusInternalServerError, "internal error")
}

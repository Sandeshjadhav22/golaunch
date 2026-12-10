package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Sandeshjadhav22/golaunch/github"
	"github.com/Sandeshjadhav22/golaunch/store"
)

// handleGitHubHook receives push and pull request events and queues builds.
func (s *Server) handleGitHubHook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 25<<20))
	if err != nil {
		httpError(w, http.StatusBadRequest, "could not read body")
		return
	}
	eventType := r.Header.Get("X-GitHub-Event")

	// Find the repository first: each one has its own webhook secret.
	var head struct {
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &head); err != nil || head.Repository.FullName == "" {
		httpError(w, http.StatusBadRequest, "payload has no repository")
		return
	}
	repo, err := s.store.RepoByName(r.Context(), head.Repository.FullName)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			httpError(w, http.StatusNotFound, "repository is not active on this server")
			return
		}
		s.serverError(w, r, err)
		return
	}
	if repo.Forge != store.ForgeGitHub || !github.VerifySignature(repo.WebhookSecret, body, r.Header.Get("X-Hub-Signature-256")) {
		s.log.Warn("webhook with a bad signature", "repo", repo.FullName, "remote", r.RemoteAddr)
		httpError(w, http.StatusUnauthorized, "bad signature")
		return
	}

	ev, err := github.ParseHook(eventType, body)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if ev == nil {
		writeJSON(w, http.StatusOK, map[string]string{"result": "ignored"})
		return
	}
	if skipRequested(ev.Message) {
		writeJSON(w, http.StatusOK, map[string]string{"result": "skipped: commit message asks to skip CI"})
		return
	}
	b := &store.Build{
		Event: ev.Event, Ref: ev.Ref, Branch: ev.Branch, Commit: ev.Commit, Message: firstLine(ev.Message),
		Author: ev.Author, AuthorAvatar: ev.AuthorAvatar, Link: ev.Link, PRNumber: ev.PRNumber,
		PRSourceBranch: ev.PRSourceBranch, Fork: ev.Fork, CreatedBy: "github",
	}
	if err := s.queueBuild(r.Context(), repo, b); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"result": "queued", "build": b.Number})
}

// skipRequested is true when a commit message contains [skip ci] or [ci skip].
func skipRequested(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "[skip ci]") || strings.Contains(m, "[ci skip]")
}

package server

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Sandeshjadhav22/golaunch/model"
	"github.com/Sandeshjadhav22/golaunch/pipeline"
	"github.com/Sandeshjadhav22/golaunch/store"
)

// longPoll is how long /api/runner/next waits for a build before answering "nothing yet".
const longPoll = 25 * time.Second

// handleRunnerNext gives the runner the oldest pending build, waiting up to longPoll for one.
func (s *Server) handleRunnerNext(w http.ResponseWriter, r *http.Request, name string) {
	ctx := r.Context()
	capacity, _ := strconv.Atoi(r.Header.Get("X-Golaunch-Runner-Capacity"))
	_ = s.store.TouchRunner(ctx, store.Runner{
		Name: name, Version: r.Header.Get("X-Golaunch-Runner-Version"), Platform: r.Header.Get("X-Golaunch-Runner-Platform"), Capacity: max(capacity, 1),
	})
	deadline := time.NewTimer(longPoll)
	defer deadline.Stop()
	for {
		wake := s.hub.waitJob() // grab before checking, so a build queued in between still wakes us
		b, err := s.store.ClaimBuild(ctx, name)
		if err == nil {
			job, err := s.jobFor(ctx, b)
			if err != nil {
				s.log.Error("prepare job", "build", b.ID, "err", err)
				s.finishBuild(ctx, b.ID, model.BuildResult{Status: model.StatusError, Error: "the server could not prepare this build"})
				continue
			}
			s.log.Info("build started", "repo", job.Repo, "build", b.Number, "runner", name)
			s.hub.publish(b.ID, event{changed: true})
			if repo, err := s.store.Repo(ctx, b.RepoID); err == nil {
				s.reportStatus(repo, b)
			}
			writeJSON(w, http.StatusOK, job)
			return
		}
		if !errors.Is(err, store.ErrNotFound) {
			s.serverError(w, r, err)
			return
		}
		select {
		case <-wake:
		case <-deadline.C:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-ctx.Done():
			return
		}
	}
}

// runnerBuild loads the build in the URL and checks that this runner is running it.
func (s *Server) runnerBuild(w http.ResponseWriter, r *http.Request, name string) (*store.Build, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, http.StatusBadRequest, "bad build id")
		return nil, false
	}
	b, err := s.store.Build(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return nil, false
	}
	if b.Runner != name || b.Status != model.StatusRunning {
		// The build was cancelled, timed out or handed to someone else. Tell the runner to stop.
		httpError(w, http.StatusConflict, "this build is no longer running on this runner")
		return nil, false
	}
	return b, true
}

func stepNum(r *http.Request) (int, error) { return strconv.Atoi(r.PathValue("num")) }

func (s *Server) handleRunnerPlan(w http.ResponseWriter, r *http.Request, name string) {
	b, ok := s.runnerBuild(w, r, name)
	if !ok {
		return
	}
	var planned []model.PlannedStep
	if err := readJSON(r, &planned); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.PlanSteps(r.Context(), b.ID, planned); err != nil {
		s.serverError(w, r, err)
		return
	}
	// Environments appear in the UI as soon as a pipeline mentions them.
	for _, p := range planned {
		if p.Environment != "" && pipeline.ValidEnvironmentName(p.Environment) {
			if _, err := s.store.EnsureEnvironment(r.Context(), b.RepoID, p.Environment); err != nil {
				s.serverError(w, r, err)
				return
			}
		}
	}
	s.hub.publish(b.ID, event{changed: true})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunnerStepStart(w http.ResponseWriter, r *http.Request, name string) {
	b, ok := s.runnerBuild(w, r, name)
	if !ok {
		return
	}
	num, err := stepNum(r)
	if err != nil {
		httpError(w, http.StatusBadRequest, "bad step number")
		return
	}
	if err := s.store.StartStep(r.Context(), b.ID, num); err != nil {
		s.serverError(w, r, err)
		return
	}
	if st, err := s.store.Step(r.Context(), b.ID, num); err == nil && st.Environment != "" {
		kind := b.DeployKind
		if kind == "" {
			kind = store.DeployAuto
		}
		if err := s.store.StartDeployment(r.Context(), &store.Deployment{
			RepoID: b.RepoID, Environment: st.Environment, BuildID: b.ID, StepNum: num, Commit: b.Commit,
			Kind: kind, StartedBy: b.CreatedBy, ApprovedBy: b.ApprovedBy,
		}); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	s.hub.publish(b.ID, event{changed: true})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunnerStepDone(w http.ResponseWriter, r *http.Request, name string) {
	b, ok := s.runnerBuild(w, r, name)
	if !ok {
		return
	}
	num, err := stepNum(r)
	if err != nil {
		httpError(w, http.StatusBadRequest, "bad step number")
		return
	}
	var u model.StepUpdate
	if err := readJSON(r, &u); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !u.Status.Done() {
		httpError(w, http.StatusBadRequest, "status must be a final status")
		return
	}
	if err := s.store.FinishStep(r.Context(), b.ID, num, u); err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.store.FinishDeployment(r.Context(), b.ID, num, u.Status); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.hub.publish(b.ID, event{changed: true})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunnerLogs(w http.ResponseWriter, r *http.Request, name string) {
	b, ok := s.runnerBuild(w, r, name)
	if !ok {
		return
	}
	var lines []model.LogLine
	if err := readJSON(r, &lines); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	kept, err := s.store.AppendLogs(r.Context(), b.ID, lines)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if len(kept) > 0 {
		s.hub.publish(b.ID, event{logs: kept})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunnerHeartbeat(w http.ResponseWriter, r *http.Request, name string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpError(w, http.StatusBadRequest, "bad build id")
		return
	}
	cancel, err := s.store.Heartbeat(r.Context(), id, name)
	if errors.Is(err, store.ErrNotFound) {
		// Gone, finished or taken over: the runner must stop and stop reporting.
		httpError(w, http.StatusConflict, "this build is no longer running on this runner")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, model.HeartbeatReply{Cancel: cancel})
}

func (s *Server) handleRunnerDone(w http.ResponseWriter, r *http.Request, name string) {
	b, ok := s.runnerBuild(w, r, name)
	if !ok {
		return
	}
	var res model.BuildResult
	if err := readJSON(r, &res); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.finishBuild(r.Context(), b.ID, res)
	w.WriteHeader(http.StatusNoContent)
}

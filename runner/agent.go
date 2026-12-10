package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Sandeshjadhav22/golaunch/model"
)

// Agent connects to a server, takes builds and runs them.
type Agent struct {
	Server   string // e.g. https://golaunch.example.com
	Secret   string
	Name     string
	Capacity int // builds at the same time
	Version  string
	Docker   *Docker
	Log      *slog.Logger

	http *http.Client
}

// errGone means the server no longer wants this build (cancelled, timed out, reassigned).
var errGone = errors.New("build is no longer running on this runner")

// Run takes builds until ctx is cancelled. Builds already running are cancelled too.
func (a *Agent) Run(ctx context.Context) error {
	a.http = &http.Client{Timeout: 60 * time.Second}
	a.Server = strings.TrimRight(a.Server, "/")
	if a.Capacity < 1 {
		a.Capacity = 1
	}
	a.Log.Info("runner started", "server", a.Server, "name", a.Name, "capacity", a.Capacity)
	var wg sync.WaitGroup
	for i := range a.Capacity {
		wg.Go(func() { a.worker(ctx, i) })
	}
	wg.Wait()
	return nil
}

func (a *Agent) worker(ctx context.Context, slot int) {
	backoff := time.Second
	for ctx.Err() == nil {
		job, err := a.next(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			a.Log.Warn("could not reach the server, retrying", "err", err, "in", backoff)
			sleep(ctx, backoff)
			backoff = min(backoff*2, 30*time.Second)
			continue
		}
		backoff = time.Second
		if job == nil {
			continue // nothing to do; ask again
		}
		a.runJob(ctx, job)
	}
}

// next long-polls the server for a build. It returns (nil, nil) when there is nothing to do.
func (a *Agent) next(ctx context.Context) (*model.Job, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.Server+"/api/runner/next", nil)
	if err != nil {
		return nil, err
	}
	a.headers(req)
	resp, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil, nil
	case http.StatusOK:
		var job model.Job
		if err := json.NewDecoder(resp.Body).Decode(&job); err != nil {
			return nil, err
		}
		return &job, nil
	case http.StatusUnauthorized:
		return nil, errors.New("the server rejected the runner secret (check GOLAUNCH_RUNNER_SECRET)")
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("server answered %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
}

func (a *Agent) headers(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+a.Secret)
	req.Header.Set("X-Golaunch-Runner", a.Name)
	req.Header.Set("X-Golaunch-Runner-Version", a.Version)
	req.Header.Set("X-Golaunch-Runner-Platform", runtime.GOOS+"/"+runtime.GOARCH)
	req.Header.Set("X-Golaunch-Runner-Capacity", strconv.Itoa(a.Capacity))
}

func (a *Agent) runJob(ctx context.Context, job *model.Job) {
	log := a.Log.With("build", job.BuildID, "repo", job.Repo)
	log.Info("build started", "branch", job.Branch, "event", job.Event)
	start := time.Now()

	timeout := time.Duration(job.TimeoutMinutes) * time.Minute
	if timeout <= 0 {
		timeout = time.Hour
	}
	buildCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	rep := &remoteReporter{agent: a, buildID: job.BuildID, cancel: cancel, log: log, lines: map[int]int{}}
	stopBeat := rep.heartbeat(buildCtx)

	res := a.Docker.Execute(buildCtx, Spec{
		ID: fmt.Sprintf("%d-%d", job.BuildID, time.Now().UnixNano()%1e6),
		Clone: &Clone{
			URL: job.CloneURL, Ref: job.Ref, Commit: job.Commit,
			Username: job.GitUsername, Password: job.GitPassword,
		},
		Branch:         job.Branch,
		Event:          job.Event,
		Env:            job.Env,
		Secrets:        job.Secrets,
		AllowDocker:    job.Trusted,
		DeployTo:       job.DeployTo,
		Environments:   job.Environments,
		EnvSecrets:     job.EnvSecrets,
		NoDeploy:       job.NoDeploy,
		NoDeployReason: "pull requests from forks never deploy",
	}, rep)
	stopBeat()
	rep.flush()

	// A cancel from the server shows up as a cancelled context, but so does stopping the runner.
	if ctx.Err() != nil && res.Status == model.StatusCancelled {
		res = model.BuildResult{Status: model.StatusError, Error: "the runner was stopped", Commit: res.Commit}
	}
	if rep.gone.Load() {
		log.Info("build was cancelled or taken away by the server")
	}
	// Report the result even if the runner is shutting down.
	doneCtx, doneCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer doneCancel()
	if _, err := a.post(doneCtx, job.BuildID, "/done", res); err != nil && !errors.Is(err, errGone) {
		log.Error("could not report the build result", "err", err)
	}
	log.Info("build finished", "status", res.Status, "took", time.Since(start).Round(time.Second))
}

// post sends JSON to a runner endpoint for a build, retrying network and server errors a few times.
// It returns the response body, or errGone if the server no longer wants this build.
func (a *Agent) post(ctx context.Context, buildID int64, path string, body any) ([]byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	url := fmt.Sprintf("%s/api/runner/builds/%d%s", a.Server, buildID, path)
	var lastErr error
	for attempt := range 4 {
		if attempt > 0 {
			sleep(ctx, time.Duration(attempt)*time.Second)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		a.headers(req)
		req.Header.Set("Content-Type", "application/json")
		resp, err := a.http.Do(req)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		switch {
		case resp.StatusCode < 300:
			return respBody, nil
		case resp.StatusCode == http.StatusConflict:
			return nil, errGone
		case resp.StatusCode >= 500:
			lastErr = fmt.Errorf("server error %s", resp.Status)
		default:
			return nil, fmt.Errorf("server answered %s: %s", resp.Status, strings.TrimSpace(string(respBody)))
		}
	}
	return nil, lastErr
}

// remoteReporter sends a build's progress to the server. Log lines are batched; step changes are sent
// at once, after flushing the lines before them so the order is kept.
type remoteReporter struct {
	agent   *Agent
	buildID int64
	cancel  context.CancelFunc
	log     *slog.Logger

	mu      sync.Mutex
	pending []model.LogLine
	lines   map[int]int // last line number per step
	gone    atomic.Bool // the server no longer wants this build: stop sending
}

func (r *remoteReporter) post(path string, body any) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return r.agent.post(ctx, r.buildID, path, body)
}

func (r *remoteReporter) send(path string, body any) {
	if r.gone.Load() {
		return
	}
	if _, err := r.post(path, body); err != nil {
		if errors.Is(err, errGone) {
			r.gone.Store(true)
			r.cancel()
			return
		}
		r.log.Warn("could not send progress", "path", path, "err", err)
	}
}

func (r *remoteReporter) Plan(steps []model.PlannedStep) { r.flush(); r.send("/plan", steps) }

func (r *remoteReporter) StepStarted(step int) {
	r.flush()
	r.send(fmt.Sprintf("/steps/%d/start", step), struct{}{})
}

func (r *remoteReporter) StepDone(step int, u model.StepUpdate) {
	r.flush()
	r.send(fmt.Sprintf("/steps/%d/done", step), u)
}

func (r *remoteReporter) Log(step int, text string) {
	r.mu.Lock()
	r.lines[step]++
	r.pending = append(r.pending, model.LogLine{Step: step, Line: r.lines[step], Text: text, Time: time.Now()})
	full := len(r.pending) >= 200
	r.mu.Unlock()
	if full {
		r.flush()
	}
}

func (r *remoteReporter) flush() {
	r.mu.Lock()
	batch := r.pending
	r.pending = nil
	r.mu.Unlock()
	if len(batch) > 0 {
		r.send("/logs", batch)
	}
}

// heartbeat flushes logs every 300ms and tells the server the build is alive every 5s. When someone
// presses cancel, the build's context is cancelled (the runner still reports how it ended). Call the
// returned func to stop.
func (r *remoteReporter) heartbeat(ctx context.Context) func() {
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		flushT := time.NewTicker(300 * time.Millisecond)
		beatT := time.NewTicker(3 * time.Second)
		defer flushT.Stop()
		defer beatT.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-flushT.C:
				r.flush()
			case <-beatT.C:
				body, err := r.post("/heartbeat", struct{}{})
				if errors.Is(err, errGone) {
					r.log.Info("the server took this build away")
					r.gone.Store(true)
					r.cancel()
					return
				}
				var hb model.HeartbeatReply
				if err == nil && json.Unmarshal(body, &hb) == nil && hb.Cancel {
					r.log.Info("build cancelled by a user")
					r.cancel()
					return
				}
			}
		}
	}()
	return func() { close(done); <-stopped }
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

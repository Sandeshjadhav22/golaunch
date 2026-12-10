package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sandeshjadhav22/golaunch/model"
)

// fakeGitHub plays GitHub's OAuth and REST endpoints and records what the server sent.
type fakeGitHub struct {
	mu         sync.Mutex
	hookSecret string
	hookURL    string
	statuses   []map[string]string
}

func (f *fakeGitHub) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == "/login/oauth/access_token" {
			_, _ = w.Write([]byte(`{"access_token":"gh-token-alice"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer gh-token-alice" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
			return
		}
		switch {
		case r.URL.Path == "/user":
			_, _ = w.Write([]byte(`{"login":"alice","name":"Alice","avatar_url":"https://avatars.example/a.png"}`))
		case r.URL.Path == "/repos/team/app" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"full_name":"team/app","clone_url":"https://github.com/team/app.git","html_url":"https://github.com/team/app","default_branch":"main","private":true,"permissions":{"admin":true}}`))
		case r.URL.Path == "/repos/team/app/hooks" && r.Method == http.MethodPost:
			var in struct {
				Config map[string]string `json:"config"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.hookSecret, f.hookURL = in.Config["secret"], in.Config["url"]
			_, _ = w.Write([]byte(`{"id":99}`))
		case strings.HasPrefix(r.URL.Path, "/repos/team/app/statuses/"):
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			in["sha"] = strings.TrimPrefix(r.URL.Path, "/repos/team/app/statuses/")
			f.statuses = append(f.statuses, in)
			w.WriteHeader(http.StatusCreated)
		default:
			t.Logf("fake github: unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func (f *fakeGitHub) waitStatus(t *testing.T, sha, state string) map[string]string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for _, s := range f.statuses {
			if s["sha"] == sha && s["state"] == state {
				f.mu.Unlock()
				return s
			}
		}
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no %q status for %s; got %v", state, sha, f.statuses)
	return nil
}

type testEnv struct {
	t      *testing.T
	srv    *Server
	ts     *httptest.Server
	gh     *fakeGitHub
	client *http.Client // carries the session cookie
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	gh := &fakeGitHub{}
	ghServer := httptest.NewServer(gh.handler(t))
	t.Cleanup(ghServer.Close)

	cfg := Config{
		Host: "http://ci.test", DataDir: t.TempDir(), RunnerSecret: "runner-secret-123456",
		AdminToken: "admin-token-0123456789", Admins: []string{"alice"},
		GitHubClientID: "id", GitHubClientSecret: "secret", GitHubURL: ghServer.URL, GitHubAPIURL: ghServer.URL,
		StatusContext: "golaunch",
	}
	srv, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &testEnv{t: t, srv: srv, ts: ts, gh: gh, client: client}
}

func (e *testEnv) do(method, path string, body any, headers map[string]string) (*http.Response, []byte) {
	e.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		r = bytes.NewReader(b)
	default:
		data, _ := json.Marshal(b)
		r = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, r)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

func (e *testEnv) runner(method, path string, body any) (*http.Response, []byte) {
	return e.do(method, path, body, map[string]string{"Authorization": "Bearer runner-secret-123456", "X-Golaunch-Runner": "r1"})
}

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func (e *testEnv) hook(event string, body []byte, secret string) (*http.Response, []byte) {
	return e.do(http.MethodPost, "/hook/github", body, map[string]string{
		"X-GitHub-Event": event, "X-Hub-Signature-256": sign(secret, body), "Content-Type": "application/json",
	})
}

func TestGitHubFlow(t *testing.T) {
	e := newTestEnv(t)

	// 1. Log in with GitHub (OAuth round trip against the fake).
	resp, _ := e.do(http.MethodGet, "/login/github", nil, nil)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login redirect: %d", resp.StatusCode)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	state := loc.Query().Get("state")
	resp, _ = e.do(http.MethodGet, "/login/github/callback?code=abc&state="+state, nil, nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/" {
		t.Fatalf("callback: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, body := e.do(http.MethodGet, "/api/user", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"login":"alice"`) || !strings.Contains(string(body), `"admin":true`) {
		t.Fatalf("user after login: %d %s", resp.StatusCode, body)
	}

	// A wrong state is refused.
	resp, _ = e.do(http.MethodGet, "/login/github/callback?code=abc&state=forged", nil, nil)
	if !strings.HasPrefix(resp.Header.Get("Location"), "/login?error=") {
		t.Fatalf("forged state should fail, got %s", resp.Header.Get("Location"))
	}

	// 2. Activate the repository: creates the webhook.
	resp, body = e.do(http.MethodPost, "/api/repos", map[string]string{"full_name": "team/app"}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("activate: %d %s", resp.StatusCode, body)
	}
	if e.gh.hookURL != "http://ci.test/hook/github" || e.gh.hookSecret == "" {
		t.Fatalf("webhook not created right: %q %q", e.gh.hookURL, e.gh.hookSecret)
	}
	resp, _ = e.do(http.MethodPut, "/api/repos/team/app/secrets/API_KEY", map[string]string{"value": "top-secret"}, nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("put secret: %d", resp.StatusCode)
	}

	// 3. A push with a bad signature is refused; a good one queues a build and sets a pending status.
	push := []byte(`{"ref":"refs/heads/main","after":"sha-push-1","repository":{"full_name":"team/app"},
	  "head_commit":{"message":"add feature","url":"https://github.com/team/app/commit/sha-push-1"},
	  "sender":{"login":"alice","avatar_url":"a.png"}}`)
	if resp, _ := e.hook("push", push, "wrong-secret"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad signature: %d", resp.StatusCode)
	}
	resp, body = e.hook("push", push, e.gh.hookSecret)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("push hook: %d %s", resp.StatusCode, body)
	}
	pending := e.gh.waitStatus(t, "sha-push-1", "pending")
	if pending["target_url"] != "http://ci.test/repos/team/app/builds/1" || pending["context"] != "golaunch" {
		t.Fatalf("pending status: %v", pending)
	}

	// 4. A runner picks it up and gets credentials, secrets and variables.
	resp, body = e.runner(http.MethodPost, "/api/runner/next", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("runner next: %d %s", resp.StatusCode, body)
	}
	var job model.Job
	_ = json.Unmarshal(body, &job)
	if job.Commit != "sha-push-1" || job.Ref != "refs/heads/main" || job.GitPassword != "gh-token-alice" ||
		job.Secrets["API_KEY"] != "top-secret" || job.Env["CI_BUILD_NUMBER"] != "1" || job.Env["CI_REPO"] != "team/app" {
		t.Fatalf("job: %+v", job)
	}
	bp := "/api/runner/builds/" + itoa(job.BuildID)
	e.runner(http.MethodPost, bp+"/plan", []model.PlannedStep{{Name: "clone"}, {Name: "test"}})
	e.runner(http.MethodPost, bp+"/steps/0/start", struct{}{})
	e.runner(http.MethodPost, bp+"/logs", []model.LogLine{{Step: 0, Line: 1, Text: "cloning"}})
	e.runner(http.MethodPost, bp+"/steps/0/done", model.StepUpdate{Status: model.StatusSuccess})
	e.runner(http.MethodPost, bp+"/steps/1/start", struct{}{})
	e.runner(http.MethodPost, bp+"/steps/1/done", model.StepUpdate{Status: model.StatusFailure, ExitCode: 2})
	resp, _ = e.runner(http.MethodPost, bp+"/done", model.BuildResult{Status: model.StatusFailure, Error: `step "test" failed with exit code 2`})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("done: %d", resp.StatusCode)
	}
	failed := e.gh.waitStatus(t, "sha-push-1", "failure")
	if !strings.Contains(failed["description"], "exit code 2") {
		t.Fatalf("failure status: %v", failed)
	}
	// After the build ended, the runner is told to stop sending.
	if resp, _ := e.runner(http.MethodPost, bp+"/heartbeat", struct{}{}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("heartbeat after done: %d", resp.StatusCode)
	}

	resp, body = e.do(http.MethodGet, "/api/repos/team/app/builds/1", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"status":"failure"`) || !strings.Contains(string(body), `"exit_code":2`) {
		t.Fatalf("build detail: %s", body)
	}

	// 5. A pull request from a fork gets no secrets.
	pr := []byte(`{"action":"opened","number":5,"repository":{"full_name":"team/app"},
	  "pull_request":{"title":"Try this","html_url":"u","user":{"login":"stranger"},
	  "head":{"ref":"patch","sha":"sha-fork","repo":{"full_name":"stranger/app"}},
	  "base":{"ref":"main","repo":{"full_name":"team/app"}}}}`)
	if resp, body := e.hook("pull_request", pr, e.gh.hookSecret); resp.StatusCode != http.StatusCreated {
		t.Fatalf("pr hook: %d %s", resp.StatusCode, body)
	}
	_, body = e.runner(http.MethodPost, "/api/runner/next", nil)
	var forkJob model.Job
	_ = json.Unmarshal(body, &forkJob)
	if len(forkJob.Secrets) != 0 || forkJob.Ref != "refs/pull/5/head" || forkJob.Env["CI_PR_NUMBER"] != "5" {
		t.Fatalf("fork job should have no secrets: %+v", forkJob)
	}

	// 6. "[skip ci]" in the commit message does not start a build.
	skip := []byte(`{"ref":"refs/heads/main","after":"sha-skip","repository":{"full_name":"team/app"},"head_commit":{"message":"docs [skip ci]"}}`)
	if _, body := e.hook("push", skip, e.gh.hookSecret); !strings.Contains(string(body), "skipped") {
		t.Fatalf("skip ci: %s", body)
	}
}

func TestCancelAndRunnerAuth(t *testing.T) {
	e := newTestEnv(t)
	admin := map[string]string{"Authorization": "Bearer admin-token-0123456789"}

	if resp, _ := e.do(http.MethodGet, "/api/repos", nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("API without login: %d", resp.StatusCode)
	}
	if resp, _ := e.do(http.MethodPost, "/api/runner/next", nil, map[string]string{"Authorization": "Bearer wrong", "X-Golaunch-Runner": "r"}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("runner with bad secret: %d", resp.StatusCode)
	}

	resp, body := e.do(http.MethodPost, "/api/repos", map[string]string{"full_name": "team/lib", "clone_url": "https://git.example.com/lib.git"}, admin)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add git repo: %d %s", resp.StatusCode, body)
	}
	if resp, body := e.do(http.MethodPost, "/api/repos/team/lib/builds", map[string]string{"branch": "main"}, admin); resp.StatusCode != http.StatusCreated {
		t.Fatalf("start build: %d %s", resp.StatusCode, body)
	}
	_, body = e.runner(http.MethodPost, "/api/runner/next", nil)
	var job model.Job
	_ = json.Unmarshal(body, &job)
	bp := "/api/runner/builds/" + itoa(job.BuildID)

	// Pressing cancel flags the build; the next heartbeat tells the runner.
	if resp, body := e.do(http.MethodPost, "/api/repos/team/lib/builds/1/cancel", nil, admin); resp.StatusCode != 200 {
		t.Fatalf("cancel: %d %s", resp.StatusCode, body)
	}
	_, body = e.runner(http.MethodPost, bp+"/heartbeat", struct{}{})
	if !strings.Contains(string(body), `"cancel":true`) {
		t.Fatalf("heartbeat should ask to cancel: %s", body)
	}
	e.runner(http.MethodPost, bp+"/done", model.BuildResult{Status: model.StatusCancelled, Error: "cancelled"})
	_, body = e.do(http.MethodGet, "/api/repos/team/lib/builds/1", nil, admin)
	if !strings.Contains(string(body), `"status":"cancelled"`) {
		t.Fatalf("build should be cancelled: %s", body)
	}

	// Another runner can't report on someone else's build.
	resp, _ = e.do(http.MethodPost, bp+"/done", model.BuildResult{Status: model.StatusSuccess},
		map[string]string{"Authorization": "Bearer runner-secret-123456", "X-Golaunch-Runner": "intruder"})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("intruder done: %d", resp.StatusCode)
	}

	// Personal tokens work for the API and can be revoked.
	_, body = e.do(http.MethodPost, "/api/user/tokens", map[string]string{"name": "cli"}, admin)
	var tok struct {
		Token string `json:"token"`
		Info  struct {
			ID int64 `json:"id"`
		} `json:"info"`
	}
	_ = json.Unmarshal(body, &tok)
	personal := map[string]string{"Authorization": "Bearer " + tok.Token}
	if resp, _ := e.do(http.MethodGet, "/api/repos", nil, personal); resp.StatusCode != 200 {
		t.Fatalf("personal token: %d", resp.StatusCode)
	}
	e.do(http.MethodDelete, "/api/user/tokens/"+itoa(tok.Info.ID), nil, admin)
	if resp, _ := e.do(http.MethodGet, "/api/repos", nil, personal); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token still works: %d", resp.StatusCode)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

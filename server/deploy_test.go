package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Sandeshjadhav22/golaunch/model"
	"github.com/Sandeshjadhav22/golaunch/seal"
	"github.com/Sandeshjadhav22/golaunch/store"
)

// fakeRun plays a runner: takes the next job, reports the plan, runs the steps marked to run, and
// finishes with commit. It returns the job.
func (e *testEnv) fakeRun(plan []model.PlannedStep, commit string) model.Job {
	e.t.Helper()
	resp, body := e.runner(http.MethodPost, "/api/runner/next", nil)
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("runner next: %d %s", resp.StatusCode, body)
	}
	var job model.Job
	_ = json.Unmarshal(body, &job)
	bp := "/api/runner/builds/" + itoa(job.BuildID)
	e.runner(http.MethodPost, bp+"/plan", plan)
	for i, p := range plan {
		if p.Status == model.StatusSkipped {
			e.runner(http.MethodPost, bp+"/steps/"+itoa(int64(i))+"/done", model.StepUpdate{Status: model.StatusSkipped})
			continue
		}
		e.runner(http.MethodPost, bp+"/steps/"+itoa(int64(i))+"/start", struct{}{})
		e.runner(http.MethodPost, bp+"/steps/"+itoa(int64(i))+"/done", model.StepUpdate{Status: model.StatusSuccess})
	}
	if resp, _ := e.runner(http.MethodPost, bp+"/done", model.BuildResult{Status: model.StatusSuccess, Commit: commit}); resp.StatusCode != http.StatusNoContent {
		e.t.Fatalf("done: %d", resp.StatusCode)
	}
	return job
}

func (e *testEnv) noJob() {
	e.t.Helper()
	// Shorten the long poll: a queued build is claimed at once, so an immediate 204 isn't possible to
	// get faster than the poll; instead check the queue directly.
	if b, err := e.srv.store.ClaimBuild(context.Background(), "probe"); err == nil {
		e.t.Fatalf("expected nothing in the queue, got build %d (%s)", b.Number, b.Status)
	}
}

func decode[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

func TestDeployFlow(t *testing.T) {
	e := newTestEnv(t)
	e.srv.cfg.AllowedUsers = []string{"bob"}
	admin := map[string]string{"Authorization": "Bearer admin-token-0123456789"}

	// bob is a regular team member with an API token.
	ctx := context.Background()
	bob, _ := e.srv.store.UpsertUser(ctx, "bob", "Bob", "", false, nil)
	_, _ = e.srv.store.CreateToken(ctx, bob.ID, "cli", seal.HashToken("gl_bobtoken"))
	asBob := map[string]string{"Authorization": "Bearer gl_bobtoken"}

	do := func(h map[string]string, method, path string, body any) (int, []byte) {
		resp, b := e.do(method, path, body, h)
		return resp.StatusCode, b
	}
	if code, b := do(admin, "POST", "/api/repos", map[string]string{"full_name": "team/app", "clone_url": "https://git.example.com/app.git"}); code != 201 {
		t.Fatalf("add repo: %d %s", code, b)
	}

	steps := func(prodStatus model.Status) []model.PlannedStep {
		return []model.PlannedStep{
			{Name: "clone", Status: model.StatusPending},
			{Name: "test", Status: model.StatusPending},
			{Name: "deploy-staging", Environment: "staging", Status: model.StatusPending},
			{Name: "deploy-production", Environment: "production", Status: prodStatus, Note: "production needs approval"},
		}
	}

	// 1. A push-like build on main auto-deploys staging; production stays protected.
	do(admin, "POST", "/api/repos/team/app/builds", map[string]string{"branch": "main"})
	e.fakeRun(steps(model.StatusSkipped), "c1")

	code, b := do(asBob, "GET", "/api/repos/team/app/environments", nil)
	envs := decode[[]struct {
		Name            string            `json:"name"`
		RequireApproval bool              `json:"require_approval"`
		Current         *store.Deployment `json:"current"`
	}](t, b)
	if code != 200 || len(envs) != 2 {
		t.Fatalf("environments: %d %s", code, b)
	}
	if envs[0].Name != "production" || !envs[0].RequireApproval || envs[0].Current != nil {
		t.Fatalf("production should be protected and empty: %+v", envs[0])
	}
	if envs[1].Name != "staging" || envs[1].RequireApproval || envs[1].Current == nil || envs[1].Current.Commit != "c1" || envs[1].Current.Kind != "auto" {
		t.Fatalf("staging should have c1 auto-deployed: %+v", envs[1].Current)
	}

	// 2. Secrets per environment; bob approves production deploys, but not his own.
	do(admin, "PUT", "/api/repos/team/app/environments/staging/secrets/KEY", map[string]string{"value": "staging-key"})
	do(admin, "PUT", "/api/repos/team/app/environments/production/secrets/KEY", map[string]string{"value": "prod-key"})
	if code, b := do(admin, "PUT", "/api/repos/team/app/environments/production", map[string]any{"allow_self_approval": false, "approvers": []string{"bob"}}); code != 200 {
		t.Fatalf("update env: %d %s", code, b)
	}
	if code, _ := do(asBob, "PUT", "/api/repos/team/app/environments/production", map[string]any{"require_approval": false}); code != http.StatusForbidden {
		t.Fatalf("bob must not change environment rules, got %d", code)
	}

	// A normal build gets staging's secrets (unprotected, may auto-deploy) but never production's.
	do(admin, "POST", "/api/repos/team/app/builds", map[string]string{"branch": "main"})
	job := e.fakeRun(steps(model.StatusSkipped), "c2")
	if job.EnvSecrets["staging"]["KEY"] != "staging-key" || job.EnvSecrets["production"] != nil || !job.Environments["production"].Protected {
		t.Fatalf("normal build environments: %+v / %+v", job.EnvSecrets, job.Environments)
	}

	// 3. bob deploys build #1 to production: it waits for approval and no runner gets it.
	code, b = do(asBob, "POST", "/api/repos/team/app/deployments", map[string]any{"build": 1, "environment": "production"})
	dep := decode[store.Build](t, b)
	if code != 201 || dep.Status != model.StatusBlocked || dep.DeployTo != "production" || dep.Commit != "c1" || dep.DeployKind != "promote" { // build #1 already went live on staging
		t.Fatalf("deploy: %d %s", code, b)
	}
	e.noJob()
	if code, b := do(asBob, "POST", "/api/repos/team/app/builds/"+itoa(dep.Number)+"/approve", nil); code != http.StatusForbidden || !strings.Contains(string(b), "someone else") {
		t.Fatalf("self-approval should be refused: %d %s", code, b)
	}
	if code, b := do(admin, "POST", "/api/repos/team/app/builds/"+itoa(dep.Number)+"/approve", nil); code != 200 {
		t.Fatalf("approve: %d %s", code, b)
	}
	job = e.fakeRun([]model.PlannedStep{
		{Name: "clone", Status: model.StatusPending},
		{Name: "test", Status: model.StatusSkipped},
		{Name: "deploy-staging", Environment: "staging", Status: model.StatusSkipped},
		{Name: "deploy-production", Environment: "production", Status: model.StatusPending},
	}, "")
	if job.DeployTo != "production" || job.Commit != "c1" || job.Event != "deploy" || job.EnvSecrets["production"]["KEY"] != "prod-key" ||
		job.EnvSecrets["staging"] != nil || job.Env["CI_DEPLOY_TO"] != "production" || job.Env["CI_ROLLBACK"] != "" {
		t.Fatalf("deploy job: %+v", job)
	}

	// 4. Promote what's on staging (c2's deploy build would be a promote; here deploy build #2 = c2).
	code, b = do(admin, "POST", "/api/repos/team/app/deployments", map[string]any{"environment": "production"})
	dep2 := decode[store.Build](t, b)
	if code != 201 || dep2.Commit != "c2" || dep2.DeployKind != "promote" { // build #2 is already live on staging
		t.Fatalf("deploy latest green main build: %d %s", code, b)
	}
	do(asBob, "POST", "/api/repos/team/app/builds/"+itoa(dep2.Number)+"/approve", nil)
	e.fakeRun([]model.PlannedStep{{Name: "clone"}, {Name: "deploy-production", Environment: "production", Status: model.StatusPending}}, "")
	code, b = do(admin, "POST", "/api/repos/team/app/deployments", map[string]any{"build": dep2.Number, "environment": "staging"})
	if promo := decode[store.Build](t, b); code != 201 || promo.DeployKind != "promote" || promo.Status != model.StatusPending {
		t.Fatalf("promote: %d %s", code, b)
	}
	e.fakeRun([]model.PlannedStep{{Name: "clone"}, {Name: "deploy-staging", Environment: "staging", Status: model.StatusPending}}, "")

	// 5. Roll production back: goes to c1, needs approval, and the job says it's a rollback.
	code, b = do(asBob, "POST", "/api/repos/team/app/environments/production/rollback", nil)
	rb := decode[store.Build](t, b)
	if code != 201 || rb.Commit != "c1" || rb.DeployKind != "rollback" || rb.Status != model.StatusBlocked {
		t.Fatalf("rollback: %d %s", code, b)
	}
	do(admin, "POST", "/api/repos/team/app/builds/"+itoa(rb.Number)+"/approve", nil)
	job = e.fakeRun([]model.PlannedStep{{Name: "clone"}, {Name: "deploy-production", Environment: "production", Status: model.StatusPending}}, "")
	if job.Env["CI_ROLLBACK"] != "true" || job.Commit != "c1" {
		t.Fatalf("rollback job: %+v", job.Env)
	}
	_, b = do(asBob, "GET", "/api/repos/team/app/deployments?environment=production", nil)
	hist := decode[[]store.Deployment](t, b)
	if len(hist) != 3 || hist[0].Kind != "rollback" || hist[0].Commit != "c1" || hist[0].ApprovedBy != "admin" || hist[1].Commit != "c2" {
		t.Fatalf("production history: %s", b)
	}

	// 6. Branch rules and declining.
	do(admin, "PUT", "/api/repos/team/app/environments/production", map[string]any{"branches": []string{"main"}})
	do(admin, "POST", "/api/repos/team/app/builds", map[string]string{"branch": "feature"})
	e.fakeRun(steps(model.StatusSkipped), "c3")
	var featureBuild int64
	{
		_, b := do(admin, "GET", "/api/repos/team/app/builds", nil)
		featureBuild = decode[[]store.Build](t, b)[0].Number
	}
	if code, b := do(admin, "POST", "/api/repos/team/app/deployments", map[string]any{"build": featureBuild, "environment": "production"}); code != 400 || !strings.Contains(string(b), "only deploys from main") {
		t.Fatalf("branch rule: %d %s", code, b)
	}
	_, b = do(asBob, "POST", "/api/repos/team/app/deployments", map[string]any{"build": 1, "environment": "production"})
	d3 := decode[store.Build](t, b)
	_, b = do(admin, "POST", "/api/repos/team/app/builds/"+itoa(d3.Number)+"/decline", nil)
	if got := decode[store.Build](t, b); got.Status != model.StatusDeclined {
		t.Fatalf("decline: %s", b)
	}
	if code, _ := do(admin, "POST", "/api/repos/team/app/builds/"+itoa(d3.Number)+"/approve", nil); code != http.StatusConflict {
		t.Fatalf("approving a declined deploy should conflict, got %d", code)
	}
}

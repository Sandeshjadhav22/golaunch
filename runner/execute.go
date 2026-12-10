// Package runner runs a pipeline's steps in Docker containers. It is used by `golaunch exec` on a laptop
// and by `golaunch runner` on a build machine.
package runner

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Sandeshjadhav22/golaunch/model"
	"github.com/Sandeshjadhav22/golaunch/pipeline"
)

// Reporter receives everything that happens during a build.
type Reporter interface {
	// Plan is called with the full list of steps known so far; it may be called again with a longer list.
	Plan(steps []model.PlannedStep)
	StepStarted(step int)
	Log(step int, text string)
	StepDone(step int, update model.StepUpdate)
}

// Spec describes one build to execute.
type Spec struct {
	// ID is unique per build and is used to name Docker networks, volumes and containers.
	ID string
	// HostDir mounts this folder as the workspace instead of cloning (used by `golaunch exec`).
	HostDir string
	// Clone clones a repository into a fresh volume. Used when HostDir is empty.
	Clone *Clone
	// Pipeline is the parsed pipeline. When nil it is read from the workspace after cloning.
	Pipeline *pipeline.Config
	Branch   string
	Event    string
	// Env holds the built-in CI_* variables.
	Env     map[string]string
	Secrets map[string]string
	// AllowDocker lets steps with `docker: true` mount the Docker socket.
	AllowDocker bool
	// OnlyStep runs just this step and skips the rest (`golaunch exec --step`).
	OnlyStep string

	// DeployTo makes this a deploy build: only the steps for this environment run, and the pipeline's
	// `when`, the other steps and the services are skipped.
	DeployTo string
	// Environments are the rules for environment steps in normal builds. Missing means unprotected.
	Environments map[string]model.EnvPolicy
	// EnvSecrets are secrets per environment; they override repository secrets of the same name.
	EnvSecrets map[string]map[string]string
	// NoDeploy skips every environment step in a normal build, with NoDeployReason as the note.
	NoDeploy       bool
	NoDeployReason string
}

// PlanSteps decides which pipeline steps run and explains every skip. It needs no Docker, so the rules
// are easy to test.
func PlanSteps(spec Spec, cfg *pipeline.Config) []model.PlannedStep {
	out := make([]model.PlannedStep, 0, len(cfg.Steps))
	for _, s := range cfg.Steps {
		p := model.PlannedStep{Name: s.Name, Image: s.Image, Environment: s.Environment, Status: model.StatusPending}
		skip := func(note string) { p.Status, p.Note = model.StatusSkipped, note }
		switch {
		case spec.OnlyStep != "" && s.Name != spec.OnlyStep:
			skip("not selected")
		case spec.DeployTo != "":
			if s.Environment != spec.DeployTo {
				skip("this is a deploy to " + spec.DeployTo + ", which only runs its own steps")
			}
		case s.Environment == "":
			if !s.When.Match(spec.Branch, spec.Event) {
				skip("`when` does not match")
			}
		case spec.NoDeploy:
			skip(spec.NoDeployReason)
		case spec.Event == pipeline.EventPullRequest:
			skip("pull requests don't deploy; merge first")
		default:
			pol, known := spec.Environments[s.Environment]
			if !known {
				pol.Protected = model.ProtectedByDefault(s.Environment)
			}
			switch {
			case pol.Protected:
				skip(s.Environment + " needs approval: start a deploy to " + s.Environment)
			case !BranchAllowed(pol.Branches, spec.Branch):
				skip(s.Environment + " only deploys from " + strings.Join(pol.Branches, ", "))
			case !s.When.Match(spec.Branch, spec.Event):
				skip("`when` does not match")
			}
		}
		out = append(out, p)
	}
	return out
}

// BranchAllowed reports whether branch matches one of the patterns; no patterns allows every branch.
func BranchAllowed(patterns []string, branch string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, p := range patterns {
		if ok, _ := path.Match(p, branch); ok && branch != "" {
			return true
		}
	}
	return false
}

// Clone says what to clone.
type Clone struct {
	URL      string
	Ref      string
	Commit   string
	Username string
	Password string
}

const cloneScript = `set -e
git init -q .
git remote add origin "$CI_CLONE_URL"
if [ -n "$CI_GIT_AUTH" ]; then git config http.extraHeader "Authorization: Basic $CI_GIT_AUTH"; fi
echo "+ git fetch origin $CI_REF"
git fetch -q --depth=50 origin "$CI_REF"
if [ -n "$CI_COMMIT_SHA" ]; then
  git checkout -q "$CI_COMMIT_SHA" 2>/dev/null || { git fetch -q origin "$CI_COMMIT_SHA" && git checkout -q "$CI_COMMIT_SHA"; }
else
  git checkout -q FETCH_HEAD
fi
git config --unset http.extraHeader || true
echo "commit $(git rev-parse HEAD)"
git log -1 --format='%h %an: %s'
`

// Execute runs a whole build and returns its result. It always cleans up the containers, network
// and volume it created.
func (d *Docker) Execute(ctx context.Context, spec Spec, rep Reporter) model.BuildResult {
	mask := newMasker(spec)
	r := &maskedReporter{Reporter: rep, mask: mask}

	env, err := d.setup(ctx, spec.ID, spec.HostDir)
	if err != nil {
		return model.BuildResult{Status: model.StatusError, Error: err.Error()}
	}
	defer d.teardown(env)

	var planned []model.PlannedStep
	var commit string

	// 1. Clone.
	if spec.HostDir == "" {
		if spec.Clone == nil {
			return model.BuildResult{Status: model.StatusError, Error: "nothing to build: no folder and no repository to clone"}
		}
		planned = append(planned, model.PlannedStep{Name: "clone", Image: d.CloneImage, Status: model.StatusPending})
		r.Plan(planned)
		idx := len(planned) - 1
		r.StepStarted(idx)
		cloneEnv := map[string]string{
			"CI_CLONE_URL":  spec.Clone.URL,
			"CI_REF":        spec.Clone.Ref,
			"CI_COMMIT_SHA": spec.Clone.Commit,
		}
		if spec.Clone.Password != "" {
			cloneEnv["CI_GIT_AUTH"] = gitAuth(spec.Clone)
		}
		code, err := d.run(ctx, env, containerSpec{
			name: "clone", image: d.CloneImage,
			entrypoint: []string{"/bin/sh", "-c"}, cmd: []string{cloneScript}, env: cloneEnv,
		}, func(line string) {
			if sha, ok := strings.CutPrefix(line, "commit "); ok {
				commit = sha
				return
			}
			r.Log(idx, line)
		})
		if res, stop := finishStep(ctx, r, idx, code, err); stop {
			res.Commit = commit
			if res.Status == model.StatusFailure {
				res.Status, res.Error = model.StatusError, "could not clone the repository"
			}
			return res
		}
	}

	// Manual builds of plain git repositories only learn their commit after cloning.
	if commit != "" && spec.Env["CI_COMMIT_SHA"] == "" {
		spec.Env = maps.Clone(spec.Env)
		if spec.Env == nil {
			spec.Env = map[string]string{}
		}
		spec.Env["CI_COMMIT_SHA"] = commit
	}

	// 2. Read the pipeline file.
	cfg := spec.Pipeline
	if cfg == nil {
		data, err := d.readPipelineFile(ctx, env)
		if err != nil {
			return model.BuildResult{Status: model.StatusError, Error: err.Error(), Commit: commit}
		}
		if cfg, err = pipeline.Parse(data); err != nil {
			return model.BuildResult{Status: model.StatusError, Error: err.Error(), Commit: commit}
		}
	}
	deploy := spec.DeployTo != ""
	if !deploy && !cfg.When.Match(spec.Branch, spec.Event) {
		return model.BuildResult{Status: model.StatusSkipped, Error: fmt.Sprintf("the pipeline's `when` does not match branch %q and event %q", spec.Branch, spec.Event), Commit: commit}
	}

	// 3. Plan the rest. Deploy builds don't start services: they only run the deploy steps.
	stepPlan := PlanSteps(spec, cfg)
	if deploy && !slices.ContainsFunc(stepPlan, func(p model.PlannedStep) bool { return p.Status == model.StatusPending }) {
		return model.BuildResult{Status: model.StatusError, Error: fmt.Sprintf("%s has no steps with `environment: %s`", pipeline.FileName, spec.DeployTo), Commit: commit}
	}
	servicesIdx := -1
	if len(cfg.Services) > 0 && !deploy {
		planned = append(planned, model.PlannedStep{Name: "services", Image: "", Status: model.StatusPending})
		servicesIdx = len(planned) - 1
	}
	first := len(planned)
	planned = append(planned, stepPlan...)
	r.Plan(planned)
	skipRest := func(from int) {
		for i := from; i < len(planned); i++ {
			r.StepDone(i, model.StepUpdate{Status: model.StatusSkipped})
		}
	}

	// 4. Start services.
	if servicesIdx >= 0 {
		r.StepStarted(servicesIdx)
		for _, svc := range cfg.Services {
			r.Log(servicesIdx, fmt.Sprintf("Starting %s (%s)", svc.Name, svc.Image))
			err := d.startService(ctx, env, containerSpec{
				name: svc.Name, image: svc.Image, cmd: svc.Command, env: svc.Env, alias: svc.Name, noWorkdir: true,
			}, func(line string) { r.Log(servicesIdx, line) })
			if err != nil {
				res, _ := finishStep(ctx, r, servicesIdx, -1, err)
				skipRest(first)
				res.Commit = commit
				return res
			}
		}
		r.StepDone(servicesIdx, model.StepUpdate{Status: model.StatusSuccess})
	}

	// 5. Run the steps in order. The first failure stops the build.
	for i, s := range cfg.Steps {
		idx := first + i
		if planned[idx].Status == model.StatusSkipped {
			r.StepDone(idx, model.StepUpdate{Status: model.StatusSkipped})
			continue
		}
		r.StepStarted(idx)
		if s.Docker && !spec.AllowDocker {
			r.Log(idx, "This step uses `docker: true`, which is only allowed for trusted repositories.")
			r.StepDone(idx, model.StepUpdate{Status: model.StatusError, ExitCode: -1, Error: "docker: true is not allowed for this repository"})
			skipRest(idx + 1)
			return model.BuildResult{Status: model.StatusError, Error: fmt.Sprintf("step %q needs a trusted repository", s.Name), Commit: commit}
		}
		code, err := d.run(ctx, env, containerSpec{
			name: s.Name, image: s.Image,
			entrypoint: []string{"/bin/sh", "-c"}, cmd: []string{pipeline.Script(s.Run)},
			env: stepEnv(spec, cfg, s), mountDock: s.Docker,
		}, func(line string) { r.Log(idx, line) })
		if res, stop := finishStep(ctx, r, idx, code, err); stop {
			skipRest(idx + 1)
			res.Commit = commit
			if res.Status == model.StatusFailure {
				res.Error = fmt.Sprintf("step %q failed with exit code %d", s.Name, code)
			}
			return res
		}
	}
	return model.BuildResult{Status: model.StatusSuccess, Commit: commit}
}

// finishStep reports how a step ended and says whether the build must stop.
func finishStep(ctx context.Context, r Reporter, idx, code int, err error) (model.BuildResult, bool) {
	switch {
	case ctx.Err() != nil:
		status, msg := model.StatusCancelled, "cancelled"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			status, msg = model.StatusError, "the build timed out"
		}
		r.StepDone(idx, model.StepUpdate{Status: status, ExitCode: -1, Error: msg})
		return model.BuildResult{Status: status, Error: msg}, true
	case err != nil:
		r.Log(idx, "error: "+err.Error())
		r.StepDone(idx, model.StepUpdate{Status: model.StatusError, ExitCode: code, Error: err.Error()})
		return model.BuildResult{Status: model.StatusError, Error: err.Error()}, true
	case code != 0:
		r.StepDone(idx, model.StepUpdate{Status: model.StatusFailure, ExitCode: code})
		return model.BuildResult{Status: model.StatusFailure}, true
	default:
		r.StepDone(idx, model.StepUpdate{Status: model.StatusSuccess})
		return model.BuildResult{}, false
	}
}

func (d *Docker) readPipelineFile(ctx context.Context, env *buildEnv) ([]byte, error) {
	if env.hostDir != "" {
		data, err := os.ReadFile(filepath.Join(env.hostDir, pipeline.FileName))
		if err != nil {
			return nil, fmt.Errorf("no %s found: %w", pipeline.FileName, err)
		}
		return data, nil
	}
	out, code, err := d.capture(ctx, env, containerSpec{
		name: "read-pipeline", image: d.CloneImage,
		entrypoint: []string{"/bin/sh", "-c"}, cmd: []string{"cat " + pipeline.FileName},
	})
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("no %s found at the root of the repository", pipeline.FileName)
	}
	return []byte(out), nil
}

// stepEnv merges, lowest priority first: built-in CI variables, pipeline env, step env, then the
// secrets the step asked for (an environment's own secret wins over the repository's). Secrets that
// don't exist are left unset.
func stepEnv(spec Spec, cfg *pipeline.Config, s pipeline.Step) map[string]string {
	env := map[string]string{}
	maps.Copy(env, spec.Env)
	maps.Copy(env, cfg.Env)
	maps.Copy(env, s.Env)
	if s.Environment != "" {
		env["CI_ENVIRONMENT"] = s.Environment
	}
	for _, name := range s.Secrets {
		if v, ok := spec.Secrets[name]; ok {
			env[name] = v
		}
		if v, ok := spec.EnvSecrets[s.Environment][name]; ok && s.Environment != "" {
			env[name] = v
		}
	}
	return env
}

func gitAuth(c *Clone) string {
	user := c.Username
	if user == "" {
		user = "x-access-token"
	}
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + c.Password))
}

// masker hides secret values in log lines.
type masker struct{ r *strings.Replacer }

// Secrets shorter than this are not masked, otherwise a secret like "1" would hide every "1" in the logs.
const minMaskLen = 3

func newMasker(spec Spec) *masker {
	var values []string
	for _, v := range spec.Secrets {
		values = append(values, v)
	}
	for _, secrets := range spec.EnvSecrets {
		for _, v := range secrets {
			values = append(values, v)
		}
	}
	if spec.Clone != nil && spec.Clone.Password != "" {
		values = append(values, spec.Clone.Password, gitAuth(spec.Clone))
	}
	return newMaskerFor(values)
}

func newMaskerFor(values []string) *masker {
	// Longest first, so a secret that contains another is masked whole.
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	var pairs []string
	seen := map[string]bool{}
	for _, v := range values {
		for _, line := range strings.Split(v, "\n") { // multi-line secrets show up one line at a time
			line = strings.TrimSpace(line)
			if len(line) >= minMaskLen && !seen[line] {
				seen[line] = true
				pairs = append(pairs, line, "********")
			}
		}
	}
	if len(pairs) == 0 {
		return &masker{}
	}
	return &masker{r: strings.NewReplacer(pairs...)}
}

func (m *masker) Mask(s string) string {
	if m.r == nil {
		return s
	}
	return m.r.Replace(s)
}

type maskedReporter struct {
	Reporter
	mask *masker
}

func (m *maskedReporter) Log(step int, text string) { m.Reporter.Log(step, m.mask.Mask(text)) }

func (m *maskedReporter) StepDone(step int, u model.StepUpdate) {
	u.Error = m.mask.Mask(u.Error)
	m.Reporter.StepDone(step, u)
}

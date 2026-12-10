package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Sandeshjadhav22/golaunch/model"
	"github.com/Sandeshjadhav22/golaunch/pipeline"
	"github.com/Sandeshjadhav22/golaunch/runner"
)

func runExec(args []string) error {
	fs := flag.NewFlagSet("exec", flag.ExitOnError)
	file := fs.String("file", pipeline.FileName, "pipeline file to run")
	step := fs.String("step", "", "run only this step")
	branch := fs.String("branch", "", "branch to pretend we are on (default: current git branch)")
	event := fs.String("event", pipeline.EventPush, "event to pretend triggered the build")
	timeout := fs.Duration("timeout", 60*time.Minute, "stop the build after this long")
	asJSON := fs.Bool("json", false, "print one JSON event per line instead of coloured text")
	deployTo := fs.String("deploy-to", "", "run only the steps with this `environment:` (deploy steps are skipped otherwise)")
	var secrets, envs multiFlag
	fs.Var(&secrets, "secret", "secret as NAME=VALUE, or NAME to read it from your environment (repeatable)")
	fs.Var(&envs, "env", "extra environment variable as KEY=VALUE (repeatable)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: golaunch exec [flags]\n\nRuns the pipeline in the current folder using Docker. The folder is mounted into\nevery step at /workspace, so steps can change your files.\n\nFlags:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(*file)
	if err != nil {
		return fmt.Errorf("read pipeline: %w", err)
	}
	cfg, err := pipeline.Parse(data)
	if err != nil {
		return err
	}
	if *step != "" && !hasStep(cfg, *step) {
		return fmt.Errorf("no step named %q in %s", *step, *file)
	}

	if *deployTo != "" {
		*event = pipeline.EventDeploy
		env0 := false
		for _, s := range cfg.Steps {
			env0 = env0 || s.Environment == *deployTo
		}
		if !env0 {
			return fmt.Errorf("no steps with `environment: %s` in %s", *deployTo, *file)
		}
	}
	if *branch == "" {
		*branch = gitOutput(dir, "symbolic-ref", "--short", "HEAD") // works before the first commit too
	}
	secretMap, err := parseSecrets(secrets)
	if err != nil {
		return err
	}
	env := map[string]string{
		"CI":              "true",
		"CI_LOCAL":        "true",
		"CI_REPO":         filepath.Base(dir),
		"CI_BRANCH":       *branch,
		"CI_EVENT":        *event,
		"CI_COMMIT_SHA":   gitOutput(dir, "rev-parse", "HEAD"),
		"CI_BUILD_NUMBER": "0",
		"CI_WORKSPACE":    runner.WorkspacePath,
	}
	if *deployTo != "" {
		env["CI_DEPLOY_TO"] = *deployTo
		env["CI_DEPLOY_KIND"] = "deploy"
	}
	for _, kv := range envs {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf("--env %q: use KEY=VALUE", kv)
		}
		env[k] = v
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	docker, err := runner.NewDocker()
	if err != nil {
		return err
	}
	defer docker.Close()
	if err := docker.Ping(ctx); err != nil {
		return err
	}

	start := time.Now()
	var rep interface {
		runner.Reporter
		summary(model.BuildResult, time.Duration)
	} = newTermReporter()
	if *asJSON {
		rep = &jsonReporter{enc: json.NewEncoder(os.Stdout)}
	}
	res := docker.Execute(ctx, runner.Spec{
		ID:             fmt.Sprintf("local-%d", time.Now().UnixNano()),
		HostDir:        dir,
		Pipeline:       cfg,
		Branch:         *branch,
		Event:          *event,
		Env:            env,
		Secrets:        secretMap,
		AllowDocker:    true, // your own machine
		OnlyStep:       *step,
		DeployTo:       *deployTo,
		NoDeploy:       *deployTo == "",
		NoDeployReason: "deploy steps don't run locally unless you pass --deploy-to",
	}, rep)
	rep.summary(res, time.Since(start))
	if res.Status != model.StatusSuccess {
		return &exitError{code: 1} // the summary already said why
	}
	return nil
}

func hasStep(cfg *pipeline.Config, name string) bool {
	for _, s := range cfg.Steps {
		if s.Name == name {
			return true
		}
	}
	return false
}

func parseSecrets(list []string) (map[string]string, error) {
	out := map[string]string{}
	for _, s := range list {
		name, value, ok := strings.Cut(s, "=")
		if !ok {
			v, found := os.LookupEnv(name)
			if !found {
				return nil, fmt.Errorf("--secret %s: not set in your environment (use NAME=VALUE)", name)
			}
			value = v
		}
		out[name] = value
	}
	return out, nil
}

func gitOutput(dir string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// jsonReporter prints one JSON object per line: plan, step_started, log, step_done, build_done.
type jsonReporter struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func (j *jsonReporter) emit(v map[string]any) {
	j.mu.Lock()
	defer j.mu.Unlock()
	v["time"] = time.Now().Format(time.RFC3339Nano)
	_ = j.enc.Encode(v)
}

func (j *jsonReporter) Plan(steps []model.PlannedStep) {
	j.emit(map[string]any{"event": "plan", "steps": steps})
}
func (j *jsonReporter) StepStarted(i int) { j.emit(map[string]any{"event": "step_started", "step": i}) }
func (j *jsonReporter) Log(i int, text string) {
	j.emit(map[string]any{"event": "log", "step": i, "text": text})
}
func (j *jsonReporter) StepDone(i int, u model.StepUpdate) {
	j.emit(map[string]any{"event": "step_done", "step": i, "status": u.Status, "exit_code": u.ExitCode, "error": u.Error})
}
func (j *jsonReporter) summary(res model.BuildResult, took time.Duration) {
	j.emit(map[string]any{"event": "build_done", "status": res.Status, "error": res.Error, "duration_ms": took.Milliseconds()})
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// termReporter prints a build to the terminal.
type termReporter struct {
	mu      sync.Mutex
	steps   []model.PlannedStep
	started map[int]time.Time
	color   bool
}

func newTermReporter() *termReporter {
	color := os.Getenv("NO_COLOR") == ""
	if fi, err := os.Stdout.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		color = false
	}
	return &termReporter{started: map[int]time.Time{}, color: color}
}

func (t *termReporter) paint(code, s string) string {
	if !t.color {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func (t *termReporter) Plan(steps []model.PlannedStep) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.steps = steps
}

func (t *termReporter) name(i int) string {
	if i < len(t.steps) {
		return t.steps[i].Name
	}
	return fmt.Sprintf("step %d", i)
}

func (t *termReporter) StepStarted(i int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.started[i] = time.Now()
	img := ""
	if i < len(t.steps) && t.steps[i].Image != "" {
		img = t.paint("2", " ("+t.steps[i].Image+")")
	}
	fmt.Printf("%s %s%s\n", t.paint("1;36", "▶"), t.paint("1", t.name(i)), img)
}

func (t *termReporter) Log(i int, text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	fmt.Printf("%s %s\n", t.paint("2", "│"), text)
}

func (t *termReporter) StepDone(i int, u model.StepUpdate) {
	t.mu.Lock()
	defer t.mu.Unlock()
	took := ""
	if s, ok := t.started[i]; ok {
		took = t.paint("2", fmt.Sprintf(" %s", time.Since(s).Round(100*time.Millisecond)))
	}
	switch u.Status {
	case model.StatusSuccess:
		fmt.Printf("%s %s%s\n\n", t.paint("32", "✔"), t.name(i), took)
	case model.StatusSkipped:
		fmt.Printf("%s %s %s\n", t.paint("2", "–"), t.paint("2", t.name(i)), t.paint("2", "skipped"))
	case model.StatusFailure:
		fmt.Printf("%s %s %s%s\n\n", t.paint("31", "✘"), t.name(i), t.paint("31", fmt.Sprintf("exit code %d", u.ExitCode)), took)
	default:
		msg := string(u.Status)
		if u.Error != "" {
			msg += ": " + u.Error
		}
		fmt.Printf("%s %s %s%s\n\n", t.paint("31", "✘"), t.name(i), t.paint("31", msg), took)
	}
}

func (t *termReporter) summary(res model.BuildResult, took time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	took = took.Round(100 * time.Millisecond)
	if res.Status == model.StatusSuccess {
		fmt.Printf("\n%s in %s\n", t.paint("1;32", "Build passed"), took)
		return
	}
	msg := "Build " + string(res.Status)
	if res.Error != "" {
		msg += ": " + res.Error
	}
	fmt.Printf("\n%s (%s)\n", t.paint("1;31", msg), took)
}

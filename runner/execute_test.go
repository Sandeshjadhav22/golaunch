package runner

import (
	"strings"
	"testing"

	"github.com/Sandeshjadhav22/golaunch/model"
	"github.com/Sandeshjadhav22/golaunch/pipeline"
)

func TestMasker(t *testing.T) {
	m := newMaskerFor([]string{"hunter2", "hunter2-longer", "x", "line1\nline-two"})
	cases := map[string]string{
		"password is hunter2":        "password is ********",
		"token hunter2-longer here":  "token ******** here",
		"x marks the spot":           "x marks the spot", // too short to mask
		"got line-two and line1 too": "got ******** and ******** too",
	}
	for in, want := range cases {
		if got := m.Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
	if (&masker{}).Mask("same") != "same" {
		t.Error("empty masker should not change text")
	}
}

func TestLineWriter(t *testing.T) {
	var lines []string
	w := &lineWriter{emit: func(s string) { lines = append(lines, s) }}
	_, _ = w.Write([]byte("hello\nwor"))
	_, _ = w.Write([]byte("ld\r\nlast"))
	w.Flush()
	if got := strings.Join(lines, "|"); got != "hello|world|last" {
		t.Errorf("lines = %q", got)
	}
}

func TestPlanSteps(t *testing.T) {
	cfg, err := pipeline.Parse([]byte(`
steps:
  - name: test
    image: node:24
    run: [npm test]
  - name: staging
    image: alpine:3.20
    environment: staging
    run: [./deploy staging]
  - name: production
    image: alpine:3.20
    environment: production
    run: [./deploy production]
  - name: docs
    image: alpine:3.20
    when: {branch: main}
    run: [make docs]
`))
	if err != nil {
		t.Fatal(err)
	}
	policies := map[string]model.EnvPolicy{
		"production": {Protected: true},
		"staging":    {Branches: []string{"main", "release/*"}},
	}
	plan := func(spec Spec) string {
		var out []string
		for _, p := range PlanSteps(spec, cfg) {
			mark := "run"
			if p.Status == model.StatusSkipped {
				mark = "skip(" + p.Note + ")"
			}
			out = append(out, p.Name+"="+mark)
		}
		return strings.Join(out, " ")
	}
	cases := []struct {
		name string
		spec Spec
		want string
	}{
		{"push to main auto-deploys staging only",
			Spec{Branch: "main", Event: "push", Environments: policies},
			"test=run staging=run production=skip(production needs approval: start a deploy to production) docs=run"},
		{"feature branch doesn't deploy",
			Spec{Branch: "feature/x", Event: "push", Environments: policies},
			"test=run staging=skip(staging only deploys from main, release/*) production=skip(production needs approval: start a deploy to production) docs=skip(`when` does not match)"},
		{"pull requests never deploy",
			Spec{Branch: "main", Event: "pull_request", Environments: policies},
			"test=run staging=skip(pull requests don't deploy; merge first) production=skip(pull requests don't deploy; merge first) docs=run"},
		{"forks / exec turn deploys off",
			Spec{Branch: "main", Event: "push", NoDeploy: true, NoDeployReason: "off"},
			"test=run staging=skip(off) production=skip(off) docs=run"},
		{"a deploy build runs only its environment",
			Spec{Branch: "feature/x", Event: "deploy", DeployTo: "production", Environments: policies},
			"test=skip(this is a deploy to production, which only runs its own steps) staging=skip(this is a deploy to production, which only runs its own steps) production=run docs=skip(this is a deploy to production, which only runs its own steps)"},
		{"before environments exist, production is still protected",
			Spec{Branch: "main", Event: "push"},
			"test=run staging=run production=skip(production needs approval: start a deploy to production) docs=run"},
		{"an admin can unprotect production on purpose",
			Spec{Branch: "main", Event: "push", Environments: map[string]model.EnvPolicy{"production": {}}},
			"test=run staging=run production=run docs=run"},
	}
	for _, c := range cases {
		if got := plan(c.spec); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
	}
}

func TestStepEnvUsesEnvironmentSecrets(t *testing.T) {
	spec := Spec{
		Secrets:    map[string]string{"KEY": "repo-value", "OTHER": "o"},
		EnvSecrets: map[string]map[string]string{"production": {"KEY": "prod-value"}},
	}
	cfg := &pipeline.Config{}
	prod := stepEnv(spec, cfg, pipeline.Step{Environment: "production", Secrets: []string{"KEY", "OTHER"}})
	if prod["KEY"] != "prod-value" || prod["OTHER"] != "o" || prod["CI_ENVIRONMENT"] != "production" {
		t.Fatalf("production step env: %v", prod)
	}
	plain := stepEnv(spec, cfg, pipeline.Step{Secrets: []string{"KEY"}})
	if plain["KEY"] != "repo-value" || plain["CI_ENVIRONMENT"] != "" {
		t.Fatalf("normal step env: %v", plain)
	}
	if m := newMasker(spec); m.Mask("prod-value") != "********" {
		t.Fatal("environment secrets must be masked too")
	}
}

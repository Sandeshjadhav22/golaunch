package pipeline

import (
	"strings"
	"testing"
)

const sample = `
when:
  branch: [main, "release/*"]
  event: [push, pull_request]

env:
  GOFLAGS: -mod=mod

steps:
  - name: test
    image: golang:1.26
    run:
      - go test ./...
  - name: publish
    image: docker:27
    docker: true
    secrets: [DOCKER_PASSWORD]
    when:
      branch: main
      event: push
    run:
      - docker build -t me/app .

services:
  - name: postgres
    image: postgres:18
    env:
      POSTGRES_PASSWORD: test
`

func TestParse(t *testing.T) {
	cfg, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Steps) != 2 || len(cfg.Services) != 1 {
		t.Fatalf("got %d steps, %d services", len(cfg.Steps), len(cfg.Services))
	}
	pub := cfg.Steps[1]
	if !pub.Docker || pub.Secrets[0] != "DOCKER_PASSWORD" {
		t.Fatalf("publish step parsed wrong: %+v", pub)
	}
	if len(pub.When.Branch) != 1 || pub.When.Branch[0] != "main" {
		t.Fatalf("single-string branch not parsed: %+v", pub.When)
	}
	if cfg.Env["GOFLAGS"] != "-mod=mod" {
		t.Fatalf("env not parsed: %+v", cfg.Env)
	}
}

func TestWhenMatch(t *testing.T) {
	w := When{Branch: StringList{"main", "release/*"}, Event: StringList{"push"}}
	cases := []struct {
		branch, event string
		want          bool
	}{
		{"main", "push", true},
		{"release/1.0", "push", true},
		{"feature/x", "push", false},
		{"main", "pull_request", false},
	}
	for _, c := range cases {
		if got := w.Match(c.branch, c.event); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.branch, c.event, got, c.want)
		}
	}
	if !(When{}).Match("anything", "tag") {
		t.Error("empty When should match everything")
	}
}

func TestValidate(t *testing.T) {
	bad := `
steps:
  - name: a
    image: alpine
    run: [echo hi]
  - name: a
    run: []
  - image: alpine
    run: [x]
    when:
      event: [release]
services:
  - name: a
    image: redis
`
	_, err := Parse([]byte(bad))
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	for _, want := range []string{
		"name is used twice",
		"image is required",
		"run needs at least one command",
		"name is required",
		`unknown event "release"`,
		"already used by a step or service",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error should mention %q, got:\n%s", want, msg)
		}
	}
}

func TestParseRejectsUnknownFieldsAndEmpty(t *testing.T) {
	if _, err := Parse([]byte("steps:\n  - name: a\n    image: alpine\n    commands: [x]\n")); err == nil {
		t.Error("unknown field 'commands' should be rejected")
	}
	if _, err := Parse([]byte("")); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("empty file should say so, got %v", err)
	}
}

func TestScript(t *testing.T) {
	got := Script([]string{"echo 'hi'", "make test"})
	want := "set -e\nprintf '%s\\n' '+ echo '\\''hi'\\'''\necho 'hi'\nprintf '%s\\n' '+ make test'\nmake test\n"
	if got != want {
		t.Errorf("Script:\n%s\nwant:\n%s", got, want)
	}
}

func TestWarnings(t *testing.T) {
	cfg, err := Parse([]byte("steps:\n  - name: a\n    image: alpine\n    run: [x]\n  - name: b\n    image: localhost:5000/tool:1.0\n    docker: true\n    run: [x]\n"))
	if err != nil {
		t.Fatal(err)
	}
	w := strings.Join(Warnings(cfg), "\n")
	if !strings.Contains(w, `image "alpine" has no tag`) || strings.Contains(w, "localhost:5000/tool:1.0\" has no tag") || !strings.Contains(w, "docker: true") {
		t.Fatalf("warnings:\n%s", w)
	}
}

func TestEnvironmentKey(t *testing.T) {
	cfg, err := Parse([]byte("steps:\n  - name: ship\n    image: alpine:3.20\n    environment: eu-production\n    run: [./deploy.sh]\n"))
	if err != nil || cfg.Steps[0].Environment != "eu-production" {
		t.Fatalf("environment not parsed: %v %+v", err, cfg)
	}
	for _, bad := range []string{"Production", "prod env", "-x", ""} {
		if bad == "" {
			continue
		}
		_, err := Parse([]byte("steps:\n  - name: ship\n    image: alpine:3.20\n    environment: \"" + bad + "\"\n    run: [x]\n"))
		if err == nil || !strings.Contains(err.Error(), "environment") {
			t.Errorf("environment %q should be rejected, got %v", bad, err)
		}
	}
	cfg, _ = Parse([]byte("steps:\n  - name: ship\n    image: alpine:3.20\n    environment: staging\n    when: {branch: main}\n    run: [x]\n"))
	if w := strings.Join(Warnings(cfg), "\n"); !strings.Contains(w, "only applies to normal builds") {
		t.Errorf("expected a warning about when on deploy steps, got %q", w)
	}
}

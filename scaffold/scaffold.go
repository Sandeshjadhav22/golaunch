// Package scaffold writes a starter .golaunch.yml by looking at the files in a project.
package scaffold

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Result is a generated pipeline and why it looks the way it does.
type Result struct {
	Kind     string   `json:"kind"`     // go, node, python, rust, docker, generic
	Detected []string `json:"detected"` // files that decided it
	Pipeline string   `json:"pipeline"` // the .golaunch.yml content
	Notes    []string `json:"notes"`    // things the user should check
}

// Detect looks at dir and returns a starter pipeline for it.
func Detect(dir string) Result {
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	switch {
	case has("go.mod"):
		return goPipeline(dir)
	case has("package.json"):
		return nodePipeline(dir, has)
	case has("pyproject.toml"), has("requirements.txt"):
		return pythonPipeline(has)
	case has("Cargo.toml"):
		return Result{Kind: "rust", Detected: []string{"Cargo.toml"}, Pipeline: header + `steps:
  - name: test
    image: rust:1
    run:
      - cargo test --locked

  - name: build
    image: rust:1
    run:
      - cargo build --release --locked
`, Notes: []string{}}
	case has("Dockerfile"):
		return Result{Kind: "docker", Detected: []string{"Dockerfile"}, Pipeline: header + `steps:
  - name: build-image
    image: docker:27
    docker: true          # needs a trusted repository (an admin sets this)
    run:
      - docker build -t app:$CI_COMMIT_SHA .
`, Notes: []string{"`docker: true` mounts the Docker socket; an admin must mark the repository as trusted on the server."}}
	default:
		return Result{Kind: "generic", Detected: []string{}, Pipeline: header + `steps:
  - name: hello
    image: alpine:3.20
    run:
      - echo "Hello from golaunch on $CI_BRANCH"
      - ls -la
`, Notes: []string{"No known project type found; replace the hello step with your build and test commands."}}
	}
}

const header = `# golaunch pipeline. Reference: https://github.com/Sandeshjadhav22/golaunch/blob/main/docs/pipeline.md
# Try it locally with: golaunch exec

when:
  event: [push, pull_request, manual]

`

var goVersion = regexp.MustCompile(`(?m)^go (\d+\.\d+)`)

func goPipeline(dir string) Result {
	version := "1.26"
	if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
		if m := goVersion.FindSubmatch(data); m != nil {
			version = string(m[1])
		}
	}
	img := "golang:" + version
	return Result{Kind: "go", Detected: []string{"go.mod"}, Notes: []string{}, Pipeline: header + fmt.Sprintf(`steps:
  - name: vet
    image: %[1]s
    run:
      - go vet ./...

  - name: test
    image: %[1]s
    run:
      - go test ./...

  - name: build
    image: %[1]s
    run:
      - go build ./...
`, img)}
}

func nodePipeline(dir string, has func(string) bool) Result {
	detected := []string{"package.json"}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if data, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		_ = json.Unmarshal(data, &pkg)
	}
	node := "24"
	if data, err := os.ReadFile(filepath.Join(dir, ".nvmrc")); err == nil {
		v := strings.TrimPrefix(strings.TrimSpace(string(data)), "v")
		if major, _, _ := strings.Cut(v, "."); regexp.MustCompile(`^\d+$`).MatchString(major) {
			node = major
			detected = append(detected, ".nvmrc")
		}
	}
	install, run := "npm ci", "npm run"
	switch {
	case has("pnpm-lock.yaml"):
		install, run = "corepack enable && pnpm install --frozen-lockfile", "pnpm run"
		detected = append(detected, "pnpm-lock.yaml")
	case has("yarn.lock"):
		install, run = "corepack enable && yarn install --immutable", "yarn run"
		detected = append(detected, "yarn.lock")
	case has("package-lock.json"):
		detected = append(detected, "package-lock.json")
	default:
		install = "npm install"
	}
	img := "node:" + node
	var b strings.Builder
	b.WriteString(header + "steps:\n")
	fmt.Fprintf(&b, "  - name: install\n    image: %s\n    run:\n      - %s\n", img, install)
	notes := []string{}
	added := 0
	for _, script := range []string{"lint", "test", "build"} {
		if _, ok := pkg.Scripts[script]; ok {
			fmt.Fprintf(&b, "\n  - name: %s\n    image: %s\n    run:\n      - %s %s\n", script, img, run, script)
			added++
		}
	}
	if added == 0 {
		fmt.Fprintf(&b, "\n  - name: test\n    image: %s\n    run:\n      - echo \"add a test script to package.json\"\n", img)
		notes = append(notes, "package.json has no lint, test or build script; edit the test step.")
	}
	return Result{Kind: "node", Detected: detected, Pipeline: b.String(), Notes: notes}
}

func pythonPipeline(has func(string) bool) Result {
	detected, install := []string{}, ""
	switch {
	case has("requirements.txt"):
		detected, install = append(detected, "requirements.txt"), "pip install -r requirements.txt"
	default:
		detected, install = append(detected, "pyproject.toml"), "pip install ."
	}
	return Result{Kind: "python", Detected: detected, Notes: []string{"Assumes pytest; change the test step if you use something else."}, Pipeline: header + fmt.Sprintf(`steps:
  - name: test
    image: python:3.13
    run:
      - %s
      - pip install pytest
      - pytest -q
`, install)}
}

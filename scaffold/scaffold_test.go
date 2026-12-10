package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Sandeshjadhav22/golaunch/pipeline"
)

func project(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestDetect(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		kind  string
		want  []string
	}{
		{"go", map[string]string{"go.mod": "module x\n\ngo 1.25.3\n"}, "go", []string{"golang:1.25", "go test ./..."}},
		{"pnpm", map[string]string{"package.json": `{"scripts":{"test":"vitest","build":"vite build"}}`, "pnpm-lock.yaml": "", ".nvmrc": "v22.11.0"},
			"node", []string{"node:22", "pnpm install --frozen-lockfile", "pnpm run test", "pnpm run build"}},
		{"npm no scripts", map[string]string{"package.json": `{}`, "package-lock.json": "{}"}, "node", []string{"npm ci", "add a test script"}},
		{"python", map[string]string{"requirements.txt": "flask\n"}, "python", []string{"pip install -r requirements.txt", "pytest"}},
		{"rust", map[string]string{"Cargo.toml": ""}, "rust", []string{"cargo test"}},
		{"docker", map[string]string{"Dockerfile": "FROM scratch\n"}, "docker", []string{"docker: true"}},
		{"empty", map[string]string{}, "generic", []string{"Hello from golaunch"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := Detect(project(t, c.files))
			if res.Kind != c.kind {
				t.Fatalf("kind = %s, want %s", res.Kind, c.kind)
			}
			for _, w := range c.want {
				if !strings.Contains(res.Pipeline, w) {
					t.Errorf("pipeline should contain %q:\n%s", w, res.Pipeline)
				}
			}
			// Every generated pipeline must be valid.
			if _, err := pipeline.Parse([]byte(res.Pipeline)); err != nil {
				t.Fatalf("generated pipeline is invalid: %v\n%s", err, res.Pipeline)
			}
		})
	}
}

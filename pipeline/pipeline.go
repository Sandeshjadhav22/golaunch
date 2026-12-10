// Package pipeline reads and validates a .golaunch.yml file.
package pipeline

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// FileName is the pipeline file the CI looks for at the root of a repository.
const FileName = ".golaunch.yml"

// Event names a build can be started by.
const (
	EventPush        = "push"
	EventPullRequest = "pull_request"
	EventTag         = "tag"
	EventManual      = "manual"
	EventDeploy      = "deploy" // a deploy, promote or rollback started from the UI, CLI or API
)

var knownEvents = []string{EventPush, EventPullRequest, EventTag, EventManual, EventDeploy}

// Config is a parsed .golaunch.yml file.
type Config struct {
	When     When              `yaml:"when"`
	Env      map[string]string `yaml:"env"`
	Steps    []Step            `yaml:"steps"`
	Services []Service         `yaml:"services"`
}

// Step is one command list that runs in its own container.
type Step struct {
	Name    string            `yaml:"name"`
	Image   string            `yaml:"image"`
	Run     []string          `yaml:"run"`
	Env     map[string]string `yaml:"env"`
	Secrets []string          `yaml:"secrets"`
	When    When              `yaml:"when"`
	// Docker mounts the host's Docker socket so the step can build and push images.
	// On a server this only works for repositories an admin marked as trusted.
	Docker bool `yaml:"docker"`
	// Environment makes this a deploy step for that environment (staging, production, ...). It gets
	// the environment's secrets and is recorded in its deployment history.
	Environment string `yaml:"environment"`
}

// Service is a container that runs next to the steps for the whole build (a database, a cache, ...).
// Steps reach it by its name, e.g. postgres:5432.
type Service struct {
	Name    string            `yaml:"name"`
	Image   string            `yaml:"image"`
	Env     map[string]string `yaml:"env"`
	Command []string          `yaml:"command"`
}

// When limits a build or a step to some branches and events. An empty list matches everything.
type When struct {
	Branch StringList `yaml:"branch"`
	Event  StringList `yaml:"event"`
}

// StringList accepts either a single string or a list of strings in YAML.
type StringList []string

// UnmarshalYAML lets `branch: main` and `branch: [main, dev]` both work.
func (s *StringList) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		*s = StringList{node.Value}
		return nil
	case yaml.SequenceNode:
		var list []string
		if err := node.Decode(&list); err != nil {
			return err
		}
		*s = list
		return nil
	default:
		return fmt.Errorf("line %d: expected a string or a list of strings", node.Line)
	}
}

// Match reports whether a build on this branch and event should run.
// Branch entries may use glob patterns such as "release/*".
func (w When) Match(branch, event string) bool {
	if len(w.Event) > 0 && !slices.Contains(w.Event, event) {
		return false
	}
	if len(w.Branch) == 0 {
		return true
	}
	for _, pattern := range w.Branch {
		if ok, _ := path.Match(pattern, branch); ok {
			return true
		}
	}
	return false
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// environmentPattern is for deploy environment names like "staging" or "eu-production".
var environmentPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// ValidEnvironmentName reports whether name can be used as a deploy environment.
func ValidEnvironmentName(name string) bool { return environmentPattern.MatchString(name) }

// Parse reads and validates a .golaunch.yml file.
func Parse(data []byte) (*Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("pipeline file is empty")
		}
		return nil, fmt.Errorf("invalid %s: %w", FileName, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Validate checks the rules a pipeline must follow.
func (c *Config) Validate() error {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	if len(c.Steps) == 0 {
		add("at least one step is required")
	}
	checkWhen := func(where string, w When) {
		for _, e := range w.Event {
			if !slices.Contains(knownEvents, e) {
				add("%s: unknown event %q (use one of %s)", where, e, strings.Join(knownEvents, ", "))
			}
		}
		for _, b := range w.Branch {
			if _, err := path.Match(b, ""); err != nil {
				add("%s: bad branch pattern %q", where, b)
			}
		}
	}
	checkEnv := func(where string, env map[string]string) {
		for k := range env {
			if !envNamePattern.MatchString(k) {
				add("%s: bad environment variable name %q", where, k)
			}
		}
	}
	checkWhen("when", c.When)
	checkEnv("env", c.Env)

	names := map[string]bool{}
	for i, s := range c.Steps {
		where := fmt.Sprintf("steps[%d]", i)
		if s.Name != "" {
			where = fmt.Sprintf("step %q", s.Name)
		}
		switch {
		case s.Name == "":
			add("%s: name is required", where)
		case !namePattern.MatchString(s.Name):
			add("%s: name may only use letters, numbers, '-', '_' and '.'", where)
		case names[s.Name]:
			add("%s: name is used twice", where)
		}
		names[s.Name] = true
		if s.Image == "" {
			add("%s: image is required", where)
		}
		if len(s.Run) == 0 {
			add("%s: run needs at least one command", where)
		}
		for _, sec := range s.Secrets {
			if !envNamePattern.MatchString(sec) {
				add("%s: bad secret name %q", where, sec)
			}
		}
		checkWhen(where+": when", s.When)
		checkEnv(where+": env", s.Env)
		if s.Environment != "" && !environmentPattern.MatchString(s.Environment) {
			add("%s: environment %q may only use lowercase letters, numbers, '-' and '_'", where, s.Environment)
		}
	}
	for i, s := range c.Services {
		where := fmt.Sprintf("services[%d]", i)
		if s.Name != "" {
			where = fmt.Sprintf("service %q", s.Name)
		}
		switch {
		case s.Name == "":
			add("%s: name is required", where)
		case !namePattern.MatchString(s.Name):
			add("%s: name may only use letters, numbers, '-', '_' and '.'", where)
		case names[s.Name]:
			add("%s: name is already used by a step or service", where)
		}
		names[s.Name] = true
		if s.Image == "" {
			add("%s: image is required", where)
		}
		checkEnv(where+": env", s.Env)
	}
	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

// ValidationError lists everything wrong with a pipeline at once.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("invalid %s:\n  - %s", FileName, strings.Join(e.Problems, "\n  - "))
}

// Script turns a step's commands into one shell script that prints each command before running it
// and stops at the first failure.
func Script(commands []string) string {
	var b strings.Builder
	b.WriteString("set -e\n")
	for _, c := range commands {
		fmt.Fprintf(&b, "printf '%%s\\n' %s\n", shellQuote("+ "+c))
		b.WriteString(c)
		b.WriteString("\n")
	}
	return b.String()
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Warnings lists things in a valid pipeline that are allowed but often a mistake.
func Warnings(c *Config) []string {
	var out []string
	check := func(where, image string) {
		if image != "" && !strings.ContainsAny(lastPart(image), ":@") {
			out = append(out, fmt.Sprintf("%s: image %q has no tag, so it means :latest and can change under you; pin a version like %s:1.2", where, image, image))
		}
	}
	for _, s := range c.Steps {
		where := fmt.Sprintf("step %q", s.Name)
		check(where, s.Image)
		if s.Docker {
			out = append(out, where+": uses `docker: true`, which only runs on repositories an admin marked as trusted")
		}
		if s.Environment != "" && len(s.When.Branch)+len(s.When.Event) > 0 {
			out = append(out, where+": `when` only applies to normal builds; deploy builds for "+s.Environment+" run this step regardless")
		}
	}
	for _, s := range c.Services {
		check(fmt.Sprintf("service %q", s.Name), s.Image)
	}
	return out
}

// lastPart returns the image name after the registry, so "localhost:5000/app" is not seen as tagged.
func lastPart(image string) string {
	if i := strings.LastIndex(image, "/"); i >= 0 {
		return image[i+1:]
	}
	return image
}

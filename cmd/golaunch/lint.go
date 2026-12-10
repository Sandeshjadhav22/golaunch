package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/Sandeshjadhav22/golaunch/pipeline"
)

// lintResult is what `golaunch lint --json` prints.
type lintResult struct {
	File     string     `json:"file"`
	Valid    bool       `json:"valid"`
	Problems []string   `json:"problems"`
	Warnings []string   `json:"warnings"`
	Steps    []lintStep `json:"steps"`
	Services []string   `json:"services"`
}

type lintStep struct {
	Name        string   `json:"name"`
	Image       string   `json:"image"`
	Secrets     []string `json:"secrets"`
	Docker      bool     `json:"docker"`
	Environment string   `json:"environment,omitempty"`
	When        string   `json:"when,omitempty"`
}

func runLint(args []string) error {
	fs := flag.NewFlagSet("lint", flag.ExitOnError)
	file := fs.String("file", pipeline.FileName, "pipeline file to check")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: golaunch lint [--file .golaunch.yml] [--json]\n\nChecks a pipeline file without running anything. Exits 1 if it is invalid.\n\nFlags:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	res := lintResult{File: *file, Problems: []string{}, Warnings: []string{}, Steps: []lintStep{}, Services: []string{}}
	data, err := os.ReadFile(*file)
	if err != nil {
		res.Problems = append(res.Problems, fmt.Sprintf("cannot read %s: %v", *file, err))
	} else if cfg, err := pipeline.Parse(data); err != nil {
		var ve *pipeline.ValidationError
		if errors.As(err, &ve) {
			res.Problems = append(res.Problems, ve.Problems...)
		} else {
			res.Problems = append(res.Problems, err.Error())
		}
	} else {
		res.Valid = true
		res.Warnings = nonNil(pipeline.Warnings(cfg))
		for _, s := range cfg.Steps {
			res.Steps = append(res.Steps, lintStep{Name: s.Name, Image: s.Image, Secrets: nonNil(s.Secrets), Docker: s.Docker, Environment: s.Environment, When: describeWhen(s.When)})
		}
		for _, s := range cfg.Services {
			res.Services = append(res.Services, s.Name+" ("+s.Image+")")
		}
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
	} else if res.Valid {
		fmt.Printf("✔ %s is valid: %d step(s), %d service(s)\n", res.File, len(res.Steps), len(res.Services))
		for _, s := range res.Steps {
			extra := ""
			if s.Environment != "" {
				extra += "  deploys to " + s.Environment
			}
			if s.When != "" {
				extra += "  only " + s.When
			}
			fmt.Printf("  - %s (%s)%s\n", s.Name, s.Image, extra)
		}
		for _, w := range res.Warnings {
			fmt.Printf("! %s\n", w)
		}
	} else {
		fmt.Fprintf(os.Stderr, "✘ %s is invalid:\n", res.File)
		for _, p := range res.Problems {
			fmt.Fprintf(os.Stderr, "  - %s\n", p)
		}
	}
	if !res.Valid {
		return &exitError{code: 1}
	}
	return nil
}

func describeWhen(w pipeline.When) string {
	var parts []string
	if len(w.Branch) > 0 {
		parts = append(parts, "branch "+strings.Join(w.Branch, ","))
	}
	if len(w.Event) > 0 {
		parts = append(parts, "event "+strings.Join(w.Event, ","))
	}
	return strings.Join(parts, "; ")
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

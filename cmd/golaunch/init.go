package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/Sandeshjadhav22/golaunch/pipeline"
	"github.com/Sandeshjadhav22/golaunch/scaffold"
)

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	force := fs.Bool("force", false, "overwrite an existing "+pipeline.FileName)
	stdout := fs.Bool("stdout", false, "print the pipeline instead of writing the file")
	asJSON := fs.Bool("json", false, "print what was detected and the pipeline as JSON (writes nothing)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: golaunch init [--force] [--stdout] [--json]\n\nLooks at the current folder (go.mod, package.json, requirements.txt, Cargo.toml,\nDockerfile) and writes a starter "+pipeline.FileName+".\n\nFlags:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	res := scaffold.Detect(".")
	switch {
	case *asJSON:
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	case *stdout:
		fmt.Print(res.Pipeline)
		return nil
	}
	if _, err := os.Stat(pipeline.FileName); err == nil && !*force {
		return errors.New(pipeline.FileName + " already exists (use --force to replace it, or --stdout to just print a suggestion)")
	}
	if err := os.WriteFile(pipeline.FileName, []byte(res.Pipeline), 0o644); err != nil {
		return err
	}
	fmt.Printf("✔ Wrote %s for a %s project", pipeline.FileName, res.Kind)
	if len(res.Detected) > 0 {
		fmt.Printf(" (found %v)", res.Detected)
	}
	fmt.Println()
	for _, n := range res.Notes {
		fmt.Println("! " + n)
	}
	fmt.Println("\nNext: golaunch lint   then   golaunch exec")
	return nil
}

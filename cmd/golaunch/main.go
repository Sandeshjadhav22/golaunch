// Command golaunch is an open source CI/CD tool: `golaunch exec` runs a pipeline locally, `golaunch server` and
// `golaunch runner` run the CI for a team, and the other commands talk to a server.
package main

import (
	"fmt"
	"os"
	"runtime/debug"
	"strings"
)

// version is set at build time with -ldflags "-X main.version=v0.1.0".
var version = "dev"

type command struct {
	name    string
	summary string
	run     func(args []string) error
}

func commands() []command {
	return []command{
		{"init", "Write a starter .golaunch.yml for the project in this folder", runInit},
		{"lint", "Check .golaunch.yml without running it", runLint},
		{"exec", "Run .golaunch.yml on this machine in Docker", runExec},
		{"server", "Start the CI server (web UI, API, webhooks)", runServer},
		{"runner", "Start a runner that takes jobs from a server", runRunner},
		{"repo", "List and add repositories on a server", runRepo},
		{"build", "List, start, restart and cancel builds", runBuild},
		{"secret", "Manage a repository's secrets", runSecret},
		{"deploy", "Deploy or promote a build to an environment", runDeploy},
		{"approve", "Approve a deploy that is waiting", func(a []string) error { return runDecision(a, "approve") }},
		{"decline", "Decline a deploy that is waiting", func(a []string) error { return runDecision(a, "decline") }},
		{"rollback", "Go back to an earlier deployment", runRollback},
		{"deployments", "Show deployment history", runDeployments},
		{"env", "List and configure environments and their secrets", runEnv},
		{"version", "Print the version", runVersion},
	}
}

func main() {
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help" {
		usage()
		return
	}
	name := os.Args[1]
	for _, c := range commands() {
		if c.name == name {
			if err := c.run(os.Args[2:]); err != nil {
				if err.Error() != "" {
					fmt.Fprintln(os.Stderr, "error:", err)
				}
				os.Exit(exitCode(err))
			}
			return
		}
	}
	fmt.Fprintf(os.Stderr, "unknown command %q\n\n", name)
	usage()
	os.Exit(2)
}

// currentVersion is the version stamped at build time, or the module version `go install` records.
func currentVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

func runVersion(args []string) error {
	version := currentVersion()
	if len(args) > 0 && (args[0] == "--json" || args[0] == "-json") {
		return printJSON(map[string]string{"version": version})
	}
	fmt.Println("golaunch", version)
	return nil
}

func usage() {
	var b strings.Builder
	b.WriteString("golaunch — open source CI/CD for small teams\n\nUsage:\n  golaunch <command> [flags]\n\nCommands:\n")
	for _, c := range commands() {
		fmt.Fprintf(&b, "  %-12s %s\n", c.name, c.summary)
	}
	b.WriteString("\nRun 'golaunch <command> -h' for a command's flags. Most commands take --json.\n")
	b.WriteString("Exit codes: 0 success, 1 failed build or error, 2 wrong usage.\n")
	fmt.Print(b.String())
}

// exitError carries a specific exit code (e.g. a failed build exits 1 without an extra message).
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

func exitCode(err error) int {
	if e, ok := err.(*exitError); ok {
		return e.code
	}
	return 1
}

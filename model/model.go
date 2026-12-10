// Package model holds the types shared by the server, the runner and the CLI,
// including the JSON the server and runners send each other.
package model

import "time"

// Status of a build or a step.
type Status string

// Statuses a build or step moves through: pending → running → one of the final ones.
const (
	StatusPending   Status = "pending"
	StatusRunning   Status = "running"
	StatusSuccess   Status = "success"
	StatusFailure   Status = "failure"   // a step exited with a non-zero code
	StatusError     Status = "error"     // something outside the steps broke (bad pipeline file, runner lost, ...)
	StatusCancelled Status = "cancelled" // someone pressed cancel
	StatusSkipped   Status = "skipped"   // `when` did not match, or an earlier step failed
	StatusBlocked   Status = "blocked"   // a deploy waiting for someone to approve it
	StatusDeclined  Status = "declined"  // a deploy someone declined
)

// Done reports whether the status is final.
func (s Status) Done() bool {
	switch s {
	case StatusSuccess, StatusFailure, StatusError, StatusCancelled, StatusSkipped, StatusDeclined:
		return true
	}
	return false
}

// Job is what the server hands a runner: everything needed to clone and build one commit.
type Job struct {
	BuildID     int64             `json:"build_id"`
	Repo        string            `json:"repo"`
	CloneURL    string            `json:"clone_url"`
	Ref         string            `json:"ref"`
	Commit      string            `json:"commit"`
	Branch      string            `json:"branch"`
	Event       string            `json:"event"`
	GitUsername string            `json:"git_username,omitempty"`
	GitPassword string            `json:"git_password,omitempty"`
	Env         map[string]string `json:"env"`
	Secrets     map[string]string `json:"secrets"`
	// Trusted repositories may run steps with `docker: true`.
	Trusted bool `json:"trusted"`
	// TimeoutMinutes stops the build after this long.
	TimeoutMinutes int `json:"timeout_minutes"`

	// DeployTo is set for deploy builds: only the steps for this environment run.
	DeployTo string `json:"deploy_to,omitempty"`
	// Environments are the repository's environment rules, used to decide which environment steps a
	// normal build may run on its own. Environments not listed are unprotected.
	Environments map[string]EnvPolicy `json:"environments,omitempty"`
	// EnvSecrets holds secrets per environment, only for environments this build may deploy to.
	EnvSecrets map[string]map[string]string `json:"env_secrets,omitempty"`
	// NoDeploy turns off every environment step (pull requests from forks).
	NoDeploy bool `json:"no_deploy,omitempty"`
}

// ProtectedByDefault reports whether an environment starts out needing approval before anyone has
// configured it, so the first push to a new pipeline can't deploy straight to production. The server
// (when it creates the environment) and the runner (when it hasn't been created yet) both use this.
func ProtectedByDefault(name string) bool {
	switch name {
	case "production", "prod", "live":
		return true
	}
	return false
}

// EnvPolicy is what a runner needs to know about an environment.
type EnvPolicy struct {
	// Protected environments only run in deploy builds someone approved.
	Protected bool `json:"protected"`
	// Branches limits which branches may deploy here (glob patterns). Empty means any branch.
	Branches []string `json:"branches,omitempty"`
}

// PlannedStep is one entry in the list of steps a runner reports after reading the pipeline file.
type PlannedStep struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	Status Status `json:"status"` // pending, or skipped when `when` did not match
	// Environment is the step's `environment:`, if any.
	Environment string `json:"environment,omitempty"`
	// Note explains a skip, e.g. "production needs approval".
	Note string `json:"note,omitempty"`
}

// LogLine is one line of output from a step.
type LogLine struct {
	Step int       `json:"step"`
	Line int       `json:"line"`
	Text string    `json:"text"`
	Time time.Time `json:"time"`
}

// StepUpdate reports a step starting or finishing.
type StepUpdate struct {
	Status   Status `json:"status"`
	ExitCode int    `json:"exit_code"`
	Error    string `json:"error,omitempty"`
}

// BuildResult is the final report for a build.
type BuildResult struct {
	Status Status `json:"status"`
	Error  string `json:"error,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// HeartbeatReply tells a runner whether its build was cancelled.
type HeartbeatReply struct {
	Cancel bool `json:"cancel"`
}

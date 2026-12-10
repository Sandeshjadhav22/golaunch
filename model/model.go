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
)

// Done reports whether the status is final.
func (s Status) Done() bool {
	switch s {
	case StatusSuccess, StatusFailure, StatusError, StatusCancelled, StatusSkipped:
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
}

// PlannedStep is one entry in the list of steps a runner reports after reading the pipeline file.
type PlannedStep struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	Status Status `json:"status"` // pending, or skipped when `when` did not match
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

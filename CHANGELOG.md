# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.2.0] - 2026-12-11

### Added

- **CD.** Steps can declare `environment:`; environments have their own secrets, approval rules (approvers, no-self-approval) and branch rules.
- Deploy builds run only one environment's steps for an already-tested commit, and wait as `blocked` (without holding a runner) when approval is needed.
- Promote and one-click rollback, deployment history and "live now" per environment, in the web UI (new Environments tab) and the CLI (`deploy`, `approve`, `decline`, `rollback`, `deployments`, `env`).
- `golaunch exec --deploy-to <env>`; without it, deploy steps are skipped locally.
- `production`, `prod` and `live` need approval until someone changes it, so a new pipeline can't deploy straight to production.
- Deploys report to GitHub under their own status (`golaunch/deploy-<env>`).

### Fixed

- `golaunch version` shows the real version when installed with `go install`.

## [0.1.0] - 2026-12-11

### Added

- `golaunch exec` runs `.golaunch.yml` locally in Docker, with services, secrets (masked in logs), `when` filters and `--json` events.
- `golaunch server`: web UI, REST API, GitHub OAuth login, webhooks, commit statuses, job queue, live logs (SSE), SQLite storage, encrypted secrets.
- `golaunch runner`: long-polls the server, runs several builds at once, cancels on request, cleans up after crashes.
- `golaunch init` writes a starter pipeline for Go, Node, Python, Rust and Docker projects.
- `golaunch lint` checks a pipeline without running it.
- Client commands `repo`, `build`, `secret` with `--json` output.
- JSON Schema for `.golaunch.yml`, `llms.txt`, an agent setup runbook, migration guides and a Claude Code skill.

# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- `golaunch exec` runs `.golaunch.yml` locally in Docker, with services, secrets (masked in logs), `when` filters and `--json` events.
- `golaunch server`: web UI, REST API, GitHub OAuth login, webhooks, commit statuses, job queue, live logs (SSE), SQLite storage, encrypted secrets.
- `golaunch runner`: long-polls the server, runs several builds at once, cancels on request, cleans up after crashes.
- `golaunch init` writes a starter pipeline for Go, Node, Python, Rust and Docker projects.
- `golaunch lint` checks a pipeline without running it.
- Client commands `repo`, `build`, `secret` with `--json` output.
- JSON Schema for `.golaunch.yml`, `llms.txt`, an agent setup runbook, migration guides and a Claude Code skill.

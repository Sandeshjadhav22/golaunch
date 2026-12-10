---
name: golaunch
description: Set up, run and debug golaunch CI/CD for a project. Use when the user wants CI for their repo with golaunch, asks to write or fix a .golaunch.yml, convert GitHub Actions/Jenkins/GitLab/Drone pipelines to golaunch, set up a golaunch server or runner, or find out why a golaunch build failed.
---

# golaunch

golaunch is an open source, self-hosted CI/CD tool: one Go binary, pipelines in `.golaunch.yml`, every step runs in a Docker container. Docs: https://github.com/Sandeshjadhav22/golaunch (start with `llms.txt`).

## Rules

- Use `--json` output and exit codes (0 ok, 1 failed/error, 2 usage) instead of parsing human text.
- Never print, log or commit secret values. Put them in `.env` (git-ignored) or `golaunch secret add` via stdin.
- Pin image tags (`node:24`, not `node`).
- Ask before: creating a GitHub OAuth app, exposing a port, `golaunch repo trust`, adding secrets.
- If a fix fails twice, stop and show the user the error.

## Write or fix a pipeline

1. `golaunch version` (if missing: `go install github.com/Sandeshjadhav22/golaunch/cmd/golaunch@latest` or a release download). Docker must run: `docker info`.
2. No `.golaunch.yml` yet: `golaunch init` (detects Go, Node, Python, Rust, Dockerfile). Existing CI files: convert using `docs/agents/migrate.md`.
3. Make the steps match how the project really builds and tests (README, Makefile, package.json scripts).
4. `golaunch lint --json`, fix every `problems` entry, consider `warnings`.
5. `golaunch exec --json` and read the events. On failure, look at `log` events for the failing `step`, fix, rerun with `--step <name>`. Pass secrets with `--secret NAME`.
6. Done when the last event is `{"event":"build_done","status":"success"}`.

Pipeline essentials:

```yaml
when: { event: [push, pull_request, manual] }   # optional
services:                                        # optional, reached by name
  - { name: postgres, image: postgres:18, env: { POSTGRES_PASSWORD: test } }
steps:                                           # run in order, share /workspace
  - name: test
    image: node:24
    env: { DATABASE_URL: "postgres://postgres:test@postgres:5432/postgres" }
    secrets: [NPM_TOKEN]                         # optional
    when: { branch: main }                       # optional
    run:
      - npm ci
      - npm test
```

Keys allowed: top level `when, env, steps, services`; step `name, image, run, env, secrets, when, docker`; service `name, image, env, command`. Built-in variables: `CI, CI_REPO, CI_BRANCH, CI_COMMIT_SHA, CI_EVENT, CI_BUILD_NUMBER, CI_PR_NUMBER, CI_TAG, CI_WORKSPACE` and more (`docs/pipeline.md`).

## Set up a team server

Follow `docs/agents/setup-runbook.md` step by step, checking each step before the next.

## Debug a failed server build

```shell
export GOLAUNCH_SERVER=<url> GOLAUNCH_TOKEN=<token>
golaunch build list  <owner>/<repo> --json
golaunch build info  <owner>/<repo> <n> --json     # failed step + exit code + build error
golaunch build logs  <owner>/<repo> <n> --json
```

Reproduce with `golaunch exec --step <step> --branch <branch> --event <event>`, fix, push, then `golaunch build start <owner>/<repo> --branch <branch> --wait --json`.

# AGENTS.md

Instructions for AI coding agents working **on the golaunch codebase**. (Setting golaunch up for a project instead? Read [`llms.txt`](llms.txt) and [`docs/agents/setup-runbook.md`](docs/agents/setup-runbook.md).)

## What this is

golaunch is a self-hosted CI/CD tool in Go: one binary with `server`, `runner`, `exec` and client commands. Go 1.26, standard library HTTP, SQLite through the pure-Go `modernc.org/sqlite` driver (no cgo), Docker through `github.com/moby/moby/client`. The web UI is plain JS/CSS with no build step, embedded with `go:embed`.

## Layout

| Path | What lives there |
| --- | --- |
| `cmd/golaunch/` | CLI entry point and commands (`exec`, `init`, `lint`, `server`, `runner`, `repo`, `build`, `secret`) |
| `pipeline/` | `.golaunch.yml` parsing, validation, warnings, `when` matching |
| `runner/` | Docker execution (`docker.go`, `execute.go`) and the agent that talks to a server (`agent.go`) |
| `server/` | HTTP handlers: API, auth, webhooks, runner protocol, SSE stream, deployments (`deploy.go`), embedded web UI (`server/web/`) |
| `store/` | SQLite schema (migrations in `store.go`) and queries |
| `github/` | GitHub OAuth, REST calls, webhook parsing |
| `seal/` | Encryption of secrets, cookie signing, token hashing |
| `scaffold/` | `golaunch init` project detection |
| `model/` | Types shared by server, runner and CLI (statuses, job, log line) |
| `schema/` | JSON Schema for `.golaunch.yml` |
| `docs/` | User and agent docs; `docs/agents/` is written for AI agents |

## Commands

```shell
make build        # bin/golaunch
make test         # go test ./...
make race         # go test -race ./...
make vet          # go vet + gofmt check
go run ./cmd/golaunch exec    # golaunch builds itself with .golaunch.yml
```

Before finishing a change: `make vet race` passes and `gofmt -l .` prints nothing.

## Conventions

- **Standard library first.** No web frameworks or ORMs. Add a dependency only when it saves real work, and say why.
- **SQLite runs with one connection** (`SetMaxOpenConns(1)`). Never keep a `*sql.Rows` open while running another query; that deadlocks. Schema changes are a **new** entry at the end of `migrations` in `store/store.go`; never edit an old one.
- **Statuses** are the `model.Status` constants. Don't write status strings by hand.
- **Which steps run** is decided in one place, `runner.PlanSteps` (normal vs deploy builds, environment rules, forks, `exec`). Change it there and extend `TestPlanSteps`. Protected-by-default names live in `model.ProtectedByDefault`, shared by server and runner.
- **Environment secrets** of protected environments must only be sent for approved deploy builds to that environment (`server.addEnvironments`). `TestDeployFlow` checks this.
- **Pipeline changes** must update, in the same change: `pipeline/pipeline.go`, `schema/golaunch.schema.json` (`TestSchemaMatchesStructs` fails otherwise), `docs/pipeline.md`, and `llms.txt` / `skills/golaunch/SKILL.md` if the key list changes.
- **CLI commands** that print data take `--json` and use exit codes 0/1/2. Update `docs/cli.md`.
- **API changes** update `docs/api.md`. The runner protocol (`/api/runner/*`) is internal, but a new server must keep working with the previous runner release.
- **Errors for users** say what to do next ("set GOLAUNCH_SERVER …"), not just what failed.
- **Comments** explain why, in plain English.
- **Web UI:** build DOM with the `h()` helper; never `innerHTML` with data. The CSP forbids inline scripts and styles.

## Security rules

- Secrets are only ever stored encrypted (`seal.Box`), masked in logs (`runner/execute.go` masker), and never sent for fork pull requests (`server/builds.go`).
- Compare tokens and signatures with constant-time functions.
- Anything that widens what a build can touch (like `docker: true`) must be opt-in per repository and admin-only.

## Testing

- Unit tests sit next to the code. `server/server_test.go` runs the full GitHub flow against a fake GitHub; extend it for new API behaviour.
- Docker-dependent behaviour is checked by hand with `golaunch exec` and a local server + runner. A quick end-to-end setup:

  ```shell
  # a git repo the runner can clone
  git daemon --export-all --base-path=/tmp/git --port=9418 /tmp/git &
  GOLAUNCH_ADMIN_TOKEN=local-admin-token-1234 ./bin/golaunch server &
  GOLAUNCH_SERVER=http://localhost:8080 GOLAUNCH_RUNNER_SECRET=$(cat golaunch-data/runner.secret) ./bin/golaunch runner &
  export GOLAUNCH_SERVER=http://localhost:8080 GOLAUNCH_TOKEN=local-admin-token-1234
  ./bin/golaunch repo add team/demo --url git://host.docker.internal:9418/demo.git
  ./bin/golaunch build start team/demo --wait
  ```

## Commits

[Conventional Commits](https://www.conventionalcommits.org/): `feat(runner): …`, `fix(server): …`, `docs: …`. One logical change per commit.

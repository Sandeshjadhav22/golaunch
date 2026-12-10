<p align="center">
  <img src="docs/logo.svg" width="150" alt="The golaunch gopher, in a captain's hat, waving from a launch boat">
</p>

<h1 align="center">golaunch</h1>

<p align="center">
  <b>CI/CD for small teams. One binary, your own servers, pipelines you can run on your laptop.</b><br>
  Open source and self-hosted. Built for people and their AI agents.
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#install">Install</a> ·
  <a href="#features">Features</a> ·
  <a href="#built-for-ai-agents">AI agents</a> ·
  <a href="#documentation">Docs</a> ·
  <a href="ROADMAP.md">Roadmap</a>
</p>

<p align="center">
  <a href="https://github.com/Sandeshjadhav22/golaunch/actions/workflows/test.yml"><img src="https://github.com/Sandeshjadhav22/golaunch/actions/workflows/test.yml/badge.svg" alt="Tests"></a>
  <a href="https://github.com/Sandeshjadhav22/golaunch/releases/latest"><img src="https://img.shields.io/github/v/release/Sandeshjadhav22/golaunch?label=release&color=4f46e5" alt="Release"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/Sandeshjadhav22/golaunch" alt="Go version"></a>
  <a href="https://goreportcard.com/report/github.com/Sandeshjadhav22/golaunch"><img src="https://goreportcard.com/badge/github.com/Sandeshjadhav22/golaunch" alt="Go Report Card"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache%202.0-blue.svg" alt="License: Apache 2.0"></a>
</p>

<p align="center">
  <img src="docs/demo.svg" alt="A terminal session: golaunch init writes a pipeline for a Node project, then golaunch exec runs it in Docker with a Postgres service, hides a secret as ********, skips a main-only step and reports Build passed">
</p>

## Why golaunch?

Small teams usually choose between **Jenkins** (powerful, but heavy and a lot of upkeep) and **hosted CI** (easy, but per-minute bills and your code on someone else's machines). golaunch sits in between.

- **One small binary.** Server, runner and CLI in one ~35 MB image. The server idles in tens of MB of RAM and starts in about a second. SQLite inside, nothing else to install.
- **Your machines.** Runners only make outbound calls, so they work behind a firewall or NAT. Your code and secrets stay with you.
- **Run CI before you push.** `golaunch exec` runs the exact same pipeline on your laptop. No more "push and pray".
- **Simple pipelines.** One short YAML file. Every step is a Docker image plus shell commands. No plugins to keep upgrading.
- **CI and CD in one place.** Environments, approvals, promote and one-click rollback, with a history of what's live where.
- **GitHub built in.** Log in with GitHub, activate a repo in one click, and get ✔/✘ on commits and pull requests.
- **Ready for AI agents.** `--json` on every command, a JSON Schema, `llms.txt` and a step-by-step setup runbook, so your coding agent can set it up for you.

## Quick start

### 1. Install

```shell
go install github.com/Sandeshjadhav22/golaunch/cmd/golaunch@latest     # or see "Install" below
```

### 2. Try a pipeline on your machine (needs Docker)

```shell
cd your-project
golaunch init        # writes .golaunch.yml for Go, Node, Python, Rust or Docker projects
golaunch lint        # checks it
golaunch exec        # runs it in Docker, just like the server will
```

### 3. Run it for your team

```shell
git clone https://github.com/Sandeshjadhav22/golaunch.git && cd golaunch
cp .env.example .env          # set GOLAUNCH_HOST, the secrets and your GitHub OAuth app
docker compose up -d          # starts the server and one runner
```

Open `GOLAUNCH_HOST`, log in with GitHub, press **Activate** on a repository, and push. Full guide: [docs/server.md](docs/server.md).

| Your situation | What to do |
| --- | --- |
| Just trying it | Steps 1 and 2. No server needed. |
| Code on GitHub | Step 3 with a [GitHub OAuth app](docs/server.md#connecting-github) |
| Code on GitLab, Gitea or elsewhere | Step 3 without GitHub; start builds from the UI, CLI or API ([how](docs/server.md#without-github)) |
| Moving from GitHub Actions, Jenkins, GitLab CI, Drone | [Migration guide](docs/agents/migrate.md) |
| Using an AI coding agent | Point it at [`llms.txt`](llms.txt) (see [below](#built-for-ai-agents)) |

## Install

| Method | Command |
| --- | --- |
| Go | `go install github.com/Sandeshjadhav22/golaunch/cmd/golaunch@latest` |
| Binary (Linux, macOS, Windows) | [Download a release](https://github.com/Sandeshjadhav22/golaunch/releases/latest) and put `golaunch` on your `PATH` |
| Docker | `docker run ghcr.io/sandeshjadhav22/golaunch:latest version` |
| From source | `git clone https://github.com/Sandeshjadhav22/golaunch.git && cd golaunch && make build` |

Builds run in **Docker**, so runners and `golaunch exec` need Docker Engine or Docker Desktop. The server doesn't.

## Your first pipeline

`.golaunch.yml` at the root of your repository:

```yaml
when:
  event: [push, pull_request]

services:
  - name: postgres                 # reachable from steps as postgres:5432
    image: postgres:18
    env:
      POSTGRES_PASSWORD: test

steps:
  - name: install
    image: node:24
    run:
      - npm ci

  - name: test
    image: node:24
    env:
      DATABASE_URL: postgres://postgres:test@postgres:5432/postgres
    run:
      - npm test

  - name: deploy-staging
    image: alpine:3.20
    environment: staging           # deploys by itself after tests pass
    secrets: [DEPLOY_TOKEN]        # masked as ******** in logs
    run:
      - ./scripts/deploy.sh staging

  - name: deploy-production
    image: alpine:3.20
    environment: production        # waits for someone to approve
    secrets: [DEPLOY_TOKEN]
    run:
      - ./scripts/deploy.sh production
```

Steps run top to bottom in one shared `/workspace` folder; the first failure stops the build. Steps with `environment:` are deploy steps: staging updates on its own, production waits for approval ([how deployments work](docs/deployments.md)). Every key is in the [pipeline reference](docs/pipeline.md), and there are more [examples](examples/).

## Everyday commands

| I want to… | Run |
| --- | --- |
| Create a pipeline for this project | `golaunch init` |
| Check my pipeline | `golaunch lint` |
| Run it locally | `golaunch exec` |
| Run one step with a secret | `golaunch exec --step test --secret API_KEY` |
| See what runs on `main` | `golaunch exec --branch main --event push` |
| Start the server | `golaunch server` |
| Add a build machine | `golaunch runner` |
| Start a build and wait for it | `golaunch build start myteam/app --wait` |
| Read a failed build's logs | `golaunch build logs myteam/app 42` |
| Add a secret | `golaunch secret add myteam/app DEPLOY_TOKEN` |
| Deploy build 42 to production | `golaunch deploy myteam/app 42 --to production` |
| Approve a waiting deploy | `golaunch approve myteam/app 57` |
| Undo the last production deploy | `golaunch rollback myteam/app --env production` |
| See what's live where | `golaunch env list myteam/app` |
| Get output a script can read | add `--json` to any of these |

Every command and flag is in the [CLI reference](docs/cli.md).

## Features

| Feature | Description |
| --- | --- |
| **Local runs** | `golaunch exec` runs the same pipeline as the server, with services and secrets. |
| **Live logs** | Watch every line as it happens in the web UI; replayed if you reload. |
| **GitHub integration** | OAuth login, one-click activation (webhook created for you), ✔/✘ commit statuses, pull requests. |
| **Safe secrets** | Encrypted with AES-256-GCM, masked in logs, only given to steps that ask, never to pull requests from forks. |
| **Services** | Postgres, Redis or any image next to your steps, reachable by name. |
| **Filters** | Run the pipeline or a step only for some branches (`release/*`) or events. `[skip ci]` in a commit message skips it. |
| **Many runners** | Add machines anytime; each can run several builds at once. Builds are handed out fairly, oldest first. |
| **Self-healing** | A crashed runner's builds are marked as errored after 90s; on restart it cleans up its leftover containers. |
| **Environments** | Staging, production or any name, each with its own secrets, branch rules and approvers. |
| **Approvals** | Protected environments wait for an approver; optionally forbid approving your own deploy. |
| **Promote & rollback** | Send what's on staging to production, or go back to any earlier deployment, in one click. Deploys skip the tests, so they're fast. |
| **Deployment history** | Who deployed which commit where, who approved it, and what's live now. |
| **Docker builds** | `docker: true` steps can build and push images, on repositories an admin trusts. |
| **Web UI, CLI, API** | Same features everywhere. The UI is built into the binary; the [REST API](docs/api.md) is plain JSON. |

## How it works

<p align="center">
  <img src="docs/architecture.svg" alt="Architecture: GitHub sends a webhook to the golaunch server; runners on your machines ask the server for work, run each step in Docker and stream logs back; the server sets the commit status on GitHub; browsers and the CLI talk to the server">
</p>

1. You push. GitHub sends a **webhook**; the server checks its signature and queues a build.
2. A free **runner** asks the server for work and gets the build.
3. The runner **clones** the commit into a fresh Docker volume, starts the **services**, and runs each **step** in its own container, streaming every log line back.
4. The server stores the result and sets ✔/✘ on the commit. Anyone watching sees it live.

| Part | What it is |
| --- | --- |
| **Server** | Web UI, REST API, webhooks, job queue, live logs. One process, one SQLite file. |
| **Runner** | A loop: ask for work → run in Docker → report back. Run as many as you like. |
| **CLI** | `golaunch exec`, `init`, `lint`, and commands that talk to the server. Same binary. |

## Built for AI agents

Most teams now set things up with a coding agent at their side. golaunch is designed so that an agent can install it, write pipelines and fix failing builds without guessing.

| For agents | What it gives them |
| --- | --- |
| [`llms.txt`](llms.txt) | A short map of every doc, the first thing to read |
| [Setup runbook](docs/agents/setup-runbook.md) | Team setup step by step, with a check after each step and a troubleshooting table |
| [Migration guide](docs/agents/migrate.md) | Mapping tables from GitHub Actions, Jenkins, GitLab CI and Drone/Woodpecker |
| [JSON Schema](schema/golaunch.schema.json) | Validate `.golaunch.yml` in editors and tools |
| `golaunch init` / `lint --json` / `exec --json` | Write a pipeline, check it, run it, read structured results |
| `--json` + exit codes `0` / `1` / `2` | Reliable output for every command |
| [Claude Code skill](skills/golaunch/SKILL.md) | Copy to `.claude/skills/golaunch/` in your project |
| [AGENTS.md](AGENTS.md) | For agents working on golaunch's own code |

> **Tip:** Ask your agent: *"Set up golaunch CI for this repository. Start by reading https://raw.githubusercontent.com/Sandeshjadhav22/golaunch/main/llms.txt"*

## How it compares

| | **golaunch** | Jenkins | GitHub Actions | Woodpecker / Drone |
| --- | --- | --- | --- | --- |
| Open source | ✅ Apache 2.0 | ✅ MIT | ❌ (runner only) | ✅ / partly |
| Self-hosted | ✅ built for it | ✅ | 🟡 runners only | ✅ |
| Install | ✅ one binary or `docker run` | ❌ Java + plugins | ✅ nothing (SaaS) | ✅ easy |
| Server memory | ✅ tens of MB | ❌ GBs | — | ✅ small |
| Pipeline format | ✅ short YAML | ❌ Groovy | ✅ YAML | ✅ YAML |
| Run the pipeline locally | ✅ `golaunch exec` | ❌ | 🟡 third-party | 🟡 basic |
| Agent-ready (`--json`, schema, runbook) | ✅ | ❌ | 🟡 | 🟡 |
| Plugins / marketplace | ❌ shell commands only | ✅ huge | ✅ huge | 🟡 some |
| Environments, approvals, rollback | ✅ built in | 🟡 plugins | ✅ (approvals for private repos need a paid plan) | 🟡 promotions |
| Matrix, caching, parallel steps | ❌ [planned](ROADMAP.md) | ✅ | ✅ | ✅ |
| macOS / Windows build machines | ❌ Linux containers | ✅ | ✅ | 🟡 |

Honest summary: if you need a huge plugin ecosystem or macOS builders today, use what you have. If you want simple, self-hosted CI you can understand in an afternoon, try golaunch.

## Roadmap

CD (environments, approvals, promote, rollback, history) shipped in v0.2. Next come caching, parallel steps and matrix builds, then an MCP server so agents can read failed builds and trigger deploys directly. See [ROADMAP.md](ROADMAP.md).

## Documentation

| Guide | Description |
| --- | --- |
| [Pipeline reference](docs/pipeline.md) | Every `.golaunch.yml` key, variables, secrets, limits |
| [Deployments](docs/deployments.md) | Environments, approvals, promote, rollback, history |
| [CLI reference](docs/cli.md) | Every command and flag, `--json` formats, exit codes |
| [Server and runners](docs/server.md) | Install, settings, GitHub app, HTTPS, backups |
| [REST API](docs/api.md) | Endpoints and the live log stream |
| [Security model](docs/security.md) | What's protected and what's up to you |
| [Agent setup runbook](docs/agents/setup-runbook.md) | Step-by-step setup with checks |
| [Migration guide](docs/agents/migrate.md) | From GitHub Actions, Jenkins, GitLab CI, Drone |

## Community

- **Found a bug or have an idea?** [Open an issue](https://github.com/Sandeshjadhav22/golaunch/issues/new/choose).
- **Want to help?** Start with [CONTRIBUTING.md](CONTRIBUTING.md). Docs and examples for more languages are great first contributions.
- **Security problem?** Report it privately, see [SECURITY.md](SECURITY.md).

## Credit & license

golaunch is licensed under the [Apache License 2.0](LICENSE).

The golaunch gopher is remixed from the original Go gopher by Renée French, licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

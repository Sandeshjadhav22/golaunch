> **Note:** these are the original design notes written before the first line of code (when the project was still called `ci`). They're kept for history; the docs in this folder describe how golaunch actually works.

# Open Source CI/CD in Go — MVP Sketch

> A self-hosted, open source CI/CD tool for small and medium teams.
> One binary, `docker run` to install, pipelines as a YAML file in the repo, every step runs in a container.
> Name TBD — called **`ci`** below.

---

## 1. What v1 must do (and nothing more)

**The one-line goal:** push code to GitHub → pipeline runs in Docker → you see live logs → GitHub shows ✅ or ❌.

### In v1

- Log in with GitHub
- Turn on a repo with one click (the CI adds the webhook itself)
- Read `.golaunch.yml` from the repo
- Run each step in a Docker container
- Live logs in the browser
- Report ✅ / ❌ back to GitHub (commit status on the PR)
- Secrets (e.g. `DOCKER_PASSWORD`), encrypted, hidden in logs
- Re-run and cancel buttons
- One or more runners (build machines)
- SQLite by default, Postgres optional

### Not in v1 (later)

- GitLab / Bitbucket / Gitea (GitHub only first)
- Mac / Windows builders (Linux + Docker only)
- Kubernetes runner
- Smart caching, test splitting
- Preview environments, deploy/rollback screen
- Teams, roles and permissions beyond "repo admins"
- Plugin marketplace

---

## 2. The big picture

There are only **3 pieces**:

| Piece | What it does | Where it runs |
|---|---|---|
| **Server** | Gets webhooks, stores everything, serves the web UI and API, hands jobs out | One small VM |
| **Runner** | Asks the server for work, runs steps in Docker, sends logs back | Any machine with Docker (can be many) |
| **CLI** | Run a pipeline locally, manage secrets, trigger builds | Developer laptop |

All three are written in Go. The server and runner can even be the **same binary** (`golaunch server`, `golaunch runner`, `golaunch exec`).

```
                    ┌──────────────┐
   git push ──────► │    GitHub    │
                    └──────┬───────┘
                           │ 1. webhook (push / PR)
                           ▼
┌───────────────────────────────────────────────────────┐
│                       SERVER                          │
│                                                       │
│  ┌───────────┐   ┌───────────┐   ┌────────────────┐   │
│  │ Webhook   │──►│ Pipeline  │──►│  Job queue     │   │
│  │ handler   │   │ parser    │   │  (in database) │   │
│  └───────────┘   └───────────┘   └───────┬────────┘   │
│                                          │            │
│  ┌───────────┐   ┌───────────┐           │            │
│  │ Web UI +  │◄──│ Log hub   │◄────┐     │            │
│  │ REST API  │   │ (live)    │     │     │            │
│  └───────────┘   └───────────┘     │     │            │
│                                    │     │            │
│  ┌──────────────────────────────┐  │     │            │
│  │ Database (SQLite / Postgres) │  │     │            │
│  └──────────────────────────────┘  │     │            │
└────────────────────────────────────┼─────┼────────────┘
                     3. stream logs  │     │ 2. "any work?" → job
                                     │     ▼
                          ┌──────────┴──────────┐
                          │       RUNNER        │
                          │  ┌───────────────┐  │
                          │  │ Docker:       │  │
                          │  │  step 1 ──►   │  │
                          │  │  step 2 ──►   │  │
                          │  │  step 3       │  │
                          │  └───────────────┘  │
                          └─────────────────────┘
```

**Key design choice:** the **runner calls the server**, never the other way round.
So runners can sit behind a firewall or on a laptop with no open ports.

---

## 3. The flow, step by step

### A. One-time setup

1. Admin runs the server: `docker run -p 8080:8080 ci/server`
2. Admin opens the UI → **"Log in with GitHub"** (OAuth)
3. Admin starts a runner on any Docker machine:
   `docker run -v /var/run/docker.sock:/var/run/docker.sock ci/runner --server https://ci.myteam.dev --token <runner-token>`
4. In the UI, admin clicks **"Activate"** on a repo → the server creates the GitHub webhook automatically

### B. Every push

```
Developer        GitHub          Server                 Runner            Docker
    │               │               │                      │                 │
    │── git push ──►│               │                      │                 │
    │               │── webhook ───►│                      │                 │
    │               │               │ check signature      │                 │
    │               │◄─ fetch ──────│ get .golaunch.yml          │                 │
    │               │               │ parse → steps        │                 │
    │               │               │ save build "pending" │                 │
    │               │◄─ status ─────│ "⏳ pending"         │                 │
    │               │               │                      │                 │
    │               │               │◄── any work? ────────│ (polling)       │
    │               │               │─── here's a job ────►│                 │
    │               │               │                      │── clone repo ──►│
    │               │               │                      │── run step 1 ──►│
    │               │               │◄── log lines ────────│◄── output ──────│
    │  (browser shows live logs)    │                      │── run step 2 ──►│
    │               │               │◄── step done ────────│                 │
    │               │               │◄── job finished ✅ ──│                 │
    │               │◄─ status ─────│ "✅ success"         │                 │
```

In plain words:

1. **Push** — developer pushes code or opens a PR.
2. **Webhook** — GitHub tells the server "something changed in repo X at commit Y."
3. **Check** — server verifies the webhook really came from GitHub (signature check).
4. **Read pipeline** — server downloads `.golaunch.yml` for that commit and turns it into a list of steps.
5. **Queue** — server saves a new build as `pending` and tells GitHub "⏳ running."
6. **Pick up** — a free runner asks "any work?" and gets the job (with the secrets it needs).
7. **Run** — runner clones the repo into a shared folder, then runs each step in its own container, one after another.
8. **Stream** — every log line goes to the server, which pushes it live to anyone watching in the browser.
9. **Finish** — runner reports pass or fail; server saves it and tells GitHub ✅ or ❌.
10. **Clean up** — runner deletes the containers and the folder, then asks for the next job.

---

## 4. The pipeline file (`.golaunch.yml`)

Kept small on purpose. If it fits on one screen, people will understand it.

```yaml
# .golaunch.yml
when:
  branch: [main]
  event: [push, pull_request]

steps:
  - name: install
    image: node:24
    run:
      - npm ci

  - name: test
    image: node:24
    run:
      - npm test

  - name: build-image
    image: docker:27
    secrets: [DOCKER_PASSWORD]
    when:
      branch: main            # only on main, not on PRs
    run:
      - echo "$DOCKER_PASSWORD" | docker login -u myteam --password-stdin
      - docker build -t myteam/app:$CI_COMMIT_SHA .
      - docker push myteam/app:$CI_COMMIT_SHA

services:                     # extra containers the steps can reach
  - name: postgres
    image: postgres:18
    env:
      POSTGRES_PASSWORD: test
```

Rules for v1:

- Steps run **top to bottom**; the first failure stops the build.
- All steps share one working folder (`/workspace`) with the code in it.
- The CI sets built-in variables: `CI_COMMIT_SHA`, `CI_BRANCH`, `CI_EVENT`, `CI_BUILD_NUMBER`, `CI_REPO`.
- `services` start before the first step and stop at the end.

---

## 5. Inside the server

```
server/
 ├── webhook      receives GitHub events, checks the signature
 ├── pipeline     reads .golaunch.yml, validates it, turns it into steps
 ├── queue        hands jobs to runners (just a table in the database)
 ├── runners      runner registration, heartbeats, "any work?" endpoint
 ├── logs         collects log lines, pushes them live to browsers
 ├── secrets      encrypts and decrypts secrets
 ├── github       OAuth login, webhooks, commit statuses
 ├── api          REST API used by the UI and the CLI
 └── ui           built web app, embedded inside the Go binary
```

### Data (database tables)

| Table | What's in it |
|---|---|
| `users` | GitHub ID, name, token (encrypted) |
| `repos` | GitHub repo, active yes/no, webhook secret |
| `builds` | repo, number, commit, branch, event, status, start/end time |
| `steps` | build, name, image, status, exit code, start/end time |
| `logs` | step, log lines (or a file path if big) |
| `secrets` | repo, name, encrypted value |
| `runners` | name, token hash, last seen, busy yes/no |

Build / step status: `pending → running → success | failure | cancelled | error`

### How the queue works (no Redis needed)

- A new job = a row in `builds` with status `pending`.
- A runner asks "any work?" → the server picks the oldest `pending` build, marks it `running` and assigns it to that runner, **in one database transaction** so two runners never get the same job.
- The runner sends a heartbeat every few seconds. If it goes quiet for too long, the server marks the build `error` (the runner probably crashed).

### Live logs

- Runner → server: sends log lines in small batches over HTTP.
- Server → browser: **Server-Sent Events (SSE)**, a simple one-way live stream that browsers support natively.
- Lines are kept in memory while the step runs, then saved to the database or disk when it ends.

### Secrets

- Stored **encrypted** (AES-GCM) with a key the admin sets via an environment variable.
- Only sent to the runner for steps that list them under `secrets:`.
- **Masked** in logs: any secret value that shows up in output becomes `********`.
- **Never** given to pull requests from forks (otherwise anyone could open a PR and print your secrets).

---

## 6. Inside the runner

The runner is a simple loop:

```
forever:
    job = ask server "any work?"      (wait a bit if none)
    if no job: continue

    make a temp folder and a Docker network for this build
    start service containers (postgres, redis, ...)
    clone the repo at the commit into the folder

    for each step:
        start a container from step.image
        mount the folder at /workspace
        set env vars + the secrets this step asked for
        run the commands
        stream output to the server line by line
        if exit code != 0: mark failed, stop

    report the result to the server
    remove containers, network and folder
```

- It talks to Docker through the **Docker Engine API** (official Go SDK).
- It can run **N jobs at the same time** (setting: `--max-jobs 2`), one goroutine each.
- **Cancel:** the server tells the runner (in the reply to its next heartbeat) and the runner stops the containers.

---

## 7. The CLI

```bash
golaunch exec                     # run .golaunch.yml on your laptop, same as the server would
golaunch exec --step test         # run just one step
golaunch secret add DOCKER_PASSWORD --repo myteam/app
golaunch build list --repo myteam/app
golaunch build restart 42 --repo myteam/app
```

`golaunch exec` reuses the **same runner code**, just reading the file from disk instead of getting a job from the server.
That's the "test your CI before you push" feature, almost for free.

---

## 8. Tech choices (keep them boring)

| Need | Choice | Why |
|---|---|---|
| Language | Go | One binary, low memory, great for concurrency |
| HTTP | Go standard library (`net/http`), maybe a small router | Fewer dependencies |
| Database | SQLite (default), Postgres (option) | SQLite = zero setup for small teams |
| Containers | Docker Engine API | Every team already has Docker |
| Live logs | Server-Sent Events | Simpler than WebSockets, enough for one-way logs |
| UI | Small SPA (e.g. React or Svelte) built and embedded in the binary | Still one file to ship |
| Auth | GitHub OAuth | Teams already have GitHub accounts |
| Config | Environment variables | Easy with Docker |
| License | Apache 2.0 | Most adoption; never change it later |

---

## 9. Repo layout

```
ci/
├── cmd/
│   └── ci/              main.go → `golaunch server`, `golaunch runner`, `golaunch exec`
├── server/              webhook, api, queue, logs, secrets, github
├── runner/              job loop + Docker execution (also used by `golaunch exec`)
├── pipeline/            .golaunch.yml parsing and validation (shared)
├── store/               database code (SQLite + Postgres)
├── web/                 UI source, built into server at compile time
├── docs/                install guide, .golaunch.yml reference
├── examples/            sample .golaunch.yml for Node, Go, Python, Docker
├── Dockerfile
├── LICENSE              Apache 2.0
├── CONTRIBUTING.md
└── README.md            "docker run ... and you're done"
```

---

## 10. Build order (milestones)

| # | Milestone | You can… |
|---|---|---|
| 1 | **`golaunch exec`** | run a `.golaunch.yml` locally in Docker, with logs in the terminal |
| 2 | **Server + runner** | trigger a build with an API call, the runner runs it, logs saved |
| 3 | **GitHub** | push → webhook → build → ✅/❌ on the PR |
| 4 | **Web UI** | log in, list repos/builds, watch live logs, re-run, cancel |
| 5 | **Secrets + services** | push Docker images, run tests against Postgres |
| 6 | **Polish + release** | install docs, examples, Docker images, v0.1 on GitHub |

Starting with `golaunch exec` is deliberate: it builds the hardest part (running steps in Docker) first, with no server, and it's already useful by itself.

---

## 11. After v1 (ideas, in rough order)

1. **Caching** — keep `node_modules`, Go modules and similar between builds
2. **Parallel steps** — `depends_on:` so steps can run side by side
3. **More git hosts** — Gitea/Forgejo, GitLab
4. **Matrix builds** — test on Node 20, 22 and 24 in one go
5. **Deploy screen** — environments, one-click deploy, rollback
6. **Preview environments** per PR
7. **Kubernetes runner**
8. **Hosted version** — how the project can pay for itself

---

## 12. How it compares

> Your CI is a **plan**, not a product yet, so its column shows **targets**.
> It won't beat Jenkins and GitHub Actions at everything. The goal is to win clearly in a few places.

### Features

| | **Your CI (planned)** | **Jenkins** | **GitHub Actions** | **GitLab CI** | **Woodpecker / Drone** | **CircleCI** |
|---|---|---|---|---|---|---|
| **Open source** | ✅ Yes (Apache 2.0) | ✅ Yes (MIT) | ❌ No (only the runner) | 🟡 Core yes, extras paid | ✅ Woodpecker yes; Drone now owned by Harness | ❌ No |
| **Self-host** | ✅ Built for it | ✅ Yes | 🟡 Runners only; GitHub runs the brain | ✅ Yes, but heavy | ✅ Yes | 🟡 Paid server edition |
| **Install effort** | ✅ One `docker run` | ❌ Java + plugins + setup | ✅ Nothing (if on GitHub) | ❌ Big install | ✅ Easy | ✅ Nothing (SaaS) |
| **Pipeline file** | ✅ Short YAML | ❌ Groovy (Jenkinsfile) | ✅ YAML | ✅ YAML | ✅ YAML | ✅ YAML |
| **Steps run in containers** | ✅ Always | 🟡 Optional, via plugins | 🟡 Optional | ✅ Usually | ✅ Always | ✅ Usually |
| **Run pipeline locally** | ✅ `golaunch exec`, same code as server | ❌ No | 🟡 Third-party tools only | 🟡 Limited | 🟡 Basic | 🟡 Limited CLI |
| **Plugins / integrations** | ❌ Few at first | ✅ Huge (~1,800) | ✅ Huge marketplace | ✅ Lots built in | 🟡 Some | ✅ Good |
| **Maintenance** | ✅ Little (one binary) | ❌ A lot (plugin upgrades break) | ✅ None | 🟡 Medium | ✅ Little | ✅ None |
| **Cost** | ✅ Free; you pay for your server | ✅ Free; admin time costs | 🟡 Free minutes, then per minute | 🟡 Free tier, paid plans | ✅ Free | ❌ Pay per usage |
| **Data stays on your machines** | ✅ Yes | ✅ Yes | ❌ Goes through GitHub | ✅ If self-hosted | ✅ Yes | ❌ No (unless paid server) |
| **Other git hosts** | ❌ GitHub only in v1 | ✅ All | ❌ GitHub only | ❌ GitLab only | ✅ Several | 🟡 GitHub, Bitbucket, GitLab |
| **Mac / Windows builds** | ❌ Not in v1 | ✅ Yes | ✅ Yes | ✅ Yes | 🟡 Limited | ✅ Yes |
| **Maturity / community** | ❌ Brand new | ✅ 15+ years, huge | ✅ Very mature, huge | ✅ Mature, big | 🟡 Medium, small | ✅ Mature, big |

### Performance

> **Important:** most of a build's time is **your own work** (installing packages, compiling, running tests)
> and **the machine it runs on**. The CI tool mostly adds **overhead around it**: waiting in the queue,
> starting containers and restoring caches. Go makes the **server** light and fast; it doesn't make
> `npm test` faster.
>
> Numbers below are **rough, typical figures** from common setups, not benchmarks. Measure your own before quoting them.

| | **Your CI (target)** | **Jenkins** | **GitHub Actions** | **GitLab CI (self-hosted)** | **Woodpecker** | **CircleCI** |
|---|---|---|---|---|---|---|
| **Server memory (idle)** | ✅ < 100 MB | ❌ ~1–4 GB (JVM) | — (GitHub runs it) | ❌ 4–8 GB+ (whole GitLab) | ✅ ~50–100 MB | — (they run it) |
| **Server start time** | ✅ ~1 second | ❌ 30 s – minutes (more plugins = slower) | — | ❌ Minutes | ✅ ~1 second | — |
| **Smallest server that works** | ✅ $5–10 VM, Raspberry Pi | 🟡 2 GB+ VM | — | ❌ 4 CPU / 8 GB VM | ✅ $5–10 VM | — |
| **Push → build starts** | ✅ ~1–5 s (your runners, idle) | ✅ Seconds (agents ready) | 🟡 Seconds – minute+ (shared runners, busy times) | ✅ Seconds | ✅ ~1–5 s | ✅ Seconds |
| **Step startup overhead** | ✅ Container start (~1 s if image cached) | 🟡 Depends on agent setup | 🟡 Fresh VM each job; setup actions add time | ✅ Container start | ✅ Container start | ✅ Container start |
| **Image / dependency caching** | 🟡 Runner keeps images; dependency cache after v1 | 🟡 Plugins, manual setup | 🟡 `actions/cache`; fresh VM every time | ✅ Built in | 🟡 Basic / plugins | ✅ Built in, good |
| **Live log delay** | ✅ Near real time (SSE) | 🟡 Polling, can lag | ✅ Near real time | ✅ Near real time | ✅ Near real time | ✅ Near real time |
| **Build machine power** | ✅ Whatever you own | ✅ Whatever you own | 🟡 Small by default; bigger costs more | ✅ Whatever you own | ✅ Whatever you own | 🟡 Pay for bigger |
| **Many builds at once** | ✅ Add runners; goroutines per job | 🟡 Add agents; server can get slow | ✅ Scales for you (within plan limits) | ✅ Add runners | ✅ Add agents | ✅ Scales (within plan) |
| **Server under heavy load** | ✅ Light per job (goal) | ❌ Known to slow down with many jobs/plugins | — | 🟡 Heavy but OK with big VM | ✅ Light | — |

### Where performance really comes from

| What makes builds fast | Who controls it |
|---|---|
| A strong build machine (CPU, RAM, SSD) | **You**, with any self-hosted CI. GitHub/CircleCI charge for bigger machines |
| Docker images already on the runner | **Self-hosted** wins: images stay between builds. Hosted runners often start fresh |
| Caching `node_modules`, Go modules, etc. | Every tool; this is the **#1 speed win** and planned right after v1 |
| Running independent steps in parallel | Planned after v1 (`depends_on:`) |
| Not waiting in a queue | **Self-hosted** wins when you have enough runners |
| A light, quick server | **Go tools** (your CI, Woodpecker) beat Jenkins and GitLab clearly |

**Performance pitch in one line:** a tiny, instant-start server, builds that start in seconds on
your own (warm) machines, and images that stay cached. You get **faster feedback for less money**,
not magic speed-ups to the build itself.

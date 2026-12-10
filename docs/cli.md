# CLI reference

`golaunch` is one binary with several commands.

```text
golaunch init      Write a starter .golaunch.yml for the project in this folder
golaunch lint      Check .golaunch.yml without running it
golaunch exec      Run .golaunch.yml on this machine in Docker
golaunch server    Start the CI server (web UI, API, webhooks)
golaunch runner    Start a runner that takes jobs from a server
golaunch repo      List and add repositories on a server
golaunch build     List, start, restart and cancel builds
golaunch secret    Manage a repository's secrets
golaunch deploy    Deploy or promote a build to an environment
golaunch approve   Approve a deploy that is waiting
golaunch decline   Decline a deploy that is waiting
golaunch rollback  Go back to an earlier deployment
golaunch deployments  Show deployment history
golaunch env       List and configure environments and their secrets
golaunch version   Print the version
```

**Machine-readable output.** Every command that prints data takes `--json`. `exec --json` prints one JSON object per line as the build runs.

**Exit codes.**

| Code | Meaning |
| --- | --- |
| `0` | Success (for builds: passed or skipped) |
| `1` | The build failed, the pipeline is invalid, or the command hit an error |
| `2` | Wrong usage (unknown command, missing argument) |

## Local commands (no server needed)

### `golaunch init`

Looks at the current folder and writes a starter `.golaunch.yml`.

| Finds | Writes steps for |
| --- | --- |
| `go.mod` | `go vet`, `go test`, `go build` using the Go version in `go.mod` |
| `package.json` | install + the `lint`, `test`, `build` scripts that exist; picks npm, pnpm or yarn from the lockfile and Node from `.nvmrc` |
| `requirements.txt` / `pyproject.toml` | `pip install` + `pytest` |
| `Cargo.toml` | `cargo test`, `cargo build --release` |
| `Dockerfile` only | `docker build` (needs a trusted repository) |
| nothing known | a hello-world step to edit |

| Flag | Meaning |
| --- | --- |
| `--force` | Replace an existing `.golaunch.yml` |
| `--stdout` | Print the pipeline, write nothing |
| `--json` | Print `{kind, detected, pipeline, notes}`, write nothing |

### `golaunch lint`

Checks a pipeline without Docker. Prints the steps and warnings (for example images without a tag).

| Flag | Default | Meaning |
| --- | --- | --- |
| `--file` | `.golaunch.yml` | File to check |
| `--json` | | Print `{file, valid, problems[], warnings[], steps[], services[]}` |

### `golaunch exec`

Runs the pipeline in the current folder with Docker, like the server would. The folder is mounted into every step at `/workspace`, **so steps can change your files**.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--file` | `.golaunch.yml` | Pipeline to run |
| `--step` | | Run only this step (others are skipped; services still start) |
| `--branch` | current git branch | Branch to pretend we're on (affects `when`) |
| `--event` | `push` | Event to pretend triggered the build |
| `--secret` | | `NAME=value`, or `NAME` to read from your environment. Repeatable. |
| `--env` | | Extra variable `KEY=value`. Repeatable. |
| `--timeout` | `60m` | Stop after this long |
| `--deploy-to` | | Run only the steps with this `environment:`, like a deploy build. Without it, deploy steps are skipped locally. |
| `--json` | | One JSON event per line (see below) |

`exec --json` events, one per line:

```json
{"event":"plan","steps":[{"name":"services","image":"","status":"pending"},{"name":"test","image":"node:24","status":"pending"}]}
{"event":"step_started","step":1}
{"event":"log","step":1,"text":"+ npm test"}
{"event":"step_done","step":1,"status":"success","exit_code":0,"error":""}
{"event":"build_done","status":"success","error":"","duration_ms":12400}
```

`step` is the index into the latest `plan`. Every event also has a `time` field.

## Running the CI

### `golaunch server`

Configured with environment variables; see [server.md](server.md).

### `golaunch runner`

| Flag | Environment variable | Default | Meaning |
| --- | --- | --- | --- |
| `--server` | `GOLAUNCH_SERVER` | | Server URL |
| | `GOLAUNCH_RUNNER_SECRET` | | Shared runner secret (required) |
| `--name` | `GOLAUNCH_RUNNER_NAME` | hostname | Name shown in the UI. Must be unique per runner. |
| `--max-jobs` | `GOLAUNCH_RUNNER_MAX_JOBS` | `1` | Builds to run at the same time |
| | `GOLAUNCH_CLONE_IMAGE` | `alpine/git:latest` | Image used to clone repositories |
| | `GOLAUNCH_DOCKER_SOCKET_SOURCE` | `/var/run/docker.sock` | Socket path mounted into `docker: true` steps |

On start, the runner removes containers, networks and volumes that an earlier run with the same name left behind (for example after a crash).

## Talking to a server

These commands need two variables:

```shell
export GOLAUNCH_SERVER=https://ci.example.com
export GOLAUNCH_TOKEN=gl_…        # web UI → Settings → API tokens (or the admin token)
```

### `golaunch repo`

```shell
golaunch repo list
golaunch repo add myteam/app                                   # activate a GitHub repo (creates the webhook)
golaunch repo add myteam/app --url https://git.example.com/app.git --branch main   # any git repo (admins)
golaunch repo trust myteam/app            # allow docker: true steps (admins); --off to undo
golaunch repo remove myteam/app           # deletes the webhook, builds, logs and secrets
```

### `golaunch build`

```shell
golaunch build list    myteam/app
golaunch build start   myteam/app --branch main --wait     # --wait exits 1 if the build fails
golaunch build info    myteam/app 42
golaunch build logs    myteam/app 42
golaunch build restart myteam/app 42
golaunch build cancel  myteam/app 42
```

### `golaunch secret`

```shell
golaunch secret list myteam/app
golaunch secret add  myteam/app DOCKER_PASSWORD            # prompts, or reads stdin when piped
echo -n "$VALUE" | golaunch secret add myteam/app DOCKER_PASSWORD
golaunch secret rm   myteam/app DOCKER_PASSWORD
```

Avoid `--value` on shared machines: it ends up in your shell history.

### Deployments

See [deployments.md](deployments.md) for how environments work.

```shell
golaunch deploy      myteam/app 42 --to production [--wait]   # deploy or promote build #42's commit
golaunch deploy      myteam/app --to staging                  # newest green build of the environment's branch
golaunch approve     myteam/app 57
golaunch decline     myteam/app 57
golaunch rollback    myteam/app --env production [--to <deployment id>] [--wait]
golaunch deployments myteam/app [--env production]

golaunch env list    myteam/app
golaunch env set     myteam/app production --require-approval=true --approvers alice,bob --branches main --self-approval=false
golaunch env secret  add|list|rm myteam/app production DEPLOY_KEY
```

`--wait` keeps waiting while a deploy is `blocked` and exits `1` if it fails or is declined.

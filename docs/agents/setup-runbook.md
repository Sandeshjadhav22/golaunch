# Runbook: set up golaunch for a team

**Audience:** an AI coding agent (Claude Code, Codex, Cursor, Copilot, …) helping a small or medium team adopt golaunch, or a person who likes checklists.
**Goal:** pushes and pull requests are built and tested by golaunch, with ✔/✘ on GitHub, in under an hour.

Every step has a **check**. Don't move on until the check passes. Commands are copy-pasteable; replace `<…>` placeholders.

## Ground rules for agents

- **Ask the user before:** creating a GitHub OAuth app (they do it in the browser), opening a port to the internet, marking a repository as trusted, or adding secrets.
- **Never print, log or commit secret values** (`GOLAUNCH_SECRET_KEY`, runner secret, admin token, OAuth client secret, repository secrets). Write them to `.env` (git-ignored) or the user's secret store and refer to them by name.
- **Prefer machine-readable output:** `golaunch lint --json`, `golaunch exec --json`, `golaunch build info … --json`. Exit code `0` = success, `1` = failed build or error, `2` = wrong usage.
- **Pin image tags** in pipelines you write (`node:24`, not `node`).
- If a check fails twice, stop and show the user the exact error and what you tried.

## Step 0: Ask these questions

| Question | Why it matters | Default if the user doesn't care |
| --- | --- | --- |
| Is the code on GitHub (github.com or Enterprise)? | Webhooks, login and ✔/✘ statuses need GitHub. Other git hosts work with manual/API-started builds. | GitHub |
| Where will the server run? A laptop (try-out) or a server/VM? | A try-out needs no public URL. | Try locally first (Path A), then a VM |
| Is there a public HTTPS URL for the server, or can we use a tunnel? | GitHub must reach `GOLAUNCH_HOST` to send webhooks. | A Caddy/nginx reverse proxy on a VM |
| How many build machines? | One runner per machine; `--max-jobs` builds each. | The server machine also runs one runner |
| Do builds need `docker build` / `docker push`? | Needs `docker: true` and a **trusted** repository. | No |

## Path A: try it locally (5 minutes, no server)

**A1. Check Docker.**

```shell
docker info --format '{{.ServerVersion}}'
```

Check: prints a version. If not, the user must install/start Docker Desktop or Docker Engine.

**A2. Install the binary** (pick one).

```shell
go install github.com/Sandeshjadhav22/golaunch/cmd/golaunch@latest     # needs Go
# or: download the archive for your OS from https://github.com/Sandeshjadhav22/golaunch/releases and put golaunch on PATH
```

Check: `golaunch version` prints `golaunch v…`.

**A3. Create a pipeline in the project folder.**

```shell
cd <project>
golaunch init            # writes .golaunch.yml based on go.mod / package.json / requirements.txt / Cargo.toml / Dockerfile
golaunch lint --json     # "valid": true
```

Check: `valid` is `true`. Read `warnings` and fix what makes sense. Open `.golaunch.yml` and adjust the commands to what the project really uses (look at the README, `Makefile`, `package.json` scripts, existing CI files). If the project already has CI, see [migrate.md](migrate.md).

**A4. Run it.**

```shell
golaunch exec --json > /tmp/golaunch-run.jsonl; echo "exit=$?"
```

Check: `exit=0`, and the last line has `"event":"build_done","status":"success"`. If a step fails, read its `log` events (`"step": <n>`), fix the pipeline or the code, and run again. Use `--step <name>` to rerun one step. Secrets: `--secret NAME=value`.

Path A is done when `golaunch exec` passes. Commit `.golaunch.yml`.

## Path B: team server with GitHub

**B1. Pick the machine and URL.** You need `GOLAUNCH_HOST`, e.g. `https://ci.example.com`, reachable by browsers, runners and GitHub.

**B2. Generate secrets** (store them; never print them back to the chat):

```shell
umask 077
cat > .env <<EOF
GOLAUNCH_HOST=https://ci.example.com
GOLAUNCH_SECRET_KEY=$(openssl rand -hex 32)
GOLAUNCH_RUNNER_SECRET=$(openssl rand -hex 32)
GOLAUNCH_ADMIN_TOKEN=$(openssl rand -hex 24)
GOLAUNCH_ADMINS=<github-login-of-the-admin>
GOLAUNCH_ALLOWED_USERS=<comma-separated teammates>
GOLAUNCH_GITHUB_CLIENT_ID=
GOLAUNCH_GITHUB_CLIENT_SECRET=
EOF
```

Tell the user that `GOLAUNCH_SECRET_KEY` must never change and should be saved in their password manager.

**B3. Create the GitHub OAuth app (the user does this in the browser).** Give them these exact values:

- Where: GitHub → **Settings → Developer settings → OAuth Apps → New OAuth App** (or the organization's settings)
- **Homepage URL:** `<GOLAUNCH_HOST>`
- **Authorization callback URL:** `<GOLAUNCH_HOST>/login/github/callback`

Ask them to paste the **Client ID** and generate a **Client secret** into `.env` themselves (or give it to you to write, without echoing it).

**B4. Start the server and one runner.**

```shell
git clone https://github.com/Sandeshjadhav22/golaunch.git /opt/golaunch && cd /opt/golaunch
cp /path/to/.env .env
docker compose up -d
```

If `docker compose` can't pull `ghcr.io/sandeshjadhav22/golaunch`, build it: `docker compose build`.

Check:

```shell
curl -fsS <GOLAUNCH_HOST>/healthz                       # ok
docker compose logs server | grep "server started"
docker compose logs runner | grep "runner started"
```

**B5. HTTPS.** If the server isn't behind HTTPS yet, add a reverse proxy (Caddy example in [server.md](../server.md#behind-a-reverse-proxy)). Check: `curl -fsS https://<host>/healthz` prints `ok`.

**B6. Log in and activate the repository.** The user opens `GOLAUNCH_HOST`, clicks **Log in with GitHub**, then **Add repository → Activate** on their repo. Or, with the admin token:

```shell
export GOLAUNCH_SERVER=<GOLAUNCH_HOST> GOLAUNCH_TOKEN=<admin token>
golaunch repo list --json
```

Activation through the CLI needs a GitHub-logged-in user's token, so the browser route is simplest. Check: `golaunch repo list --json` shows the repository with `"forge": "github"`.

**B7. Add secrets the pipeline needs** (only names listed under `secrets:` in `.golaunch.yml`):

```shell
printf '%s' "$VALUE_FROM_USER" | golaunch secret add <owner>/<repo> <NAME>
golaunch secret list <owner>/<repo> --json
```

**B8. First build.** Commit `.golaunch.yml` and push (or `golaunch build start <owner>/<repo> --wait --json`).

Check: `golaunch build list <owner>/<repo> --json` shows the build `success`, and the commit on GitHub shows a ✔ named `golaunch`.

**B9. Optional: more runners.** On each extra machine:

```shell
docker run -d --name golaunch-runner --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -e GOLAUNCH_SERVER=<GOLAUNCH_HOST> -e GOLAUNCH_RUNNER_SECRET=<runner secret> \
  -e GOLAUNCH_RUNNER_NAME=<unique-name> -e GOLAUNCH_RUNNER_MAX_JOBS=2 \
  ghcr.io/sandeshjadhav22/golaunch:latest runner
```

Check: web UI → **Settings → Runners** shows it online.

**B10. Optional: Docker builds.** If a step uses `docker: true`, an admin runs `golaunch repo trust <owner>/<repo>` after the user agrees (it gives that repository's builds root on the runners).

**B11. Optional: deployments.** If the team wants CD, add `environment: staging` / `environment: production` to the deploy steps, then (after the user agrees on who approves):

```shell
golaunch env set <owner>/<repo> staging --branches main
golaunch env set <owner>/<repo> production --require-approval=true --branches main --approvers <logins>
printf '%s' "$VALUE_FROM_USER" | golaunch env secret add <owner>/<repo> production <NAME>
```

Check: after a push to `main`, `golaunch env list <owner>/<repo>` shows staging live at the new commit and production unchanged. Deploy with `golaunch deploy <owner>/<repo> <build> --to production --wait --json`; someone runs `golaunch approve`. Guide: [deployments.md](../deployments.md).

## Path C: without GitHub (GitLab, Gitea, self-hosted git)

Same as Path B without B3 and B6. Add the repository by URL and start builds from the UI, CLI or API (for example from your git host's own webhook or a cron job):

```shell
golaunch repo add <team>/<app> --url https://git.example.com/team/app.git --branch main
golaunch build start <team>/<app> --branch main --wait --json
```

The repository must be cloneable without credentials for now.

## Debugging a failed build

```shell
golaunch build info <owner>/<repo> <number> --json    # which step failed, exit code, build error
golaunch build logs <owner>/<repo> <number> --json    # every step's lines
```

Then reproduce locally with `golaunch exec --step <failed step>` (add `--branch`/`--event` to match), fix, push.

## Troubleshooting

| Symptom | Likely cause | Fix |
| --- | --- | --- |
| `docker is not reachable` | Docker isn't running, or the user can't access the socket | Start Docker; on Linux add the user to the `docker` group |
| `invalid .golaunch.yml: … field … not found` | Typo or unsupported key | `golaunch lint`; see [pipeline.md](../pipeline.md) |
| Build stays `pending` | No runner connected | Check runner logs; **Settings → Runners**; same `GOLAUNCH_RUNNER_SECRET` on both sides |
| Runner logs `rejected the runner secret` | Secrets differ | Copy the server's runner secret (Settings, or `runner.secret` in the data folder) |
| Push doesn't start a build | GitHub can't reach the server, or the repository isn't activated | GitHub repo → Settings → Webhooks → Recent deliveries; fix `GOLAUNCH_HOST`/HTTPS |
| Webhook delivery shows `401 bad signature` | Webhook was edited or re-created by hand | Remove and re-activate the repository |
| Login says `not allowed to use this server` | Login not in `GOLAUNCH_ADMINS`/`GOLAUNCH_ALLOWED_USERS` | Add it and restart the server |
| GitHub login redirects to an error | Callback URL mismatch | OAuth app callback must be exactly `<GOLAUNCH_HOST>/login/github/callback` |
| `could not clone the repository` | Private repo without credentials (plain git), or wrong URL | Use a GitHub repository, or a public clone URL |
| Build `skipped` | Top-level `when` doesn't match the branch/event | Adjust `when`, or start a `manual` build |
| Step fails with `docker: true is not allowed` | Repository not trusted | `golaunch repo trust <repo>` (admins, after the user agrees) |
| Service not reachable | Service not ready yet, or wrong host name | Use the service `name` as host; wait in the step (`until …; do sleep 1; done`) |
| Build `error: the runner stopped responding` | Runner crashed or lost network for 90s | Restart the runner; it cleans up after itself; restart the build |
| Secrets show up empty in a PR build | PR from a fork | Expected: forks never get secrets |
| Deploy step `skipped: production needs approval` | Protected environment | Expected. `golaunch deploy <repo> <build> --to production`, then approve |
| Deploy stays `blocked` | Waiting for approval | `golaunch approve <repo> <n>` by an allowed approver (not the starter if self-approval is off) |
| `only deploys from main` | Environment branch rule | Deploy a build from an allowed branch, or change `--branches` |
| `there is no earlier successful deployment to roll back to` | Only one good deployment so far | Nothing to roll back to yet |

## Facts to keep handy

| Thing | Value |
| --- | --- |
| Pipeline file | `.golaunch.yml` at the repository root |
| Schema | `schema/golaunch.schema.json` |
| Webhook URL (created automatically) | `<GOLAUNCH_HOST>/hook/github` |
| OAuth callback | `<GOLAUNCH_HOST>/login/github/callback` |
| Health check | `GET /healthz` → `ok` |
| Data folder | `GOLAUNCH_DATA_DIR` (`/data` in the image): `golaunch.db`, `secret.key`, `runner.secret` |
| Client variables | `GOLAUNCH_SERVER`, `GOLAUNCH_TOKEN` |
| Runner variables | `GOLAUNCH_SERVER`, `GOLAUNCH_RUNNER_SECRET`, `GOLAUNCH_RUNNER_NAME`, `GOLAUNCH_RUNNER_MAX_JOBS` |
| Image | `ghcr.io/sandeshjadhav22/golaunch:latest` (`server` or `runner` as the command) |

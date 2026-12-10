# REST API

Everything the web UI and the CLI do goes through this JSON API.

**Authentication:** `Authorization: Bearer <token>`, where the token is a personal API token (web UI → **Settings → API tokens**, starts with `gl_`) or the server's admin token. The web UI uses a session cookie instead.

**Errors** look like `{"error": "message"}` with a matching HTTP status (`400`, `401`, `403`, `404`, `409`, `500`).

Repository paths use the full name: `/api/repos/{owner}/{name}`.

## Endpoints

| Method | Path | Body | Returns |
| --- | --- | --- | --- |
| GET | `/healthz` | | `ok` (no auth) |
| GET | `/api/info` | | `{version, github_enabled}` (no auth) |
| GET | `/api/user` | | `{user, github_enabled, has_github, version}` |
| GET | `/api/user/tokens` | | `[{id, name, created_at, last_used_at}]` |
| POST | `/api/user/tokens` | `{name}` | `{token, info}`. The token is shown only once. |
| DELETE | `/api/user/tokens/{id}` | | `204` |
| GET | `/api/runners` | | `[{name, version, platform, capacity, busy, last_seen_at}]` |
| GET | `/api/admin/settings` | | Admins: `{host, runner_secret, runner_image, github_enabled, admins, allowed_users}` |
| GET | `/api/github/repos` | | Your GitHub repositories: `[{full_name, private, admin, active}]` |
| GET | `/api/repos` | | `[repo + {last_build}]` |
| POST | `/api/repos` | `{full_name}` (GitHub) or `{full_name, clone_url, default_branch}` (any git, admins) | `201` repo |
| GET | `/api/repos/{owner}/{name}` | | `{repo, can_manage, is_admin}` |
| PATCH | `/api/repos/{owner}/{name}` | any of `{trusted, timeout_minutes, default_branch, clone_url}` | repo. `trusted` and `clone_url`: admins only. |
| DELETE | `/api/repos/{owner}/{name}` | | `204`. Removes the webhook, builds, logs, secrets. |
| GET | `/api/repos/{owner}/{name}/builds?page=1` | | 25 builds per page, newest first |
| POST | `/api/repos/{owner}/{name}/builds` | `{branch}` (empty = default branch) | `201` build |
| GET | `/api/repos/{owner}/{name}/builds/{number}` | | `{build, steps}` |
| POST | `/api/repos/{owner}/{name}/builds/{number}/restart` | | `201` new build |
| POST | `/api/repos/{owner}/{name}/builds/{number}/cancel` | | build (`409` if already finished) |
| GET | `/api/repos/{owner}/{name}/builds/{number}/logs/{step}` | | `[{step, line, text, time}]` |
| GET | `/api/repos/{owner}/{name}/builds/{number}/stream` | | Server-Sent Events, see below |
| GET | `/api/repos/{owner}/{name}/secrets` | | `[{name, created_at, updated_at}]` (never values) |
| PUT | `/api/repos/{owner}/{name}/secrets/{NAME}` | `{value}` | `204` |
| DELETE | `/api/repos/{owner}/{name}/secrets/{NAME}` | | `204` |
| POST | `/api/repos/{owner}/{name}/builds/{number}/approve` | | Approve a `blocked` deploy (`403` with the reason if you may not) |
| POST | `/api/repos/{owner}/{name}/builds/{number}/decline` | | Decline a `blocked` deploy |
| GET | `/api/repos/{owner}/{name}/environments` | | `[environment + {current, last, waiting}]` |
| GET | `/api/repos/{owner}/{name}/environments/{env}` | | `{environment, can_manage}` |
| PUT | `/api/repos/{owner}/{name}/environments/{env}` | any of `{require_approval, approvers[], branches[], allow_self_approval}` | Creates or updates the environment |
| DELETE | `/api/repos/{owner}/{name}/environments/{env}` | | `204`. History stays. |
| POST | `/api/repos/{owner}/{name}/environments/{env}/rollback` | `{deployment}` (optional) | `201` deploy build |
| GET / PUT / DELETE | `/api/repos/{owner}/{name}/environments/{env}/secrets[/{NAME}]` | `{value}` for PUT | Environment secrets (never values) |
| GET | `/api/repos/{owner}/{name}/deployments?environment=&page=` | | Deployment history, newest first |
| POST | `/api/repos/{owner}/{name}/deployments` | `{environment, build}` (`build` optional) | `201` deploy build (`blocked` if approval is needed) |
| POST | `/hook/github` | GitHub webhook | Signed with the repository's webhook secret |

## Objects

**Build**

```json
{
  "id": 17, "repo_id": 3, "number": 42, "status": "failure",
  "event": "push", "ref": "refs/heads/main", "branch": "main",
  "commit": "9f1c2e0…", "message": "fix login", "author": "octocat", "author_avatar": "https://…",
  "link": "https://github.com/myteam/app/commit/9f1c2e0…",
  "pr_number": 0, "pr_source_branch": "", "fork": false,
  "error": "step \"test\" failed with exit code 1", "runner": "build-1",
  "cancel_requested": false, "created_by": "github",
  "created_at": 1765400000, "started_at": 1765400002, "finished_at": 1765400060
}
```

Deploy builds also have `deploy_to`, `deploy_kind` (`deploy`, `promote`, `rollback`), `source_build_id`, `approved_by` and `approved_at`.

Times are Unix seconds; `0` means "not yet". `status` is one of `pending, running, success, failure, error, cancelled, skipped, blocked, declined`.

**Deployment**

```json
{ "id": 7, "environment": "production", "build_number": 58, "step": 3, "commit": "9f1c2e0…", "message": "Roll back production to 9f1c2e0 (build #51)",
  "branch": "main", "kind": "rollback", "status": "success", "started_by": "alice", "approved_by": "bob", "created_at": 1765400100, "finished_at": 1765400130 }
```

**Step**

```json
{ "num": 2, "name": "test", "image": "node:24", "environment": "", "note": "", "status": "failure", "exit_code": 1, "error": "", "started_at": 1765400010, "finished_at": 1765400050 }
```

Step `0` is `clone`; if the pipeline has services, the next step is `services`.

## Live stream

`GET …/builds/{number}/stream` is a Server-Sent Events stream:

| Event | Data | Meaning |
| --- | --- | --- |
| `reset` | `true` | Start over (sent first on every connect) |
| `build` | `{build, steps}` | The build or a step changed |
| `logs` | `[{step, line, text, time}]` | New log lines |

The full log is replayed on every connect, then new lines follow. Browsers' `EventSource` reconnects by itself.

## Examples

```shell
H="Authorization: Bearer $GOLAUNCH_TOKEN"

# start a build and get its number
curl -s -X POST -H "$H" -d '{"branch":"main"}' $GOLAUNCH_SERVER/api/repos/myteam/app/builds | jq .number

# status of build 42
curl -s -H "$H" $GOLAUNCH_SERVER/api/repos/myteam/app/builds/42 | jq '.build.status, (.steps[] | {name, status})'

# logs of the failing step
curl -s -H "$H" $GOLAUNCH_SERVER/api/repos/myteam/app/builds/42/logs/2 | jq -r '.[].text'
```

The runner protocol (`/api/runner/*`) is internal and may change between versions.

# Running the server and runners

golaunch has two long-running parts, both in the same binary and image:

- **`golaunch server`**: web UI, REST API, GitHub webhooks, job queue, database. Run **one**.
- **`golaunch runner`**: takes builds from the server and runs them in Docker. Run **one or more**, on any machine with Docker.

Runners only make outbound HTTP calls to the server, so they can sit behind a firewall or NAT. The server must be reachable by the runners, by your browser and (for GitHub webhooks) by GitHub.

## Requirements

| | Server | Runner |
| --- | --- | --- |
| CPU / memory | 1 vCPU, 256 MB is plenty for a small team | Whatever your builds need |
| Disk | A few GB for logs (SQLite) | Docker images and build volumes |
| Software | Nothing (or Docker, to run the image) | A recent Docker Engine (or Docker Desktop) |
| Network | Reachable on one port (default 8080) | Outbound HTTP(S) to the server |

## Option 1: Docker Compose (server + runner on one machine)

```shell
git clone https://github.com/Sandeshjadhav22/golaunch.git && cd golaunch
cp .env.example .env
# fill in .env: GOLAUNCH_HOST, GOLAUNCH_SECRET_KEY, GOLAUNCH_RUNNER_SECRET, GOLAUNCH_ADMIN_TOKEN, GitHub settings
docker compose up -d
```

Open `GOLAUNCH_HOST` in a browser.

## Option 2: Docker, server and runners on different machines

```shell
# Server
docker run -d --name golaunch --restart unless-stopped -p 8080:8080 \
  -v golaunch-data:/data \
  -e GOLAUNCH_HOST=https://ci.example.com \
  -e GOLAUNCH_SECRET_KEY=$(openssl rand -hex 32) \
  -e GOLAUNCH_RUNNER_SECRET=<long random string> \
  -e GOLAUNCH_ADMIN_TOKEN=<long random string> \
  ghcr.io/sandeshjadhav22/golaunch:latest server

# Each runner machine
docker run -d --name golaunch-runner --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -e GOLAUNCH_SERVER=https://ci.example.com \
  -e GOLAUNCH_RUNNER_SECRET=<same secret> \
  -e GOLAUNCH_RUNNER_NAME=build-1 \
  ghcr.io/sandeshjadhav22/golaunch:latest runner
```

> **Keep `GOLAUNCH_SECRET_KEY` the same forever** (save it in your password manager). Secrets and GitHub tokens are encrypted with it; if it changes, they can't be decrypted.

## Option 3: The binary

```shell
go install github.com/Sandeshjadhav22/golaunch/cmd/golaunch@latest
# or download a release from https://github.com/Sandeshjadhav22/golaunch/releases

GOLAUNCH_ADMIN_TOKEN=change-me-to-something-long golaunch server
GOLAUNCH_SERVER=http://localhost:8080 GOLAUNCH_RUNNER_SECRET=$(cat golaunch-data/runner.secret) golaunch runner
```

## Server settings

All settings are environment variables.

| Variable | Default | Meaning |
| --- | --- | --- |
| `GOLAUNCH_HOST` | `http://localhost:8080` | Public URL. Used for links, the GitHub login callback and the webhook URL. Use `https://` in production (it also makes cookies `Secure`). |
| `GOLAUNCH_ADDR` | `:8080` | Address to listen on. |
| `GOLAUNCH_DATA_DIR` | `./golaunch-data` (`/data` in the image) | Database (`golaunch.db`) and generated keys. Back this up. |
| `GOLAUNCH_SECRET_KEY` | generated into `secret.key` | Encrypts secrets, signs login cookies. At least 16 characters. |
| `GOLAUNCH_RUNNER_SECRET` | generated into `runner.secret` | Runners connect with it. Admins can also see it under **Settings**. |
| `GOLAUNCH_ADMIN_TOKEN` | | Optional. Full admin access for the CLI, automation and first login without GitHub. At least 16 characters. |
| `GOLAUNCH_ADMINS` | | Comma-separated GitHub logins that are admins. |
| `GOLAUNCH_ALLOWED_USERS` | | Comma-separated GitHub logins that may log in. Admins are always allowed. **If both are empty, nobody can log in with GitHub.** |
| `GOLAUNCH_GITHUB_CLIENT_ID` | | GitHub OAuth app client ID. GitHub features are off without it. |
| `GOLAUNCH_GITHUB_CLIENT_SECRET` | | GitHub OAuth app client secret. |
| `GOLAUNCH_GITHUB_URL` | `https://github.com` | For GitHub Enterprise Server. |
| `GOLAUNCH_GITHUB_API_URL` | `https://api.github.com` | For GitHub Enterprise Server (`https://ghe.example.com/api/v3`). |
| `GOLAUNCH_STATUS_CONTEXT` | `golaunch` | Name shown next to the ✔/✘ on GitHub. |
| `GOLAUNCH_RUNNER_IMAGE` | `ghcr.io/sandeshjadhav22/golaunch:latest` | Image shown in the "Add a runner" command in the UI. |

## Connecting GitHub

1. On GitHub: **Settings → Developer settings → OAuth Apps → New OAuth App** (or the same under an organization).
2. Fill in:
   - **Homepage URL:** your `GOLAUNCH_HOST`, e.g. `https://ci.example.com`
   - **Authorization callback URL:** `GOLAUNCH_HOST` + `/login/github/callback`
3. Create a client secret. Set `GOLAUNCH_GITHUB_CLIENT_ID`, `GOLAUNCH_GITHUB_CLIENT_SECRET` and `GOLAUNCH_ADMINS=<your-login>`, then restart the server.
4. Log in with GitHub, open **Add repository**, and press **Activate**. golaunch creates the webhook (`GOLAUNCH_HOST/hook/github`, push + pull request events) for you.

golaunch asks GitHub for the `repo`, `admin:repo_hook` and `read:user` scopes: `repo` to clone private repositories and set commit statuses, `admin:repo_hook` to create the webhook. The token of whoever activated a repository is used for that repository.

**GitHub must be able to reach `GOLAUNCH_HOST`** for webhooks. For a quick test on a laptop, a tunnel works (for example `cloudflared tunnel --url http://localhost:8080`); set `GOLAUNCH_HOST` to the tunnel URL.

## Without GitHub

Set `GOLAUNCH_ADMIN_TOKEN`, log in with it, and add repositories by git URL (**Add repository → Any git repository**, or `golaunch repo add team/app --url <clone url>`). Start builds from the UI, the CLI or the [API](api.md). Private repositories are not supported this way yet.

## Behind a reverse proxy

Put nginx, Caddy or Traefik in front for HTTPS. Live logs use Server-Sent Events: turn off response buffering for `/api/` (golaunch already sends `X-Accel-Buffering: no` for nginx) and allow long-lived responses (runners long-poll for 25 seconds).

```caddyfile
ci.example.com {
    reverse_proxy localhost:8080
}
```

## Trusted repositories

A step with `docker: true` gets the host's Docker socket, which is equivalent to root on that runner machine. It only runs on repositories an admin marked as **trusted** (repository **Settings**, or `golaunch repo trust team/app`). Only trust repositories whose contributors you trust, and consider separate runners for them.

## Backups and upgrades

- **Back up** the data folder (`golaunch.db`, `secret.key`, `runner.secret`). SQLite is in WAL mode; for a consistent copy stop the server, or use `sqlite3 golaunch.db ".backup backup.db"`.
- **Upgrade** by replacing the binary or image and restarting. The database upgrades itself on start. Runners retry for a few seconds, so builds usually survive a quick restart; if the server is gone for more than 90 seconds, builds that were running are marked `error` and can be restarted.

## Health check

`GET /healthz` returns `200 ok`.

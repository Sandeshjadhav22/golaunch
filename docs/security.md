# Security model

CI servers hold deploy keys and run code from pull requests, so they are a favourite target. This page says what golaunch protects, how, and what it leaves to you.

## What is protected, and how

| Risk | What golaunch does |
| --- | --- |
| Secrets read from the database or a backup | Secret values and GitHub tokens are encrypted with AES-256-GCM using a key derived from `GOLAUNCH_SECRET_KEY`. |
| Secrets printed in logs | Every secret value (3+ characters) is replaced with `********` before a log line leaves the runner. The clone token is masked too. |
| A stranger's pull request stealing secrets | Pull requests from **forks** never get secrets. |
| Fake webhooks starting builds | Each repository has its own webhook secret; every webhook's `X-Hub-Signature-256` is checked. |
| Deploying without permission | Environments can require approval from named people, forbid self-approval and limit which branches deploy. `production`, `prod` and `live` need approval until someone changes it. Protected environments' secrets only reach approved deploys; pull requests never run deploy steps. |
| Steps taking over the build machine | Steps run in containers without the Docker socket. `docker: true` only works on repositories an admin marked as trusted. |
| Anyone with a GitHub account logging in | Only logins in `GOLAUNCH_ADMINS` or `GOLAUNCH_ALLOWED_USERS` can log in. If both are empty, nobody can. Removing someone from the list takes effect immediately. |
| Stolen API tokens | Only a SHA-256 hash of each token is stored. Tokens can be revoked in **Settings**. |
| Login CSRF and session tampering | OAuth `state` is checked; session cookies are signed, `HttpOnly`, `SameSite=Lax`, and `Secure` on HTTPS. |
| Rogue runners | Runners need the runner secret. A runner can only report on builds the server gave it. |
| XSS in the web UI | The UI never inserts log text or names as HTML, and a strict Content-Security-Policy blocks inline scripts. |

## What you are responsible for

- **Use HTTPS** in front of the server (`GOLAUNCH_HOST=https://…`).
- **Keep `GOLAUNCH_SECRET_KEY`, the runner secret and the admin token secret.** Store them in a password manager. Rotate the runner secret if a runner machine is compromised.
- **Back up the data folder** and protect the backups; they contain encrypted secrets *and* the key file unless you set `GOLAUNCH_SECRET_KEY` from elsewhere.
- **Treat runners as exposed to the code they build.** A build runs whatever is in the repository. Use separate runners for trusted and untrusted work.
- **Trust carefully.** `docker: true` gives a step root on the runner machine.
- **Pin images** (`node:24`, or a digest) so an upstream image change can't change your build.

## Known limits (v0.x)

- All logged-in users can see all repositories and builds on a server (it's built for one team). Settings and secrets are limited to admins, the person who activated the repository and GitHub admins of it.
- Masking catches secrets as written; a step that base64-encodes or splits a secret can still leak it.
- Plain git repositories (without GitHub) can only be cloned without credentials.

## Reporting a vulnerability

See [SECURITY.md](../SECURITY.md). Please don't open public issues for security problems.

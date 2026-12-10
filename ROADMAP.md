# Roadmap

golaunch is young. This is what's planned, roughly in order. Ideas and votes are welcome in [issues](https://github.com/Sandeshjadhav22/golaunch/issues).

## Done in v0.1

- [x] `golaunch exec`: run a pipeline locally in Docker
- [x] Server + runners, job queue, live logs, cancel and restart
- [x] GitHub login, webhooks and commit statuses; pull requests from forks get no secrets
- [x] Web UI embedded in the binary
- [x] Encrypted secrets, masked in logs; services (databases, caches)
- [x] `golaunch init`, `golaunch lint`, `--json` everywhere, JSON Schema, agent docs

## Done in v0.2: real CD

- [x] **Named environments** (staging, production) with their own secrets
- [x] **Manual approval**: "click to deploy to production", with approvers and no-self-approval
- [x] **One-click rollback** to a previous version
- [x] **Deployment history**: what's deployed where, by whom, when
- [x] **Promote** a tested build from staging to production

## Next: faster builds

- [ ] Dependency cache between builds (`node_modules`, Go modules, pip, …)
- [ ] Parallel steps (`depends_on`)
- [ ] Matrix builds (one pipeline, several versions)

## CD, next steps

- [ ] Deploy notifications (Slack, email, webhook)
- [ ] Deploy windows / freeze periods
- [ ] Preview environments per pull request

## For AI agents

- [ ] `golaunch mcp`: an MCP server so agents can list builds, read failed logs and restart builds directly
- [ ] Explain-a-failure: a summary of why a build failed, with the relevant log lines

## Later

- [ ] More git hosts: Gitea/Forgejo, GitLab
- [ ] Credentials for private plain-git repositories
- [ ] Postgres as an alternative to SQLite
- [ ] Kubernetes runner
- [ ] Scheduled builds (cron)
- [ ] Per-repository permissions for larger teams

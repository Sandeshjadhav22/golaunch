# Moving to golaunch from another CI

**Audience:** AI agents and people converting an existing pipeline. Convert, then run `golaunch lint --json` and `golaunch exec --json` until the build passes locally.

## The golaunch model in one paragraph

A pipeline is a list of **steps** that run **in order**. Each step is one Docker **image** plus shell commands (**`run`**). All steps share the same `/workspace` folder, so files (installed dependencies, build output) carry over. **Services** are extra containers (databases, caches) reachable by name. `when` limits the pipeline or a step to branches and events. **Secrets** are listed per step. That's the whole model; anything else is a shell command.

## What maps and what doesn't (v0.x)

| Concept | golaunch | Notes |
| --- | --- | --- |
| Jobs / stages | Steps, in order | No parallel steps yet. Merge parallel jobs into one ordered list. |
| Runs-on / agent / executor | `image:` per step | Every step is a container. Pick an image with the tools you need. |
| Reusable actions / plugins / orbs | Shell commands | Replace `actions/setup-node` with `image: node:24`, and so on. |
| Services (`services:`) | `services:` | Same idea. Reach them by `name`, not `localhost`. |
| Env vars | `env:` (top level or step) | |
| Secrets | `secrets: [NAME]` on the step | Add values with `golaunch secret add`. |
| Branch / event filters | `when: {branch, event}` | Events: `push`, `pull_request`, `tag`, `manual`. |
| Matrix builds | Not yet | Write one step per version (`test-node-22`, `test-node-24`). |
| Caching | Not yet | Dependencies install each build. Files are shared between steps in the same build. |
| Artifacts | Not yet | Upload from a step (e.g. `aws s3 cp`, `gh release upload`). |
| Environments, required reviewers | `environment:` on a step + `golaunch env set … --require-approval --approvers` | See [deployments.md](../deployments.md). Environment secrets: `golaunch env secret add`. |
| Scheduled builds (cron) | Not built in | Call `golaunch build start` or the API from cron. |
| Build Docker images | `docker: true` + trusted repo | Uses the runner's Docker. |

## From GitHub Actions

| GitHub Actions | golaunch |
| --- | --- |
| `on: push / pull_request` | `when: { event: [push, pull_request] }` |
| `on.push.branches: [main]` | `when: { branch: main, event: push }` |
| `jobs.<id>.steps[*].run` | `steps[*].run` (list of commands) |
| `runs-on: ubuntu-latest` + `actions/setup-node@v4 with node-version 24` | `image: node:24` |
| `actions/setup-go` / `setup-python` / `setup-java` | `image: golang:1.26` / `python:3.13` / `eclipse-temurin:21` |
| `actions/checkout` | Nothing: the code is already in `/workspace` |
| `actions/cache` | Not needed for correctness; no cache yet |
| `${{ secrets.X }}` | `secrets: [X]`, then `$X` |
| `${{ github.sha }}` / `github.ref_name` | `$CI_COMMIT_SHA` / `$CI_BRANCH` |
| `if: github.ref == 'refs/heads/main'` | `when: { branch: main }` |
| `services: postgres: image: postgres:18` | `services: [{ name: postgres, image: postgres:18 }]`, host `postgres` |
| `environment: production` on a job (with required reviewers) | `environment: production` on the deploy step; `golaunch env set myteam/app production --require-approval=true --approvers …` |
| Environment secrets | `golaunch env secret add myteam/app production NAME` |

Before:

```yaml
on:
  push: { branches: [main] }
  pull_request:
jobs:
  test:
    runs-on: ubuntu-latest
    services:
      redis: { image: redis:7, ports: ["6379:6379"] }
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-node@v4
        with: { node-version: 24 }
      - run: npm ci
      - run: npm test
        env: { REDIS_URL: redis://localhost:6379 }
```

After (`.golaunch.yml`):

```yaml
when:
  event: [push, pull_request]
services:
  - name: redis
    image: redis:7
steps:
  - name: install
    image: node:24
    run: [npm ci]
  - name: test
    image: node:24
    env:
      REDIS_URL: redis://redis:6379
    run: [npm test]
```

Note `localhost` became `redis`, because services are reached by name.

## From Jenkins (declarative Jenkinsfile)

| Jenkins | golaunch |
| --- | --- |
| `agent { docker { image 'node:24' } }` | `image: node:24` on each step |
| `stage('Test') { steps { sh 'npm test' } }` | `- name: test` with `run: [npm test]` |
| `when { branch 'main' }` | `when: { branch: main }` |
| `environment { X = 'y' }` | `env: { X: y }` |
| `withCredentials([string(credentialsId: 'tok', variable: 'TOKEN')])` | `secrets: [TOKEN]` + `golaunch secret add … TOKEN` |
| `post { always { … } }` | Not supported yet; put cleanup in the step's commands |
| `parallel { … }` | Not yet; run in order |
| Plugins (Slack, etc.) | A step that calls the service's API with `curl` |

## From GitLab CI

| GitLab CI | golaunch |
| --- | --- |
| `image:` (global) | Repeat `image:` on every step |
| `stages:` + jobs | One ordered list of steps |
| `script:` | `run:` |
| `before_script:` | Put the commands at the start of `run:` |
| `services: [postgres:18]` | `services: [{ name: postgres, image: postgres:18 }]` |
| `rules: - if: $CI_COMMIT_BRANCH == "main"` | `when: { branch: main }` |
| `only: [merge_requests]` | `when: { event: pull_request }` |
| `variables:` | `env:` |
| `$CI_COMMIT_SHA`, `$CI_COMMIT_BRANCH` | `$CI_COMMIT_SHA`, `$CI_BRANCH` |

## From Drone or Woodpecker

These are the closest. Most pipelines translate almost line by line:

| Drone / Woodpecker | golaunch |
| --- | --- |
| `steps: - name, image, commands` | `steps: - name, image, run` |
| `when: branch / event` | `when: branch / event` (events: `push`, `pull_request`, `tag`, `manual`) |
| `environment:` | `env:` |
| `from_secret:` / `secrets:` | `secrets: [NAME]` |
| `services:` | `services:` |
| `privileged: true` / docker plugin | `docker: true` (trusted repositories) |
| `CI_COMMIT_SHA`, `CI_COMMIT_BRANCH`, `CI_REPO` | `CI_COMMIT_SHA`, `CI_BRANCH`, `CI_REPO` |
| `depends_on`, matrix, plugins | Not yet |

## Checklist after converting

1. `golaunch lint --json` → `"valid": true`, no surprising `warnings`.
2. `golaunch exec --json` → last event `build_done` with `status: success`. Pass secrets with `--secret NAME`.
3. Try the filters: `golaunch exec --branch main --event push` and `--event pull_request`, and check that the right steps are `skipped`.
4. Keep the old CI running until golaunch has passed on a few real pushes, then remove it.

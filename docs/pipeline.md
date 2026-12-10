# Pipeline reference: `.golaunch.yml`

A pipeline is one YAML file at the root of your repository. Steps run **top to bottom**, each in its own Docker container, all sharing one folder (`/workspace`) that holds your code. The first step that fails stops the build.

> Check a file without running it: `golaunch lint`. Run it on your machine: `golaunch exec`.
> Editors and AI agents can validate it with the JSON Schema in [`schema/golaunch.schema.json`](../schema/golaunch.schema.json).

## A complete example

```yaml
when:                         # optional: when to run the pipeline at all
  branch: [main, "release/*"]
  event: [push, pull_request]

env:                          # optional: variables for every step
  NODE_ENV: test

services:                     # optional: containers that run next to the steps
  - name: postgres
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

  - name: publish
    image: docker:27
    docker: true              # mounts the Docker socket (trusted repositories only)
    secrets: [DOCKER_PASSWORD]
    when:
      branch: main
      event: push
    run:
      - echo "$DOCKER_PASSWORD" | docker login -u myteam --password-stdin
      - docker build -t myteam/app:$CI_COMMIT_SHA .
      - docker push myteam/app:$CI_COMMIT_SHA
```

## Top-level keys

| Key | Required | Type | What it does |
| --- | --- | --- | --- |
| `steps` | **yes** | list of [steps](#steps) | What to run, in order. At least one. |
| `services` | no | list of [services](#services) | Containers started before the first step. |
| `when` | no | [when](#when) | If it doesn't match, the build is marked **skipped** and nothing runs. |
| `env` | no | map of strings | Environment variables for every step. |

Unknown keys are an error, so a typo like `command:` instead of `run:` is caught by `golaunch lint`.

## Steps

| Key | Required | Type | What it does |
| --- | --- | --- | --- |
| `name` | **yes** | string | Shown in the UI. Letters, numbers, `-`, `_`, `.`. Unique across steps and services. |
| `image` | **yes** | string | Docker image the commands run in. Pin a tag (`node:24`, not `node`). |
| `run` | **yes** | list of strings | Shell commands, run with `/bin/sh` in `/workspace`. Each is printed (`+ npm test`) before it runs. The step stops at the first failing command (`set -e`). |
| `env` | no | map of strings | Extra variables for this step. |
| `secrets` | no | list of names | Repository secrets to expose as environment variables. See [Secrets](#secrets). |
| `when` | no | [when](#when) | Run only for some branches or events; otherwise the step is **skipped**. |
| `docker` | no | bool | Mount the Docker socket so the step can `docker build` and `docker push`. On a server this only works for repositories an admin marked as **trusted**. |
| `environment` | no | string | Makes this a **deploy step** for that environment (`staging`, `production`, …). It gets the environment's secrets, is recorded in its history, and runs by itself only for environments that don't need approval. See [deployments.md](deployments.md). |

**The image needs `/bin/sh`.** Distroless and `scratch` images can't be used as steps (use them in your Dockerfile instead).

**Files carry over between steps** because every step mounts the same `/workspace`. Run `npm ci` once and later steps see `node_modules`.

## Services

| Key | Required | Type | What it does |
| --- | --- | --- | --- |
| `name` | **yes** | string | The hostname steps use to reach it (`postgres:5432`). |
| `image` | **yes** | string | Docker image. |
| `env` | no | map of strings | Environment variables for the service. |
| `command` | no | list of strings | Overrides the image's command. |

Services start before the first step and are removed when the build ends. golaunch does **not** wait for them to be ready; wait in your step if needed:

```yaml
run:
  - until pg_isready -h postgres; do sleep 1; done
  - npm test
```

## When

`when` works the same at the top level and on a step. An empty or missing list matches everything.

| Key | Type | Matches |
| --- | --- | --- |
| `branch` | string or list | Branch names or glob patterns (`main`, `release/*`). For pull requests this is the **target** branch. |
| `event` | string or list | `push`, `pull_request`, `tag`, `manual` (started from the UI, CLI or API), `deploy` (deploy builds). |

```yaml
when:
  branch: main            # a single value is fine
  event: [push, manual]
```

Tag builds have no branch, so a step with `when.branch` set never runs on a tag. Use `when: { event: tag }` for release steps.

## Deploy steps

Add `environment:` to a step to make it a deploy step. Normal builds run it only for environments that don't need approval (`production`, `prod` and `live` need approval by default); everything else goes through a deploy build that runs only that environment's steps, after approval if required. `golaunch exec` skips deploy steps unless you pass `--deploy-to`. The full guide is [deployments.md](deployments.md).

```yaml
  - name: deploy-production
    image: alpine:3.20
    environment: production
    secrets: [DEPLOY_KEY]
    run: [./deploy.sh production "$CI_COMMIT_SHA"]
```

## Secrets

Secrets are stored encrypted on the server and added with the web UI (**Repository → Secrets**) or the CLI:

```shell
golaunch secret add myteam/app DOCKER_PASSWORD     # prompts for the value
```

- A step only gets the secrets it lists under `secrets:`.
- Values are replaced with `********` in logs (values shorter than 3 characters are not masked).
- **Pull requests from forks never get secrets**, so a stranger can't open a PR that prints them.
- With `golaunch exec`, pass secrets with `--secret NAME=value` or `--secret NAME` (read from your environment).

## Built-in variables

Every step gets these:

| Variable | Example | Notes |
| --- | --- | --- |
| `CI` | `true` | Many tools check this to know they're in CI. |
| `CI_REPO` | `myteam/app` | |
| `CI_REPO_URL` | `https://github.com/myteam/app` | Empty for plain git repositories. |
| `CI_BRANCH` | `main` | Target branch for pull requests. Empty for tags. |
| `CI_COMMIT_SHA` | `9f1c2e…` | |
| `CI_COMMIT_MESSAGE` | `fix login` | |
| `CI_COMMIT_AUTHOR` | `octocat` | |
| `CI_EVENT` | `push` | `push`, `pull_request`, `tag` or `manual`. |
| `CI_BUILD_NUMBER` | `42` | `0` with `golaunch exec`. |
| `CI_BUILD_URL` | `https://ci.example.com/repos/myteam/app/builds/42` | |
| `CI_PR_NUMBER` | `7` | Pull requests only. |
| `CI_PR_SOURCE_BRANCH` | `feature/login` | Pull requests only. |
| `CI_TAG` | `v1.2.0` | Tag builds only. |
| `CI_WORKSPACE` | `/workspace` | |
| `CI_SERVER` | `https://ci.example.com` | Server builds only. |
| `CI_LOCAL` | `true` | `golaunch exec` only. |
| `CI_ENVIRONMENT` | `staging` | Steps with `environment:` only. |
| `CI_DEPLOY_TO` | `production` | Deploy builds only. |
| `CI_DEPLOY_KIND` | `rollback` | Deploy builds only: `deploy`, `promote` or `rollback`. |
| `CI_ROLLBACK` | `true` | Rollbacks only. |

Priority when names clash (highest last): built-in variables → top-level `env` → step `env` → repository secrets → environment secrets.

## Skipping CI

A push whose commit message contains `[skip ci]` or `[ci skip]` doesn't start a build.

## Limits

| Limit | Value |
| --- | --- |
| Build timeout | 60 minutes by default; 1–1440 per repository (**Settings**) |
| Log lines kept per step | 50,000 |
| Secret value size | 64 KB |

## Statuses

| Status | Meaning |
| --- | --- |
| `pending` | Waiting for a free runner. |
| `running` | A runner is working on it. |
| `success` | Every step that ran exited 0. |
| `failure` | A step exited non-zero. |
| `error` | Something outside your steps broke: invalid pipeline, clone failed, runner disappeared, timeout. |
| `cancelled` | Someone pressed cancel. |
| `skipped` | The top-level `when` didn't match (also used for steps that didn't run). |
| `blocked` | A deploy waiting for approval. |
| `declined` | A deploy someone declined. |

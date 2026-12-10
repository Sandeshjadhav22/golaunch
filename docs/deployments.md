# Deployments: environments, approvals, promote and rollback

golaunch separates **testing** from **deploying**:

- **Normal builds** (pushes, pull requests, manual builds) test your code. They can also deploy to environments that don't need approval, like staging.
- **Deploy builds** take a commit that already passed and run **only the deploy steps** for one environment. They're fast, because they don't run your tests again, and they can wait for approval without holding a runner.

## 1. Mark deploy steps with `environment:`

```yaml
steps:
  - name: test
    image: node:24
    run: [npm ci, npm test]

  - name: deploy-staging
    image: alpine:3.20
    environment: staging          # a deploy step for "staging"
    secrets: [DEPLOY_KEY]         # staging's own DEPLOY_KEY if it has one
    run:
      - ./deploy.sh staging "$CI_COMMIT_SHA"

  - name: deploy-production
    image: alpine:3.20
    environment: production
    secrets: [DEPLOY_KEY]
    run:
      - ./deploy.sh production "$CI_COMMIT_SHA"
```

Environment names use lowercase letters, numbers, `-` and `_`. An environment is created the first time a pipeline or a deploy mentions it.

> **Deploy what you built, by commit.** Deploy builds clone the commit but skip your test and build steps. Push the artifact once from a normal build (for example a Docker image tagged `$CI_COMMIT_SHA`) and have the deploy step use that tag. Then deploy, promote and rollback are all the same fast operation.

## 2. What runs when

| Build | Environment steps |
| --- | --- |
| Push, tag or manual build | Run **only** for environments that **don't need approval** and whose branch rule matches. Others are skipped with a note ("production needs approval: start a deploy to production"). |
| Pull request | Never run. Merge first. |
| Pull request from a fork | Never run, and no environment secrets are sent. |
| Deploy build to `X` | Only the steps with `environment: X` run. The pipeline's `when`, other steps and services are skipped. |
| `golaunch exec` | Skipped, unless you pass `--deploy-to X`, which then works like a deploy build. |

**New environments start unprotected, except `production`, `prod` and `live`, which start needing approval.** That way the first push of a new pipeline can't deploy straight to production. Change the rules any time (below).

## 3. Environment rules

Set these in the web UI (**Environments → an environment**) or with the CLI:

```shell
golaunch env set myteam/app production --require-approval=true --approvers alice,bob --branches main --self-approval=false
golaunch env set myteam/app staging --require-approval=false --branches main,release/*
golaunch env list myteam/app
```

| Rule | Default | Meaning |
| --- | --- | --- |
| Require approval | off (on for `production`, `prod`, `live`) | Deploys wait as **blocked** until approved. Pushes never deploy here by themselves. |
| Approvers | anyone who manages the repository | GitHub logins allowed to approve. Server admins can always approve. |
| Self-approval | allowed | Turn it off to require a second person. |
| Branches | any | Glob patterns (`main`, `release/*`). Only builds from these branches can deploy here, automatically or by hand. |

Only server admins, whoever activated the repository and GitHub admins of it can change these rules.

## 4. Environment secrets

Each environment can have its own secrets. A step with `environment: production` that lists `secrets: [DEPLOY_KEY]` gets production's `DEPLOY_KEY`, or the repository's `DEPLOY_KEY` if production doesn't have one.

```shell
golaunch env secret add myteam/app production DEPLOY_KEY     # prompts, or reads stdin
golaunch env secret list myteam/app production
```

A protected environment's secrets are only sent to the runner for an approved deploy to that environment. Normal builds never see them.

## 5. Deploy, approve, promote, roll back

```shell
golaunch deploy myteam/app 42 --to production --wait   # deploy build #42's commit
golaunch deploy myteam/app --to production             # newest green build of production's branch (or the default branch)
golaunch approve myteam/app 57                          # or: golaunch decline myteam/app 57
golaunch rollback myteam/app --env production           # back to the previous good deployment
golaunch rollback myteam/app --env production --to 12   # back to deployment #12
golaunch deployments myteam/app --env production        # history
```

In the web UI:

- A successful build has a **Deploy to…** menu.
- A waiting deploy shows an **Approve / Decline** banner to everyone; only allowed approvers succeed.
- **Environments** shows what's live everywhere. Each environment page has **Deploy**, **↶ Roll back**, its full history, and on every successful deployment **Roll back to this** and **Promote → other environments**.

**Promote** means deploying a build that is already live on another environment (for example what's on staging) to the next one. It's recorded as a `promote`.

**Rollback** redeploys an earlier successful deployment's commit. Without a target it picks the newest successful deployment whose commit differs from what's live now. The deploy steps see `CI_ROLLBACK=true`.

Restarting a deploy build needs a new approval if the environment requires one.

## 6. Variables in deploy steps

| Variable | Value |
| --- | --- |
| `CI_ENVIRONMENT` | The step's environment (in any build) |
| `CI_EVENT` | `deploy` in deploy builds |
| `CI_DEPLOY_TO` | Target environment (deploy builds) |
| `CI_DEPLOY_KIND` | `deploy`, `promote` or `rollback` |
| `CI_ROLLBACK` | `true` for rollbacks |
| `CI_COMMIT_SHA`, `CI_COMMIT_MESSAGE`, `CI_BRANCH` | The commit being deployed |

## 7. History and statuses

Every run of an environment's step is a **deployment**: environment, commit, build, kind (`auto`, `deploy`, `promote`, `rollback`), status, who started it and who approved it. "Live now" is the newest **successful** deployment, so a failed deploy never changes what the UI says is live.

Deploy build statuses add two to the usual ones:

| Status | Meaning |
| --- | --- |
| `blocked` | Waiting for approval. Not on any runner. Can be approved, declined or cancelled. |
| `declined` | Someone declined it. It never ran. |

On GitHub, deploys report under their own status (`golaunch/deploy-production`), so they never overwrite the commit's test result.

## Example: staging on every merge, production with approval

```yaml
steps:
  - name: test
    image: node:24
    run: [npm ci, npm test]

  - name: image
    image: docker:27
    docker: true
    secrets: [REGISTRY_PASSWORD]
    when: { branch: main, event: push }
    run:
      - echo "$REGISTRY_PASSWORD" | docker login ghcr.io -u myteam --password-stdin
      - docker build -t ghcr.io/myteam/app:$CI_COMMIT_SHA .
      - docker push ghcr.io/myteam/app:$CI_COMMIT_SHA

  - name: deploy-staging
    image: alpine:3.20
    environment: staging
    secrets: [SSH_KEY]
    run: [./scripts/deploy.sh staging ghcr.io/myteam/app:$CI_COMMIT_SHA]

  - name: deploy-production
    image: alpine:3.20
    environment: production
    secrets: [SSH_KEY]
    run: [./scripts/deploy.sh production ghcr.io/myteam/app:$CI_COMMIT_SHA]
```

```shell
golaunch env set myteam/app staging --branches main
golaunch env set myteam/app production --require-approval=true --branches main --approvers lead1,lead2
```

Merging to `main` tests, builds the image and updates staging. When staging looks good, press **Promote → production** on the staging deployment, and a lead approves it.

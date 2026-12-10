# Contributing to golaunch

Thanks for helping! Bug reports, docs fixes and code are all welcome.

## Before you start

- **Bugs:** [open an issue](https://github.com/Sandeshjadhav22/golaunch/issues/new/choose) with the steps to reproduce, what you expected, and `golaunch version`.
- **Features:** open an issue first so we can agree on the approach before you spend time on it. Check the [roadmap](ROADMAP.md).
- **Security problems:** don't open an issue; see [SECURITY.md](SECURITY.md).

## Set up

You need Go (see `go.mod`) and Docker.

```shell
git clone https://github.com/Sandeshjadhav22/golaunch.git
cd golaunch
make build && ./bin/golaunch version
make test
```

[AGENTS.md](AGENTS.md) describes the layout, conventions and how to run a local server and runner. It's written for AI agents but works just as well for people.

## Making a change

1. Branch from `main`.
2. Keep the change focused: one fix or feature per pull request.
3. Add or update tests. Run `make vet race` before pushing.
4. Update the docs the change touches (`docs/`, `llms.txt`, the schema for pipeline changes).
5. Use [Conventional Commits](https://www.conventionalcommits.org/) for commit messages: `feat(runner): add --labels`, `fix(server): …`, `docs: …`.
6. Open a pull request and fill in the template.

## Good first issues

Look for the [`good first issue`](https://github.com/Sandeshjadhav22/golaunch/labels/good%20first%20issue) label. Docs and examples for more languages are always useful.

By contributing you agree that your work is licensed under the [Apache License 2.0](LICENSE).

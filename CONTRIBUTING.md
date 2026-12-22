# Contributing

mcprig is pre-1.0 and single-operator. Development happens on GitHub
(`akrhin/mcprig`): that is where the tree lives, where issues and pull requests
are opened, and where `.github/workflows/ci.yml` runs the checks;
`.github/workflows/release.yml` cuts the release and publishes the archives and
images. Gitea is a mirror of the code and runs one workflow of its own, `images`,
on a tag, because the host registry is not reachable from GitHub.

Read before you write: `AGENTS.md` (repository rules), `docs/CURRENT-GOAL.md`
(the stage and its gate), `docs/en/dev/development.md` (build, tests, live stand).
For running and maintaining an instance — support, upgrades and diagnostics — see
[docs/en/dev/maintenance.md](docs/en/dev/maintenance.md).
Behaviour comes from `docs/history/reference/ts-manager-contract.md`; a change that
contradicts it needs a record in `docs/history/decisions/`, while an internal
decision that keeps the contract lives in `docs/decisions/` (in Russian).

## Where things go

| What | Where |
| --- | --- |
| a bug or a proposal | an issue on GitHub, `akrhin/mcprig/issues` |
| a security problem | privately through GitHub Security Advisories, never a public issue — [SECURITY.md](SECURITY.md) |
| a question about setup | docs first: `docs/en/`, `docs/ru/` |
| a change | a pull request on GitHub into `dev` from a branch, never a commit on `master` or `dev` |

## Issues

One problem per issue; search the closed ones first.

- Title: `area: what is wrong`; the issue form prepends `[bug] ` or `[feat] `,
  for example `[bug] sandbox: prlimit is missing on alpine, every boxed server
  fails`. Areas: `panel`, `set`, `stdio`, `sandbox`, `config`, `cli`, `docs`,
  `docker`.
- The body must say what happened, what you expected, how to reproduce it
  (commands and a config with secrets replaced by `<token>`), the version
  (`mcprig --version` or the image tag) and the exact error line. Most errors
  (CLI, daemon API, MCP) are Russian and are searched for in the code, while
  technical and OS errors may be in English — paste the exact line, do not
  translate or retype it.
- The issue form asks for these fields; an issue without a version and an
  error line gets sent back for them.

## Branching

- `master` is the released state. Only the `dev` pull request and the
  `release/vX.Y.Z` pull request land there.
- `dev` is the integration branch. Every change lands there first, through a
  pull request from a `<prefix>/<short-name>` branch cut from `dev`.
- After a release, merge `master` into `dev` so integration carries the merge
  and release commits too.
- When a portion is ready, `dev` lands on `master` as a pull request. A release
  is `scripts/release.sh X.Y.Z`: a `release/X.Y.Z` branch from `master`, the
  tag on the release commit before its pull request — see
  [release.md](docs/en/dev/release.md).

## Pull requests

- Branch: `<prefix>/<short-name>`, for example `feat/panel-isolation`.
- Commits: Conventional Commits with a Russian subject —
  `type(scope): subject`. Types: `feat`, `fix`, `docs`, `test`, `refactor`,
  `perf`, `ci`, `chore`, `release`. One commit carries one meaningful change.
- PR title = the change in one line, same form as a commit: it becomes the
  merge commit subject.
- PR body: what changed and why, the gate you ran and its result, the docs you
  updated and the changelog category (or `no user-visible change`), and
  `Closes #N`.
- `git commit` without `--no-verify`: the hook builds the tree and runs the
  tests.

The gate before pushing:

```bash
bash scripts/gate.sh        # gofmt, build, vet, race suite, docs-check
bash scripts/gate.sh --full # + bwrap sandbox and the panel acceptance
```

The whole required CI set runs locally in one command:

```bash
make ci        # golangci-lint + gitleaks over history + gate
make ci-image  # docker build slim/full + Trivy (needs Docker)
```

`make ci` uses the linter and gitleaks versions pinned in
`.github/workflows/ci.yml`, installs them into `.tmp/ci-tools` (the first run
needs the module proxy) and runs `scripts/gate.sh`. gitleaks reads the whole
history: in a shallow clone run `git fetch --unshallow` first.

The gate runs the race suite with `-p 1`: `internal/manager` and `e2e` start
real sets on the shared test range 9200–9299 (`MCPRIG_TEST_PORT_BASE`, default
9200) and take each other's ports when packages run in parallel. The published
9100–9199 range stays for live sets. The contract suite runs against a live
panel:

```bash
E2E_BASE=http://127.0.0.1:9091 ./scripts/contract-e2e.sh
```

With `E2E_AUTH=1` and `E2E_PASSWORD` (optional `E2E_USER`, default `admin`) the
suite logs in to a password-protected panel and checks the anonymous `401`; CI
runs it and the bubblewrap sandbox as `contract-e2e` and `sandbox-e2e` jobs.

A user-visible change updates `docs/en/` and `docs/ru/` together and adds an
entry under `## [Unreleased]` in `CHANGELOG.md` (and its RU mirror) under one
Keep a Changelog category: Added, Changed, Deprecated, Removed, Fixed or
Security. Docs, tests, CI, internal refactors and tooling with no user-visible
change add no entry and say `no user-visible change` in the PR body. If no doc
update is needed, say so in the PR body instead of leaving it unsaid.

## Code

- Go standard style; a new dependency needs its reason in the PR.
- Comments explain the why the code cannot show, one line each.
- Non-trivial logic — a branch, a loop, a parser, anything touching tokens,
  auth or the sandbox — arrives with a test.
- Defects of the TypeScript reference are requirements to fix, not behaviour
  to copy: no line of TypeScript is ported here.

## Versioning

[SemVer](https://semver.org/), `MAJOR.MINOR.PATCH`, in a git tag `vX.Y.Z`; the tag is the only version source and a source build prints `dev`. Product version, release scope, the bump derived from the changelog, every pin, image channels and PR rules live in [docs/en/versioning.md](docs/en/versioning.md) (RU: [docs/ru/versioning.md](docs/ru/versioning.md)); `scripts/release-scope-check.sh` enforces scope and bump at release time. Do not bump version pins in a pull request — `scripts/release.sh` does that at release time. A user-visible change goes under `## [Unreleased]` in `CHANGELOG.md`; internal work adds no entry and says `no user-visible change` in the PR body.

## Images

Two images, `slim` and `full` (see [docs/en/install.md](docs/en/install.md)), are
distributed from GitHub Container Registry as `ghcr.io/akrhin/mcprig`.

The tag job on GitHub builds and pushes both (see below). By hand:

```bash
reg=ghcr.io/akrhin/mcprig
ver=$(git describe --tags --abbrev=0 | sed 's/^v//')
for target in slim full; do
  docker build --target "$target" --build-arg VERSION="$ver" \
    --build-arg REVISION="$(git rev-parse --short HEAD)" -t "$reg:$ver-$target" .
  docker push "$reg:$ver-$target"
done
```

On GitHub, the `v*` tag job does the same and also tags `latest` (slim) and
`latest-full`; it logs in to GHCR with `github.token` and needs no registry
secrets. Separately, Gitea's `images` workflow on the same tag builds and
pushes the host-registry images: it needs the `REGISTRY`, `REGISTRY_USER` and
`REGISTRY_PASSWORD` secrets and prints that it skipped when they are missing.
The GitHub job runs in the same pipeline as the published release, so `latest`
moves at tag time; a release that has to be re-cut leaves `latest` on the old
version — re-point the two tags by hand:

```bash
for pair in "slim latest" "full latest-full"; do
  set -- $pair
  docker build --target "$1" --build-arg VERSION="$ver" -t "$reg:$2" .
  docker push "$reg:$2"
done
```

`VERSION` is always the version without the leading `v`; the Dockerfile rejects
`vX.Y.Z` before compiling.

## Release

A release is cut in GitHub. A `v*` tag runs `.github/workflows/release.yml`: the
checks, then goreleaser builds the archives with `--skip=publish`; `gh` creates
the release page and uploads the archives and checksums. The `slim`/`full`
images go to GHCR, and to Docker Hub when `DOCKERHUB_TOKEN` is set; the host
registry is filled by Gitea's `images` workflow only. Release notes are the
tag's `CHANGELOG.md` section, cut from `## [Unreleased]` by a `release:` commit.

Every push to `master`/`dev` and every pull request runs
`.github/workflows/ci.yml`: gofmt, `go mod tidy -diff`, vet, build and
cross-build, the race suite, `golangci-lint`, `govulncheck`, `gitleaks` over the
whole history, `scripts/docs-check.sh`, `node --check web/app.js`, the panel
acceptance (`panel.cjs` and `gui-phase4.cjs`), the sandbox (`sandbox-e2e`) and
contract (`contract-e2e`) jobs, and a `docker` job on every push and pull
request with no path filter: `bash scripts/image-smoke.sh --scan` builds both
image targets, runs the smoke checks and the Trivy scan gate. `codeql.yml`
scans Go and the panel's JavaScript; `dependency-review.yml` fails a pull request
that adds a vulnerable dependency. Gitea mirrors the code and runs one workflow,
`.gitea/workflows/images.yml`, which builds the host-registry images on a tag;
the checks and the release stay on GitHub.

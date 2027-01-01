[← Docs index](../index.md)
EN · [RU](../../ru/dev/release.md)

# Release

What happens when a `vX.Y.Z` tag is pushed, in order, plus the traps. What the
archives contain and how they are installed is in [install.md](../install.md);
this page does not repeat those numbers.

## Pipeline

Two repositories, one builder. GitHub is the source of truth for checks and
releases; Gitea keeps a mirror of the code and runs exactly one workflow,
`images`, because the host registry cannot be reached from GitHub.

1. `scripts/release.sh X.Y.Z` runs the procedure end to end: it cuts
   `release/X.Y.Z` from `master`, bumps the version pins and both changelogs,
   runs `bash scripts/release-scope-check.sh --prev-tag vPREV vX.Y.Z` and
   `bash scripts/release-docs-check.sh vX.Y.Z`, commits `release: X.Y.Z`,
   and puts the annotated tag `vX.Y.Z` on that commit **before** the gate.
   `TestDocsVersionPins` reads the release version from `server.json`, so the
   gate and PR checks see the new pins before the tag is pushed. It then runs
   `bash scripts/gate.sh`, pushes only
   the branch to GitHub, opens a pull request into `master`, waits for the
   required checks and merges. `master` is protected — `enforce_admins` on,
   11 required contexts — so a release travels as a branch and a pull request,
   never as a direct push. The tag stays local until the merge: after
   fast-forwarding `master` the script verifies the tagged commit is in the
   merged `master` and only then pushes `vX.Y.Z` to GitHub, which starts the
   release workflow. Only after that are `master` and the tag pushed to Gitea,
   which runs `images` on the tag. If the PR checks or the merge fail, nothing
   was published and the tag stays local: fix on `release/X.Y.Z`, move the tag
   (`git tag -fa vX.Y.Z -m 'mcprig X.Y.Z'`), rerun the gate and repeat. If the
   tag push fails after the merge, `master` is already merged and the tag is
   still local, so rerun `git push gh vX.Y.Z` (then mirror to Gitea). If the
   release workflow fails after the tag reached GitHub, fix and re-run it, or
   delete the tag and any release by hand; there is no automatic rollback.
   `scripts/release.sh X.Y.Z --dry-run` prints the same plan, the read-only
   preflight and the planned scope-check command (not executed) without creating
   a tag or pushing; `--no-push` stops after the gate. The checklist is below.
2. GitHub `ci` runs on every push to `master` or `dev` and on every pull request: `gofmt`, `go mod tidy -diff`,
   `go vet`, `go build`, cross-build for `darwin/arm64`, `darwin/amd64`,
   `linux/arm64` and `windows/amd64`, a cross-vet of tests for `darwin/arm64`,
   `darwin/amd64` and `windows/amd64` (`go vet ./...`), `go test ./... -race
   -count=1 -p 1 -timeout 20m` with coverage uploaded as an artifact, the `macos` job
   (`macos-latest`, race suite) and the `windows` job (`windows-latest`, build,
   vet and tests without `-race` in the first iteration), `golangci-lint`
   (`.golangci.yml`: standard linters plus `gosec`, `bodyclose`, `errorlint`,
   `gocritic`, `noctx`, `unparam`), `govulncheck`, `gitleaks` over the whole
   history, `scripts/docs-check.sh`, `node --check web/app.js`, the
   `acceptance` job (`panel.cjs`, `gui-phase4.cjs`, deploy matrix), the
   `sandbox-e2e` job (bubblewrap, `scripts/sandbox-e2e.sh`) and the
   `contract-e2e` job (password-protected panel and `scripts/contract-e2e.sh`
   with `E2E_AUTH=1`), and the `docker` job on every pull request and push to
   `master` or `dev`: `scripts/image-smoke.sh --scan` builds the `slim` and `full`
   targets, checks `serve --version`, panel `/healthz` and the full `npx` smoke,
   then runs `scripts/image-scan.sh`, which fails on a HIGH or CRITICAL finding
   with an installable fix. `make ci-image` uses the same smoke script locally.
3. GitHub `codeql` scans Go and the panel's JavaScript on push to `master`, every pull request and weekly;
   `.github/codeql/codeql-config.yml` keeps generated pages (`docs/diagrams/`)
   and UI mockups (`design/ui/`) out of the scan — they are output, not code;
   `dependency-review` fails a pull request that adds a dependency with a
   high-severity advisory.
4. GitHub `release` runs on the tag. `ci` does not run on tags, so the release
   workflow repeats the checks itself — `go vet ./...` and
   `go test ./... -race -count=1 -p 1 -timeout 20m` — before it publishes
   anything. Then
   `goreleaser release --clean --skip=publish` builds four platforms and
   `checksums.txt` and publishes nothing (the archives remain linux and darwin
   on amd64 and arm64; Windows is built from source and tested in CI, with no
   release archive in this phase), `gh release` creates the page (or
   uploads into it) and forces `--draft=false --latest`, and `docker build`
   builds `<version>-slim` and `<version>-full` locally. `scripts/image-scan.sh`
   then scans both images and writes their CycloneDX SBOMs into `dist/`; only
   after the scan passes does `docker push` send `<version>-slim`,
   `<version>-full`, `latest`, `latest-full` and the flat `<version>` (tagged
   from `slim`, the image `server.json` names) to `ghcr.io/akrhin/mcprig`. The
   same workflow mirrors the five tags, including the flat `<version>`, to
   Docker Hub (`docker.io/akrhin/mcprig`) when `DOCKERHUB_TOKEN` is set — a
   mirror failure does not fail the release — and publishes `server.json` to
   the official MCP Registry after the GHCR push: the `release` job has
   `id-token: write`, installs the pinned publisher
   (`go install github.com/modelcontextprotocol/registry/cmd/publisher@v1.8.21`,
   producing the `publisher` binary in `$(go env GOPATH)/bin`) and runs
   `publisher login github-oidc`, `publisher validate` and
   `publisher publish`. The Docker Hub repository's full description is
   maintained on Docker Hub itself (the workflow updates tags only) and should
   follow `README.md`. The same workflow records the `@sha256` digest of
   all five tags in `dist/digests.txt`, appends a "Container image digests"
   section to the release notes, and `gh release upload` attaches `digests.txt`
   and the SBOMs next to the archives. Before anything is published, the job
   attests the release assets and signs the GHCR `slim`/`full` digests keyless
   (see below). Nothing is published by hand. A published
   release is immutable: a re-run reads
   `.immutable` and skips the asset upload instead of failing on it.
5. Gitea `images` runs on the same tag, and only on a tag — it has no manual
   trigger — and does one thing: builds `slim` and `full`, runs the same scan
   gate, and only then pushes them to the host registry from
   `secrets.REGISTRY`. A GitHub runner cannot push there —
   `docker login` to that registry answers `403` — so the images for the host come
   from Gitea, the release does not wait for them. Without the registry secrets,
   or without a docker socket in the runner's job container, the workflow prints
   that and exits `0`: a green `images` run does not by itself prove the images
   were pushed.
6. Release notes are the `CHANGELOG.md` section of the tag's version, cut by
   `scripts/release-notes.sh`; it looks for the exact `## [tag]` section, and a
   build suffix such as `-improved` is not supported.

What keeps the pipeline itself safe: every action is pinned to a commit SHA with
the version in a comment, `permissions` is `contents: read` unless a job needs
more, `persist-credentials: false` keeps the checkout token out of `.git/config`,
pull requests never receive repository secrets, and the scans run their own
tools (`gitleaks`, `govulncheck`) instead of third-party actions. Public
repositories are not billed for standard runners, so the checks are not trimmed
for cost.

GitHub gates merges to `master` on the required checks, `acceptance` among
them, so a red acceptance run blocks a merge; `dependency-review` is not in the
required set. Gitea's branch protection was not verified (its API answers 403); by
configuration nothing gates merges there, and Gitea runs only `images` on a tag.
A tag can be released by hand: `gh workflow run release.yml -f tag=vX.Y.Z`
(run it from `master`). The `release` job is bound to the GitHub environment
`release`: a required reviewer must approve the run before any build, signing
or publishing step starts. Pushes of `v*` tags and `workflow_dispatch` from
`master` pass the deployment policies; other refs are rejected. Approve in
Actions → the run → Review deployments, or via
`GET/POST /repos/akrhin/mcprig/actions/runs/<run_id>/pending_deployments`.

## Attestations, signing and the release gate

Every action in the workflow is pinned to a full commit SHA. Two keyless
mechanisms cover the GitHub release; neither uses a long-lived key:

- **Release assets** get SLSA build provenance through
  `actions/attest-build-provenance@v4.2.2` (pinned by SHA) for
  `dist/*.tar.gz`, `dist/checksums.txt`, `dist/*.cyclonedx.json` and
  `dist/digests.txt`. Attestations live in the GitHub API, not in the release
  assets or an OCI registry. The job grants `attestations: write` and
  `id-token: write` (the latter also serves the MCP Registry publisher).
- **GHCR images** `slim` and `full` are signed keyless by `cosign` v3.1.7
  (`sigstore/cosign-installer` v4.1.4 pinned by SHA) over the immutable digest
  recorded in `dist/digests.txt`; `:X.Y.Z-slim`, `:X.Y.Z-full`, `:latest`,
  `:latest-full` and the flat `:X.Y.Z` point at the same two digests, so one
  signature covers the tags. `cosign sign --yes IMAGE@digest` uses GitHub OIDC;
  no `--key` is used.

Both steps are fail-fast and run after the GHCR push (the digest must exist)
and before the Docker Hub mirror, MCP Registry publication and the GitHub
release page: an attestation or signing failure stops the job, so the release
page and registry entry are not published (images are already in GHCR). With
`images_only=true` asset attestation is skipped, while image signing still
runs.

The `release` job is bound to the GitHub environment `release` with a required
reviewer (`akrhin`), `can_admins_bypass=false`, and deployment branch policies
for branch `master` and tag `v*`. A reviewer must approve the run before the
first build, signing or publishing step; pushes of `v*` tags and
`workflow_dispatch` from `master` pass the policies, other refs are rejected.
Approve in Actions → the run → Review deployments, or through
`GET/POST /repos/akrhin/mcprig/actions/runs/<run_id>/pending_deployments`
(`GET` returns the environment id; `POST` with
`{"environment_ids":[…],"state":"approved"}`). The preflight of
`scripts/release.sh` verifies this through the GitHub API (read-only):
environment `release` exists with at least one required reviewer,
`can_admins_bypass` is false, custom deployment policies allow branch `master`
and tag `v*`, and an active tag ruleset covers `refs/tags/v*` (creation, update
and deletion). In `--dry-run` misses are warnings and the exit code stays 0;
the real run stops before creating a branch, tag or pushing.

Verify a release after publication:

```bash
# release assets (provenance is stored in the GitHub API)
gh attestation verify dist/checksums.txt --repo akrhin/mcprig \
  --signer-workflow akrhin/mcprig/.github/workflows/release.yml
# strict tag binding:
gh attestation verify dist/checksums.txt --repo akrhin/mcprig \
  --cert-identity 'https://github.com/akrhin/mcprig/.github/workflows/release.yml@refs/tags/vX.Y.Z'

# GHCR digest (keyless cosign; identity of a tag push)
cosign verify ghcr.io/akrhin/mcprig:X.Y.Z-slim@sha256:<digest> \
  --certificate-identity 'https://github.com/akrhin/mcprig/.github/workflows/release.yml@refs/tags/vX.Y.Z' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
# workflow_dispatch identity carries the run ref, e.g. refs/heads/master:
cosign verify ghcr.io/akrhin/mcprig:X.Y.Z-slim@sha256:<digest> \
  --certificate-identity-regexp '^https://github\.com/akrhin/mcprig/\.github/workflows/release\.yml@refs/(tags/v[^/]+|heads/.+)$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

`gh attestation verify oci://ghcr.io/akrhin/mcprig:<tag>` does not apply:
provenance is not pushed to an OCI registry (`push-to-registry` is off; GHCR
trust is the cosign signature). The `protect release tags` ruleset (`target=tag`,
`refs/tags/v*`, active, creation/update/deletion) existed before; the
environment and preflight close the release gate.

Boundaries that remain with the owner (not simulated): Gitea registry images
(`.gitea/workflows/images.yml`) have no keyless signature or attestation (they
need an owner key or OIDC decision); git tags are annotated but not
GPG/SSH-signed (needs a key and policy); the Docker Hub mirror is unsigned (a
separate decision); `apk` packages in `Dockerfile` are not version-pinned (the
boundary is the base image digest); Gitea branch/tag protection was not verified
(API answers 403) and is not configured; the `protect release tags` ruleset
still lets the repository admin role bypass (an optional later tightening).

## Release checklist

`scripts/release.sh X.Y.Z` is the checklist, run in order; it is non-interactive.
It accepts an optional leading `v` and refuses a tag that already exists.
`--dry-run` shows the planned scope-check command (not executed) without
creating a tag or pushing.

```bash
scripts/release.sh 0.9.4 --dry-run   # read-only plan and preflight, exit 0
scripts/release.sh 0.9.4             # the whole procedure
scripts/release.sh 0.9.4 --no-push   # local steps through the gate, then stop
```

The eight steps it performs:

1. **Preflight.** `HEAD` on `master`, clean working tree, local `master` equal
   to `git ls-remote gh refs/heads/master`, tag `vX.Y.Z` absent locally and on
   GitHub, `master` protected with `enforce_admins` and at least one required
   check (the script prints the count). It also checks the release gate through
   the GitHub API (read-only): environment `release` exists with at least one
   required reviewer, `can_admins_bypass` is false, custom deployment policies
   allow branch `master` and tag `v*`, and an active tag ruleset covers
   `refs/tags/v*` (creation, update and deletion). In `--dry-run` misses are
   warnings and the exit code stays 0; the real run stops before creating a
   branch, tag or pushing. Any miss stops the run.
2. **Branch.** `git switch -c release/X.Y.Z` from `master`.
3. **Version bump.** The old version comes from
   `git describe --tags --abbrev=0`. `## [X.Y.Z] - YYYY-MM-DD` goes under
   `## [Unreleased]` in `CHANGELOG.md` and `CHANGELOG.ru.md`, and the link
   block at the bottom is updated: `[Unreleased]` leads to
   `compare/vX.Y.Z...HEAD`, `[X.Y.Z]` is added as
   `compare/vPREV...vX.Y.Z` (a repeated run does not duplicate either); the old
   version is replaced in `README.md`, `README.ru.md`, `docs/en/install.md`,
   `docs/ru/install.md`, `deploy/README.md`, `deploy/docker-compose.yml` and
   `server.json`; `SECURITY.md` moves to `X.Y.x`.
4. **Release scope and docs check.** `bash scripts/release-scope-check.sh
   --prev-tag vPREV vX.Y.Z` checks the target changelog section: category set,
   bump derived from its content, `BREAKING CHANGE:` markers, item and line
   caps and EN/RU parity; then `bash scripts/release-docs-check.sh vX.Y.Z`
   checks version pins (READMEs, install pages, `deploy/README.md`,
   `server.json`), the `Keep a Changelog 1.1.0, SemVer` header in both
   changelogs, the archive names against `.goreleaser.yaml` and `SECURITY.md`.
   A failure stops the run before the commit and the tag.
5. **Commit and tag.** The ten files are committed as `release: X.Y.Z` (no
   `v` in the message) and the annotated tag `vX.Y.Z` is put on that commit,
   not on the merge result.
6. **Gate.** `bash scripts/gate.sh` (not `--full`) on the tagged commit. A red
   gate stops the run before anything is pushed; the tag is still local.
7. **Publish.** Push only `release/X.Y.Z` to GitHub, open the pull request into
   `master`, wait for the required checks and merge; then fetch, fast-forward
   `master`, verify the tagged commit is in merged `master`, and push `vX.Y.Z`
   to GitHub; only after that push `master` and the tag to Gitea. If the checks
   or the merge fail, the tag stays local: fix on `release/X.Y.Z`, move the tag
   (`git tag -fa vX.Y.Z -m 'mcprig X.Y.Z'`), rerun the gate and repeat. If the
   tag push fails after the merge, `master` is merged and the tag is local, so
   rerun `git push gh vX.Y.Z` (then mirror to Gitea). If the release workflow
   fails after the tag reached GitHub, fix and re-run it, or delete the tag and
   any release by hand; there is no automatic rollback.
8. **Report.** Wait for `gh release view vX.Y.Z`, print the release URL and
   asset names (including `digests.txt`), the expected GHCR tags — including the
   flat `X.Y.Z` — with their `@sha256` digests and, best effort, the Gitea
   `images` run. A reporting failure does not fail the release.

## What goes into a release

Only user-visible change goes in: a new or changed public contract, config key,
CLI flag, panel surface, meta-tool or operator behaviour, a bug fix, or an
observable security or performance fix. Docs, tests, CI, internal refactors,
tooling and dependency chores never enter the changelog and never force a
release. P0 and P1 defects fixed and accepted are release-worthy; P2 stays in
the backlog for a later release.

A release ships when `## [Unreleased]` holds a release-worthy item and one of:
a security or critical P0–P1 fix (a one-item `PATCH` is enough); one coherent
theme of 3–20 items and at most 120 non-empty lines; or the owner explicitly
calls for it. Hard cap: 30 items or 200 non-empty lines in a released section —
split the release past either. Once `release/X.Y.Z` is cut the scope is frozen:
only release-blocking fixes enter; everything else stays in Unreleased. Old
sections are never rewritten: published sections are frozen, the policy applies
forward. Bump derivation and changelog rules: [versioning.md](../versioning.md).

## Image scan gate

One command runs the gate everywhere — `bash scripts/image-scan.sh <image>...` —
Trivy 0.69.3 in the `aquasec/trivy:0.69.3` container with `image --scanners vuln
--severity HIGH,CRITICAL --ignore-unfixed --exit-code 1`. The image is handed to
Trivy as a file (`docker save` into a container created up front, then
`docker cp`), not through the Docker socket: the socket is not mounted into the
Trivy container, and a path inside the Gitea job container does not exist on the
Docker host. A
HIGH or CRITICAL finding with an installable fix fails the step, so `ci` blocks
the pull request, while `release` and Gitea `images` stop before `docker login`:
no vulnerable image reaches a registry.

`.trivyignore` holds one class of exception: the 20 HIGH in the `tar` 7.5.22
that npm bundles in `node:24-alpine`. Upstream 8.0.x exists, but npm 11.21.x
still bundles 7.5.22: the update comes after an npm release. Every entry carries
`exp:2027-03-01`; after that date Trivy reports it again and the gate fails,
which forces a review. CRITICAL is never ignored.

`.github/workflows/image-scan.yml` rebuilds both targets from `master` every
Monday and runs the same gate without pushing: CVEs land in the base image and
the npm bundle with no commit here, so a PR build would never see them. A red
weekly run is the signal.

Docker Hub's own scan of the published tags will show a different, larger count:
it flags the pip bundle although the image's Python already distrusts the
compromised certificate (`CVE-2026-115557`), and maps package CVEs onto images
that never ship the affected binary (`sqlite3` CLI, busybox OpenRC `httpd`).
Use such a line as a lead, not a verdict: check the installed version against
Alpine secdb and whether the binary exists in the image.

When the gate fails:

- A package in the base image: rebuild first — `apk upgrade` in both runtime
  layers already picks up the branch's fixes. If that is not enough, move the
  base to the current `alpine:3.25` or `node:24-alpine`.
- A dependency inside the npm or Python bundle: update the base tag; there is no
  `apk` package to bump.
- No upstream fix exists: add the CVE to `.trivyignore` with a comment naming
  what carries it and a short `exp:` date. Never add a CRITICAL, and never lower
  the severity or drop `--ignore-unfixed` to get a green run.

## Extra checks before a release

Beyond `scripts/gate.sh`, a release can be rehearsed by hand:

```bash
gofmt -l .                              # empty
go build ./... && go vet ./...
go test ./... -race -count=1 -p 1 -timeout 20m # -p 1: manager and e2e share test ports 9200-9299
scripts/sandbox-e2e.sh                  # 15/15
goreleaser check
goreleaser release --snapshot --clean   # build the archives, publish nothing
```

`goreleaser` is not installed on the development host — CI does the real build.

## Pre-release acceptance

A release is accepted on the host before the tag, not after it. The owner runs
this when `dev` is feature-complete:

1. **Candidate from `dev`.** Branch from `gh/dev`, then `go build ./...` and
   `bash scripts/gate.sh --full` (sandbox, panel/GUI acceptance, contract-e2e,
   deploy matrix, image build and smoke). Record the command, the exit code and
   the log.
2. **Install over the current release.** Back up the installed binary, the
   registry, the panel `env`/`seed.json` and the systemd unit under
   `$MCPRIG_DATA_DIR/backups/<timestamp>-accept-<version>/`. Build the
   candidate with `-X main.version=<version>-pre.<sha>`, install it under a
   temporary name, `mv -f` it over `~/.local/bin/mcprig` and
   `systemctl --user restart mcprig.service`. Nothing is deleted.
3. **Acceptance on the installed build.** `mcprig --version`, `mcprig doctor`
   (`итог: 0 проблем`), `/healthz` of the panel and every set, one stop and
   start of each autostart set, `list_servers`, `list_commands` and
   `search_tools` over Streamable HTTP with a set key, the variable list
   without values, and the service journal with no new `ERROR`/`WARN` and no
   `закрытие менеджера … signal: killed`.
4. **Panel.** A headless browser walks Overview, Sets, a set's Overview,
   Servers, Tools, Search, Skills, Calls, Keys, Logs, All servers, Variables
   and Statistics in EN and RU, themes dark and w98, widths 375, 768 and 1280:
   no console error, no 404 asset, no horizontal overflow. The walkthrough GIF
   is re-recorded with `design/ui/capture-demo.cjs`.
5. **Ledger.** Every finding gets a severity, `file:line`, a reproduction and a
   proposed fix. A blocker is fixed in the same branch with a test, and the
   affected gates run again.
6. **Hand-off.** Only then does the acceptance prompt go to Hermes. A failed
   walk is fixed before the tag, never after it. The report of a run lives in
   `docs/history/audits/`.

## Version string

`-X main.version` carries the version; a plain `go build` prints `dev`. For the
images pass `--build-arg VERSION=0.6.3` — **without** the leading `v`: a value
that starts with `v` is rejected and the build fails.

## Install after release

Take the binary from the GitHub release rather than building it: a local
`go build` prints `dev`, because only the release build stamps `-X main.version`;
a local build is for pre-release checks and nothing else.

```bash
ver=X.Y.Z
gh release download "v$ver" --pattern "mcprig_${ver}_linux_amd64.tar.gz" --pattern checksums.txt
grep 'linux_amd64' checksums.txt | sha256sum -c -
tar -xzf "mcprig_${ver}_linux_amd64.tar.gz"
./mcprig --version                      # the release version, not dev
go version -m ./mcprig                  # module and toolchain build info
install -m 755 mcprig ~/.local/bin/.mcprig.new
mv -f ~/.local/bin/.mcprig.new ~/.local/bin/mcprig
systemctl --user restart mcprig.service
mcprig doctor
```

Copying over a running binary fails with `ETXTBSY`; installing under another
name and renaming does not. `mcprig doctor` should end with `итог: 0 проблем`,
and every set should answer its version.

## See also

- [versioning.md](../versioning.md) — what counts as the product version, the surface map and PR rules.
- [development.md](development.md) — build, tests, the live stand.
- [maintenance.md](maintenance.md) — ownership, support, dependencies and post-release.
- [install.md](../install.md) — archive contents, units, images, state directory.
- [troubleshooting.md](../troubleshooting.md) — a set that does not come back after the restart.

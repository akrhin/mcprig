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

1. Tag `vX.Y.Z` on `master`, push to GitHub first, then to Gitea. Before the
   tag, `bash scripts/release-docs-check.sh vX.Y.Z` must pass: it checks the
   version pins, the two builds described in `install.md`, the archive names
   against `.goreleaser.yaml`, and `SECURITY.md`.
2. GitHub `ci` runs on every push and pull request: `gofmt`, `go mod tidy -diff`,
   `go vet`, `go build`, cross-build for `darwin/arm64`, `darwin/amd64` and
   `linux/arm64`, `go test ./... -race -count=1 -p 1` with coverage uploaded as
   an artifact, `golangci-lint` (`.golangci.yml`: standard linters plus `gosec`,
   `bodyclose`, `errorlint`, `gocritic`, `noctx`, `unparam`), `govulncheck`,
   `gitleaks` over the whole history, `scripts/docs-check.sh`, `node --check
   web/app.js`. `docker build` of both image targets runs on a pull request
   only, and only when `Dockerfile`, `.dockerignore`, `.trivyignore`,
   `scripts/image-scan.sh`, `go.mod`/`go.sum` or `docker/` changed — the tag
   builds the images anyway, so a push to `master` does not repeat that work.
   The built images then pass `scripts/image-scan.sh`, which fails the pull
   request on a HIGH or CRITICAL finding with an installable fix.
3. GitHub `codeql` scans Go and the panel's JavaScript on every push and weekly;
   `.github/codeql/codeql-config.yml` keeps generated pages (`docs/diagrams/`)
   and UI mockups (`design/ui/`) out of the scan — they are output, not code;
   `dependency-review` fails a pull request that adds a dependency with a
   high-severity advisory.
4. GitHub `release` runs on the tag. `ci` does not run on tags, so the release
   workflow repeats the checks itself — `go vet ./...` and
   `go test ./... -race -count=1 -p 1` — before it publishes anything. Then
   `goreleaser release --clean --skip=publish` builds four platforms and
   `checksums.txt` and publishes nothing, `gh release` creates the page (or
   uploads into it) and forces `--draft=false --latest`, and `docker build`
   builds `<version>-slim` and `<version>-full` locally. `scripts/image-scan.sh`
   then scans both images and writes their CycloneDX SBOMs into `dist/`; only
   after the scan passes does `docker push` send `<version>-slim`,
   `<version>-full`, `latest` and `latest-full` to `ghcr.io/akrhin/mcprig`, and
   `gh release upload` attaches the SBOMs next to the archives. Nothing is
   published by hand. A published release is immutable: a re-run reads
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
   `scripts/release-notes.sh`; a build tag such as `v0.7.0-improved` reads the
   shared `## [0.7.0]` section.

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
A tag can be released by hand: `gh workflow run release.yml -f tag=vX.Y.Z`.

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
  base to the current `alpine:3.24` or `node:24-alpine`.
- A dependency inside the npm or Python bundle: update the base tag; there is no
  `apk` package to bump.
- No upstream fix exists: add the CVE to `.trivyignore` with a comment naming
  what carries it and a short `exp:` date. Never add a CRITICAL, and never lower
  the severity or drop `--ignore-unfixed` to get a green run.

## Before the tag

```bash
gofmt -l .                              # empty
go build ./... && go vet ./...
go test ./... -race -count=1 -p 1       # -p 1: manager and e2e share test ports 9200-9299
scripts/sandbox-e2e.sh                  # 14/14
goreleaser check
goreleaser release --snapshot --clean   # build the archives, publish nothing
```

`goreleaser` is not installed on the development host — CI does the real build.

## Version string

`-X main.version` carries the version; a plain `go build` prints `dev`. For the
images pass `--build-arg VERSION=0.6.3` — **without** the leading `v`: a value
that starts with `v` is rejected and the build fails.

## Putting a release on a host

```bash
tar -xzf mcprig_<version>_linux_amd64.tar.gz
grep 'linux_amd64' checksums.txt | sha256sum -c -
install -m 755 mcprig ~/.local/bin/.mcprig.new
mv -f ~/.local/bin/.mcprig.new ~/.local/bin/mcprig
systemctl --user restart mcprig.service
```

Copying over a running binary fails with `ETXTBSY`; installing under another
name and renaming does not. Then `mcprig doctor` should end with
`итог: 0 проблем`, and every set should answer its version.

## See also

- [development.md](development.md) — build, tests, the live stand.
- [install.md](../install.md) — archive contents, units, images, state directory.
- [troubleshooting.md](../troubleshooting.md) — a set that does not come back after the restart.

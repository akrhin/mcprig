[← Docs index](index.md)
EN · [RU](../ru/versioning.md)

# Versioning

The versioning specification: what the product version is, which surfaces carry
it, who bumps what, and which checks guard it. The step-by-step release
procedure lives in [dev/release.md](dev/release.md); this page owns the policy
and the surface map.

## What counts as the product version

[SemVer](https://semver.org/) `MAJOR.MINOR.PATCH`, published as a git tag
`vX.Y.Z`. The tag is the only version source: there is no version constant in
the tree. `cmd/mcprig/main.go` carries `var version = "dev"`; the release build
stamps it through `-X main.version={{ .Version }}` in `.goreleaser.yaml`, so a
plain source build prints `dev`. `mcprig --version` prints the bare version,
without the leading `v` ([cli.md](cli.md)). Images take
`--build-arg VERSION=X.Y.Z`; the `Dockerfile` rejects a value with a leading `v`
before compiling.

Pre-1.0 the numbers mean:

| Change | Bump |
| --- | --- |
| A fix that keeps every contract, config key and meta-tool schema as it was | `PATCH` |
| A new meta-tool, config key, flag, panel surface, or a behaviour change an operator can notice | `MINOR` |
| A breaking change: a renamed or dropped config key, an incompatible meta-tool or `/mcp` contract, a changed auth default | `MINOR` while pre-1.0, `MAJOR` after 1.0 |
| Docs, tests, CI, a refactor with no observable change | `PATCH`, or no release at all |

A breaking change ships in a `MINOR` only while pre-1.0; it must say so in its
changelog section and carry a migration note in [upgrading.md](upgrading.md).
A published tag is never moved and never deleted — a broken release gets a new
`PATCH`.

This page does not repeat the current release number: the live pins sit in
`server.json`, the READMEs and the install pages, and `release.sh` moves them.

## How a release ships

A release happens only on the owner's explicit word; green tests are not
permission. Who does what:

1. The owner gives the word and the number.
2. `scripts/release.sh X.Y.Z` runs from `master`: it bumps the nine files
   (both changelogs, both READMEs, both install pages, `deploy/README.md`,
   `server.json`, `SECURITY.md`), commits `release: X.Y.Z` — nothing else
   changes in that commit — and puts the annotated tag `vX.Y.Z` on it **before**
   the gate:
   `TestDocsVersionPins` reads `git describe --tags --abbrev=0`, so the gate
   must see the new tag. It runs `bash scripts/gate.sh`, pushes the branch and
   the tag, opens a pull request into `master`, and only then pushes `master`
   and the tag to Gitea.
3. GitHub's `release` workflow builds the archives and images, scans them,
   records the image digests in the release notes and `digests.txt`, and
   publishes the release page. Notes are the tag's `CHANGELOG.md` section, cut
   by `scripts/release-notes.sh`.
4. Gitea's `images` workflow builds the same two targets and fills the host
   registry.

The full procedure, preflight and traps: [dev/release.md](dev/release.md).

Latest published release: the newest annotated tag `vX.Y.Z` on its
`release: X.Y.Z` commit. [dev/release.md](dev/release.md) lists every tag the
release workflow pushes, including the flat GHCR tag. No known deviations are
open.

## What affects what

Stamped at build time, from the tag alone:

| Surface | Where | Who bumps | Check |
| --- | --- | --- | --- |
| Binary version | `cmd/mcprig/main.go` (`var version`), `.goreleaser.yaml` ldflags | the tag, via `-X main.version` | `mcprig --version`; a source build prints `dev` |
| Image build version | `Dockerfile` (`ARG VERSION`) | CI, `--build-arg VERSION` from the tag | the build rejects a leading `v` |
| Archive names | `.goreleaser.yaml` (`mcprig_X.Y.Z_<os>_<arch>`) | the tag | `scripts/release-docs-check.sh` |

Pinned in the tree, bumped by `scripts/release.sh` in the `release: X.Y.Z`
commit:

| Surface | Where | Who bumps | Check |
| --- | --- | --- | --- |
| Package version and image identifier | `server.json` | `release.sh` | `release-docs-check.sh`, `TestDocsVersionPins` |
| Archive links `vX.Y.Z` (the `latest` image mention is not pinned) | `README.md`, `README.ru.md` | `release.sh` | `release-docs-check.sh`, `TestDocsVersionPins` |
| Image pins `X.Y.Z-slim`/`-full`, `VERSION=X.Y.Z`, archive names | `docs/en/install.md`, `docs/ru/install.md` | `release.sh` | `release-docs-check.sh`, `TestDocsVersionPins` |
| Image examples `X.Y.Z-slim`/`-full` | `deploy/README.md` | `release.sh` | `release-docs-check.sh` |
| `## [Unreleased]` → `## [X.Y.Z] - date` | `CHANGELOG.md`, `CHANGELOG.ru.md` | `release.sh` | `release-notes.sh` reads the tag's section |
| Supported branch `X.Y.x` | `SECURITY.md` | `release.sh` | `release-docs-check.sh`, `TestDocsVersionPins` |

Manual surfaces — `release.sh` does not touch them:

| Surface | Where | Who bumps | Check |
| --- | --- | --- | --- |
| Per-release migration sections | `docs/en/upgrading.md`, `docs/ru/upgrading.md` | the author, by hand | review |
| Compose images track `latest` / `latest-full`, no numeric pin | `deploy/docker-compose.yml` | nobody, by design | — |
| `releases/latest` link, untagged image name | `site/index.html` | nobody | none |
| Compare links at the bottom (`Unreleased` → the last tag) | `CHANGELOG.md`, `CHANGELOG.ru.md` | by hand | none |

Internal carriers — not the product version, see below:

| Surface | Where | Who bumps | Check |
| --- | --- | --- | --- |
| `skills.lock.json` format `version` and per-entry `hashVersion` | per set, in the data directory; not committed | the code writes version 2; legacy v1 entries migrate on first sight | `internal/toollock` |
| MCP wire revision | default `2026-07-28`; stdio downstream pinned to `2025-11-25` (`internal/downstream/connect.go`) | the code, with SDK upgrades | [architecture.md](architecture.md) |
| Go toolchain | `go.mod` (`go 1.27.5`), CI `GO_VERSION` | by hand, in a PR | the build |

## Channels and image tags

Two builds ship: `slim` (the default) and `full`.

| Channel | Tags | Filled by |
| --- | --- | --- |
| GHCR `ghcr.io/akrhin/mcprig` | `X.Y.Z-slim`, `X.Y.Z-full`, `latest`, `latest-full`, and the flat `X.Y.Z` (tagged from `slim`) | GitHub `release` workflow |
| Docker Hub `docker.io/akrhin/mcprig` | `X.Y.Z-slim`, `X.Y.Z-full`, `latest`, `latest-full`, and the flat `X.Y.Z` (tagged from `slim`) | the same workflow, only when `DOCKERHUB_TOKEN` is set; a mirror failure does not fail the release |
| The host registry | `X.Y.Z-slim`, `X.Y.Z-full`, `latest`, `latest-full` — no flat `X.Y.Z` | Gitea `images` workflow only |

The flat tag exists because `server.json` names the package as
`ghcr.io/akrhin/mcprig:X.Y.Z` and the MCP registry checks exactly that tag. GHCR
and Docker Hub carry it; the host registry has no flat tag — an asymmetry of the
current state, not a design choice.

`latest` and `latest-full` always point at the newest release, never at a
branch. There is no floating `X.Y` tag.

Every release records the digest (`@sha256:…`) of all five GHCR tags in its
release notes and the `digests.txt` asset, and `scripts/release.sh` prints them
in the report. A digest is immutable, while `latest`/`latest-full` stay the
default for compose and the install path; the override is documented in
[install.md](install.md) and `deploy/README.md`.

History: `0.7.0` was the only two-build exception (`0.7.0-baseline` and
`0.7.0-improved`). Those tags exist in git history, but the current scripts no
longer handle a build suffix: `scripts/release-notes.sh` looks for the exact
`## [tag]` section and `release-docs-check.sh` accepts only `X.Y.Z`.

## Separate versions inside the product

- **`skills.lock.json`** lives per set in the data directory and is not
  committed. The file format version is 2 and each entry carries `hashVersion`
  2 (`internal/toollock/toollock.go`). The version lives on the entry, not only
  on the file: an entry not re-seen after an upgrade keeps v1 and its hash is
  checked against the old canon; legacy v1 entries migrate one by one on first
  sight. This is an approval-lock format, not a product version.
- **MCP protocol revision** is separate from the product version. The default
  wire revision is `2026-07-28`; stdio downstreams stay pinned to `2025-11-25`
  (`internal/downstream/connect.go`). The wire behaviour — stateless `POST`
  (SEP-2567), `subscriptions/listen` (SEP-2575), `traceparent` forwarding
  (SEP-414) — is described in [architecture.md](architecture.md).
- **Go toolchain**: `go.mod` requires `go 1.27.5` and CI pins the same
  `GO_VERSION`. The module path `github.com/akrhin/mcprig` carries no `/vN`
  suffix; Go requires one only from v2 onward.
- **Spec layer**: capability specs live in `openspec/specs/`; they are
  versioned with the repository and `CHANGELOG.md`, not by a separate spec
  version.

## Rules for PRs

- A changelog entry goes under `## [Unreleased]` in `CHANGELOG.md` (and its RU
  mirror). `CHANGELOG.md` is the only release-notes source: Keep a Changelog
  sections Added / Changed / Fixed / Removed / Security, highest impact first.
- Never bump version pins in a PR. `server.json`, the READMEs and the install
  pages belong to `release.sh`; `TestDocsVersionPins` fails a PR that pins ahead
  of the tag.
- Docs, tests and CI changes ride along as `PATCH` or wait for the next
  release — they do not force one.
- A breaking change pre-1.0 rides in a `MINOR`, says so in its changelog
  section, and carries a migration note in `upgrading.md`.

## Checks before a tag

- `bash scripts/gate.sh` — `gofmt`, `go build`, `go vet`,
  `go test ./... -race -count=1 -p 1 -timeout 20m`, `scripts/docs-check.sh`. `release.sh`
  runs exactly this on the tagged commit.
- `bash scripts/gate.sh --full` — adds the bwrap sandbox e2e, the panel
  acceptance walk (Playwright), the contract-e2e run (password-protected panel,
  `E2E_AUTH=1`), the deploy-matrix acceptance and the Docker image build/smoke
  (`scripts/image-smoke.sh`: `slim` and `full` build, `serve --version`,
  `/healthz` smoke).
- `bash scripts/contract-e2e.sh` — the contract against the frozen TypeScript
  reference. It runs locally in `gate.sh --full` and in the CI `contract-e2e`
  job; `release.sh` runs plain `gate.sh`, so it does not invoke it on the tag.
- The Docker smoke lives in `scripts/image-smoke.sh` (builds `slim` and `full`,
  checks `serve --version`, panel `/healthz` and the full `npx` smoke): `gate.sh
  --full` runs it locally, the CI `docker` job runs `--scan` (the same smoke plus
  the scan gate) on every PR/push, and `make ci-image` uses it.
- Extra manual rehearsal (`goreleaser` snapshot and friends):
  [dev/release.md](dev/release.md), "Extra checks before a release".

## Best practices and what applies to us

The sections above describe what is implemented. This one compares the spec
with published practice. Everything in the Adopt column is a proposal, not a
commitment: nothing below is done unless the page above already says it is
implemented. The "today" column is verified current state.

| Practice | What the source recommends | How we do it today (fact) | Gap | Adopt | Cost |
| --- | --- | --- | --- | --- | --- |
| SemVer 0.x ([item 4](https://semver.org/#spec-item-4)) | "Major version zero (0.y.z) is for initial development. Anything MAY change at any time." | Stricter house rule: breaking = MINOR pre-1.0, MAJOR after; the changelog must say so and carry a migration note (above). | Nothing enforces the note. | Keep the stricter rule; no automation. | Zero. |
| Single source, generated pins ([GoReleaser](https://goreleaser.com/customization/templates/), [release-please](https://github.com/googleapis/release-please)) | Stamp from one source; release-please automates bumps and changelogs but "does not handle publication to package managers". | The tag is the source; goreleaser stamps the binary. `release.sh` runs an unanchored global `sed` over six files, `SECURITY.md` separately; `TestDocsVersionPins` derives the version from `git describe` and checks containment. | A blanket sed can rewrite an unrelated occurrence; no anchored patterns, no expected match counts, no generated pin block. | Yes, later: anchored per-surface rewrites plus match counts. No release-please: merge-commit history, bilingual hand-curated changelog, human-gated release. | Medium: ~20 lines in `release.sh` + counts. |
| Immutable tags, digests ([Docker](https://docs.docker.com/build/building/best-practices/)) | Tags are mutable; a digest is immutable. | GHCR carries `X.Y.Z-slim`/`-full`, `latest`/`latest-full`, flat `X.Y.Z`; the host registry the same without the flat tag. Policy forbids moving a published tag; the registry does not enforce it. Every release records the `@sha256` digest of each GHCR tag in its notes and `digests.txt`, and `release.sh` prints them; compose tracks `latest` by design. | None: digests are published with every release and the `@sha256` override is documented. | Done: publish the digest next to each tag, document the `@sha256` override. Keep `latest` — the compose/install path needs it. | Small: report output + docs. |
| Provenance, signing, SBOM ([SLSA](https://slsa.dev/), [attestations](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds), [cosign](https://github.com/sigstore/cosign), [CycloneDX](https://cyclonedx.org/)) | SLSA L1/L2 provenance, artifact attestations, keyless signing, machine-readable SBOM. | Trivy scan gate and CycloneDX SBOMs exist (`image-scan.sh` writes, `release.yml` uploads). Images are single-arch linux/amd64 — no buildx, no platforms; archives cover linux/darwin × amd64/arm64. No cosign, no attestation, no `id-token: write` outside `pages.yml`. | Unsigned, unattested, amd64-only images. | Signing + attestation later: two steps + `id-token: write`, GHCR is public. Multi-arch: no — no arm64 image demand, archives cover arm64, buildx+QEMU doubles build cost. | Low for signing; high for multi-arch. |
| Digest pins in deployment ([Docker](https://docs.docker.com/build/building/best-practices/)) | A digest pin guarantees the same image but opts out of automated fixes. | Compose defaults to `latest`/`latest-full` and accepts `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL`; the `@sha256` override is documented, and `deploy/README.md` pins are bumped by `release.sh` and checked by `release-docs-check.sh`. | None: the default compose still tracks `latest` by design. | Done: document `MCPRIG_IMAGE=…@sha256:…` and make the README pin part of the release check; no digest pin as the default. | Docs only. |
| Changelog discipline ([Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/), [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/)) | Added/Changed/Deprecated/Removed/Fixed/Security, Unreleased on top, dates, linkable versions; fix→PATCH, feat→MINOR, breaking→MAJOR. | Both changelogs declare `Keep a Changelog 1.1.0, SemVer` in the header, enforced by `release-docs-check.sh`; Added/Changed/Fixed dominate; Docs/Internal also appear; Deprecated/Removed/Security unused; compare links current (`Unreleased` → latest `vX.Y.Z...HEAD`, all release links defined). Subjects mostly conventional but merge commits dominate; no release-please config; goreleaser changelog inert — publish is skipped. | Deprecated/Removed/Security unused; automation would fight the bilingual hand-curated changelog. | Done: header declaration enforced; use Deprecated/Removed/Security when relevant. No to release-please. | Minutes for the fixes; high for automation. |
| Prerelease channel ([SemVer item 9](https://semver.org/#spec-item-9)) | `-rc.N` identifiers, lower precedence than the release. | `release.sh` and `release-docs-check.sh` accept only `X.Y.Z`; `release-notes.sh` wants an exact section; both tag workflows trigger on any `v*` and unconditionally move `latest`/`--latest`. | An rc tag today would run the whole publish path and move `latest` — or fail in the notes step. | Later, only if an rc channel is wanted: touches the `release.sh` regex, both check scripts, `release-notes.sh`, the `latest` guards in both workflows. | Medium: 5 files. |
| Support window ([Go policy](https://go.dev/doc/devel/release)) | No SemVer rule; Go supports a release until two newer majors exist. | `SECURITY.md` promises fixes for the current minor only (`X.Y.x`), enforced by `release-docs-check.sh` and `TestDocsVersionPins`. | A user on the previous minor has no backport path. | No change now; at 1.0 state "latest minor + previous minor for security fixes" explicitly. | Zero now. |
| Deprecation policy ([SemVer item 7](https://semver.org/#spec-item-7)) | Deprecating public API requires a MINOR bump; Keep a Changelog has a Deprecated category. | No policy; only markers in code and docs (the `namesOnly` spelling of `detail`, protocol-driven deprecations) with no stated removal release. | No window, no "deprecated in X, removed in Y" promise. | Later: one paragraph — deprecated in a MINOR, `### Deprecated`, removal no earlier than the next MINOR. Enough for one maintainer. | Low. |
| Protocol version ≠ product version ([MCP](https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning)) | Date-based revisions `YYYY-MM-DD`, incremented only on backwards-incompatible changes. | Wire `2026-07-28`, stdio downstream pinned to `2025-11-25`; no code ties the revision to `main.version`; this page and `architecture.md` already separate them. | None in substance; `architecture.md` could link the official versioning page. | No change. | Zero. |

**Priority**

- 0.10: anchored pin rewrites with match counts in `release.sh`; signing + provenance attestation; the deprecation paragraph; the rc channel only if wanted. Bounded changes with real value; rc needs workflow guards.
- Later: multi-arch images; release-please/Conventional Commits automation; digest pins as the compose default. Cost or conflict with the current design.

## See also

- [dev/release.md](dev/release.md) — the release procedure, step by step.
- [install.md](install.md) — archives, images, units, state directory.
- [cli.md](cli.md) — `--version` and the flags.
- [../../CONTRIBUTING.md](../../CONTRIBUTING.md) — contribution rules.
- [architecture.md](architecture.md) — processes, HTTP transport, protocol
  revisions.

[← Docs index](../index.md)
EN · [RU](../../ru/dev/maintenance.md)

# Maintenance and support

Who decides, where reports go, how dependencies and scans are handled, and what
happens after a release. The release checklist, version rules and build gates
live on their own pages; this playbook links to them instead of repeating them.

## Ownership and decisions

mcprig has one maintainer and owner, `akrhin` ([CONTRIBUTING.md](../../../CONTRIBUTING.md),
[SECURITY.md](../../../SECURITY.md)). The owner alone decides on cutting or
publishing a release or tag, on 1.0.0, on contract changes, and on anything
irreversible or outside a requested scope. Agents follow the repository rules
inside a bounded task and stop for an owner decision when a step is irreversible
or goes beyond the request. No response times, fix deadlines or SLA are promised.

## Start here

Read in this order: [README.md](../../../README.md) → [docs index](../index.md) →
[codemap.md](../../../codemap.md) → [development.md](development.md) /
[release.md](release.md) / [versioning.md](../versioning.md) / this page. Each
fact has one canonical page: link to it instead of copying thresholds, checklists
or lists.

## Support policy

Only the latest release gets fixes; at the moment that is 0.11.x
([SECURITY.md](../../../SECURITY.md)). The `latest` and `latest-full` image tags
follow the latest release. One maintainer runs support, with no SLA.

Report bugs and feature requests as GitHub issues using the repository
templates; GitHub is the source of truth, Gitea is a mirror. Report security
problems privately through GitHub Security Advisories:
<https://github.com/akrhin/mcprig/security/advisories/new> — never a public
issue, pull request or discussion. Include the version (`mcprig --version` or
the image tag), OS and architecture, install method, component (`serve`,
`panel`, `stdio`, `init`, `doctor`, `warm`), the exact command or request and
the exact error line or log. Most CLI, daemon, API and MCP errors are in
Russian; technical and OS errors may be in English.

Supported delivery channels:

- GitHub Releases: archives for linux and darwin on amd64/arm64 built by
  `goreleaser`, with `checksums.txt` and SBOMs; Windows is built from source and
  tested on `windows-latest`, with no release archive in this phase.
- Container images `ghcr.io/akrhin/mcprig` `slim` and `full` (linux/amd64);
  Docker Hub `docker.io/akrhin/mcprig` is a mirror when the token is configured;
  the Gitea host registry is served by a separate workflow.
- MCP Registry `io.github.akrhin/mcprig`, from `server.json` published in
  `release.yml`; GitHub Pages from `site/`.

No other external listings are confirmed.

## Issue triage and support workflow

1. Reproduce the report on the stated version, platform and install channel.
2. Check the version, platform and channel; confirm the behaviour still happens
   on the latest release.
3. Locate the code path by the exact error or log string.
4. Add a regression test for a behaviour bug.
5. Fix through the normal branch and review flow; release by
   [versioning.md](../versioning.md) and [release.md](release.md).
6. Close only after checking the installed build or release, and link the
   version or commit in the issue.

For a duplicate, link the existing issue and close with a reason. For an invalid
or out-of-scope report, say why and link the relevant docs or issue. Security
reports never go into a public issue; keep them in the private advisory.

## Compatibility and deprecation

Pre-1.0 SemVer and bump rules are owned by [versioning.md](../versioning.md);
do not restate the table here. Breaking changes carry migration notes in
`CHANGELOG.md` and [upgrading.md](../upgrading.md). Deprecation and removal are
announced through the `Deprecated` and `Removed` CHANGELOG categories and the
matching note in `upgrading.md`. Configuration, data and API compatibility is
documented in `upgrading.md` and `CHANGELOG.md`; no promise exists beyond what
those pages state. 1.0.0 is a separate owner decision, and any post-1.0
compatibility promise must be written into those docs when it is made.

## Dependencies, toolchain, images and scans

Dependabot runs weekly on Monday: gomod group `go-dependencies`, github-actions
group `actions`, and docker, with the open-PR limits in
[.github/dependabot.yml](../../../.github/dependabot.yml). Every update needs
green CI; Go and Docker bumps stay manual and need the owner's review. All
three ecosystems target `dev`, and no workflow auto-merges a Dependabot pull
request; a person merges or CI does.

Toolchain, dependency and action pins live in [go.mod](../../../go.mod),
[.github/workflows/](../../../.github/workflows/) (and
[.gitea/workflows/](../../../.gitea/workflows/)), and [Dockerfile](../../../Dockerfile);
updates to them (action and node assets included) are internal changes: no
CHANGELOG line unless users observe a change. The `slim` and `full` image targets
and their bases are defined in the `Dockerfile`; `full` adds node and uv for
npx/uvx servers.

CI scans and checks: verify, lint, `govulncheck`, `gitleaks` over the whole
history, docs, web, acceptance, sandbox-e2e, contract-e2e and the docker
image-smoke `--scan`; exact CI jobs are in
[ci.yml](../../../.github/workflows/ci.yml); image-scan versions are in
[release.md](release.md) and [scripts/image-scan.sh](../../../scripts/image-scan.sh). CodeQL runs on push to `master`,
every pull request and a weekly cron for `go` and `javascript-typescript` with
`security-and-quality`. Dependency review fails a pull request at
`fail-on-severity: high`. The Trivy gate and its thresholds are in
[release.md#image-scan-gate](release.md#image-scan-gate). The weekly
`image-scan.yml` runs on cron and manual dispatch and never pushes images. The
owner or maintainer updates bases, actions and toolchain, reviews Go and Docker
Dependabot pull requests and ships them through the release process.

## Tool-out dumps

Truncated answers live under `<state>/sets/<id>/tool-out/` (or `<state>/tool-out/`
for a manual `serve`/stdio): `<16 hex>.txt` (`0600`), `<16 hex>.owner` (`0600`,
caller fingerprint and dump token), and for a full raw `CallToolResult` dump
(mixed spill or raw fallback) a `<16 hex>.raw` sidecar (`0600`) containing
`call_tool_result_v1`; text spills have no `.raw`. HTTP `GET /tool-out/<name>`
exposes that kind as `X-Mcprig-Dump-Kind: call_tool_result_v1`, and nested
restore reads the sidecar or header instead of any field in the body. Sweep
removes `.raw` with its dump and sweeps orphan `.raw` files; `Usage` ignores
them. Never put dump type in user JSON.

## Release operations and post-release

Follow [release.md](release.md) and [versioning.md](../versioning.md); this page
does not repeat the checklist, thresholds or steps. The release branch
`release/X.Y.Z` freezes scope: only blocking fixes go in.

Channels are those listed under Support policy. After a release verify on the
installed artifact or image: `mcprig doctor` ends with `итог: 0 проблем`;
release assets, `checksums.txt`, digests and SBOMs are present; image tags
follow the documented channels; `server.json` and the MCP Registry entry carry
the new version; version pins, links and `CHANGELOG.md` are consistent. External
listings and mirrors are updated only where confirmed.

## Incidents, rollback and yank

Published tags and CHANGELOG sections are immutable; see
[versioning.md](../versioning.md) for the freeze policy.
A bad release is fixed forward with a new PATCH or MINOR according to
[versioning.md](../versioning.md); a broken release is marked `[YANKED]` in
`CHANGELOG.md` per Keep a Changelog when the owner decides. Withdrawing or
changing a GitHub release is an owner decision; tell users, update docs and
[upgrading.md](../upgrading.md), and give the rollback path from that page.
Security fixes go through the private advisory channel in
[SECURITY.md](../../../SECURITY.md). Never delete other people's data or tags,
and do not invent incident procedures.

## Documentation and codemap upkeep

English is canonical and Russian is its mirror, following the repository rules
in [AGENTS.md](../../../AGENTS.md); `bash scripts/docs-check.sh` covers relative links,
`docs/forbidden.txt`, orphan pages, EN/RU file parity, `docs/anchors.txt` and
TestDocs. A new page must be listed in both indexes and have a See also section.

`CHANGELOG.md` lists only user-visible changes under `## [Unreleased]`; internal
work gets no line and the PR says "no user-visible change"; published sections
are not rewritten. Update `codemap.md` when code or directory composition
changes, and `.slim/codemap.json`; use `node scripts/codemap.mjs changes --root
./` and `update --root ./`. `file:line` links in codemaps are maintained by
hand. No personal paths, internal hosts, secrets or forbidden strings
(`docs/forbidden.txt`).

## Quality gates, review, cleanup

Run `bash scripts/gate.sh` (or `make ci`, which adds `golangci-lint` and
`gitleaks` and already runs the gate); `bash scripts/gate.sh --full` adds
sandbox-e2e (bubblewrap), panel/GUI acceptance, contract-e2e, deploy-matrix and
image build with smoke. The test gate, its required flags and its port range are
in [development.md](development.md). Never
weaken a check or use `--no-verify`; red CI blocks merge and release. Review
comes from fresh context, not the author (arbiter role). One commit carries one
meaningful change: Conventional Commits with a Russian subject, as in
[CONTRIBUTING.md](../../../CONTRIBUTING.md). Clean up worktrees, merged
branches, test containers and temporary files; never print secrets.

## Agent onboarding checklist

- [ ] Read `README.md` and [docs index](../index.md).
- [ ] Read `codemap.md`, and the directory codemap for deeper work.
- [ ] Read this playbook, then `development.md`, `release.md` and
  `versioning.md` as the task needs.
- [ ] Check [CONTRIBUTING.md](../../../CONTRIBUTING.md) for branch, commit and
  PR rules, and [SECURITY.md](../../../SECURITY.md) for the private channel.
- [ ] Read [upgrading.md](../upgrading.md) before changing user-facing behavior.
- [ ] Know the gates: `bash scripts/gate.sh`, `make ci`, `bash scripts/gate.sh --full`.
- [ ] Know where the test gate and its port range are documented:
  [development.md](development.md).
- [ ] Never use `--no-verify`, weaken checks or print secrets.
- [ ] Work on a branch from `dev`; never commit to `dev` or `master` directly.
- [ ] Do not tag, release or publish without the owner's explicit word.
- [ ] Update EN and RU docs, indexes and CHANGELOG only for user-visible
  changes; clean up your worktrees, containers and temp files.

## See also

- [release.md](release.md) — what happens on a tag, as a checklist.
- [versioning.md](../versioning.md) — versions, release scope, CHANGELOG rules.
- [development.md](development.md) — build, tests, the live stand.
- [upgrading.md](../upgrading.md) — compatibility notes and rollback.
- [CONTRIBUTING.md](../../../CONTRIBUTING.md) — branches, commits, PRs.
- [SECURITY.md](../../../SECURITY.md) — support window and private reporting.
- [docs index](../index.md) — all product pages.

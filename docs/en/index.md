EN · [RU](../ru/index.md)

# mcprig documentation

mcprig is a single static binary that puts many MCP servers behind one endpoint:
a client sees ten meta-tools instead of every tool of every server, and each
*set* runs as its own supervised process with its own port and key. The same
binary also carries the registry, the supervisor and the web panel.
0.9.0 is one build: it carries `search_tools` — the tenth meta-tool, turning a
task in words into one ready call — catalog `detail` levels and prewarm/idle
unload. Since 0.8.0 it also carries its own embedded skills, skills from the
data directory, and downstream servers' skills aggregated under quarantine;
0.9.0 adds an inventory with origin, approved copies served when the upstream is
down, and a panel editor for set skills ([skills.md](skills.md)). Since then a
server can serve skills straight from a `skillsDir` — `skillsPriority` picks the
source — under the same quarantine and approved copies, `skills/list` paginates,
a set gained `autostart` and `resume`, and CI runs the deploy-matrix acceptance
pass while a local `make ci` repeats the required checks; the per-release list
is in [CHANGELOG.md](../../CHANGELOG.md). Version 0.7.0 shipped as two builds,
baseline and improved; that is history ([release-0.7.0.md](release-0.7.0.md)).

Everything below is written against the shipped binary. Numbers, flag names and
error strings are the real ones; if a page and the binary disagree, the binary
wins — open an issue.

## Three ways in

**Put it up.** Take a release archive or an image, install the systemd unit,
then run `mcprig doctor` once: it checks the config, the sets, the keys, the
secrets and the listening ports in one pass.
→ [install.md](install.md), then [cli.md#doctor](cli.md#doctor).

**Configure and connect.** One `servers.json` describes a set; the panel edits
it too. Get a client fragment with `mcprig init`, hand it the set's key, and the
client will see the meta-tools.
→ [configuration.md](configuration.md) → [cli.md#init](cli.md#init) →
[meta-tools.md](meta-tools.md).

**Develop.** Build, run the test gate (`-p 1` is not optional), drive the live
stand against real servers, then cut a release.
→ [dev/development.md](dev/development.md) → [dev/release.md](dev/release.md).

## Pages

| page | what is inside |
| --- | --- |
| [install.md](install.md) | release archives and what they contain, systemd user units, Docker `slim`/`full`, the state directory on disk |
| [configuration.md](configuration.md) | every field of `servers.json`: servers, `sandbox`, secrets, `transport`, `permissions`, `oauth`, and what happens to a broken entry |
| [cli.md](cli.md) | the ten subcommands with real output: `serve`, `stdio`, `auth`, `panel`, `init`, `doctor`, `warm`, `approve`, `status`, `logs`; `tool-out` retention |
| [panel.md](panel.md) | what the panel shows, the HTTP API behind it, call history, health, and how access is checked |
| [meta-tools.md](meta-tools.md) | the ten tools a client sees, exact response shapes, error text, secret scrubbing, counters |
| [skills.md](skills.md) | the skills a set serves over the MCP skills extension — its own (embedded and from its data directory), aggregated from admitted downstream servers, and read from a server's own `skillsDir`: discovery, namespace, manifest, limits, quarantine, and how opencode picks one up |
| [architecture.md](architecture.md) | how the processes fit together, why each set is its own process, health, statistics, OAuth |
| [release-0.7.0.md](release-0.7.0.md) | the two 0.7.0 builds side by side: the baseline, what the improved build adds, and how to choose |
| [alternatives.md](alternatives.md) | other proxies and gateways, the honest comparison, and where mcprig is weaker |
| [troubleshooting.md](troubleshooting.md) | symptom → cause → what to do, from the incidents that actually happened |
| [upgrading.md](upgrading.md) | version-by-version upgrade notes from 0.6.0 to 0.9.5, symptom → fix, and how to roll back |
| [glossary.md](glossary.md) | set, meta-tool, downstream/upstream, tool-out, sandbox, hook, warm |
| [versioning.md](versioning.md) | the product version: what counts as it, how a release is cut, every place a version pin lives, image channels, separate internal versions, PR rules |
| [dev/development.md](dev/development.md) | requirements, build, the test gate, the contract suite, the live stand |
| [dev/release.md](dev/release.md) | tag → CI → archives → mirror, as a checklist |
| [dev/maintenance.md](dev/maintenance.md) | ownership and decisions, support policy, dependency and scan handling, release operations, incidents and rollback, docs upkeep |
| [agentbench-testing.md](agentbench-testing.md) | the AgentBench measurement programme: what counts as success, every reviewed number, and what those numbers do and do not support |
| [agentbench-sandbox.md](agentbench-sandbox.md) | the benchmark sandbox: trust boundaries, measurement invariants and residual risk |
| [agentbench-arms.md](agentbench-arms.md) | benchmark arms — baseline, improved, conveyor — and the code path that separates them |
| [agentbench-adoption.md](agentbench-adoption.md) | the adoption branch side by side with the release: what it adds and what the 60-pair A/B measured |

The [diagram index](../diagrams/index.md) collects the standalone HTML/PNG
diagrams: why mcprig, capabilities, architecture, and the `search_tools` path.

The live stand against real MCP servers is described in
[dev-real-servers.md](../dev-real-servers.md) — internal notes, in Russian.

The archived working requirements spec for external skill sources is
[spec-skills-external-sources-2026-12-10.md](../history/spec-skills-external-sources-2026-12-10.md)
— internal, in Russian.

## Archive

[history/](../history/index.md) holds the process artefacts: the Go rewrite plan,
decisions, proposals, audits, research and the frozen contracts of the rewrite
era. It is a record of *why* things were done, not documentation of how the
product behaves today — those pages are not updated. History is in Russian.

## Language

Every product page exists in English (the canonical text) and Russian
(`../ru/`, a translation of the same page). `docs/CURRENT-GOAL.md`,
`docs/decisions/`, `docs/checkpoints/` and everything under `history/` are
internal and stay in Russian; decisions and checkpoints are internal HDAE
records.

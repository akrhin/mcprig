[← Docs index](index.md)
EN · [RU](../ru/glossary.md)

# Glossary

The words this documentation uses in a narrow sense, with the place they come
from. Where a term is a config key, the key is spelled as in the file.

**set** (also *набор*) — a named group of MCP servers published at one endpoint
with one port and one key. A set is configured by a single `servers.json` and runs
as its own process (`mcprig serve --config …`), supervised by the panel. All ten
meta-tools belong to a set, and the same server may appear in two sets with two
independent processes. See [configuration.md](configuration.md#top-level) and
[architecture.md](architecture.md#one-process-per-set).

**nested set** (also *вложенный набор*) — a downstream that is itself a set,
detected at initialize: the handshake names it `mcprig` and its catalog has
`list_servers` and `invoke_command`. Its servers are reached as
`<set>/<server>`; the outer set keeps the policy, the descriptor lock and the
physical slot, the inner set keeps its own config and checks its own rules. See
[meta-tools.md#nested-sets](meta-tools.md#nested-sets).

**path** (`<set>/<server>`) — an address of a nested server in the `server`
field: at most four `/`-separated segments, i.e. up to three nested sets between
the outer set and the leaf. Automatic expansion and the search index stop at two
nested levels below the outer set; a deeper server is reached only by the
explicit path. An exact server name in the config beats the same string read as
a path. See [meta-tools.md#nested-sets](meta-tools.md#nested-sets).

**depth** — the optional `list_servers` and `list_commands` input that says how
far to expand a nested set: `1` by default, `2` at most. It is a per-call input,
not a config field. See [meta-tools.md#nested-sets](meta-tools.md#nested-sets).

**meta-tool** — one of the ten `tools/list` entries a client of a set sees:
`list_servers`, `search_tools`, `list_commands`, `describe_commands`, `invoke_command`,
`invoke_many`, plus `list_resources`, `read_resource`, `list_prompts`,
`get_prompt` for the servers that expose resources or prompts. The tools of the
servers behind the set are never listed to the client; they are reached through
`invoke_command`. See [meta-tools.md](meta-tools.md).

**downstream** — the actual MCP server behind the proxy: a stdio process mcprig
spawns, or a remote HTTP endpoint. The Go package is `internal/downstream`. The
same server is called **upstream** where the direction of one call matters (the
server sits upstream of the hop); here the two words name the same thing.

**tool-out** — `<state dir>/tool-out/` (`MCPRIG_DATA_DIR` when set, otherwise
the default state directory, not `$TMPDIR`), where an answer cut by `maxBytes` is
written in full; the truncation marker names it by that path with `?t=<token>`
for stdio and for an open HTTP set, and by an absolute
`http://host:port/tool-out/<set>/<name>?t=<token>` URL for a keyed HTTP set (a
manual keyed serve without a set id drops `<set>` from the path; the relative
`/tool-out/<name>?t=<token>` form remains only for an empty `Host`, and readers
accept both shapes). Files live 24 hours; the directory is capped at 256 MiB,
oldest first. Each set started by the panel has its own `sets/<id>/tool-out/`.
See [cli.md#tool-out-retention](cli.md#tool-out-retention).

**skill** — a directory of files a set serves to a client through the MCP
extension `io.modelcontextprotocol/skills`: `SKILL.md` plus every file in that
directory, sent byte-for-byte unless a configured secret is detected: text is
masked and a binary blob is refused. The embedded tree (`skilldata/<name>/`) ships
with the binary; a set may also keep skills in its data directory, re-read on
reload. The panel's **Skills** tab creates, edits and deletes data-dir skills;
the embedded tree is read-only and changes only with a new binary. See
[skills.md](skills.md).

**skills** — the `skills` block of a set's `servers.json`: `enabled` (absent or
`true` reads the set's data directory, `false` serves only the embedded tree)
and `dir` (a relative subdirectory, `skills` by default). The directory is
`<dataDir>/sets/<id>/<dir>` and is read at start and on reload. See
[skills.md](skills.md#data-directory).

**skill aggregation** — listing the skills of downstream servers in the set's
own `skills/list` and serving their files through `resources/read`. A server
must be admitted with `expose: ["skills"]` and declare the
`io.modelcontextprotocol/skills` extension; its skills appear as
`skill://mcprig/<server>/<name>/...`, while the set's own keep
`skill://mcprig/<name>/...`. Manifests are checked when listed and bytes
against the manifest on every read; when a manifest changes, the last approved
copy keeps being served and the new content waits for a person
(`skills.lock.json`, the panel's **Skills** tab or `mcprig approve --skill`), so
expose only servers whose instructions you are willing to trust. See
[skills.md#downstream-servers](skills.md#downstream-servers).

**expose** — the per-server array of downstream surfaces a client may reach:
`resources`, `prompts`, `skills`. Only listed surfaces are served, and an
unknown value is a config error. Resources and prompts feed the meta-tools;
`skills` feeds the skills extension and is off by default. See
[configuration.md#expose](configuration.md#expose).

**sandbox** — the `sandbox` block of a server entry: `bwrap` (bubblewrap) plus
`prlimit`, giving the stdio server its own mount tree, a read-only root, no
`/home` and no host network. `mode: bwrap` by default, `mode: none` turns it off;
`onUnavailable` decides what happens when bubblewrap cannot run — `deny`
(fail-closed, the default), `warn` or `allow`. A server tagged `untrusted` accepts
only `deny`. See [configuration.md#sandbox](configuration.md#sandbox).

**hook** — a client-side plugin that changes what the agent is told, not what the
proxy does. In this project the word means the route hook: an opencode plugin
(`mcprig-route.ts`) that puts the line "MCP lives behind mcprig" into the agent's
context so it stops looking for individual servers. Its design and the option
that was chosen are in the archive,
[history/proposals/0001-route-hook.md](../history/proposals/0001-route-hook.md).

**warm** — preloading a set's tool cache before a client asks: `mcprig warm` calls
`list_servers`, then one `list_commands` *without* `refresh` (which would clear
the cache instead). The next client call returns in milliseconds instead of
waiting for every downstream to unpack. `deploy/mcprig-warm.timer` repeats it
every ten minutes. See [cli.md#warm](cli.md#warm).

**key** — the bearer token a closed set requires; `mcprig init` prints the client
fragment that carries it. Counter labels use the key's note when the owner has
named the key, otherwise `key:<6 hex>/<User-Agent>`: a short fingerprint of the
key plus the User-Agent product token. See
[meta-tools.md#counters](meta-tools.md#counters).

**open set** — a set with `transport.allowAnonymous: true`: no `Authorization`
header is needed. It also *rejects* any header it is given, because it has no token
to compare against.

**servers** — the top-level array of downstream server entries in `servers.json`;
an empty list is a legal set with no servers. Each entry is one stdio command or
HTTP endpoint. See [configuration.md#servers](configuration.md#servers).

**transport** — the top-level block naming the listener a set exposes: `host`,
`port`, `path`, `authTokens`/`authToken`, `allowAnonymous`, `allowedHosts`,
`clientNames`. `serve` requires it; the listener is always HTTP. A server entry
has its own `transport` (`stdio` / `http`), inferred from `url` or `command`.
See [configuration.md#transport](configuration.md#transport).

**oauth** — the client-side authorization-code flow, started only when a server
answers 401 or 403. A set-wide block supplies defaults a server block overrides:
`disabled`, `callbackPort`, `redirectUrl`, `clientId`, `clientSecret`, `scopes`.
Tokens live in `sets/<id>/oauth.json`, or `<data dir>/oauth.json` for a
standalone `serve`/`stdio` process. See [configuration.md#oauth](configuration.md#oauth).

**soft fail** — how one broken server entry is handled: the server keeps its
`_configError`, is reported as `healthy: false`, and the rest of the set starts.
Deliberate — see [configuration.md#soft-fail](configuration.md#soft-fail).

**healthMonitor** — the `{interval, timeout}` block in milliseconds, accepted for
lazy-mcp compatibility; mcprig does not read it, and health comes from the 15 s
cache. The panel writes it so the file stays byte-compatible with lazy-mcp. See
[configuration.md#top-level](configuration.md#top-level).

**requestTimeout** — the default budget in milliseconds for one `invoke_command`;
`0` or an absent key means no limit. A call's own `timeoutMs` (1000..600000) wins.
The panel writes `120000`. See [configuration.md#top-level](configuration.md#top-level).

**permissions** — the global allow/deny block: `default` plus `rules` of server
and command globs. The check runs before a downstream is connected, and the last
matching rule wins. See [configuration.md#permissions](configuration.md#permissions).

**rateLimit** — the per-caller limit: `perMinute` and `burst` for each
`server/tool` pair, with `perTool` overrides; an absent or zero block means no
limit. The caller is identified by its key's fingerprint. See
[configuration.md#ratelimit](configuration.md#ratelimit).

**profiles** — named, narrower views of a set's tools for one key: `deny` and
`allow` command globs applied after `permissions`, able only to narrow. A key
takes a profile when it is issued. See [configuration.md#profiles](configuration.md#profiles).

**state directory** — `MCPRIG_DATA_DIR`, by default `~/.local/state/mcprig`
created `0700`: `registry.json`, `env.json`, `manager.pid`, and per set
`sets/<id>/{servers.json,mcprig.log,oauth.json,stats,tool-out}`. See
[install.md#state-on-disk](install.md#state-on-disk).

**alias** — an optional `aliases` list on a server record: extra words an agent
uses for that server, scored by `search_tools` together with the server name. An
empty list turns the built-in aliases off. See
[configuration.md#aliases-and-hint](configuration.md#aliases-and-hint).

**BM25F** — the lexical score behind `search_tools`: one BM25 per field, weighted
name ×3, server ×2, description ×1, with `k1 = 1.2`, `b = 0.75` and IDF counted
over the set's whole catalog. A name hit outweighs a word that merely occurs
nearby.

**dense (dense layer)** — the optional candidate list from an OpenAI-compatible
embeddings endpoint: cosine over catalog vectors, a candidate below `0.2` is
dropped, and `vector_cache` keeps the vectors on disk. See
[configuration.md#search](configuration.md#search).

**detail level** — `detail` on `list_commands`: `names`, `brief`, `signatures` or
`full`; `MCPRIG_LIST_DETAIL_MAX` caps what the set returns, and `namesOnly` is an
older spelling of `detail: "names"`. See
[meta-tools.md#detail-levels](meta-tools.md#detail-levels).

**idle_timeout** — a set field: how long a downstream may sit without calls
before it is closed, Go duration, default `10m`; `"0"` disables the unload. See
[configuration.md#warm-up-and-idle](configuration.md#warm-up-and-idle).

**prewarm** — a set field, on by default: after the first client contact the set
warms the rest of the catalog in the background, so `list_commands` does not wait
for every `npx`/`uvx`. See
[configuration.md#warm-up-and-idle](configuration.md#warm-up-and-idle).

**query journal** — `stats/queries-YYYY-MM-DD.jsonl`: every `search_tools` call
with its query, narrowing and picks, never the arguments the caller passed. See
[configuration.md#query-journal](configuration.md#query-journal).

**rerank** — the optional deciding model over the fused pool: it picks one
candidate and lifts it to the front, reordering the pool without rewriting
scores. Descriptions reach it quoted as untrusted
data, so a tool description cannot inject an instruction; a failure or timeout
leaves the order unchanged, and a timeout opens no pause. See
[configuration.md#search](configuration.md#search).

**query_embed_timeout** — a `search` field: Go duration for the synchronous
query embedding, default `4s`; absent, empty or `0s` uses `4s`, while a
malformed or negative value is refused when the set is saved; the wait is also
capped by the 8 s network timeout and the 10 s search budget, so `15s` does not
wait 15 s. A timeout reports `dense: "unavailable"` with BM25F fallback and
opens no pause. See [configuration.md#search](configuration.md#search).

**rerank_timeout** — a `search` field: Go duration for one rerank attempt,
default `4s`; absent, empty or `0s` uses `4s`, while a malformed or negative
value is refused when the set is saved; the wait is also capped by the 8 s
network timeout and the 10 s search budget. A timeout reports
`rerank: "unavailable"` without a retry and opens no pause, so the next search
calls the model again. See [configuration.md#search](configuration.md#search).

**RRF (reciprocal rank fusion)** — how the dense and BM25F lists are merged: each
keeps its top 30, and a candidate's rank in each list contributes
`1 / (60 + rank)`.

**search** — the optional set block that adds the dense and rerank layers to
`search_tools`: `embeddings_endpoint`, `embeddings_model`, `rerank_endpoint`,
`rerank_model`, `rerank_key`, `vector_cache`, `query_embed_timeout`,
`rerank_timeout`. Without it a search stays lexical
and opens no connection. See [configuration.md#search](configuration.md#search).

**search_tools** — the tenth meta-tool: a task in words in, a ready
`{server, command_name, parameters}` call out, with a placeholder for every
required argument. `server` narrows the search; `limit` is 5 by default and at
most 25; `read_only` keeps only tools with explicit upstream `readOnlyHint:
true`. `readOnlyHint`/`destructiveHint` are unverified hints, not a guarantee,
and the optional layers are bounded by `query_embed_timeout` and
`rerank_timeout`. See [meta-tools.md#search_tools](meta-tools.md#search_tools).

## See also

- [architecture.md](architecture.md) — how these pieces run as processes.
- [configuration.md](configuration.md) — the fields named above, in full.
- [meta-tools.md](meta-tools.md) — the ten tools, with exact response shapes.

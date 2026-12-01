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

**tool-out** — `${MCPRIG_DATA_DIR:-$TMPDIR}/tool-out/`, where an answer cut by
`maxBytes` is written in full, and the path the truncation marker names. Files
live 24 hours; the directory is capped at 256 MiB, oldest first. Each set has its
own `sets/<id>/tool-out/`. See [cli.md#tool-out-retention](cli.md#tool-out-retention).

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

**soft fail** — how one broken server entry is handled: the server keeps its
`_configError`, is reported as `healthy: false`, and the rest of the set starts.
Deliberate — see [configuration.md#soft-fail](configuration.md#soft-fail).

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
candidate and lifts it to the front. Descriptions reach it quoted as untrusted
data, so a tool description cannot inject an instruction; a failure leaves the
order unchanged. See [configuration.md#search](configuration.md#search).

**RRF (reciprocal rank fusion)** — how the dense and BM25F lists are merged: each
keeps its top 30, and a candidate's rank in each list contributes
`1 / (60 + rank)`.

**search_tools** — the tenth meta-tool: a task in words in, a ready
`{server, command_name, parameters}` call out, with a placeholder for every
required argument. `server` narrows the search; `limit` is 5 by default and at
most 25. See [meta-tools.md#search_tools](meta-tools.md#search_tools).

## See also

- [architecture.md](architecture.md) — how these pieces run as processes.
- [configuration.md](configuration.md) — the fields named above, in full.
- [meta-tools.md](meta-tools.md) — the ten tools, with exact response shapes.

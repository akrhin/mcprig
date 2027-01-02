[← Docs index](index.md)
EN · [RU](../ru/meta-tools.md)

This file documents the meta-tools a client sees, with the exact response
shapes and error text.

# Meta tools

A set exposes ten MCP tools: six that work with downstream servers, plus
four for their resources and prompts. Downstream tools themselves are not
listed to the client; they are reached through `invoke_command`.

The four resource and prompt tools (`list_resources`, `read_resource`,
`list_prompts`, `get_prompt`) answer only for a server whose config names them
in `expose`; see [Resources and prompts](#resources-and-prompts) below.
Proxy-owned resources of the skills extension (`skill://mcprig/...`), including a
nested set's skills, are the exception: `read_resource` serves them from `uri`
alone.

| tool | purpose |
| --- | --- |
| `list_servers` | inventory with health and tags |
| `search_tools` | find a tool by a task in words, get a ready call |
| `list_commands` | tool names of one or more servers |
| `describe_commands` | full input schemas for the tools you name; without names, the server's tool list |
| `invoke_command` | call one downstream tool |
| `invoke_many` | call up to 8 independent tools in one request |
| `list_resources` | resources of the servers that expose them |
| `read_resource` | read one resource; a `skill://mcprig/...` resource, own or nested, needs only `uri` |
| `list_prompts` | prompts of the servers that expose them |
| `get_prompt` | render one prompt with arguments |

An mcprig error below is returned as a normal tool result with `isError: true`
and one text item carrying the error text itself, with no `Error: ` prefix. The
MCP call itself does not fail.

## Nested sets

A downstream server may itself be a set — another `mcprig serve` or
`mcprig stdio` reached over HTTP or spawned as a stdio command. The outer set
recognises it without any config field: the MCP handshake names it `mcprig`
(`InitializeResult.ServerInfo.Name`) **and** its catalog contains
`list_servers` and `invoke_command`. A server that merely calls itself `mcprig`
stays a leaf.

The servers of that set are addressed by a path in the `server` field of
`list_servers` (with `server`), `list_commands`, `describe_commands`,
`invoke_command`, `invoke_many` and `search_tools`:

```text
<set>/<server>              a direct child of the nested set
<set>/<server>/<server>     a child of a child that is itself a set
```

A path is at most four `/`-separated segments. An exact server name always
wins: a server literally named `rig-b/lemonade` in the outer `servers.json` is
that server, not a path, and it shadows the child of the same name. A path
whose root is not a nested set, or whose child the set does not have, is an
error naming the alternatives:

```text
неизвестный сервер "rig-b/nope": у вложенного набора "rig-b" нет сервера "nope"; его серверы: lemonade, context7
```

Cascade example — a client's set `work` holds three proxies, and only `rig-b`
has its own servers:

```text
client ──▶ set "work" ──┬── rig-a   (nested set: serena, xerj)
                        ├── rig-b   (nested set: lemonade, context7)
                        └── rig-c   (nested set: gitea, playwright)
```

`list_servers({})` shows the three with `kind: "set"` and their names in
`chain`; `list_servers({"server": "rig-b", "depth": 2})` expands the address
into rows named `rig-b/lemonade` and `rig-b/context7` with `parent: "rig-b"`
and `depth: 1`; a child that is itself a set adds its own children one level
deeper, with `depth: 2`. `list_commands({"server": "rig-b", "depth": 2})` then returns
rig-b's own ten meta-tools followed by the real catalogs of lemonade and
context7 inline; `list_commands({"server": "rig-b/lemonade"})` narrows to
lemonade's catalog, and
`invoke_command({"server": "rig-b/lemonade", "command_name": "lemonade_list_models"})`
calls one of its tools — no `invoke_command` of the inner set in between.

`depth` is a per-call input, not a config field: `1` by default and `2` at
most. For a named address the rows below it are counted from the address:
direct children are `depth: 1`, grandchildren `depth: 2`. A flat
`list_servers({"depth": 2})` counts levels below the top-level list instead: it
appends the direct children of every nested set as rows with `depth: 2` and
`parent` set to the set's name, and never their children. `list_commands` with
`depth: 2` adds the catalogs of a nested set's children inline.
`search_tools` recurses on its own up to two nested levels. An old
nested set that does not know `probe`/`depth` is still shown as `kind: "set"`,
but it is not expanded: `list_servers` puts the reason into `_meta.chainError`
and `search_tools` reports it in `unavailable`. Any failure while expanding a
nested set — an unreadable `chain`, a failed `depth: 2` reading, or a child
catalog that could not be read — is reported in `_meta.chainError`, keyed by the
server name (`<set>` or `<set>/<child>`) and scrubbed of secrets, while the rest
of the answer is returned; the partial tree or catalog is never returned
silently.

The outer set owns the policy, the descriptor lock, the physical slot and the
truncation of an answer — including an answer the inner set had to cut: the
outer level restores it from the inner set's dump and cuts it once with its own
marker (see [Nested paths](#nested-paths)). The inner set keeps its own config
and re-checks its own permissions, limits and quarantine. A path call is not
retried by the outer set: the inner set may repeat its own `invoke_command` only
when the request provably never reached its upstream, but the outer level
returns a failure instead of risking a second side effect.

## list_servers

Input: `{"server": "rig-b", "probe": false, "depth": 2}` or
`{"filter": "code"}` (`filter`, `server`, `probe` and `depth` are optional;
`filter` and `server` cannot be combined). The filter is matched
case-insensitively against name, description and tags **before** any
connection: a filtered-out server is never dialed. In Code Mode (`execute`) `r`
is the parsed JSON object itself (`r.servers`); raw MCP carries the same JSON
in `content[0].text` and sets no `structuredContent`; protocol `_meta` such as
`chain`/`chainError` is visible only on raw `result._meta`, not in `r`.

```json
{
  "servers": [
    {
      "name": "echo",
      "description": "",
      "type": "stdio",
      "enabled": true,
      "healthy": true,
      "state": "ready",
      "command": "echo",
      "tags": ["fixture"],
      "tools": 3
    },
    {
      "name": "context7",
      "description": "library documentation",
      "type": "remote",
      "enabled": true,
      "healthy": null,
      "unknown": true,
      "state": "unloaded",
      "url": "https://context7.example/mcp",
      "tools": 0,
      "last_error": "context7: EOF",
      "last_error_at": "2026-12-26T10:00:00Z"
    }
  ],
  "version": "dev",
  "approval_mode": "quarantine"
}
```

| field | meaning |
| --- | --- |
| `name` | server name |
| `description` | always present: the config description, else the server's `hint` (for example `keenable`'s built-in one), else an empty string `""` |
| `hint` | one line on when this server is the right one and where to start. The built-in table covers the servers this build knows; a set's own `hint` field wins over it, and an unknown server without one has no `hint` key at all |
| `type` | `stdio` or `remote` |
| `enabled` | from the config; a disabled server is not probed and is reported `state: "ready", healthy: true`, unless its config was rejected (`state: "error", healthy: false` with `error`) |
| `healthy` | nullable boolean: `true`/`false` after a probe or check; `null` exactly when health is unknown (`unknown: true`). `false` for a broken config or a failed connect |
| `unknown` | `true` exactly when `healthy` is `null`: the probe did not run (`probe: false`, no free probe slot, cancelled probe) or the server was unloaded after idling |
| `state` | always present: `ready` (probe passed, valid config, or disabled server — `healthy: true`), `error` (probe failed or config rejected — `healthy: false` with `error`), `unknown` (probe did not run — `healthy: null, unknown: true`), `unloaded` (the idle sweep closed the server, so the probe was skipped — `healthy: null, unknown: true`; the next call dials it again) |
| `error` | error of the current probe or config: a rejected config or the latest probe's error; omitted when the config is valid and the probe is healthy. It is a current status, not history: a fresh successful probe clears it, and `unknown`/`unloaded` rows carry no `error` key at all (an earlier failure stays in `last_error`). A rejected config (`ConfigError`) wins over `enabled: false` and `probe: false`: the row is `state: "error", healthy: false` with `error` and no probe runs |
| `isolation` | `bwrap` when the sandbox is applied; `без изоляции: <причина>` when it was requested but bubblewrap could not start (`onUnavailable: warn`/`allow`); `нет: конфиг отвергнут` when the record has a `_configError`; absent only for a valid server without a `sandbox` block |
| `url` | remote servers: the address, with the server's own secrets masked — a userinfo password (`https://alice:<password>@host:8443/sse`) becomes `https://alice:***@host:8443/sse` while the username, host, port and path stay visible; a public URL without a password, token or secret query is unchanged, and a password shorter than 4 characters masks the whole URL and userinfo |
| `command` | stdio servers: the first word of `command` — the executable — masked the same way |
| `tools` | integer always present: size of the catalog the set already holds (0 while the catalog has not been read or is unknown), so the number costs no dial |
| `visible` | how many of `tools` this key really sees; present only when a profile or a `permissions` rule cut the list to a non-empty part — a key cut down to nothing shows no `visible`, because the field is omitted at `0` |
| `last_error` | last recorded failure — a probe, dial or initialization, a call timeout, or a failed request, catalog, tool-list or command read on the session — not cleared by later successful calls, probes or idle unload, so its presence does not mean the server is failing now (judge the current state by `healthy`/`state`/`error`); on one line, at most 500 runes (never cutting a UTF-8 rune or a `***` mask), masked with the secrets of the whole set when written and scrubbed again when read, so one server's error cannot reveal another server's key even after a reload drops the server that owned it; absent until the first failure |
| `last_error_at` | RFC3339 UTC timestamp of `last_error`; the two keys are present together only when the final `last_error` text is non-empty, otherwise both are absent |
| `approval_mode` | top-level only: `quarantine` when the set checks descriptors against `tools.lock.json`; absent for a process that keeps no such record. Not repeated on server rows: it is the set's mode, not a server in quarantine |
| `kind` | `set` when the downstream is itself a set (see [Nested sets](#nested-sets)); absent for a leaf server. The `tools` count of such a row is the set's own catalog — the ten meta-tools — not the tree behind it |
| `chain` | names of the nested set's enabled servers, best effort; absent when empty, or when the set is old or did not answer |
| `parent` | expanded tree only: the path of the row's parent (`rig-b`, or `rig-b/child` deeper) |
| `depth` | expanded tree only: `1` for a direct child of the addressed server, `2` below it |
| `tags` | from the config, when present |
| `version` | top-level: build version of the proxy |

The server's `env` and `headers` are never part of the answer: only the
executable of `command` and the masked `url` are shown. Nested-set rows use the
same health matrix: `healthy` may be `null` and `state`/`unknown` follow it; an
old or partially updated nested set reporting `healthy: true, unknown: true`
without `state` is normalized to `healthy: null, unknown: true, state:
"unknown"`, and a child's `state: "unloaded"` stays `unloaded`.

Health probes run concurrently, at most 8 at once, with a 15 s timeout and a
15 s cache that also remembers failures. With `probe: true` (the default) a
probe only initializes the server and reads `tools/list` for the health check;
it never calls a downstream tool and changes no data. A probe cancelled by the caller
(`context canceled`) is not an outcome: it is not cached, and the row answers
`healthy: null, unknown: true, state: "unknown"`. A passed probe answers
`healthy: true, state: "ready"`; a failed probe `healthy: false, state: "error"`
with the reason in `error`; an idle-unloaded server `healthy: null, unknown:
true, state: "unloaded"`.

`healthy: null` with `unknown: true` is a neutral state — not checked or
unloaded after idling — never "sick" and not a failure. The panel and health
checks treat it as neutral: no `server.unhealthy` event or alert is emitted for
it, and returning from `null` to `ready` is not reported as a recovery; a red
error status appears only for `healthy: false`. The health note skips a `null` row without touching the remembered state or `notify.last`: an `unhealthy → null → unhealthy` sequence emits no extra `server.unhealthy` event or log line, and only `healthy: true` clears an alert.

`server` expands one address into a tree instead of listing the outer set: the
value is a nested set or a path inside one, `depth` is 1 by default and 2 at
most, and `probe` (default `true`) asks the inner set for the health of its
children. With `probe: false` no child is dialed and rows whose health was not
checked are `healthy: null, unknown: true, state: "unknown"` (a broken config
stays `error` with `healthy: false`, a disabled server `ready` with `healthy:
true`). Without `server`, `depth: 2` appends the direct
children of every nested set after the top-level rows, as rows with `depth: 2`
and `parent` set to the set's name; their own children are not included.
`depth: 1`, the default, leaves the answer as it was.

The tree comes from the nested set's own `list_servers` with the same `probe`.
Without `probe` the snapshot is cached for 60 s and an error for 15 s, and one
inventory read is bounded by 3 s so `list_servers` never waits on someone
else's probes. A read aborted by the caller is not cached; the set's own 3 s
timeout is a set error and is cached for 15 s. With `probe: true` the inner set probes its children, each probe
living up to 15 s, so that read gets a budget of the probe timeout plus 5 s. A
nested set whose `chain` could not be read keeps `kind: "set"` and gets the
reason in `_meta.chainError`, keyed by the server name; a hint the config does
not give is generated for a set: `Вложенный набор mcprig: его серверы
адресуются как <name>/<сервер>; list_servers {"server":"<name>"} покажет
дерево, search_tools ищет внутри`.

## search_tools

| | |
| --- | --- |
| What it is for | Find the right tool of the whole set from a task in words, not from a tool name, and get a ready call back |
| When to use | The client does not know the set's tool names; the task is easier to describe than to name: `find a symbol in code`, `open a PDF`, `search the web` |
| When to leave off | A known name is at hand — `list_commands` or `describe_commands` costs less. `search_tools` itself needs no `search` block; the dense and rerank layers are separate switches (see [When to leave the layer off](#when-to-leave-the-layer-off)) |
| What it costs | One lexical pass over the cached catalog, no network, plus a cold catalog collection bounded by 4 s (`searchCatalogBudget`); with a `search` block, one query embedding and/or one deciding call, bounded by `search.query_embed_timeout` and `search.rerank_timeout` (4 s each by default, 8 s together inside the 10 s budget); a timeout falls back to the computed order and marks the layer `unavailable` |

In Code Mode (`execute`) `r` is the parsed JSON object itself
(`r.results`, `r.rerank`, `r.dense`, …); raw MCP carries the same JSON in
`content[0].text` and sets no `structuredContent`, and protocol `_meta` is not
part of `r`.

Input: `{"query": "find a symbol in code", "server": "alpha", "limit": 3, "read_only": true}`.
`query` is required and describes the task in words; `server` narrows the search
to one server, a nested set or one child by path (`rig-b/lemonade`); `limit` is
5 by default, `0` or an omitted value selects that default, 1..25 are valid, and
a negative or larger value is refused with
`limit: допустимо 0..25 (0 или без значения — 5 по умолчанию)` instead of being
silently clamped. `read_only` (optional) keeps only tools whose upstream
explicitly advertises `readOnlyHint: true`; a missing or `false` hint excludes
the tool (default-deny). The filter selects candidates before the top-30 slice
in both the lexical list and the dense list, the merged pool is cut to 30
before rerank, and a final filter after merge and rerank stays a safety net
before safe-intent ordering and `limit`; a read-only tool ranked below 30
destructive hits is still found, the deciding model gets at most 30 read-only
candidates, while the dense cache and fingerprint still cover the whole catalog
and do not depend on `read_only`. `query` is
trimmed of surrounding spaces and may be at most
4096 bytes; a longer query is refused before the search runs and before
anything is journaled: `query: допустимо до 4096 байт (сейчас <N>)`.

The tool searches every enabled server of the set — tool names, tool and server
descriptions, server names, hints, tags and aliases — and answers with ready
calls: the invocation, with a placeholder for each required argument.

A nested set is indexed through its children, not through its own meta-tools:
they are left out of the index, so a result never points at a second
`invoke_command`. Children of a child that is itself a set are indexed too —
two nested levels at most. A result
behind a set carries the path in `server` (`rig-b/lemonade`), and its
`call.parameters` placeholders are filled by one `describe_commands` inside
that set for the final hits, bounded by the remaining pipeline budget: when
that budget expires first, the hits are still returned with empty `parameters`.
When a child's catalog cannot be read, it lands
in `unavailable` with the path and the reason; a set with more than 8 enabled
servers reports `каталог вложенного набора усечён: серверов больше 8`, and a
set whose index reaches 2000 documents reports `… больше 2000 документов`,
instead of silently dropping the tail. An old nested set (no `probe`) is
reported as `unavailable`; its children are not searched. Nested hits carry
annotations from the nested `list_commands`/catalog, with `annotations.title`
scrubbed like any other secret; `read_only` and safe-intent ordering apply to
nested hits too.

Ranking fuses two lists by reciprocal rank fusion (k = 60): the lexical BM25F
list and, when the `search` block configures embeddings, the dense cosine list.
Each keeps its top 30, and a tool both lists rank high outranks one strong hit in
a single list. Dense candidates below a cosine of 0.2 are noise and are dropped,
so an empty answer is possible. The dense layer reports `skipped` only when it
was expected — vectors scored (`applied`), or `read_only: true` while the
vectors are still `warming` — and the final answer pool is empty, because
neither the merge nor the lexical fallback returned anything; when dense scored
vectors but BM25 hits remain, or while `warming` with `read_only: true` and
read-only lexical hits remain, the state stays `applied` or `warming`. Without a dense list the lexical hits keep the
BM25 scale and are not passed through RRF: `score_kind` stays `bm25` and `score`
equals `score_raw`. Rerank only reorders the pool and never rewrites `score`,
`score_raw` or `score_kind`. A query carrying a safe intent (`dry run`,
`dry-run`, `without affecting`, `without changing`, `without modifying`,
`read only`, `read-only`, `safe`, `simulate`, `sandbox`) stably moves hits with
`destructiveHint: true` after the rest; scores and the order inside each group
stay as computed. Russian intent words are matched through a fixed static table
of 66 word forms (for example `поиск`/`поиска` → `find`/`search`,
`лог`/`логи` → `log`/`logs`, `деплой`/`развернуть` → `deploy`,
`символ` → `symbol`, `определение` → `definition`/`declaration`/`symbol`,
`объявлен` → `definition`, `вызывает`/`вызовы`/`ссылки` →
`callers`/`references`, `мёртвый`/`неиспользуемый` →
`unused`/`dead`/`unreferenced`): a second BM25F
pass runs only when the query contains one of those forms and adds its score
weighted `synonymBoost` 0.4 to the main BM25F score. `score_kind` stays `bm25`
and `score` equals `score_raw`; when the table matches, both hold that sum
rounded to three decimals (`roundScore`), otherwise plain BM25F. A query
without those forms, every English one included, keeps its score and order
unchanged. The table is not a general translator: words outside it are not
translated (`сайты список` matches only through server aliases or
descriptions, and the verb `найди` is not in the table), and English `dead code`
without dense or rerank is still searched worse, including when `server`
narrows the search; add English keywords or narrow `server` when a Russian
query finds nothing. The global query `поиск символа в коде` ranks
`serena/find_symbol` first (also with `read_only: true`); narrowed with
`server: "serena"` the top three contain no edit tools (`insert_before_symbol`,
`insert_after_symbol`, `rename_symbol`, `replace_symbol_body`,
`safe_delete_symbol`) while `find_symbol` is fifth — a known limitation of the
scoped ranking. BM25/DF scoring, `filterReadOnlyHits`, the top-30 pool and the
`read_only` default-deny are unchanged.

### Pipeline and states

| stage | what it does | when it runs | what it costs |
| --- | --- | --- | --- |
| lexical | BM25F over the whole catalog from the cached corpus: name ×3, server ×2, description ×1, `k1 = 1.2`, `b = 0.75`, IDF over the whole catalog; a whole-phrase hit in the name adds 8, a query equal to the name adds 10; a second pass adds weighted Russian intent synonyms (`synonymBoost` 0.4) | always | no network call of its own |
| dense | embeds the query and scores documents by cosine; candidates below 0.2 are dropped | `embeddings_endpoint` and `embeddings_model` are both set | one network call; the catalog text leaves the host; vectors come from `vector_cache` or from memory |
| fusion | reciprocal rank fusion with `k = 60`; each list keeps its top 30 | both lists exist (dense applied); otherwise the lexical list goes on | nothing |
| rerank | the deciding model sees the task and the candidate pool — up to 30 without dense or with `read_only`, up to 60 when both lists fuse without `read_only` — and lifts its pick to the front; criteria are quoted by `strconv.Quote` and labelled as data, not instructions | `rerank_model` is set | one network call, its price and its delay |
| fallback | keeps the order computed so far | timeout, network error, 429, 5xx, non-200, unreadable JSON | nothing; the answer says `unavailable` and why |

The pipeline layers have a 10 s budget that starts after catalog collection,
and each network call is also capped at 8 s;
`search.query_embed_timeout` and `search.rerank_timeout` are Go durations,
4 s each by default: absent, empty or `0s` uses 4 s, while a malformed or
negative value is refused when the set is saved with the field named, and a
value above the 8 s request cap or the 10 s budget does not wait longer. A
layer timeout — its own deadline, the network client's timeout or a timeout
while reading the response body — keeps the already computed order and reports
`dense: "unavailable"`/`rerank: "unavailable"`
with the reason in `dense_error`/`rerank_error`, without opening the 30 s
pause; a rerank timeout is not repeated either, so the next search calls the
model again. A real rerank
failure — network error, non-200 answer or unreadable JSON — opens the rerank
pause, and a 429 or 5xx is repeated once first; a failed catalog warm-up opens
the dense pause, and each layer keeps its own pause ladder with the same
steps — 30 s, doubled up to 5 min. A failed query embedding is retried by the
next search and opens no pause; background vector warm-up never blocks the
answer. Parallel catalog warm-ups keep an outcome per catalog fingerprint (up to
8), so a timeout of one fingerprint ends its `warming` without a pause while a
success of another neither leaves it `warming` nor hides its result. The lexical catalog stays outside the pipeline budget: a cold
collection has its own `searchCatalogBudget` of 4 s: servers that answered give
results, and only servers unfinished at that deadline — classified at error
time by the collection budget (saved `budget` flag, not error text) — are listed
in `pending_servers` (sorted server paths: top-level names carry no set prefix,
while a narrowed request `server: "root/child"` may list that passed path with
its prefix) with `index_complete: false`; an explicit server error, including its own
`requestTimeout` under 4 s with `context deadline exceeded`, stays in
`unavailable` only. A complete index omits both keys (no `index_complete` means
full). With an incomplete index and an empty result, `no_match: true` stays and
`hint` adds that part of the servers was not indexed within the collection
budget (pointing at `pending_servers`), so missing hits may be due to that,
suggesting a repeat or `server`. The tokenized BM25 corpus (documents, DF/IDF)
is cached as one immutable snapshot per catalog and aliases fingerprint,
rebuilt only when that fingerprint changes; before building, the catalog is
sorted stably by `(server, command_name, description)`, and hits order by
score, then shorter `command_name`, then `server`, then `command_name`, so
results match a recount from scratch, `score`/`score_raw` included.
Final hits (after `limit`) are checked read-only against `tools.lock.json` for
approval drift: `changed: true` marks a top-level hit whose full raw descriptor
(name, description, `inputSchema`, `outputSchema`, annotations, hashed before
secret scrubbing, so `***` masking does not affect it) differs from the
approved entry; nested hits receive no mark with a healthy lock, as on
`list_commands` nested paths; an unchanged tool, empty lock path or missing
lock adds no key, an unreadable or unparsable lock marks every final hit (nested
included) `changed: true`, and a changed tool is not hidden and its score is
not lowered. `dense` reports `off`, `applied`, `warming`,
`skipped` or `unavailable` (`skipped` when the dense layer was expected —
vectors scored, or `read_only` while the catalog is still `warming` — and the
final answer pool is empty); `rerank`
reports `off`, `applied`, `skipped` or `unavailable`. While a layer's pause
runs, its request is not sent and the answer keeps saying `unavailable` with
the stored reason.

### When to leave the layer off

- The catalog is small and stable, and task words repeat tool names: BM25F
  alone finds the tool, with no endpoint and no added delay.
- No external endpoint may be reached from the host.
- Privacy: dense sends names, server names and full descriptions; rerank sends
  up to 30 descriptions (always at most 30 with `read_only`), or up to 60 when
  dense is on without `read_only`.
- Latency must be predictable: both layers add a network call to the search.
- Russian words listed in the intent table (for example `мёртвый код`) match
  English terms through the weighted synonym pass without dense or rerank;
  words outside the table and English `dead code` without these layers still
  rank worse, including with `server` narrowing.

Every call also lands in the set's query journal, `stats/queries-YYYY-MM-DD.jsonl`:
the query text is kept after trimming surrounding spaces, at most 4096 bytes;
tool parameters are not (see [configuration.md](configuration.md#query-journal)).

```json
{
  "results": [
    {
      "server": "serena",
      "command_name": "find_symbol",
      "score": 0.032787,
      "score_kind": "rrf",
      "score_raw": 0.741,
      "description": "Finds symbols and code entities (classes, methods, etc.) based on the given name path pattern.…",
      "readOnlyHint": true,
      "destructiveHint": false,
      "call": {
        "server": "serena",
        "command_name": "find_symbol",
        "parameters": {"name_path_pattern": "<name_path_pattern>"}
      }
    }
  ],
  "rerank": "applied",
  "rerank_ms": 214,
  "dense": "applied"
}
```

| field | meaning |
| --- | --- |
| `results` | best match first by the fused score; empty when nothing matched |
| `score` | with `score_kind: "rrf"` — reciprocal rank fusion `1/(60 + rank)` summed over the lists that ranked the tool (~0.016–0.033; do not filter by `score > 1`); with `score_kind: "bm25"` — the BM25F score, equal to `score_raw` (with matched Russian table forms: main BM25F plus the `synonymBoost` 0.4 contribution, rounded to three decimals). Comparable within one answer, not across searches |
| `score_kind` | the scale in force: `bm25` when only the lexical list ran, `rrf` when lexical and dense lists were fused; rerank only reorders and never changes it |
| `score_raw` | the raw score on its own scale before fusion, three decimals: BM25F for a lexical hit or cosine for the dense first track; with `bm25` it equals `score` |
| `readOnlyHint` | upstream `ToolAnnotations.readOnlyHint` as is: `true` or `false` (`false` is the MCP default when an `annotations` object is present), or `null` when the upstream sent no `annotations` object. It is an unverifiable upstream hint, not a safety guarantee — check the tool's purpose and schema with `describe_commands` before calling, especially for an unfamiliar or untrusted server |
| `destructiveHint` | upstream `ToolAnnotations.destructiveHint`: `true`, `false`, or `null` when not declared (including no `annotations` object). A missing hint is not a guarantee that the tool is safe |
| `changed` | `true` on a final result item whose full raw descriptor — name, description, `inputSchema`, `outputSchema`, annotations, hashed before secret scrubbing — differs from the approved entry in `tools.lock.json`, or when the lock is unreadable or unparsable; computed read-only for the final hits after `limit`. With a healthy lock only top-level hits are checked; nested hits get no mark (as on `list_commands` nested paths). Absent when unchanged, with an empty lock path, a missing lock or no entry for the tool. The tool is not hidden and its score is not lowered |
| `no_match` | `true` together with `results: []` and `hint` when no candidate passed: the catalog answered and has nothing for this task. Absent otherwise; also kept when the index is incomplete |
| `hint` | present with `no_match: true`: a Russian line recommending English keywords (for example `host list`, `dry run`) or narrowing `server`; with `read_only: true` a separate hint says only explicit upstream `readOnlyHint: true` is kept and suggests repeating without `read_only` or checking `list_commands`, without echoing the query; with `index_complete: false` it adds that part of the servers was not indexed within the collection budget (pointing at `pending_servers`), so missing hits may be due to that, and suggests repeating or passing `server` |
| `rerank` | the deciding model: `off` (not configured), `applied` (its pick was honoured), `skipped` (there was nothing to choose from), `unavailable` (the call failed or timed out, or its pause after a failure is running — the order is the one already computed) |
| `rerank_error` | one-line reason, present only with `rerank: "unavailable"` |
| `rerank_ms` | how long the deciding call took; absent when it was not made |
| `dense` | the dense layer: `off` (not configured), `applied` (vectors scored), `warming` (the catalog vectors are being computed in the background, so this answer is lexical), `skipped` (`applied`, or `read_only` while `warming`, but the final answer pool is empty), `unavailable` (configured, but it did not answer or its pause is running) |
| `dense_error` | one-line reason, present only with `dense: "unavailable"` |
| `call` | the invocation to send as is once the placeholders are filled |
| `description` | the first 220 characters of the tool description |
| `index_complete` | `false` when part of the catalog did not answer within the cold collection budget (`searchCatalogBudget`, 4 s); absent means the whole index was collected |
| `pending_servers` | sorted server paths of servers whose catalog was unfinished at the collection deadline (classified at error time by the collection budget, not error text); top-level names carry no set prefix, while a narrowed request `server: "root/child"` may list that passed path with its prefix; present only with `index_complete: false`. Servers that failed explicitly — including their own `requestTimeout` under 4 s with `context deadline exceeded` — stay in `unavailable` and are not repeated here |
| `unavailable` | servers whose catalog could not be read, with the reason (including explicit errors, which never enter `pending_servers`) — a silent gap would read as "there is no such tool" |

`query` is matched word by word against English text: one-letter words, common
English function words and duplicates are ignored, and simple English endings are
trimmed, so `references` and `referencing` match. A fixed static table of 66
Russian word forms adds English terms in a second pass only when one of its
forms is present (for example `поиск`/`поиска` → `find`/`search`,
`лог`/`логи` → `log`/`logs`, `деплой`/`развернуть` → `deploy`,
`символ` → `symbol`, `определение` → `definition`/`declaration`/`symbol`,
`объявлен` → `definition`, `вызывает`/`вызовы`/`ссылки` →
`callers`/`references`, `мёртвый`/`неиспользуемый` →
`unused`/`dead`/`unreferenced`), weighted `synonymBoost` 0.4 on top of the main
BM25F; a query without those forms, English included, keeps its score and order
unchanged. Words outside the table are not translated (`сайты список` matches
only through server aliases or descriptions, and `найди` is not in the table),
and English `dead code` without
dense or rerank is still searched worse, including when `server` narrows the
search. `поиск символа в коде` ranks `serena/find_symbol` first globally (also
with `read_only: true`); with `server: "serena"` the top three hold no edit
tools (`insert_before_symbol`, `insert_after_symbol`, `rename_symbol`,
`replace_symbol_body`, `safe_delete_symbol`), while `find_symbol` is fifth
(known limitation); BM25/DF scoring, `filterReadOnlyHits` and the `read_only`
default-deny are unchanged. A question written in another language than the tool descriptions —
or a Russian query without a table form — finds little or nothing and answers
`results: []` with `no_match: true` and `hint`; add English keywords (for
example `host list`, `dry run`) or narrow `server`. The stemmer is English-only,
so rephrase in English when in doubt. `read_only` filters the lexical and dense
lists before their top-30 slices, cuts the merged pool to 30 before rerank, and
runs once more after merge and rerank before safe-intent ordering and `limit`.
Only tools this key may
call are offered: the profile and `permissions` rules filter the answer the same
way `list_commands` does.

`search_tools` keeps its own raw catalog cache (`searchCat`), separate from the
catalog used by `list_commands`. A snapshot belongs to the current server entry
and its `*config.Server`, expires after `searchCatalogCacheTTL` (15 min), and is
dropped on `notifications/tools/list_changed`, on an explicit catalog `refresh`
(`list_commands` resets it for any address, including a nested path;
`describe_commands` resets it for a non-nested server or set, while its nested
path returns early and does not reset the search cache) and when the entry or
its configuration changes; an expired or foreign snapshot
is deleted and read live. A local server unloaded after idling whose snapshot is
still valid answers from the cache without dialing; indexing a whole nested set
reads its children's inventory and may dial the unloaded set root. Profiles,
`permissions` (including `deny`), `visibleNames`, `visibleDocs` and `read_only`
apply over the snapshot on every request for each caller, so no tool leaks
between profiles or clients. The `read_only` filter and `changed` mark follow
the catalog snapshot (current or cached within 15 min); quarantine checks and
preflight at call time (`toolForCall` on `e.tools`, dialing live only when
quarantine is enabled and `e.tools` is empty) use the live entry catalog, never
`searchCat`. A catalog not cached yet dials the server, and the cold collection
is bounded by `searchCatalogBudget` (4 s); see
[Pipeline and states](#pipeline-and-states).

An empty query is refused with `query обязателен: опишите задачу словами,
например "найти символ в коде"`; a name the set does not have gives
`неизвестный сервер "nope"; …` with the server list, up to three close-name
suggestions and a next-call example (see [list_commands](#list_commands)).

## list_commands

Input is one of two forms:

| input | output |
| --- | --- |
| `{"server": "alpha"}` | array of commands |
| `{"servers": ["alpha", "beta"]}` | object keyed by server name, each value an array; a failed server's value is `{"error": "…"}` |
| `{"server": "rig-b/lemonade"}` | a child inside a nested set: its real tools, each row's `server` is the full path |
| `{"server": "rig-b", "depth": 2}` | a nested set: its own ten meta-tools first, then the catalogs of its children inline (at most 8), each row's `server` a path |
| `{"prefix": "se"}` | with `server` or `servers`: keep only command names starting with the prefix (case-insensitive); no match gives `[]` |
| `{"detail": "names"}` | with `server` or `servers`: names only — an array of strings, or arrays keyed by server |
| `{"detail": "brief"}` | with `server` or `servers`: entries with the name plus the first line of the description cut to at most 80 runes at a word boundary when possible (no ellipsis is appended), and `annotations`; no `inputSchema` |
| `{"detail": "signatures"}` | with `server` or `servers`: the name plus its required arguments only, `find_symbol(name_path_pattern, relative_path)`; a tool without required arguments reads `()`, and optional parameters are omitted — read them with `describe_commands` |
| `{"detail": "full"}` | entries with descriptions, `annotations` and the real `inputSchema` (`type`/`properties`/`required`/`items`) — only when `detail: "full"` is given explicitly and `MCPRIG_LIST_DETAIL_MAX` does not lower the level |
| `detail` omitted | compact entries `{server, name, command, description, changed?, annotations}`: the previous compact list plus annotations, no `inputSchema`; `annotations` is always a key, an upstream object or `null` |
| `{"namesOnly": true}` | **deprecated**: same as `detail: "names"`; when both are given, `detail` wins |
| `{"maxBytes": 4096}` | with `server` or `servers`: cap the answer, 256 to 1048576 (`0` = no cap). Unlike `invoke_command` and `invoke_many`, catalog calls have **no default cap**: without the field, or with `0`, the whole catalog arrives; over an explicit cap the answer is cut as text — a string with the `[обрезано: …]` marker and a file pointer, not valid JSON — and the marker says how much arrived; a negative (`maxBytes: не может быть отрицательным`), non-numeric, positive below 256 (`maxBytes: минимум 256 байт; 0 = по умолчанию (каталоги — без лимита)`) or above 1048576 (`maxBytes: допустимо не больше 1048576 байт`) value is an error, as in `list_resources`/`list_prompts` |
| both | `укажите server или servers, но не оба` |
| neither | `нужен параметр server или servers; например: {"server": "serena"} или {"servers": ["serena", "xerj"]}` |
| unknown detail | `detail должен быть одним из: names, brief, signatures, full` |
| bad `depth` | `depth: минимум 1` or `depth: максимум 2` |
| unknown server | `неизвестный сервер "x"; серверы набора (N): …; возможно, вы имели в виду: …` — the set's servers honestly (up to 20; above that the first 20 and `… (показаны первые 20 из N)`), up to three closest names, and an example `list_commands {"server": "…"}` |

In Code Mode (`execute`) `list_commands` returns a bare JS value: an array of
command objects (or of strings with `detail: "names"`) for `server`, an object
keyed by server name for `servers`; raw MCP carries the same JSON in
`content[0].text` with no `structuredContent`. `_meta.chain`,
`_meta.chainError` and `_meta.refreshDeferred` are protocol fields of the raw
`CallToolResult` and are not carried in the unwrapped `r` of `execute`.

With a top-level set as `server`, `depth` below 2 and no chain errors, the
answer is the set's own catalog — its ten meta-tools — and `_meta.chain` names
the next step: `{"servers": ["lemonade", "context7"], "address":
"rig-b/<server>"}`. `servers`, `depth: 2` and chain errors add no `_meta.chain`
(`depth: 2` adds the child catalogs inline instead, so one call names the real
tools, while chain errors go to `_meta.chainError`). A
path as `server` already is the addressed child's catalog; `depth` adds nothing
there. With `servers`, keys are exactly as requested, local names and paths may
be mixed, and one failed entry is `{"error": "…"}`. A child catalog that could
not be read for a `depth: 2` expansion is named in `_meta.chainError` keyed by
`<set>/<child>` (scrubbed); an old nested set's own `_meta.chainError` is passed
through the same key. A nested path (`<set>/<server>`) never carries
`inputSchema`, even with explicit `detail: "full"`: the nested catalog parser
drops schemas, so use `describe_commands` on the path. Nested entries still
carry `annotations` from the inner catalog, with `annotations.title` scrubbed
like any other secret.

### Detail levels

| level | what you get | take it when | what it costs |
| --- | --- | --- | --- |
| `names` | an array of names only | a shortlist to pick from; the cheapest way to see what a server has | smallest answer, no descriptions |
| `signatures` | the name plus its required arguments, `find_symbol(name_path_pattern, relative_path)`; `()` when there are none | enough to build a call without reading a schema; sits between a bare name and a whole description | small answer; schemas still need `describe_commands` |
| `brief` | entries with the name, the first line of the description cut at 80 characters on a word boundary, and `annotations`; no `inputSchema` | names say nothing and a full description is too much | middle answer; the tail of the description is lost |
| `full` | entries with descriptions, `annotations` and `inputSchema`; only an explicit `detail: "full"` adds the schema — omitting `detail` gives the compact entries without it | the client needs descriptions to choose at all, or schemas in the same call | largest answer; the catalog is what arrives |

`namesOnly` is deprecated in favour of `detail: "names"`.

`prefix` filters the response after the tool list is read, so the cached schemas
stay intact and a later call without it sees every command.

`MCPRIG_LIST_DETAIL_MAX` puts a ceiling on the answer: when it names a level, the
catalog is never more detailed than that level — an explicit `{"detail": "full"}`
under a `brief` ceiling returns `brief` entries without `inputSchema`, while an
explicit `names` stays `names`. An empty value keeps the default `full`; any
other value fails the call with
`MCPRIG_LIST_DETAIL_MAX должен быть одним из: names, brief, signatures, full`.
The variable is read on every call, not cached.

A key issued with a profile (see [configuration.md](configuration.md#profiles))
gets a catalog without the commands the profile refuses — `deny: ["*"]` leaves
it empty. A key without a profile sees the whole set, as before.

With `servers`, one `requestTimeout` bounds the whole call, not each server.
Servers are queried in parallel, eight at a time.

`{"refresh": true}` (with `list_commands` and `describe_commands`) drops the
cached tool list and asks the servers again — at most once every 5 s per caller
and server. `list_commands` resets the search catalog cache for any address
(including a nested path); `describe_commands` resets it only for a non-nested
server or set, because its nested path returns before that step. The caller is counted by the same identity the rate limit uses: the
fingerprint of its key, or, on an open set, the client address — behind a proxy
that address is shared, so the window is shared too. A refresh asked inside that
window is held back, the answer comes from the cache and carries
`_meta.refreshDeferred` naming the servers:
`{"refreshDeferred": "serena: обновление каталога не чаще раза в 5s"}`. It is not
an error. The cache otherwise lives as long
as the connection: the set drops it when the downstream sends
`notifications/tools/list_changed`, so a tool that appears mid-connection is
visible on the next call without a refresh.

```json
[
  {
    "server": "echo",
    "name": "echo",
    "command": "echo",
    "description": "Echo the given text back.",
    "annotations": {
      "title": "Echo",
      "readOnlyHint": true
    }
  }
]
```

`name` is the canonical field; `command` repeats it for clients written against
the older shape. `description` is present when the server provides one.
`annotations` carries the upstream MCP `ToolAnnotations` (`title`,
`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`),
secret-scrubbed, in every entry-shaped answer (`detail` omitted, `brief`,
`full`) and is always present there as an object or `null` when the upstream
sent none; it is an unverifiable hint, not a safety guarantee. `names` and
`signatures` stay plain strings. Only explicit `detail: "full"` adds
`inputSchema`, masked the same way; `describe_commands` remains the place for
complete schemas. Pagination is followed until the server
stops returning `nextCursor`; a server
that still returns one after 20 pages is an error — `каталог сервера: больше
20 страниц tools/list — каталог неполон` — instead of a silently truncated
catalog that would be cached as complete.

One failed server does not hide the others: its value is `{"error": "…"}` and
the tool returns an error only when every requested server failed.

## describe_commands

Input: `{"server": "echo", "command_names": ["echo", "nope"]}`. The answer has
two forms, and `command_names` picks which one you get. `server` is required:
without it the call fails with `server обязателен` before any dial; unknown
top-level keys are rejected (use `command_names`, not `command_name`).

`server` also accepts a path inside a nested set:
`{"server": "rig-b/lemonade", "command_names": ["lemonade_chat"]}` reaches
lemonade's own schema without the inner `describe_commands`. Schemas from a
nested set carry `server` with the full path; local schemas omit it. In Code
Mode (`execute`) `r` is the bare object `{commands, missing}` (not
`r.structuredContent`); raw MCP carries the same JSON in `content[0].text`
with no `structuredContent`.

Named tools return full schemas:

```json
{
  "commands": [
    {
      "name": "echo",
      "description": "Echo the given text back.",
      "inputSchema": {
        "type": "object",
        "properties": {"text": {"type": "string"}},
        "required": ["text"]
      },
      "changed": true
    }
  ],
  "missing": ["nope"]
}
```

`missing` is always present in this form and lists every requested name absent
from the visible catalog — the server does not expose it, or policy or the
profile hides it; an existing tool without a schema is not missing, it stays
in `commands` with `inputSchema` omitted. The list follows request order and
keeps duplicates and empty names as sent. When every name is missing the
answer is `commands: []` with `missing: [...]`. With a nested path, `missing`
also carries names the inner `describe_commands` could not describe, without
duplicating them. `changed: true` marks a local entry whose raw descriptor hash
differs from `tools.lock.json` (or an unreadable lock marks all local entries);
the key is omitted when unchanged, and nested paths never set it.
`outputSchema` appears when the downstream tool declares one; `annotations`
carries the upstream `ToolAnnotations` when declared, scrubbed of secrets.
`refresh: true` on a nested path does not reset the `search_tools` catalog
cache, while a non-nested server or set does.

Without `command_names`, or with an empty list, nothing is refused — you get the
server's tool list instead, which is the next step for an agent that does not
know the names yet:

```json
{
  "server": "echo",
  "commands": [
    {"server": "echo", "name": "echo", "command": "echo", "description": "Echo the given text back.", "annotations": null}
  ],
  "note": "схемы не запрошены: передайте command_names с именами из commands"
}
```

These entries carry `server`, `name`, `command` (same as `name`),
`description`, the `annotations` key (the scrubbed upstream object, or `null`
when the upstream sent none) and, for a tool whose descriptor no longer
matches the approved hash, `changed`. Schemas are not read in this form, so
there is no `inputSchema`; it costs far less than describing the same tools.
A server with more than 50 tools gets the first 50, and the `note` says so and
points at `search_tools` or `command_names`.

`maxBytes` works here too and, like `list_commands`, only when given: a batch of
schemas over the cap goes to a file with the same truncation marker; a negative
value, a positive one below 256 or one above 1048576 is refused the same way
(`0` or absent means no cap).

## invoke_command

Input:

```json
{
  "server": "echo",
  "command_name": "echo",
  "parameters": {"text": "hello"}
}
```

| field | meaning |
| --- | --- |
| `server` | required |
| `command_name` | one of `command_name` or its alias `command` (see below) |
| `command` | alias for `command_name`; `list_commands` returns the name in the `command` field, so either key works. Sending both with different values is refused before the upstream runs with `command и command_name должны совпадать`, while equal values are accepted. The input schema is flat (`type: "object"`, `required: ["server"]` only): `command_name` and `command` are optional in it and the runtime checks that one of them is given (or both are equal); a call without either is refused before the upstream runs with `укажите command_name (или command)`. `list_commands` has neither `required` nor `anyOf` (`server` or `servers` is checked at runtime), and `invoke_many.calls.items` is a flat object with `required: ["server"]` and no `envelope` or `maxBytes` field, so TypeScript clients type the meta-tool inputs instead of falling back to `unknown` |
| `parameters` | optional plain JSON object; `null`, an empty string and an omitted field mean `{}`. A non-object on raw MCP (a number, array, non-JSON string or a JSON-encoded string of an object) is refused as `invalid_args` with `parameters: ожидался объект`; the `execute` harness may convert a JS string itself, but the proxy contract is an object |
| `timeoutMs` | optional limit for this call in ms, 1000 to 600000; `0` or absent means the set's `requestTimeout`. It bounds the whole call, preparation included: server/path resolution (`resolveServer`, including reading the root's catalog or `list_servers` for `<set>/<server>` paths), catalog/quarantine descriptor reads (`tools/list`), nested `describe_commands`, preflight, rate limit and slot wait, not only the upstream `tools/call`. Out of range is refused before anything runs as `isError: true` with `timeoutMs: допустимо от 1000 до 600000 мс` |
| `maxBytes` | optional cap on the returned answer's payload in bytes; default 32768, 256 to 1048576; `0` means the default, and a negative value (`maxBytes: не может быть отрицательным`), a positive one below 256 (`maxBytes: минимум 256 байт; 0 = по умолчанию (каталоги — без лимита)`) or one above 1048576 (`maxBytes: допустимо не больше 1048576 байт`) is an error. For a result with `structuredContent` it bounds the compact JSON of the returned `structuredContent` (the same bytes `content[0].text` carries on a structured cut; a large text `Content` beside a fitting `structuredContent` does not bypass it — only that text is cut, and non-text `Content` takes the raw fallback whose preview is the original text and which keeps the blocks that fit `maxBytes`; see Descriptor quarantine below); for a text-only result it bounds the returned text including the marker. With mixed non-text blocks the cap is shared: `content[0]` and the kept blocks together stay within `maxBytes`. An answer within the cap comes back unchanged. The catalog tools `list_commands` and `describe_commands` are the exception: they cut nothing unless `maxBytes` is given |
| `envelope` | optional boolean, `false` by default. With `true` the answer is a stable flat envelope object in `structuredContent` and the same compact JSON in `content[0].text` (see below). Any other JSON type (a string such as `"yes"`, a number, an object) is refused before the upstream runs as `isError: true` with a text naming the boolean type; extra top-level keys are still rejected, and `envelope` is on the allowed list. Both checks before the envelope is installed (extra top-level keys and a non-boolean `envelope`) return a bare `isError: true` result without the envelope; every refusal after them is wrapped. Non-text MCP blocks are kept after the JSON envelope text and counted in the optional `non_text_blocks` field |

In Code Mode (`execute`) `r` is the unwrapped value, not a `CallToolResult`: without `envelope` it is the upstream result the harness unpacks (usually the upstream `structuredContent` object, or parsed JSON/text); with `envelope: true` a success returns the bare envelope object (`r.ok === true`, nine base keys, plus `non_text_blocks` when non-text blocks were present and `tool_out` when the answer was cut), while any refusal wrapped in the envelope keeps `isError: true`, so `execute` throws an `Error` whose `e.message` is the JSON envelope (`ok: false`, ten base keys, plus the same optional fields). Only the pre-envelope refusals (`strictArgs` extra/mistyped keys and a non-boolean `envelope`) stay plain text in `e.message`. Protocol `_meta` is visible only on raw `result._meta`, not in `r`. A compact parser for both outcomes:

```js
function parseMcpCatch(e) {
  const s = String((e && e.message) ?? e ?? "");
  let p = null;
  try { p = JSON.parse(s); } catch {}
  if (p === null && s.startsWith("Error: ")) {
    const t = s.slice(7).trim();
    if (t.startsWith("{") || t.startsWith("[")) { try { p = JSON.parse(t); } catch {} }
  }
  if (Array.isArray(p)) return { ok: false, form: "batch", items: p, error: s };
  if (p && typeof p === "object" && ("ok" in p || "error" in p)) {
    return { ok: false, form: "envelope", error: String(p.error || p.text || s), data: p.data ?? null, raw: p };
  }
  return { ok: false, form: "text", error: s, data: undefined };
}
function unwrapMcpOk(r) {
  if (typeof r === "string") {
    try { return { ok: true, truncated: false, data: JSON.parse(r), text: r }; }
    catch { return { ok: true, truncated: r.includes("[обрезано: "), data: null, text: r }; }
  }
  if (r && typeof r === "object" && !Array.isArray(r)) {
    if (r.ok === false) return { ok: false, error: r.error || r.text || "unknown error", raw: r };
    if (r.ok === true && typeof r.truncated === "boolean" && "command" in r) return { ok: true, truncated: r.truncated, data: r.data ?? null, raw: r };
    if ("_mcprig_truncated" in r) return { ok: true, truncated: true, data: r, raw: r };
    if (typeof r.result === "string" && Object.keys(r).length === 1) {
      const t = r.result.trim();
      if (t.startsWith("{") || t.startsWith("[")) {
        try { return { ok: true, truncated: false, data: JSON.parse(t), text: r.result }; } catch {}
      }
      return { ok: true, truncated: false, data: null, text: r.result };
    }
  }
  return { ok: true, truncated: false, data: r, raw: r };
}
```

With `envelope: true` the answer is a stable flat envelope object — returned both as the whole `structuredContent` and as the same compact JSON in `content[0].text` (valid JSON equal to `structuredContent`, so clients that do not unwrap `structuredContent` read the envelope too):

```json
{"ok": true, "server": "echo", "command": "echo", "ms": 12, "prepare_ms": 10, "upstream_ms": 2, "text": "echo:{\"text\":\"hello\"}", "data": null, "truncated": false}
```

An `ok: true` envelope has exactly nine base keys: `ok`, `server`, `command`, `ms`, `prepare_ms`, `upstream_ms`, `text`, `data`, `truncated`, plus `non_text_blocks: N` only when the upstream returned non-text MCP blocks (images, audio, embedded resources) and `tool_out` (the spill pointer object, see below) only when the answer was cut and carries one; a failure keeps those keys and any optional `non_text_blocks`/`tool_out`, adds `error` (masked) and carries `ok: false` (ten base keys). `content[0]` is the JSON envelope text, and non-text blocks that survived the `maxBytes` cut are preserved after it in `content` in their original order; without kept non-text blocks `content` remains one text block. `non_text_blocks` counts the original pre-trim result, so a cut that had to drop a block from the wire still reports how many the upstream returned, while only the blocks kept in the cut result go beside the envelope — a dropped block stays in the dump/pointer, not on the wire, and `text`, `data` and `truncated` describe the returned cut result. `content[0].text` is the same compact JSON as `structuredContent`; `text`, `data` and `error` are masked with the secrets of the whole set, including another server's secret: `data` goes through structural masking by `redact.Structured` against the set's secret inventory and secret key names (the same mask as ordinary `structuredContent`, but against the whole set's secrets), with FastMCP's `result` unwrapped into `data` before masking, shape and non-string types preserved and `_mcprig_truncated` kept. JSON text and the FastMCP wrapper are decoded with `json.Number` (a trailing second JSON value rejects the text as data), so integers above 2^53 stay exact instead of being rounded through float64; a JSON number whose literal matches a secret in the inventory becomes the string `"***"` (keeping JSON valid), while non-secret numbers stay exact. `ms` is the total wall time in milliseconds from handler entry to the envelope (`0` or more); `prepare_ms` is the time from entry to the start of the downstream call — parsing, validation, server/path resolution, catalog/quarantine reads, policy, rate limit and slot wait — and for an early refusal equals the elapsed time, while `upstream_ms` is the downstream attempt — `callWithRetry` (dial, retry, call, masking and stats inside it) for a direct call or `nestedInvoke` for a nested path; `0` when no attempt started (early refusal or refusal before slot). Truncation and post-processing are not part of `upstream_ms`, so `ms` may exceed `prepare_ms + upstream_ms`; all three are rounded to whole milliseconds and never negative, and the nine base keys are always present (no `omitempty`). MCP `isError` is preserved: an upstream or local failure stays `isError: true` while also carrying `ok: false` with `error` and `text` filled, and the original `_meta` is copied (for example `lazyMcpPolicy: "blocked"` or `"quarantine"` on a policy or quarantine refusal, `timeoutMs` on a timeout); in Code Mode `isError: true` throws, so use `try`/`catch` or `invoke_many`. Only the pre-envelope `strictArgs` checks — extra or mistyped top-level keys, a non-boolean `envelope` — stay bare `isError: true` results with plain error text and no `structuredContent`. A spill-write failure after a completed upstream call is not an error: the upstream outcome is kept (its `isError`, or `ok: true` on success) with a bounded preview and the marker `\n[обрезано: полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте]`, `truncated: true`, no `tool_out` and no dump; only an internal failure that produces no `CallToolResult` (`res == nil`) surfaces as an MCP protocol error (no result and no envelope). Every refusal after those checks is wrapped: empty or conflicting `command_name`/`command`, empty `server`, out-of-range `maxBytes` or `timeoutMs`, unknown server, nested-path refusals, policy/profile/quarantine blocks, preflight refusals and an upstream `isError: true` answer. `envelope` is a top-level option of `invoke_command` only: it wraps a nested-path
call made through `invoke_command` too (`server` is the requested address and
`command` the tool name, and refusals come back in the same envelope with
`ok: false`), but is never forwarded into inner calls or `invoke_many` entries
(inside `calls` it rejects the whole batch as an unknown key). Without
`envelope` the response shape is unchanged. With `envelope: true`, `maxBytes`
bounds the inner upstream result before the envelope is built: the envelope
itself is not cut, so the final envelope JSON in `content[0]` may exceed
`maxBytes` by wrapper fields and escaping (roughly 2x at a small cap); maxBytes
is not a limit on the whole wire response when the envelope is on.

In the envelope `text` is always the answer's text `Content` (text blocks joined with `\n`), even when `structuredContent` is present, so a large log or a truncation marker is not lost. When `structuredContent` is present, `data` is that object (then masked by `redact.Structured` as above), except the FastMCP shape `{"result": "<string>"}` — exactly that one key holding one string, or the same shape beside the root `_mcprig_truncated` after a structural cut — is unwrapped one level when the string starts with `{` or `[` and parses as JSON: then `data` is the parsed inner JSON (for example serena's `r.result`); when the parsed inner value is an object the root `_mcprig_truncated` is copied into it, while a parsed array stays a clean array (no marker inside `data`), `truncated` is `true` from the root marker, and `envelope.text` is the compact JSON of the cut wrapper; otherwise `data` stays the `structuredContent` object. When `structuredContent` is absent, `data` is the answer's text parsed as JSON before masking, when that raw text is a JSON object or array (for example xerj or dap-mcp `debug_launch` returning JSON in a string, or a text-only `[1, 2, 3]`), otherwise `null` and the full text stays in `text`. The FastMCP `{"result": "..."}` unwrapping happens only here in `envelope.data`: without `envelope` the same `structuredContent` reaches the client as-is. `truncated` is `true` when the answer was cut by `maxBytes`: a structural cut of an ordinary object keeps `_mcprig_truncated` inside `data` (`truncated: true` repeats the fact), a cut FastMCP wrapper keeps it on the root and inside an unwrapped map `data`, a text cut leaves `[обрезано: ...]` in `text` with `data` `null` or unparsed, and `truncated` is also `true` when only the text `Content` was cut beside a small `structuredContent` that fits without `_mcprig_truncated` — then `data` stays that small `structuredContent` and `text` carries the marker; an uncut answer has `truncated: false`.

### Nested paths

`server` also accepts `<set>/<server>` and deeper, up to four path segments.
The call goes to the inner set's `invoke_command` with `command_name`
unchanged and `parameters` bound to that child; `timeoutMs`, `maxBytes` and
`envelope` keep their meaning. The outer set checks its permission layers before it
connects to the nested set, then the inner set checks its own rules again. The
descriptor lock is keyed by the full path, and the slot belongs to the root
server's physical channel, so four virtual children cannot overload one
process.

The outer limit bounds the whole path, preparation included: the inner set
receives the remainder of the caller's budget as its `timeoutMs` (rounded up,
plus a small scheduling slack of up to 100 ms, capped by the maximum timeout of
600000 ms), and the smaller of the two limits wins. `_meta.timeoutMs` of the answer is the outer
limit. A path call is **not** retried by the outer set
when the connection drops — the inner set may already have run the tool, and a
repeat would double the side effect. The inner set's own retry applies only to a
request that provably never reached its upstream (a failed dial or transport
write), never to a break after it was sent. A failure to reach the inner set
names the full path:

```text
rig-b/lemonade/lemonade_chat: rig-b/invoke_command: …
```

An inner refusal — policy, profile, quarantine, timeout — comes back as the
inner set wrote it, as an ordinary `isError` result; the outer level does not
rewrite its text. The rate-limit error and the counter use the full path:
`лимит … для rig-b/lemonade/lemonade_chat`. The outer level asks the inner set for at most 1048576 bytes. When the answer
carries the inner set's truncation marker — the old form (`_truncated` in an
object or the last element of an array starting with `ответ усечён: `, or the
raw `[обрезано: …]` suffix) or the new structured one (`_mcprig_truncated`
inside a map `StructuredContent`, with a non-empty string `ref` and
non-negative integer `original_bytes`, `returned_items` and `total_items`) —
the outer level first fetches the full answer from that `ref` (an
`/tool-out/...` URL, or the local path with `?t=` for a stdio set). Structured
restore triggers only from `StructuredContent`: `_mcprig_truncated` sitting in
the JSON `content[0].text` of a text-only answer does not make it structured
(it stays text); `local_path` is never read by restore — only `ref` is
followed. The local file for a stdio set — only a direct regular
`<16 hex>.txt` in one of two trusted roots, its own tool-out directory or the
default state tool-out directory (`DefaultStateDir()/tool-out`; both must be
real directories, not symlinks, owned by the current user with no group/other
permissions), owned by `anonymous`, with a non-empty `?t=<token>` from the
marker matching its `.owner` sidecar in constant time and at most 16 MiB; a
missing or wrong token, a symlink, a wrong owner or permissions, or a path
outside those roots is refused — or
`GET /tool-out/<name>?t=<token>` at the nested HTTP set's configured address
with the server's headers (the marker's query carries the per-dump token). The
marker may be absolute or the older relative `/tool-out/…`, and its path may
carry the set id (`/tool-out/<set>/<name>`) or the legacy `/tool-out/<name>`:
the dump is the last segment, sixteen hex characters. Its host is not trusted,
the request always goes to the configured address. A cross-host
redirect and an `https` → `http` downgrade are refused, and the read is capped
at 16 MiB with a 30 s timeout inside the call's own deadline. After a
successful restore the caller gets the full answer: for a structured inner
answer, `StructuredContent` is the full decoded object, `content[0].text` is
its same compact JSON, `isError` and `_meta` are kept, and the inner
`_mcprig_truncated` is gone; a restored text-only answer (old marker or
text-fallback dump) stays text with `StructuredContent` nil, except that a dump
whose metadata kind is `call_tool_result_v1` (the `.raw` sidecar or
`X-Mcprig-Dump-Kind` header) is restored as the typed `CallToolResult` even
when the intermediate wire had no non-text blocks (the attachment may live only
in the inner dump — for example a small `structuredContent` beside an
attachment over the inner limit: the inner cut is text, the outer restore
returns typed `StructuredContent` + attachment, and the outer dump has its own
kind sidecar). That kind of raw dump is accepted without `structuredContent`
when its `content` carries a non-text block (image, resource), so an inner
`text + image` spill without structure restores the image; plain text-only JSON
without `structuredContent` is still rejected and stays text, and ordinary JSON
without the kind metadata stays text, including JSON carrying any old marker. Already delivered non-text blocks are preserved on every
restore and annotation path, and an attachment restored from such a dump keeps
its typed block rather than becoming JSON inside text: when a mixed structural
cut or text fallback cannot fetch the inner dump,
only the text marker is replaced — the inner `ref`/`?t=` token is removed and
the annotation note added — while the attachment blocks stay for the outer
scrub and size limit, and an accessible dump restores the attachment with the
structure. The outer `truncateResult` then cuts
the restored answer once with its own `maxBytes`, writes its own dump and kind
sidecar (`.raw` / `X-Mcprig-Dump-Kind`) on its own host and names it in the
marker — the final answer carries only the outer
`_mcprig_truncated`, whose `ref` and `local_path` point at the outer dump. If
the full answer cannot be fetched or is invalid, the call still succeeds and
the answer is not replaced by a different type: a map `StructuredContent` with
`_mcprig_truncated` gains `note` —
`полный ответ внутреннего набора недоступен: <причина>` — inside that object
and `content[0].text` is re-serialized as its compact JSON (a non-map
`StructuredContent` is never wrapped into a map); a text-only answer keeps its
previous behaviour (old marker or raw suffix gains the note), and already
delivered non-text blocks stay beside the new text. Only
the configured `headers` are sent — on the original request only, not replayed
on redirect hops — so a nested HTTP set whose `/tool-out` needs an OAuth token
cannot be restored — it degrades with that note too, as does a nested stdio set
when the outer data directory and the default state tool-out do not offer the
dump (for example, under other separate `MCPRIG_DATA_DIR` roots).

Downstream arguments go **inside** `parameters`. Any other top-level key is an
error, so a call cannot silently run with empty arguments:

```text
лишние ключи: path — допустимые: server, command_name, command, parameters, maxBytes, timeoutMs, envelope; аргументы инструмента кладутся в parameters
```

A wrong JSON type is named by key and kind, without Go types:
`ключ server: ожидался тип «строка», получен тип «число»`. The
`аргументы:` prefix appears only when the type error is not tied to a named
key — an unknown or mis-shaped top-level field, e.g.
`аргументы: ожидался тип «объект», получен тип «строка»`.

### Unknown names and hints

An unknown server name is refused with the set's server list — all of them up to
20, or above that the first 20 and `… (показаны первые 20 из N)` — up to three
closest names from the set's servers as `; возможно, вы имели в виду: name`
(server names unquoted), and a `list_commands {"server": "…"}` example. A child
missing inside a nested set lists that set's servers without name suggestions.
An unknown tool name of a local server passed to `invoke_command` or
`invoke_many` suggests up to three close names from the cached catalog only —
no dial, and an empty cache gives none. Those tool names are quoted as Go
strings (`strconv.Quote`, so quotes and newlines are escaped) and scrubbed of
the set's secrets (`***`). Nested tool names, a quarantine check of a nested
descriptor, and an unknown child path of a nested set offer no suggestions.

### Preflight

A call that leaves out a required argument declared by the tool's `inputSchema`
is refused before the downstream sees it, and the refusal carries the finished
call: the agent repeats it with the placeholders filled instead of reading the
schema again.

```text
параметры неполные: у context7/resolve-library-id нет обязательных query, libraryName. Вызов: {"command_name":"resolve-library-id","parameters":{"libraryName":"<libraryName>","query":"<query>"},"server":"context7"}
```

The refusal names every missing field at once and prints the finished call with
a `<field>` placeholder for each of them, so one round trip replaces a schema
read plus another call.

A call whose top-level argument has the wrong JSON type for a plain schema
property is refused before dialing as well, with a hint when a `string` arrives
as an array or object:

```text
неверный тип параметров: у serena/find_symbol параметр "breakpoints" ожидался string, получен массив — передайте JSON-строкой (например, через JSON.stringify(...)), а не массивом/объектом. Вызов: {...}
```

Each top-level non-`null` argument is checked when its property declares one
plain `type` — `string`, `boolean`, `array`, `object`, `number` or `integer`.
`integer` rejects a fraction (`1.5` is reported as `число с дробной частью`),
`number` takes any number. A property with `anyOf`, `oneOf`, `allOf`, `enum`,
`const` or `$ref`, a type list (`"type": [...]`) or no known type is skipped, and nested
fields are not checked. A `null` in an optional field is not a type error; a
required field sent as JSON `null` counts as missing unless its property accepts
null — explicit `const: null`, `nullable: true`, type `"null"`, a type list with
`"null"`, an `enum` that contains JSON `null` (the string `"null"` does not make
JSON `null` valid), or an `anyOf` / `oneOf` branch that accepts null
(recursively). A required `const: null` property with `{"field": null}` is
present, while another value is refused as `параметр "<name>" ожидался null
(const:null), получен <kind>`. Several
type errors are joined with `; `, and missing fields plus type errors share one
refusal, joined the same way before `. Вызов:`.

A top-level string value outside a simple `enum` is refused locally as well:
the allowed values are listed in Russian and the sent value is not echoed:

```text
недопустимые значения параметров: у gitea/label_read значение параметра "method" не входит в допустимые: list_repo_labels, get_repo_label, list_org_labels. Вызов: {"command_name":"label_read","parameters":{"method":"<method>"},"server":"gitea"}
```

Only a plain property (no `anyOf`, `oneOf`, `allOf`, `$ref` or `const`) whose
non-empty `enum` consists of strings and JSON `null` is checked, and only a
top-level string value is compared; non-simple enums, `const` properties and
non-string values stay with the upstream. JSON `null` in the enum keeps its null
semantics (accepted there, not an enum error). Several enum errors join with
`; ` like type errors, and their parameters take the `<field>` placeholder in
the suggested call.

The suggested call keeps keys declared in the schema's `properties` or
`required` (with the values sent), replaces a value that failed the type or enum
check with a `<field>` placeholder instead of repeating the wrong value, and adds
`<field>` placeholders for missing required fields; numbers are decoded as
`json.Number` (also rejecting trailing JSON), so the example keeps integers above
2^53 exact; in a schema without
`properties`, sent `required` keys stay in the example and are not unknown.
Keys sent outside `properties` and `required` stay out of the example and are
listed after it, sorted:

```text
неизвестные для этой схемы ключи (не в properties): bogus, file_path. additionalProperties не задан. Известные ключи: filePath, query. Вызов отклонён локально. Подсказка: проверьте имя параметра по списку известных ключей
```

It continues with `. additionalProperties: false` or `. additionalProperties:
true` for a boolean keyword, `. additionalProperties не задан` when the keyword
is absent, `. additionalProperties задан не булевым значением` when it is
present as JSON null, and `. additionalProperties задан схемой` for another
non-boolean value (for example a schema map); then it adds
`. Известные ключи: …` (sorted `properties` names) or `. Схема не
объявляет properties`, followed by `. Вызов отклонён локально. Подсказка:
проверьте имя параметра по списку известных ключей`. Known key names are
compared against `properties`, `required` and top-level `patternProperties`. A
sent key matching a top-level `patternProperties` pattern stays declared and in
the suggested call (not listed as unknown); only the key name is matched against
those patterns (the value is not validated against the pattern schema, required
keys inside a pattern are not synthesized and nested objects are not checked),
and a malformed `patternProperties` (not an object or an invalid regular
expression) disables the unknown-key refusal instead of producing a false
rejection.

Unknown keys are refused locally when the schema is strict:
`additionalProperties: false` always refuses an undeclared key (even with empty
or absent `properties`), and an absent `additionalProperties` refuses it on a
flat schema that declares `properties`. The check stays open for
`additionalProperties: true`, a schema-map `additionalProperties`, a schema
without `properties`, and a schema carrying conditional or reference constructs
— `if`/`then`/`else`, `dependentSchemas`/`dependencies`,
`$defs`/`definitions`/`$ref`/`$dynamicRef`, `not`,
`unevaluatedProperties`/`unevaluatedItems` — at the top level or nested in
`properties`, `patternProperties`, `items`, `allOf`/`anyOf`/`oneOf` or
`additionalProperties` subschemas: those can declare keys the flat check cannot
see. Unknown keys alone are refused with no missing or wrong-typed field, and a
call with `{}` passes when `required` is empty. The reason precedes the example,
so the refusal never starts with `. Вызов:`, and the typo-checked example keeps
only declared keys:

```text
неизвестные параметры: схема перечисляет только properties. Вызов: {"command_name":"typed","parameters":{"file":"a.go"},"server":"alpha"}
неизвестные для этой схемы ключи (не в properties): bogus. additionalProperties не задан. Известные ключи: file. Вызов отклонён локально. Подсказка: проверьте имя параметра по списку известных ключей
```

When `additionalProperties: false` makes the schema strict, the reason is
`неизвестные параметры (схема запрещает additionalProperties)`.

Regardless of the schema's unknown-key verdict, a key outside `properties` and
`required` is refused when its lowercase form with `_` and `-` removed equals
exactly one declared `properties` key while the sent key differs from it — a
case, `_` or `-` typo such as `project_path` or `ProjectPath` for `projectPath`.
The example gets a `<name>` placeholder for the declared property, never the
value sent under the wrong key, and a hint line names both keys:

```text
неизвестные параметры: опечатка в имени объявленного свойства. Вызов: {"command_name":"typed","parameters":{"file":"f","projectPath":"<projectPath>"},"server":"alpha"}
неизвестный параметр "project_path": возможно, имелся в виду "projectPath" (отличается только регистром или знаками _/-)
```

Two declared properties matching the same normalized name are ambiguous and are
not refused, a schema without `properties` is not normalized at all, and a name
holding a non-ASCII rune is skipped by the typo check (Unicode case folding
would turn U+212A KELVIN SIGN into `k`).
Unrelated extra keys pass through to the downstream unchanged only where the
schema is not strict — the open cases above, for example `configPath` beside
`config`, `filePath` beside `file`, or any `bogusParam`. The unknown-keys line
is still appended after those refusals and after a refusal for a missing
required field, a wrong type or a bad enum value, with the schema's own
`additionalProperties` verdict — unless the schema has top-level `anyOf`,
`oneOf` or `allOf` (see below).

Only a plain top-level `required` list is read. A schema with `anyOf`, `oneOf`
or `allOf` on top skips the flat `required` list as well as the unknown-key
check (including `additionalProperties: false`) and the typo check: a branch
may declare a sent key or carry its own required list, and a wrong refusal
costs more than a downstream error. A wrong-typed top-level `properties` value
is still checked under alternatives. Preflight runs on
`invoke_command` from the cached `inputSchema` without invoking the tool: a
refused call never invokes the upstream tool or sends its arguments, and the
check itself makes no tool call. When descriptor quarantine is on and the
catalog cache is empty, `toolForCall` may read `tools/list` before preflight (a
catalog read that may dial first, not a tool call); without quarantine, an
empty cache leaves no schema and the checks are skipped. So preflight refuses a
call only when the schema is available and the call breaks these plain
top-level rules: a missing `required` field, a wrong simple type, a string
outside a simple string `enum`, an unknown key under the strict unknown-key
policy above, or a case/`_`/`-` typo of one declared property — the flat
`required`, unknown-key and typo checks being skipped when `anyOf`, `oneOf` or
`allOf` is on top; otherwise the call goes through and the downstream decides.
`invoke_many` entries and nested paths run the same preflight as
`invoke_command` — missing required fields, top-level simple types, simple
string enums, the suggested call, strict unknown keys and case/`_`/`-` typos; a
local refusal never promises that unknown keys are forwarded. An
`invoke_many` entry that fails it gets `ok: false` with a masked `error` while
the other calls proceed; if every entry failed, the batch itself carries
`isError: true`. Refusal text itself is scrubbed with the server's secrets
(the whole set's secrets for an `invoke_many` entry and for a nested-path
error), so a required field name or server name that matches a secret from
`env`/`headers` becomes `***`.

The downstream result is returned as-is: `content`, `structuredContent` and
`isError` are preserved. A call is repeated only when the request provably never
reached the upstream — a failed dial (refused, DNS, unreachable) or a short
transport write (a stdio pipe gone, a broken TCP connection). Then the proxy
drops the session, waits 250 ms and repeats the call once on a fresh one. A
break after the request was sent (`ErrConnectionClosed`, `io.EOF`, a reset on
read) is not repeated: the tool may already have run, and a repeat would perform
the side effect twice; the failure is returned and a broken transport is dropped
so the next call reconnects. A net timeout is not repeated either. If the tool
returned `isError`, there is no retry. `list_commands` and `describe_commands`
are never repeated: they have their own timeouts.
`requestTimeout`, when set, bounds one call unless the call brings its own
`timeoutMs`, which wins. That limit — `timeoutMs`, `requestTimeout` or the limit
reported as `_meta.timeoutMs` — bounds the whole `invoke_command` call,
preparation included: server/path resolution (`resolveServer`, including reading
the root's catalog or `list_servers` for `<set>/<server>` paths), catalog or
quarantine descriptor reads (`tools/list`), a nested `describe_commands`,
preflight, the rate limit and the slot wait, not only the upstream `tools/call`;
argument parsing and the early validation of `server`, `command_name`,
`maxBytes` and `timeoutMs` run before the budget starts. If the budget runs out
during preparation, the error keeps the timeout format below with the limit
named (in `envelope: true` an ordinary `ok: false` envelope) and no target
`tools/call` is sent (a call does not start after its deadline expires); a slot
wait that runs out still names the queue. Only the call's own deadline decides
a timeout: a foreign `DeadlineExceeded` (for example the 30 s connect timeout
while the call has no deadline) keeps its original refusal text instead of
`таймаут вызова 0 мс`. If the call already reached the upstream and ends on its
deadline, the hung session is detached by the usual timeout policy even when
preparation consumed most of the budget. A client cancel (`context.Canceled`)
before the call starts is not recorded as a tool refusal and the call is not
retried.
A call that ran reports `_meta.timeoutMs` — the limit it
actually ran under, `requestTimeout` included — so a client compares its own
budget against the real one; the key is absent only when no limit applies.
A refusal before the call starts carries no `_meta`, except a `timeout` or
`slot_timeout` refusal (budget expiry during preparation or slot wait), which
carries `_meta.timeoutMs` when a limit applies. `timeoutMs`, `requestTimeout` and a sandbox's `timeoutSec` (the smallest limit wins) become the call's context deadline passed to the downstream: on expiry the SDK sends the downstream `notifications/cancelled` and stops waiting. When the call's deadline expires the proxy detaches the hung session from the cache at once and closes it in the background, so the next call opens a new one; a stdio server has one session per server and closing it shuts down its process group (up to ~3 s of grace, then `SIGTERM` for up to 1 s, then `SIGKILL` in the background), so the next call starts a fresh process instead of waiting on the hung one. That session is shared by up to four parallel calls of the server: detaching it immediately sends new calls to a fresh session, while a parallel call already in flight on the old session finishes normally (the SDK's graceful close waits for its in-flight requests; the old session stays open until they end, each bounded by its own timeout), so one call's timeout does not abort its neighbours. A sandbox `timeoutSec` (`CallTimeout`) expiry detaches the same shared session and fails with `таймаут <N>s (песочница)`. A client disconnect over HTTP/SSE to mcprig does not by itself cancel an already started downstream call; its own deadline still applies. A call — or its preparation — that does not finish in time fails with the deadline named:

```text
таймаут вызова 120000 мс: serena/find_symbol не ответил: context deadline exceeded
таймаут вызова 200 мс: serena/find_symbol не ответил: context deadline exceeded
```

A downstream server takes at most four calls at a time, and a single
`invoke_command` is one of them: the slots are the same ones `invoke_many` uses. A
fifth call waits for a free slot, and the wait counts against the call's own
limit — its `timeoutMs`, or the set's `requestTimeout`. When the limit runs out
while the call is still queued, the answer names the queue, not the upstream:

```text
нет свободного слота для serena/find_symbol: context deadline exceeded
```

The call is not sent in that case, and the cause in the text says so. When
neither `timeoutMs` nor `requestTimeout` is set, the slot wait is still bounded
by a default of 30 s (the error still carries `context deadline exceeded`); the
call itself, once started, has no limit.

### Rate limit

A set may carry `rateLimit` (see
[configuration.md](configuration.md#ratelimit)). A call over the limit is
refused as an ordinary tool error — `isError: true` with the plain error text —
and the MCP call itself stays up:

```text
лимит 60 вызовов в минуту для serena/find_symbol, повторите через 980 мс
```

The delay comes from the same token bucket that refused the call. Each inner
call of `invoke_many` is counted on its own and carries the same refusal in its
`error` field, so one refused entry never hides the others. The check runs before
the set opens a downstream session: a refused call never reaches a server, and a
refusal is counted in `/stats` as `throttled` and recorded as a failed local call
(see [Counters](#counters)).

### Profiles

A key issued with a profile (see [configuration.md](configuration.md#profiles))
is refused what the profile does not allow, in the same shape as a policy
denial — `isError: true`, `_meta.lazyMcpPolicy: "blocked"`:

```text
🚫 Blocked by mcprig policy: профиль reader не разрешает serena/find_symbol
```

The refusal is a tool result, not a broken connection: the MCP call stays up.
Inside `invoke_many` it lands in that entry's `error`, and the other entries run
as usual. `permissions` is checked first, so a command denied by a rule reports
its message rather than the profile. `list_commands` hides such commands
instead of reporting them. The profile is found by the key's fingerprint, not by
its note, and a key without a profile is not filtered at all.

`describe_commands` is filtered the same way: a name a rule denies or a profile
hides is left out of `commands` and lands in `missing`, so the catalog never
gives it away; a call to a guessed name is still refused with the policy marker.

### Descriptor quarantine

A tool's descriptor is its `name`, `description`, `inputSchema`,
`outputSchema` and `annotations`. The first time a set sees a tool, the proxy
approves that descriptor itself (`approvedBy: "auto"` in
`<data>/sets/<id>/tools.lock.json`) and the call goes through. A descriptor
that differs from the approved one later — a new version, a swapped
implementation — is quarantined: the call is refused before anything reaches
the downstream, with `isError: true` and `_meta.lazyMcpPolicy: "quarantine"`:

```text
🚫 Инструмент изменился и заблокирован карантином: serena/find_symbol (одобрен 6f1c2b0e9a4d, сейчас 9b7a10c3f25e). Требуется одобрение оператором в панели управления или владельцем хоста — агенту не следует одобрять схему самостоятельно через shell.
```

The hash is sha256 over the canonical record as `json.Marshal` writes it, not
over the raw answer bytes: a server that reorders keys does not trip it. The
policy is one and has no switch. Exactly those five fields are hashed:
`title` and `icons` are decoration and do not trip it. Quarantine needs the set's
data directory (`MCPRIG_DATA_DIR`, which the panel gives the set process): a
hand-run `mcprig serve --config …` keeps no record and therefore no quarantine.
Only the changed tool is refused — its
neighbours on the same server keep working, and inside `invoke_many` the other
calls run while that entry carries the message in `error`.

The record is one entry per server × tool pair. When a set lists a server's
catalog it marks the entries of tools that catalog no longer lists `stale`
(nested `<set>/<child>/<tool>` keys belong to the inner level and stay), so the
panel's count, `GET /api/sets/<id>/tools` and `list_servers` describe the live
catalog once it has been listed. A stale entry keeps its approval and a pending
change, the panel hides it, and the entry is live again when the tool returns;
a return with a changed descriptor is quarantined as usual, not approved as a
first sighting.

A nested tool is quarantined under its full path: the key is
`<set>/<child>/<tool>` (the first `/` splits the root server from the rest),
and the descriptor is read lazily with one `describe_commands` inside the set
just before the first call, `annotations` included. The first sighting is
auto-approved; a change refuses the call and names the path:

```text
🚫 Инструмент изменился и заблокирован карантином: rig-b/lemonade/lemonade_chat (одобрен 6f1c2b0e9a4d, сейчас 9b7a10c3f25e). Требуется одобрение оператором в панели управления или владельцем хоста — агенту не следует одобрять схему самостоятельно через shell.
```

The outer level is the only lock when the nested set runs over stdio:
`MCPRIG_DATA_DIR` is a reserved name and is never passed to a stdio child, so
the inner set keeps no record of its own. A nested HTTP set on its own host
keeps and checks its own lock; the outer check still runs first. A nested
`list_commands` row does not carry `changed`: the outer level has no descriptor
of that tool until the first call.

`list_commands`, `search_tools` and `describe_commands` (`command_names` form)
show a quarantined tool rather than hiding it, marked `"changed": true` for a
local server (nested paths carry no `changed`); an unreadable lock marks every
top-level tool `changed: true`. `permissions` and profiles are checked first,
so their message wins when both apply.

The second approval is a person's: from the panel (`Tools` button on the server
row) or from the CLI (the MCP refusal itself names no shell command; the panel
and CLI keep showing it):

```bash
mcprig approve --set main serena/find_symbol   # one tool
mcprig approve --set main --all                # everything currently changed
```

Quarantine survives a set restart; entries of a server removed from the set are
pruned when the set config is rebuilt, and entries of tools the server no longer
lists are marked stale on the next listing.

A `tools.lock.json` that does not parse is not read as a blank slate: the set
leaves the file untouched and refuses every call while the record is unknown, and
`list_commands` marks every tool of that server `changed` instead of showing
"nothing to approve" —

```text
🚫 Карантин неизвестен: файл одобрений не прочитан (tools.lock.json не разобран: …) — вызов serena/find_symbol отклонён
```

— until the file is repaired or removed. A missing file is still a normal start:
the first descriptor seen is approved, and the set logs a warning that the record
is gone and trust was reset to first sightings, so a deleted lock is not a silent
switch. A set that keeps this record reports `approval_mode: "quarantine"` at
the top level of `list_servers`, so the mode is visible before the first
refusal (and is not repeated on every server row).

Lock waits for `tools.lock.json` and `skills.lock.json` are bounded by the
smaller of the call/request deadline and 10 s: an expired wait refuses the call
or approval instead of hanging, the skills lock wait does not hold the
in-process mutex, and an aborted quarantine check never returns a silent
success.

An answer within `maxBytes` is returned untouched — no file, no marker — and
may keep its original pretty `content`. The cap measures the payload the call
returns, not the whole JSON-RPC envelope on the wire: for a result with
`structuredContent` it bounds the compact JSON of the returned
`structuredContent` (over MCP both `content` and `structuredContent` travel;
Hermes collapses that dual emit to the object, and OpenChamber Code Mode hands
`structuredContent` as an object); for a text-only result it bounds the
returned text (items joined by a newline) including the marker. A large
`Content` beside a fitting `structuredContent` never bypasses the cap: text-only
`Content` is cut while the structure stays intact, and non-text `Content` goes to
the raw fallback. A `structuredContent` answer is cut by one of three
deterministic branches:

- **The compact `structuredContent` and `Content` both fit.** The result is
  returned untouched.
- **The compact `structuredContent` fits, `Content` does not.** Only the text
  is cut. Text-only `Content` becomes one `TextContent` with a UTF-8/word
  boundary head and the `[обрезано: …]` marker; the full original text is
  written to a text spill file, and `StructuredContent` stays the original
  object untouched — no `_mcprig_truncated` is added. When `Content` carries
  non-text items (image, resource and so on), the raw fallback runs instead:
  the spill file holds the full raw `CallToolResult` JSON (`content` and
  `structuredContent`, attachments included), and the reply is a preview of
  the original text content (never serialized `CallToolResult` JSON or base64)
  plus the marker with `StructuredContent` nil, followed by the non-text blocks
  that fit `maxBytes` in their original order.
- **The compact `structuredContent` exceeds `maxBytes`.** Its full compact JSON
  is written to the spill file first. A FastMCP wrapper `{"result": "<string>"}`
  — exactly that one key whose trimmed string starts with `{` or `[` and parses
  as JSON — is cut structurally first, keeping the wrapper shape (below); if
  even its empty skeleton with the header does not fit a tiny `maxBytes`, it
  falls back to text like any other root that does not fit. Otherwise, if the root is a JSON object and the
  skeleton — every original top-level key, every array emptied, plus the
  `_mcprig_truncated` header — fits `maxBytes` and the structural walk stays
  inside its guards (depth at most 128 and total path slots at most 262144), the
  answer stays structured
  and is cut structurally (below). Otherwise — the skeleton does not fit
  (large strings or dictionaries without arrays) or the root is not an object
  (an array, scalar, string) — the answer falls back to text: one
  `TextContent` holding a valid UTF-8/word head of the compact JSON (or of the
  original text content for a mixed result, never serialized `CallToolResult`
  JSON or base64) plus the `[обрезано: …]` marker, with `StructuredContent`
  nil; the spill file holds the full compact JSON. The root is never disguised
  by an invented wrapper object, and cut JSON text is never passed off as valid
  JSON. When a result to be cut this way also carries non-text MCP blocks
  (image, resource and so on), those blocks share one `maxBytes` budget with
  `content[0]`: the mandatory floor — the longest cut marker and, when the
  root supports a structural cut, the minimal skeleton — is reserved first,
  then blocks are selected by encoded size (smaller blocks first) into the
  remaining budget and `content[0]` is cut to what is left, so a large block
  that nearly fills the budget is spilled instead of evicting a small one; kept
  blocks follow `content[0]` in their original order (and are counted by
  `non_text_blocks` in an envelope). A block that does not fit is skipped
  without dropping the others and remains intact only in the full raw dump.
  When the root is a JSON object and its structural skeleton fits the full
  `maxBytes` but not the attachment-reserved budget, the cut is retried
  structurally at the full `maxBytes` and keeps any attachment that still fits
  the remaining cap; text fallback is used only when the structure cannot fit
  the full `maxBytes` or the root is not a JSON object. The spill
  file holds the full raw `mcp.CallToolResult` JSON (`content` and
  `structuredContent`, attachments included) as a plain result with no marker
  field, while `original_bytes` remains the compact `structuredContent` size,
  not the raw dump size. Dump type is service metadata separate from the body:
  both full raw dump paths — the mixed-result spill and the raw fallback for a
  small or unsupported `structuredContent` beside non-text `Content` over the
  limit — write a sidecar file `<name>.raw` (`0600`) containing
  `call_tool_result_v1`; a text spill has no `.raw`. Nested local restore reads
  the kind from that sidecar under the trusted tool-out root, and HTTP
  `/tool-out/<name>` serves it as `X-Mcprig-Dump-Kind: call_tool_result_v1`;
  restore requires that metadata and never trusts user JSON (ordinary JSON text
  carrying any marker plus `content`/`structuredContent` stays text and cannot
  spoof a typed result). The shared budget applies to a plain structural cut, a
  FastMCP wrapper and a mixed text-fallback cut. Every spill that cuts the answer — a text spill, the
  mixed fallback and the raw fallback — carries the same pointer in
  `_meta["mcprig/tool-out"]` (below); a text-fallback dump restored with kind
  metadata becomes the typed result with `StructuredContent` and attachments. Cleanup and sweep remove `.raw` with the
  dump and sweep orphan `.raw` files; `Usage` ignores `.raw`.

A structurally cut answer (`structuredContent` present) stays one valid JSON
document. Only array lengths are shortened: each over-long
array keeps the longest prefix that fits the budget, in its original order —
nested arrays such as `data.list` too — picking the largest number of whole
elements that fits. Map keys are never removed, and values inside the kept
elements are never changed: UUIDs, hashes, URLs, paths and any other string stay
bit-for-bit as they came; strings are never shortened. The cut
is recorded in the same object under `_mcprig_truncated`:

```json
{"data": {"list": [{"code": "6f1c2b0e-9a4d-4c1e-8b2f-1d3f5a7e9c2d"}]}, "_mcprig_truncated": {"original_bytes": 298714, "returned_items": 1, "total_items": 70, "ref": "http://192.0.2.10:9220/tool-out/main/1f3c9a2b7d4e5f60?t=3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d", "local_path": "/home/user/.local/state/mcprig/sets/main/tool-out/1f3c9a2b7d4e5f60.txt"}}
```

`StructuredContent` is the shortened object with the same top-level keys as the
original plus `_mcprig_truncated`: `original_bytes` (size of the original compact
JSON), `returned_items` (total number of elements across all arrays of the
returned tree), `total_items` (the same count for the original), `ref` (the
`/tool-out/...` URL for an HTTP set, or the local path plus `?t=<dump token>`
for stdio or a set without a URL; empty when a remote client has neither) and
`local_path` — the absolute spill-file path
without the query, present only for a local client; a remote client gets no such
field. `content[0]` is one `TextContent` carrying the compact `json.Marshal`
of that same shortened `StructuredContent` — valid JSON identical to it, so
Hermes and Code Mode see one truth — and non-text blocks from a mixed result
follow it only within the shared `maxBytes` budget (above). `isError` and `_meta` of the original result
are kept, and the original result is not mutated. The root key
`_mcprig_truncated` is reserved for this metadata: an upstream value under the
same key at the root is overwritten, while same-named keys nested inside the
data are kept and counted. Only a nested restore that could not fetch the inner
dump adds an optional `note` inside `_mcprig_truncated` (`полный ответ
внутреннего набора недоступен: <причина>`) and removes the inner `local_path`
and `ref` from that marker (they are useless and must not leak the inner host's
path or `?t=` token); an ordinary cut never carries a `note`.

A cut FastMCP wrapper keeps its two-key shape:
`{"result": "<shrunk JSON>", "_mcprig_truncated": {…}}` in `StructuredContent`.
`result` stays a string holding valid compact JSON: for an inner array the
longest prefix of whole elements that fits `maxBytes` is kept in original
order; for an inner object its arrays shrink to fitting prefixes while scalar
keys stay. Element values are never changed or shortened, and the marker sits
only on the outer root, never inside the `result` string. `original_bytes` is
the compact size of the full original wrapper (the spill file holds it
verbatim); `returned_items` and `total_items` count all array elements of the
returned and original inner trees by the same rule as above (for a single
array, the kept and original element counts). A single element that does not
fit at all (for example one giant string) is never cut: `result` becomes `"[]"`
with `returned_items: 0` and the full element stays in the spill. `content[0].text`
is the compact `json.Marshal` of that `StructuredContent`, within `maxBytes`.
A wrapper whose `result` string is not JSON, has other keys beside `result`,
or is not a string takes the general branch above; an inner object with no
arrays whose skeleton still exceeds `maxBytes` (for example long scalar
strings) falls back to the text branch too. With `envelope: true` such a
cut wrapper is unwrapped again in `envelope.data` (above).

A text-only answer (`structuredContent` absent) keeps its type: no
`structuredContent` is invented. The text is cut on a UTF-8 rune boundary,
preferring not to cut inside a word, and ends with an explicit marker
`\n[обрезано: <X> из <Y> байт, ...]`, where X is the byte length of the returned
head and Y that of the full original text; the marker counts toward `maxBytes`,
so the returned text is at most `maxBytes` when the marker fits. `maxBytes`
below 256 is refused before anything runs, so a cut leaves room for some head;
with a positive `maxBytes` and an HTTP set (`ToolOutURL`) or a local client
(stdio/loopback, whose marker carries the absolute dump path), when even the
compact worst-case marker cannot fit the budget (for example a long
`toolOutBase` or data directory at `maxBytes: 256`), the call is refused
locally BEFORE any upstream call with `maxBytes: URL выгрузки не помещается в
лимит <maxBytes> байт (нужно минимум <need>); увеличьте maxBytes; вызов не
отправлен` (or `путь выгрузки` for a local path) (`isError: true`/`ok: false`,
no dump); `invoke_many` conservatively refuses every element the same way
before any upstream call, since the URL/path and limit are common to the batch
and result sizes are unknown before the calls. The HTTP marker drops the local
path first (the pointer keeps it); if an unexpectedly long marker still cannot
fit after a completed call, the dump and `_meta` pointer are kept and the
honest fallback marker is `\n[обрезано: <X> из <Y> байт, полный ответ
выгружен; указатель не помещается в лимит <maxBytes> — увеличьте maxBytes в
следующем вызове; вызов выполнен]`, and the reply NEVER advises repeating the
call. When no reachable reference exists (a remote client without an HTTP
URL), the marker says `полный ответ недоступен удалённому клиенту`. The same
rule applies to a structured answer that fell back to text; there Y is the byte length of the full compact JSON, or of the full raw
`CallToolResult` dump when a mixed result fell back to the raw path. A remote
HTTP client sees
`\n[обрезано: <X> из <Y> байт, URL: Authorization: Bearer <ключ набора> +
?t=<токен t>, полный ответ — <URL>]`; a local client of a set with a URL gets
the file path as well:
`\n[обрезано: <X> из <Y> байт, URL: Authorization: Bearer <ключ набора> +
?t=<токен t>, локальный файл — <path>, полный ответ — <URL>]`. For stdio or a
set without a URL the marker ends with the local path and token:
`\n[обрезано: <X> из <Y> байт, полный ответ — <path>?t=<token>]`. A remote HTTP
client never sees the local path; a remote client of an open set that has no
URL reads `полный ответ недоступен удалённому клиенту`. The real set key is
never in the marker or a pointer: `Bearer <ключ набора>` is a placeholder and
`?t=` is the per-dump token. Non-text
`Content` (image, resource and so on) without `structuredContent` still takes
the raw fallback: the dump holds the full raw `CallToolResult` JSON and the
reply is the original text content preview (never serialized `CallToolResult`
JSON or base64) with the `[обрезано: ...]` marker, followed by the non-text
blocks that fit `maxBytes` in their original order; blocks that do not fit stay
in the dump. A cut JSON text is never passed off as valid JSON: a fitting
structure keeps `structuredContent`, and a fallback answer has
`StructuredContent` nil.

Every cut through a spill — a text cut built through spilled full text (a
text-only answer, text-only `Content` cut beside a fitting
`structuredContent`, or a structured answer that fell back to text), the mixed
fallback and the raw fallback for non-text `Content` — carries one
machine-readable pointer in the MCP `_meta` of the returned result under the
key `"mcprig/tool-out"`: an object with `original_bytes` (the full original text,
compact JSON or full raw dump in bytes), `kept_bytes` (the returned head plus
kept non-text blocks in bytes), `local_path` (only when a local client is shown
the path) and `ref` (when a reachable reference exists: the absolute
`/tool-out/...?t=...` URL for an HTTP set, or `<path>?t=<token>` for a local
client of a stdio or URL-less set). For an HTTP URL the pointer additionally
carries `url` (equal to `ref`) and `auth` (`Authorization: Bearer <ключ набора>
+ ?t=<токен выгрузки>`); neither exists for a stdio or URL-less set, and the
real set key is never embedded. The marker text above stays for clients that do
not read `_meta`; prefer `_meta["mcprig/tool-out"].local_path`, `.ref` or `.url`
for extraction. The pointer is added to the cut result alone (the original
result's `_meta` is not mutated), `copyMeta` keeps it, and with `envelope: true`
the same object is copied into the optional envelope field `tool_out` (no
`tool_out` without a spill). The key appears only when this set itself cut the
text: an inner set's `mcprig/tool-out` is stripped on the outer set's boundary,
and `invoke_many` entries carry only the text marker in `result`; if that
marker hit the defensive fallback, `truncatedValue` embeds the real pointer
from `_meta` (`<local_path>?t=<token>` or the URL with the Bearer hint) into
the string element so it stays readable without `_meta`.

The full answer is written `0600` to the spill file:
`<state dir>/sets/<set>/tool-out/<16 hex>.txt` for a set started by the panel
(the panel sets `MCPRIG_DATA_DIR=<state>/sets/<id>`),
`<state dir>/tool-out/<16 hex>.txt` for a manual `serve` or a nested stdio
process; the state directory is `~/.local/state/mcprig` by default, never
`$TMPDIR`. Beside it sits `<16 hex>.owner` (`0600`) holding `<client fingerprint>
<dump token>`; a full raw `CallToolResult` dump also has `<16 hex>.raw` (`0600`)
containing `call_tool_result_v1` (text spills have no `.raw`). The directory is
created `0700` on first use without following symlinks; sweep and creation
touch only the current user's own regular files. A
client is local when it is stdio (no peer address), an HTTP connection whose TCP
peer is a loopback address (`127.0.0.0/8`, `::1`), the string `localhost`, or a
same-host connection whose peer IP equals the local address of the accepted
socket (`http.LocalAddrContextKey`) — for example a client connecting from
`192.168.1.92` to a set bound on `192.168.1.92`; only connection addresses are
used, never `Host` or `X-Forwarded-For`. Behind a local reverse proxy the
loopback peer still counts as local — the divider is coarse, not a security
boundary. Only local clients are shown the local path, in
`_mcprig_truncated.local_path` and in text markers; a remote HTTP client gets
only the `/tool-out/` URL. A non-numeric `maxBytes`, a negative one, a positive
one below 256 or one above 1048576 is an error like any other bad argument
(`maxBytes: не может быть отрицательным`, `maxBytes: минимум 256 байт; 0 = по
умолчанию (каталоги — без лимита)`, `maxBytes: допустимо не больше 1048576
байт`).

### Fetching the full answer over HTTP

Over HTTP, a keyed set names the dump by a URL and serves it over the same
listener, under the same guard as `/mcp` — the set's bearer key, `allowedHosts`
and the `Origin` check. `GET /tool-out/<set>/<name>?t=<token>` without
`Authorization: Bearer <set key>` is `401`; the `?t=` query is the per-dump
token, not the set key, and the set key never appears in a marker or an answer.
A local client (stdio, an HTTP connection from a loopback peer, `localhost`, or
a same-host peer whose IP equals the accepted socket's local address) also gets
the absolute spill-file path in `_mcprig_truncated.local_path` and in the text
marker; a remote HTTP client gets only the URL, never the local path.

The marker names the dump by an absolute
`scheme://host[:port]/tool-out/<set>/<name>?t=<32 hex>` address pointing where
the client fetches it, not the panel. A panel set always carries its id in the
path, so a proxy at one HTTPS origin routes `/tool-out/<set>/…` to that set's
port — the panel does not serve this route. A manual serve without a set id
keeps the legacy `scheme://host[:port]/tool-out/<name>?t=<32 hex>` form. The
scheme and an explicitly named port are those of the public address: with
`MCPRIG_PUBLIC_URL=https://mcp.example.com` the marker is
`https://mcp.example.com/tool-out/<set>/...`, and that proxy must route
`/tool-out/<set>/...` to the set; a plain-HTTP set reached directly yields
`http://host:port/tool-out/<set>/...`. When the public URL names no port, the
set's own port is not appended: the address is the proxy origin. The panel
writes the base as `transport.toolOutBase`: the scheme and host of
`MCPRIG_PUBLIC_URL`, plus its explicit port (path and query are dropped). An
unspecified public host (`0.0.0.0`, `::`, `::0`) is discarded. Without a usable
public address the set process derives `http://<bound host>:<bound port>` when
the bound host is concrete: `-addr` names the listen address, so its host wins
over `transport.host` and its port over `transport.port`; without `-addr` the
configured host stands. An `-addr` without a host (`:8080`) or a wildcard bind
leaves the base empty. When `transport.toolOutBase` is empty (the usual wildcard
bind), the marker is built from the `Host` of the request that produced the
answer: `http://<Host>/tool-out/<set>/<name>?t=<token>`. The address comes from
that `Host`; the marker names the port actually bound instead of whatever port
a proxy, the client or `transport.port` named, while the host name stays the
client's. With a different external port (port forwarding, a proxy on another
port), `MCPRIG_PUBLIC_URL` must name it — otherwise the marker would carry a
listener port the client cannot reach. The marker still does not resolve
against the panel origin, so the default deployment gets an absolute address.
Stdio keeps the dump-file path itself and appends `?t=<token>`: no URL, because
the file is on the caller's own filesystem; the token lets an outer set verify
the dump's `.owner` before restoring it. A set without a key (an open set) has
no `/tool-out` URL: a local client sees the file path with `?t=<token>`, and a
remote client reads `полный ответ недоступен удалённому клиенту`. A request with
an empty or invalid `Host` over HTTP keeps the relative
`/tool-out/<name>?t=<token>` form. `transport.toolOutBase` always wins over the
request `Host`, so `MCPRIG_PUBLIC_URL` still names the set the way the outside
world knows it. A structurally cut answer carries the URL in
`_mcprig_truncated.ref` (a local client also gets `local_path`), and the marker
of a text cut for a remote client reads:

```text
[обрезано: 32630 из 149873 байт, URL: Authorization: Bearer <ключ набора> + ?t=<токен t>, полный ответ — http://192.0.2.10:9220/tool-out/main/1f3c9a2b7d4e5f60?t=3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d]
```

For a local client the marker also names the file:
`[обрезано: 32630 из 149873 байт, URL: Authorization: Bearer <ключ набора> + ?t=<токен t>, локальный файл — /home/user/.local/state/mcprig/sets/main/tool-out/1f3c9a2b7d4e5f60.txt, полный ответ — http://192.0.2.10:9220/tool-out/main/1f3c9a2b7d4e5f60?t=3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d]`.

`GET /tool-out/<set>/<name>?t=<token>`, or the legacy
`GET /tool-out/<name>?t=<token>`, returns the whole answer:
`text/plain; charset=utf-8`, `no-store`, `Referrer-Policy: no-referrer`, byte
ranges honoured (`Range: bytes=0-9` is a `206`), `HEAD` answering the length
without the body. A request whose set id is not this set's id is `404`. The
reader opens only a regular dump and `.owner` inside the trusted root; a symlink
or another non-regular file is `404`. The name is the file name without `.txt`,
sixteen hex characters; anything else is `404`, and so is a name whose file is
gone, a missing or wrong token, or a sidecar from before the token.

A dump older than the retention TTL is `410 Gone` — the marker's promise has run
out. The endpoint reads the TTL of its own process, once at start: a set started
by the panel gets it from its registry policy (`transport.toolOutTtl`, written
from `MCPRIG_TOOLOUT_TTL` when the panel builds `servers.json`), a hand-started
process reads `MCPRIG_TOOLOUT_TTL` itself (default `24h`). A shorter panel
retention may delete the file first; then the endpoint answers `404`, not `410`.

The dump belongs to the key whose call produced it and to the holder of the
dump's token: the file `<name>.owner` holds both in one line, the key's
fingerprint and the token, and both are compared when the dump is read. A reader
with another key, without `?t=`, or with the token of a different dump gets
`404`, not `403` — a wrong name must not confirm that a dump exists. The token
is fresh for every dump, so neither the name nor the same key reads an answer
whose marker one never saw. Revoking or rotating the key closes its dumps to
everyone; a non-key holder (an open set) owns its dump as `anonymous` and still
proves itself with the token. The token is never logged: the request line logs
the path without the query.

The endpoint is never anonymous, not even on an open set: `/mcp` may admit a
request without a key, the dump does not. A set over stdio keeps the path in the
marker — its file is on the caller's own filesystem, and there is no listener to
ask — and appends `?t=<token>`; a nested reader requires that non-empty token to
match the `.owner` sidecar in constant time, reads only a direct regular
16-hex `.txt` file in one of two trusted roots (its own tool-out or the default
state tool-out; both real directories owned by the current user without
group/other permissions) and refuses a symlink, a wrong owner or a path outside
them. The panel deployment with a nested stdio set works this way because the
nested process writes to the default state tool-out; with other mismatched data
directories the local dump is not found and restoration degrades to the note.

## invoke_many

Input: `{"calls": [{"server": "echo", "command_name": "echo", "parameters": {"text": "a"}}, …], "maxBytes": 4096}`

| field | meaning |
| --- | --- |
| `calls` | required; 1 to 8 call objects; the only allowed keys are `server`, `command_name`, `command`, `parameters` and `timeoutMs`, and any other key (including `envelope`) rejects the whole batch before execution (0 upstream calls) |
| `maxBytes` | optional cap applied to **each** answer; default 32768, 256 to 1048576, `0` = default; a negative value, a positive one below 256 or one above 1048576 is refused before any call (`maxBytes: …`); the whole batch is still capped at 1048576 bytes |

A call's `server` may be a path inside a nested set. That entry is the same
call `invoke_command` would make: the outer permission layers run, the
descriptor lock is keyed by the path, the physical slot is counted by the root
set, and the outer level does not retry it. The other entries are unaffected by
its failure.

Calls run in parallel. At most 4 calls hit one downstream server at the same
time (eight at once made a downstream drop the batch), and at most 8 run in
total; the same per-server limit applies to a single `invoke_command`. The
fan-out budget exists only when the set carries a `requestTimeout`: it is then
the largest of the set's `requestTimeout` and the `timeoutMs` of its calls, so a
call that asked for more room is not cut short before its own limit, and it
covers the whole batch, preparation included. A call's own `timeoutMs` bounds
its whole entry — path resolution (`resolveServer`, including the root's
catalog/`list_servers`), preparation (catalog/quarantine read, nested
`describe_commands`, preflight, rate limit) and slot wait — as well as the call
itself. Without a
`requestTimeout` there is no fan-out budget, and a neighbour's limit never
reaches a call that brought no `timeoutMs` of its own; such a call has no limit
once started, but its wait for a slot is still bounded by a default of 30 s.

Each entry also runs the same preflight as `invoke_command` (required
arguments, top-level simple types, simple string enums, suggested call, strict
unknown keys under the policy in [Preflight](#preflight) and case/`_`/`-` typos
of declared properties; a local refusal never promises upstream forwarding). A
refused entry becomes `ok: false` with
a non-empty masked `error` carrying the cause and `ms` of that entry's own wait
(from the start of its processing, so a slow neighbour does not inflate it), and
the rest of the batch still runs; if every entry failed, the batch carries
`isError: true`. A call's own `timeoutMs`, `requestTimeout`
or sandbox `timeoutSec` is its deadline: on expiry the downstream call is
cancelled (`notifications/cancelled`) and the hung session is detached from the
cache at once and closed in the background, so the next call opens a new
session (for a stdio server, a fresh process). A parallel entry already in
flight on the old session finishes normally (the SDK's graceful close waits for
its requests), so one entry's timeout does not abort its neighbours and only
delays old-session cleanup until they end, as in `invoke_command`.

The answer is an array with one entry per call, **in the order of `calls`**, not
in completion order:

```json
[
  {"ok": true, "server": "echo", "command_name": "echo", "result": "echo:{\"text\":\"a\"}", "ms": 12, "timeout_ms": 120000},
  {"ok": false, "server": "nope", "command_name": "x", "result": null, "error": "неизвестный сервер \"nope\"", "ms": 0, "timeout_ms": 120000}
]
```

`timeout_ms` names the limit that particular call ran under — its own
`timeoutMs` or the set's `requestTimeout`; the answer's `_meta.timeoutMs` is the
fan-out budget. Both are omitted only when no limit applies.

In Code Mode (`execute`) `r` is the bare JS array of entries (not wrapped in
`{calls}`); a partial failure has `isError: false` and returns `r` with
`ok: false` on failed entries, while a fully failed batch keeps `isError: true`
and `execute` throws an `Error` whose `e.message` is the JSON array of entries
(`parseMcpCatch` returns `form: "batch"`); raw MCP carries the same JSON array
in `content[0].text` with no `structuredContent`.

`result` is always present. It is what a call would see from
`invoke_command`/Code Mode: when the answer carries `structuredContent` AND at
least one non-text `Content` block that survived the cap, `result` is the whole
`CallToolResult` object (`content` with the block(s), `structuredContent`,
`isError`, `_meta`) — whether or not anything was truncated, so the attachment
and the structure are not dropped silently; otherwise a structured answer
reduces to its `structuredContent` object (the original when it fits, or the
shortened object with `_mcprig_truncated`; never a `{content, structuredContent}`
wrapper without surviving non-text blocks). A FastMCP `{"result": "<json>"}`
wrapper is not unwrapped here, only `envelope.data` unwraps it, and a cut
FastMCP wrapper arrives in the same `{"result": "<shrunk JSON>",
"_mcprig_truncated": …}` shape as in `invoke_command`, with the same inner
valid JSON for the same answer. Otherwise `result` is the text of a single text
item (`""` when the tool answered with an empty string) — including a
structured answer that fell back to text or a text or raw answer cut by
`maxBytes`, which arrive as that marker-bearing string when only one text block
is left; otherwise the whole result object (`content`, `_meta`, `isError`). The whole result object appears
for a policy or quarantine refusal on purpose: `invoke_command` shows its
client only the text, while the fan-out keeps the marker in `content` and
`_meta.lazyMcpPolicy: "blocked"` so a host reading the JSON can see it; it also
appears for any other uncut answer that is neither a single text item nor
`structuredContent` — zero content items, several content items within the cap,
or non-text content (image, resource). A truncated answer reduces to the
shortened `structuredContent` object or a single marker-bearing string, except
that a result carrying both `structuredContent` and a surviving non-text block
is returned as the whole `CallToolResult` object (`content` with the block,
`structuredContent`, `isError`), so the attachment and the structure are not
dropped silently. A
downstream `isError: true` result that carries non-text block(s) also keeps a
bounded `result` in that `CallToolResult` shape beside `ok: false` and `error`
instead of `null`, while a plain text-only error keeps `result: null`. If the
dump write fails after the upstream call, the entry keeps its outcome: a
successful call stays `ok: true` and an `isError` entry keeps `ok: false` and
`error`, while `result` is a bounded preview carrying the marker
`[обрезано: полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте]`
(no dump and no `tool_out`; attachments that no longer fit stay out). If even
that bounded result cannot be built, an `isError` entry falls back to the
notice `[обрезано: результат ошибки не удалось сохранить — вложение недоступно]`. A
call that produced no answer carries `null`, so an empty answer and no answer
are different states. `envelope` belongs to
`invoke_command` only: even with `envelope: true` on a single call, an entry's
`result` here is the unpacked value, never the envelope; `envelope` inside
`calls` rejects the whole batch before anything runs (0 upstream calls). A call
that failed — unknown or disabled server, denied by permissions, transport
error, timeout, or a downstream result with `isError: true` — keeps its slot
with `ok: false` and `error`; the other calls are unaffected. A local refusal
before the upstream call is recorded under the entry's server and tool, like a
successful call; a batch-wide refusal is one record with `server: "mcprig"`,
`tool: "invoke_many"` (see [Counters](#counters)). For a permissions
refusal `error` carries the same `🚫 Blocked by mcprig policy: …` text.

The whole answer is capped at 1048576 bytes, the same ceiling as one
`invoke_command`: `maxBytes` bounds each entry, not their sum. A batch within
the cap keeps the pretty JSON format (shallow ones; deep nesting is serialized
compactly). Over the cap the answer is still a valid JSON array of `manyAnswer`
entries with no `structuredContent`: `ok`, `server`, `command_name`, `ms`,
`timeout_ms` and `error` stay on every entry, and only `result` (then `error`)
values are shortened. The largest value is dumped to a `tool-out/` file and
replaced by a marker with up to 512 bytes of the original text before it
(structured or non-text values get the marker alone; values under 1024 bytes are
not spilled while larger ones remain). When the full marker does not fit the
response budget it degrades to a shorter pointer built from the same origin and
the canonical `/tool-out` path with the dump token, and if even that cannot fit
to the honest notice
`[обрезано: результат выгружен; указатель опущен из-за лимита ответа]`; a failed
dump write never turns the batch into a tool error and leaves the neutral
`[обрезано: результат выгружен не полностью — выгрузка недоступна]` instead.
Remaining full markers degrade the same way while every status stays on the
wire; if only status fields remain, the valid JSON array is the floor.
Downstream calls are not repeated by this cap, and `isError: true` of a fully
failed fan-out survives it.

Bad input fails the whole request with `isError: true` and nothing is run: no
calls, more than 8, an unknown key inside a call, a missing `server` or
`command_name`/`command` (equal `command` and `command_name` are accepted; a
differing pair is refused as `calls[i]: command и command_name должны
совпадать`), `parameters` that is not an object, or a bad `timeoutMs` or
`maxBytes`. When every call failed, the answer itself carries
`isError: true`; a partial failure stays data with `ok: false` on the entries
that failed.

A call that waited for a free slot on its server and did not get one is refused
with the queue named, not the call:

```text
нет свободного слота у сервера serena (лимит 4): ждали 120000ms, вызов не отправлен: context deadline exceeded
```

## Resources and prompts

A downstream server's resources and prompts are off by default: the client sees
them only when the server's config names the surface in `expose`
(`"resources"`, `"prompts"`, or both — see
[configuration.md](configuration.md#expose)). The third value, `"skills"`,
belongs to the skills extension, not these meta-tools
([skills.md](skills.md#downstream-servers)). An unknown value is a config error
and the server does not start, so a typo never reads as a deliberate "expose
nothing".

### list_resources / list_prompts

Input: `{"server": "notes"}` or `{}` (both fields optional; `maxBytes` is
optional too, 256 to 1048576 with no default cap, as in `list_commands`; `0` or
absent means no cap, and a negative value, a positive one below 256 or one
above 1048576 is refused as `maxBytes: …`). `list_resources` returns only resources of downstream servers that
name `resources` in `expose` — usually `{"resources": []}` — and never includes
the proxy's own `skill://` resources (those are served by protocol
`resources/list` and the `skills/list` extension and read with
`read_resource` by URI alone). In Code Mode (`execute`) `r` is the bare array
(with `server`), the map keyed by server name (without `server`) or
`{"resources": []}` / `{"prompts": []}` when nobody exposes the surface; raw
MCP carries the same JSON in `content[0].text` with no `structuredContent`.

With `server` the answer is a JSON array (`[]resourceInfo` or `[]promptInfo`);
an empty list is `[]`, never `null`. Without `server`, an object keyed by
server name over every usable server that exposes that surface — a server
without `expose` does not appear at all — and each working server's value is an
array, `[]` when it has none; a failed server's value is `{"error": "…"}`, and
when every server failed the object also carries `_errors` with the first
reason. When no server of the set exposes the surface,
the answer is `{"resources": []}` or `{"prompts": []}` (valid JSON in
`content[0].text`), not `{}`. An empty `list_resources` aggregate (no `server`,
no server exposes resources) also carries a string `hint` pointing to
`skills/list` and `read_resource({uri: "skill://mcprig/<server>/<skill>/SKILL.md"})`;
`list_prompts`, non-empty answers and the `resources` array below are unchanged,
and skill bodies are never embedded there:

```json
[
  {"server": "notes", "uri": "notes://welcome", "name": "welcome", "mimeType": "text/markdown", "size": 240}
]
```

```json
[
  {"server": "notes", "name": "greet", "description": "приветствие",
   "arguments": [{"name": "who", "required": true}]}
]
```

Both listings follow `nextCursor` for up to 20 pages; a repeated cursor or a
server that still returns one after 20 pages is an error instead of a partial
catalog. A nil resource, prompt or prompt argument from an upstream is a local
server error (`ресурсы: элемент N пуст`, `промпты: элемент N пуст`, `промпты: у
<name> аргумент N пуст`) instead of a panic, and in an aggregate answer it
becomes that server's `{"error": …}` — `ресурсы: больше 20 страниц resources/list — список неполон` or
`промпты: больше 20 страниц prompts/list — список неполон`, and in an
aggregate answer that server appears as `{"error": "…"}`. A reconnect during a
listing restarts it from an empty list, so entries are not duplicated.

### read_resource

Input: `{"server": "notes", "uri": "notes://welcome", "maxBytes": 4096}`.
`uri` is the one `list_resources` returned. Without `maxBytes` the cap is
32768 bytes, as in `invoke_command`; a given `maxBytes` must be 256 to 1048576
and `0` means the default. A downstream URI needs `server`; a
resource of the proxy's own skills (`skill://mcprig/<skill>/SKILL.md` and its
sibling files) belongs to the skills extension, not to a server, and needs
only `uri`. The same holds for a nested set's skill
(`skill://mcprig/<server>/<name>/SKILL.md` and its files): `read_resource`
reads it from that set's owner, so `server` is not needed either. The nested
skill is readable by `uri` only when that server names `skills` in `expose`
or has `skillsDir`; the same gate puts it into `skills/list`
([configuration.md](configuration.md#expose)).
The input
schema requires only `uri`; `server` stays required for downstream resources.
The three missing-field cases get separate messages: both empty —
`server и uri обязательны: скилл прокси читается по uri skill://mcprig/<имя>/SKILL.md, скилл вложенного набора — skill://mcprig/<server>/<имя>/SKILL.md, downstream-ресурс — по server и uri из list_resources`;
`uri` empty — `uri обязателен: передайте uri ресурса, например test://open/one`;
`server` empty with a non-skill URI —
`server обязателен для downstream-ресурса: передайте server и uri из list_resources; скилл прокси читается по uri skill://mcprig/<имя>/SKILL.md, вложенный — skill://mcprig/<server>/<имя>/SKILL.md`.
A `skill://` URI together with a non-empty `server` is refused before the
`expose` check with `для ресурса скилла <uri> параметр server не нужен:
вызовите read_resource только с uri (пример: read_resource({uri:
"skill://mcprig/<server>/<skill>/SKILL.md"})) — серверы апстрима и expose
ресурсов здесь не используются`. Without `maxBytes`, or with `0`, the cap is
32768 bytes, as in `invoke_command`.

The answer carries the upstream `contents[]` unchanged — `uri`, `mimeType`, and
`text` or `blob` (base64) — cut at the cap; in Code Mode (`execute`) `r` is the
bare JS array `[{uri, mimeType, text|blob}]` (not `r.contents`), while raw MCP
carries the same JSON in `content[0].text` with no `structuredContent`. The
marker names the file with the whole answer, and the server's own secrets are
scrubbed as in any other answer.

### get_prompt

Input: `{"server": "notes", "name": "greet", "arguments": {"who": "мир"}}`.
`server` and `name` are required exact names (nested paths are refused) and
the server must expose prompts; `arguments` is an optional flat
string-to-string map. The upstream `GetPromptResult` comes back as JSON
`{"description": "…", "messages": [{"role": "user", "content": …}]}` in the
result text (secret-scrubbed and capped at `maxBytes`, default 32768, 256 to
1048576, and `0` also uses the default); in Code Mode (`execute`) `r` is that parsed object
`{description, messages}`; a policy `prompt:<name>` block is `isError: true`
with `_meta.lazyMcpPolicy: "blocked"`.

### What is refused

A server without the matching `expose` entry, or a surface the server does not
have, is refused with `isError: true`: the server name and
`сервер не отдаёт ресурсы` (or `промпты`), then, when other usable servers
expose that surface (up to five names),
`; ресурсы есть у: a, b — передайте одно из этих имён в server`; otherwise
`, и больше в наборе их нет — добавьте "resources" в expose этого сервера`
(`"prompts"` for prompts). For example:
`fx: сервер не отдаёт ресурсы; ресурсы есть у: a, b — передайте одно из этих имён в server`.

For skills (`read_resource`/`skills/get` on a `skill://` URI) the refusal counts
every server with `skillsDir` or `expose: skills` as a skill carrier: when any
exist (up to five names) it answers
`fx: сервер не отдаёт скиллы; скиллы есть у: a, b — прочитайте по URI: read_resource({uri: "skill://mcprig/<server>/<skill>/SKILL.md"})`;
with none it appends
`, и больше в наборе их нет — добавьте "skills" в expose этого сервера или задайте ему skillsDir; читать по URI: read_resource({uri: "skill://mcprig/<server>/<skill>/SKILL.md"})`
— a skill is read by URI, never by `server`. Resources and prompts keep the
text above.

### Permissions

No new rule kind: a resource is addressed as `resource:<uri>` and a prompt as
`prompt:<name>`, matched by the usual glob rules, and the caller's profile sees
the same string:

```json
{"rules": [
  {"pattern": "resource:notes://secret/*", "action": "deny", "message": "secret"},
  {"pattern": "prompt:*", "action": "allow"}
]}
```

The gate runs before the downstream is connected, and a denial returns the same
`🚫 Blocked by mcprig policy: …` result as `invoke_command`. That applies to the
listings too: `list_resources` and `list_prompts` show only what the rules and
the caller's profile allow, so a `default: deny` yields an empty catalogue until
a rule names the resource or prompt.

## Secret scrubbing

Before an answer is counted or written to `tool-out`, all of its MCP `Content`,
its `structuredContent` and the result's top-level `Meta` (`_meta`) are scrubbed
of the server's own secrets: each value in the server's inventory is replaced
with `***`. The scrub works on copies — the original result is not mutated, and
the same pointer is returned when nothing changed. The inventory selects actual
secrets rather than every `env` and `headers` value:

- a value under a secret-named key — the name is split into words on `_`, `-`,
  `.` and camelCase and matched whole-word against `pass`, `passwd`,
  `password`, `passphrase`, `passcode`, `pwd`, `pw`, `token`, `secret`,
  `key`, `apikey`, `api`+`key`, `auth`, `authorization`, `bearer`,
  `credential`, `cookie`, `sig`, `signature` and the like, plus glued ALL-CAPS
  suffixes (`*PASSWORD`, `*PASSPHRASE`, `*PASSCODE`, `*CREDENTIAL`, `*SECRET`,
  `*TOKEN`, `*PWD`, `*PW`, `*PASS`; `COMPASS`, `BYPASS`, `SURPASS`,
  `TRESPASS` and `WINDPASS` are exempt; `MONKEY` is not `KEY`). A standalone
  `AUTH`, `COOKIE`, `Set-Cookie`, `HTTP_COOKIE`, `SIG` or `SIGNATURE` is
  secret, while attribute names like `AUTH_MODE`, `AUTH_TYPE`,
  `AUTH_METHOD`, `COOKIE_PATH`, `COOKIE_DOMAIN`, `COOKIE_NAME`,
  `COOKIE_MAX_AGE` and `COOKIE_SAMESITE` are not. Trimming and stripping a
  leading `Authorization` scheme are applied first (`Bearer`, `Basic`,
  `Token`, `Digest`, case-insensitive); `Bearer` contributes only the token
  (previous form), while `Basic`, `Token` and `Digest` contribute both the
  remainder and the original header line. A scheme word alone under a secret
  name (`token`, `basic`, `digest`, `bearer`) is itself a value and is masked.
  A `Bearer` token shorter than 4 characters masks the whole `Bearer abc`
  header line instead of the bare `abc`, which stays readable elsewhere and
  does not enter `Secrets()` alone; `Basic`/`Token`/`Digest` with a short
  remainder likewise contribute only the full header line, not the bare word.
  Cookie fields (`Cookie`, `Set-Cookie`, `HTTP_COOKIE`) are also split on `;`:
  the whole line, each `name=value` pair and each value are masked. All values
  under a secret name (including cookie pairs and values) are masked from 4
  characters. A secret name wins over whitespace and stop-words: a password
  `DB_PASSWORD="correct horse battery"` or `production` is masked whole
  because the name says so, not the value shape;
- from a URL under any other name (`scheme://…`), the password in userinfo
  (raw and decoded), a token-like username of 16+ characters (a provider prefix
  such as `ghp_`, `gho_`, `ghs_`, `ghr_`, `github_pat_` or `glpat-`, a UUID or
  a random token), token segments in the path (a Slack webhook tail, a Telegram
  `bot<token>` segment) and values of query parameters with a secret name
  (raw and decoded), at least 4 characters — a `?token=...` parameter masks
  its value, not the parameter name. A UUID in userinfo is a credential
  and is masked, while a UUID in the path without userinfo
  (`https://host/services/<uuid>`) stays visibly readable. Host, port and clean
  path stay visible, and a URL without passwords, token segments or secret
  query is not masked at all — clean endpoints such as
  `http://192.168.1.50:6333`, `/collections/codebase_c5dd46ace7c7`,
  `/api/v1/host/list` and `/services/T00/B00` stay readable. A password shorter
  than 4 masks the whole URL and the `user:pass` userinfo instead, so
  credentials do not survive. An opaque/JDBC address
  (`jdbc:postgresql://app:pass@db:5432/prod`, mysql alike) is parsed
  recursively into its inner URL, so the password is masked in the real error
  too while the `jdbc:…://` prefix, host, port and database stay visible; a
  broken inner URL (percent escape, space) still yields the raw userinfo
  password, and a benign JDBC URL without credentials stays visible. When
  `url.Parse` fails (a malformed percent escape or a space), the raw fallback
  still takes the raw userinfo password and raw and decoded secret query
  values;
- a scheme-less DSN (`root:pass@tcp(db:3306)/app`) contributes the userinfo
  password raw and decoded — a password with `@` is cut at the last `@` before
  the host/database — while host, port and database stay visible; a password
  shorter than 4 characters (`root:abc@tcp(db:3306)/app`) does not enter the
  inventory bare — only the contextual `root:abc` userinfo pair is masked, so
  a standalone `abc` elsewhere stays visible;
- a connection string of `key=value`, `key='value'` or `key="value"` pairs
  separated by `;` or whitespace (`Server=db;User Id=sa;Password=…`,
  `host=… user=… password=…`) contributes values under secret names; benign
  pairs such as `Server=db`, `User Id=sa` and `host=db` stay visible;
- from a non-URL value under a non-secret name, only a random-token shape: at
  least 16 characters, no whitespace, not a path or JSON/list/quotes, not an
  IP, hostname, `host:port` or UUID (`8-4-4-4-12`), not a common stop-word
  (`production`, `development`, `staging`, `testing`, `localhost`, `external`,
  `internal`, `enabled`, `disabled`, `default`, `application/json`, `true`,
  `false`, `none`, `null`, `auto`, `local`, `remote`, `sandbox`, `debug`,
  `info`, `warn`, `error`), with a digit or mixed case and Shannon entropy
  above 3.5 bits per character, or 32+ hex characters (letters `a`–`f` alone
  included), a 32+ alphanumeric token with digits, or a JWT under a benign name
  (three base64url segments separated by `.`, the first starting with `eyJ` and
  at least 12 characters, e.g. `Cf-Access-Jwt-Assertion: eyJ…`); `_` and `-` are
  allowed inside. Benign modes, paths, collection names, node addresses and
  public URLs stay readable, including hosts such as `example.com`,
  `db.internal.example.org` and `long-service-name.internal.example`.

`ExplicitSecrets` is the admission predicate for skills and repeats the same
parsing of secret fields: secret-named values from 4 characters (including
4–7-character passwords such as `pass12`), `Authorization` scheme forms (the
remainder when it has 4+ characters and the full line; for a short `Bearer`
token the full `Bearer abc` line), and cookie pairs and values. A skill whose
frontmatter repeats an explicit secret is refused rather than masked — skipped
in the list and rejected on get and copy — because a client compares the
frontmatter with `SKILL.md` byte for byte; benign frontmatter stays visible
verbatim.

Replacement is longest secret first: a secret of 8 characters or more is
replaced anywhere, a shorter one (4–7) only as a whole token with
non-alphanumeric boundaries — a password `root` leaves `rootfs` intact but is
masked in `root=1`, `"root"` or spaces (so `{"password":"root"}` becomes
`{"password":"***"}`). The walk covers every content type on any depth:
`TextContent` text; `EmbeddedResource` resource text, URI, MIME type and
metadata (its blob is not rewritten); `ResourceLink` URI, name, title,
description, MIME type and metadata; `AudioContent`/`ImageContent` MIME type
and metadata; `ToolUseContent` ID, name and input; `ToolResultContent` ID,
content, structured content and metadata recursively; `Meta` is walked
recursively on every content and resource type. Binary data stays
byte-for-byte as it was. `ResourceLink` URI and embedded resource `URI` values
use literal plus numeric-token masking at URI token boundaries and also inspect
decoded URI components — userinfo, path segments, query names and values and
fragment. Query decoding applies both standard form semantics (`+` as space)
and literal `+` semantics, so partially percent-encoded secrets and literal `+`
both match; decoded component text is matched against literal secrets as well
as equivalent numeric tokens with the same longest-first rules as `ScrubSecrets`
(8+ bytes anywhere, 4–7 bytes whole-token boundaries), span collection is
linear in matches (no quadratic scan), overlapping decoded spans are unioned
and only matched raw spans are replaced (URL-encoded literals such as `%2B`,
`%40`, `%2F`, `%3D` in userinfo/path/query/fragment and numeric `1e+21`/
`1e%2B21` for `1e21` are covered), non-secret URLs stay byte-for-byte, and
binary blobs are untouched; `ResourceLink` name, title, description and MIME
type and embedded resource MIME type use the JSON-aware text mask. The server's OAuth `clientSecret` and the access and
refresh tokens stored for it are masked as well — every non-empty value
regardless of length, together with up to four recent token generations and
previous client secrets after a change, so a call started before a refresh or
a reload cannot leak the old value. The panel's own paths — probe, browse and
the log endpoints — additionally mask values substituted from `${VAR}` into
the server's `url`, `command` and `cwd`; the set process does not expand those
fields ([configuration.md](configuration.md#secrets)). `structuredContent` is
walked at any depth: every string value is masked against the inventory, and a
non-empty string under a sensitive key name (same rules as the inventory:
`authorization`, `token`, `key`, `secret`, `password`, `passphrase`,
`credential` and their compound or plural forms) becomes `***` even when the
value is not in the inventory. The result's `_meta` is treated the same way —
recursively by inventory and by secret key name. Map keys, the shape and
non-string scalar types are left unchanged, so clients that read the result by
schema keep working, with one exception: a JSON number whose literal matches a
secret in the inventory (same boundaries, and equivalent numeric notation such
as `1e21`/`1e+21`) becomes the string `"***"` in `structuredContent`, JSON text
and FastMCP wrappers, keeping JSON valid; other numbers stay exact
(`json.Number`, no float64 rounding). Ordinary answers (`TextContent`, FastMCP
`result` strings, `invoke_many` entries and proxy error texts) are scrubbed with
the whole set's secret inventory, not only the called server's; JSON objects and
arrays are parsed with `json.Number` and structurally masked before deciding
nothing changed, and plain text also masks numeric tokens matching the
inventory. Numeric normalization compares mantissa and exponent without
building powers (bounded literal length/exponent), so huge literals such as
`1e100000000` do not cause blowup. Server metadata sent to clients is scrubbed the same way
on `list_commands`, `describe_commands`, `search_tools`, `list_resources`,
`list_prompts` and `list_servers`, including nested entries: names,
descriptions, URIs, MIME types, metadata and JSON Schema values or defaults are
masked while keys and the valid JSON Schema shape stay. The panel's resource
and prompt viewer uses the same scrubber across every MCP `Content` type and
`ResourceContents` text, URI, MIME type and metadata; binary blobs stay
untouched. A secret typed literally into `url` or `command` instead of `${VAR}`
is not part of the inventory and is not masked; use `${VAR}`. Error text the
proxy itself produces is scrubbed with the same inventory: quarantine and
lock-failure messages, per-server `{"error": …}` values of partial
`list_commands`, `list_resources` and `list_prompts` answers (those return
`isError: false`, so the result walk does not see them), `read_resource` error
answers, and unknown-server errors; tool names quoted in those texts escape
`\r` and `\n`. An invalid `oauth.redirectUrl` is masked with `ScrubSecrets` and
`appendURLSecrets` in the `OAuth.validate` message before it enters
`ConfigError` — host and path stay visible, userinfo password and secret query
values become `***`, and a password shorter than 4 masks the whole URL — and
the inventory includes the credentials of `OAuth.RedirectURL` (userinfo
password raw and decoded, secret query values, raw/token fallback), so a valid
loopback redirect URL with `?token=` is masked too. `list_servers`' `error` and `last_error` fields are masked with
the secrets of the whole set (`last_error` is one line of at most 500 runes,
scrubbed when written and again when read; `url` masks a userinfo password), so
one server's failure cannot reveal another server's key; `text`, `data` and
`error` of `envelope: true` answers and error text of `invoke_many` entries and
nested-path calls are masked the same way, against the whole set's inventory. The reason: an upstream repeats the key in an error body (tavily returns `api_key` in
validation details), and that text would otherwise reach the model context.

## Permissions

The allow/deny block is checked before the server is connected; see
[configuration.md](configuration.md#permissions). A denied call returns:

```json
{
  "isError": true,
  "content": [{"type": "text", "text": "🚫 Blocked by mcprig policy: no destructive SQL"}],
  "_meta": {"lazyMcpPolicy": "blocked"}
}
```

The `_meta.lazyMcpPolicy` marker is what host hooks look for. A `deny` rule also
hides the name from the catalog: `list_commands` does not list it,
`describe_commands` puts it in `missing`, and `list_servers` counts it out of
`visible` — so a key never sees a name it could not call.

A path inside a nested set is checked in two layers. The root server's own
`permissions` block sees the child path as the command — a `serena/*` rule
matches `rig-b/serena/find_symbol` — while the global block and the caller's
profile see `server: "rig-b/serena"` and `command: "find_symbol"`, so
`rig-b/*` and `rig-b/serena/*` work there; `*` matches `/`. The outer refusal
happens before the nested set is dialed. The inner set then checks its own
rules and profile, and its refusal comes back as an ordinary `isError` result.
The catalog tools filter nested rows with the same two layers, so a hidden name
is not offered by `list_commands`, `describe_commands` or `search_tools`.

## Counters

Every `invoke_command` — and every call inside `invoke_many` — is recorded in
`Stats.Record` (the set's call counters), including local refusals made before a
request reaches the upstream: per client, per server and per tool, with p50/p95
and a ring of recent calls; such refusals are visible in the panel and in
`raw-YYYY-MM-DD.jsonl` as `failed: true`. A call addressed by a path is counted once at the outer level
under the logical path and tool name (`rig-b/lemonade`, `lemonade_chat`), not as
`invoke_command` on the set; the inner set records its own copy. A downstream
result carrying `isError: true` counts as a failure. The panel reads this through
`GET /stats`; in stdio mode the same counters and history are written to
`$MCPRIG_DATA_DIR/stdio/stats/`, every call labelled `stdio` — there is simply
no panel above the process to read them.

A local refusal produces at most one record, never duplicated by a successful or
upstream call, and internal service calls (`ServiceCall`) are not counted;
records are written only when the set keeps statistics. Its `err` and
`Tail.Message` are `<reason>: <scrubbed cause>`: `cause` is the refusal text
masked with all set secrets (OAuth included), and `reason` is one of twelve:
`strict_args`, `invalid_args`, `unknown_server` (an unknown server or nested
child, or a malformed path; a resolution failure caused by an unavailable
server or a catalog read error maps to `server_unavailable` or `tool_catalog`),
`server_unavailable` (a server disabled or unavailable by config, including the
root of a nested path), `policy_denied`, `quarantine`, `unknown_tool`,
`tool_catalog` (the tool catalog (`tools/list`) or descriptor before the call
could not be read for a reason other than the call budget or a client cancel;
a nested set's server inventory (`list_servers`) read error is not classified
by the outer set — the path call proceeds into the nested set, which resolves
the child itself, retrying the `list_servers` read once on a dropped
connection), `preflight`, `rate_limit`
(also counted in `Throttled`/`ThrottledTools`; `RecordThrottled` adds no
`Tail`/`raw` record of its own), `slot_timeout` (the wait for a free slot ran
out: the call's own deadline or the default slot wait), or `timeout` (the
`timeoutMs`/`requestTimeout` budget expired during preparation — path
resolution, catalog read or dial before the call starts — or during the call;
on the slot only the race when the slot is acquired as the budget expires). A
client `context.Canceled` while waiting for a slot is not recorded, like any
other client cancel. `strict_args` and the early top-level `invalid_args` (argument
parsing and validation) are always recorded under `server: "mcprig"`,
`tool: "invoke_command"`. An `invoke_many` entry records under its own server
and tool, like a successful entry, at most one record per failed entry, and a
batch-wide refusal (top-level `strict_args`, empty or more-than-8 `calls`,
invalid batch input, parsing failure) is one record with `server: "mcprig"`,
`tool: "invoke_many"`. A client `context.Canceled` and a failed dial that did
not hit the call budget (`callCtx.Err() == nil`) are not recorded in
`Stats`/`raw`; an expired budget on a dial before `CallTool` starts is one
`timeout: ` record, and a call that already started (its outcome recorded by
`callWithRetry`/`recordNestedCall`) gets no second record. In the record,
`msg`/`error`, `server`, `tool` and `client` are masked with the secrets of the
whole set and OAuth before writing; `server`, `tool` and `client` in statistics
and `raw` are cut to `MaxLabelBytes` (64 bytes) and cleared of control
characters (`CleanLabel`, now applied to `server` in `Stats.Record` too). Input
`server` longer than 256 bytes or `command_name` longer than 512 bytes is
refused as `invalid_args` with a short fixed message (`server слишком длинный
(максимум 256 байт)`, `command_name слишком длинный (максимум 512 байт)`)
without echoing the string, for `invoke_many` entries too. For local refusals
`raw.ms`/`Tail.ms` is the wait from handler entry to the refusal for
`invoke_command` and a nested path, and from the start of processing that entry
for an `invoke_many` entry (after batch parsing, so a slow neighbour does not
inflate it); upstream calls and successes keep the call's own duration
(`callWithRetry`/`recordNestedCall`). With `envelope: true`, `ms` is the total
handler time from entry to the envelope; `prepare_ms` is the time from entry to
the start of the downstream call (parsing, validation, server/path resolution,
catalog/quarantine reads, policy, rate limit and slot wait), and for an early
refusal equals the elapsed time; `upstream_ms` is the downstream attempt —
`callWithRetry` (dial, retry, call, masking and stats inside it) for a direct
call or `nestedInvoke` for a nested path; `0` when no attempt started (early
refusal or refusal before slot); truncation and post-processing are outside
`upstream_ms`, so `ms` may exceed `prepare_ms + upstream_ms`; all three are
rounded to whole milliseconds and never negative. The `latencies` calculation is unchanged: upstream calls still contribute
the call's own duration, while recorded local refusals add their wait to refusal
into their tool's sample, so p50/p95 for a tool with refusals include those
refusals too. `policy_denied` and `quarantine` refusals keep their previous
envelope, text and `_meta`; only the accounting changes. Known limitation of
`ScrubSecrets`: a partial prefix of a longer secret that is cut at the
8192-byte scan bound before matching (`msg`/`label` tail) can survive in the
record; tails of secrets of 4+ bytes are trimmed (`trimPartialSecretSuffix`).

The client label comes from `_meta["io.modelcontextprotocol/clientInfo"]` of the
request being counted — the SEP-2575 per-request client info. It is written as
`name/version` (`opencode/2.2.6`) or as the bare `name` when the client sends no
version (`mcprig`). This matters for stateless HTTP, where there is no
`initialize` handshake: the label follows every request, not the session. When
`_meta` has no client info, the label falls back to the transport: the key's
note when the key is signed (`PATCH /api/sets/<id>/keys/<keyID>`), otherwise
`key:<6 hex of a token hash>/<User-Agent product token>` for a keyed set, the
`User-Agent` alone without a key, and `unknown` when neither is present. Reading
the `/stats` of an open set without its token still redacts every label to
`(аноним)`.

## See also

- [configuration.md](configuration.md) — permissions, secrets and the servers behind the tools.
- [cli.md#init](cli.md#init) — the client fragment that connects to a set.
- [architecture.md](architecture.md) — lazy connections and the per-set process.
- [troubleshooting.md](troubleshooting.md) — when a tool call comes back as an error.

The normative contract of the rewrite era, with the shapes frozen at that time,
is in [../history/reference/meta-tools-contract.md](../history/reference/meta-tools-contract.md).

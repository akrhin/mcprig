[← Docs index](index.md)
EN · [RU](../ru/release-0.7.0.md)

# Release 0.7.0: baseline and improved

Version 0.7.0 ships as two builds. They read the same `servers.json` format,
expose the same endpoint and differ only in what the set does with a call.

| build | archive | source | what it contains |
| --- | --- | --- | --- |
| baseline | `mcprig_0.7.0-baseline_<os>_<arch>.tar.gz` (e.g. `mcprig_0.7.0-baseline_linux_amd64.tar.gz`) | product code of `v0.6.7`, unchanged | the nine meta-tools, registry, supervisor and panel of 0.6.7 |
| improved | `mcprig_0.7.0-improved_<os>_<arch>.tar.gz` (e.g. `mcprig_0.7.0-improved_linux_amd64.tar.gz`) | `v0.6.7` plus the changes below | the same, plus `search_tools`, catalog detail levels, prewarm and idle unload, argument preflight, and an optional dense+rerank layer |

Both are cut from product code only: no benchmark harness, no research run
artifacts and no research numbers are part of either tree or its documentation.

## What improved adds

### `search_tools`

A tenth meta-tool that takes a task in words and returns a ready call. It scores
tool names, descriptions, server names and server aliases with BM25F over the
whole catalog of the set, and answers `{server, command_name, parameters}` with a
placeholder for every required argument. `server` narrows the search to one
server, `limit` is 5 by default and at most 25. An unknown server is refused by
name; an empty result is explicit (`no_match`) instead of looking like an absent
tool. The full response shape is in [meta-tools.md](meta-tools.md#search_tools).

### Warm-up and idle unload

The set warms the rest of its catalog on the first client contact, so the first
`list_commands` does not wait for every `npx`/`uvx` child. A downstream with no
call for `idle_timeout` (default `10m`) is closed; `"0"` disables the sweep.
A stateful upstream loses its session when closed — repeat `activate_project`
for serena or reopen the browser for playwright, or give that server a larger
timeout. The status file next to `servers.json` feeds the same state to the
panel. See [configuration.md](configuration.md#warm-up-and-idle).

### Aliases and hints

A server entry may name the words an agent would use for it (`"aliases":
["docker", "containers"]`) and one line of guidance (`hint`). Aliases widen
`search_tools`; the hint replaces the built-in line `list_servers` shows. An
empty alias list turns the built-in aliases off and survives a registry rewrite.

### Catalog detail levels

`list_commands` accepts `detail: names | brief | signatures | full`. `names`
returns bare names, `signatures` adds required arguments, `brief` adds the first
line of the description cut at 80 characters on a word boundary, and `full` (the
default) returns whole entries.
`MCPRIG_LIST_DETAIL_MAX` puts a ceiling on what a set will return. The deprecated
`namesOnly` still works as `detail: "names"`. Exact shapes and errors:
[meta-tools.md](meta-tools.md#list_commands).

### Argument preflight

`invoke_command` checks the tool's required arguments before dialing the
upstream. A call that leaves one out is refused with the name of every missing
field and a finished call with `<field>` placeholders, so the next attempt needs
no schema read and no downstream round trip.

### Optional dense+rerank layer

A `search` block adds dense candidates from an OpenAI-compatible embeddings
endpoint and a deciding model that lifts its pick to the front. Both lists keep
their top 30 and are fused by reciprocal rank fusion. Every network failure —
timeout, 429, 5xx, unreadable answer — falls back to the order already computed,
and the answer says `off`, `applied`, `warming`, `skipped` or `unavailable` with
a one-line reason. Without the block search stays lexical and opens no
connection. `vector_cache` keeps catalog vectors on disk, so a restart does not
pay the full computation. Fields and defaults:
[configuration.md](configuration.md#search).

### Query journal

Every `search_tools` call is appended to `stats/queries-YYYY-MM-DD.jsonl`: the
query text, the narrowing and the picks, never the arguments the caller passed.
The journal follows the call history and needs no switch of its own. See
[configuration.md](configuration.md#query-journal).

### Refusals that name the server

A meta-tool no longer reports a generic failure for a server that is not in the
set: it says `неизвестный сервер "<name>"`. In a multi-server answer each failed
server carries its own error, so one broken downstream does not hide the rest.

## Choosing a build

- **baseline** — behavior identical to 0.6.7. Take it when you want the existing
  proxy semantics under release version 0.7.0 (the reported version string is
  `0.7.0-baseline`), or when comparing against a set that must not change.
- **improved** — the default for new installs. It keeps every baseline behavior
  when the new fields are absent; only `idle_timeout` changes the default
  behavior (downstreams are closed after ten idle minutes), and `"0"` restores
  the old always-on behavior.

Both builds answer `mcprig --version` with the tag, build suffix included and the
leading `v` dropped: `0.7.0-baseline` and `0.7.0-improved`. There is no
`version` subcommand. The archive name repeats the tag.

## See also

- [meta-tools.md](meta-tools.md) — every meta-tool, exact response shapes and errors.
- [configuration.md](configuration.md) — `search`, `prewarm`, `idle_timeout`, `aliases`.
- [upgrading.md](upgrading.md) — what answers differently in 0.7.0 and how to roll back.

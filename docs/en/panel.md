[← Docs index](index.md)
EN · [RU](../ru/panel.md)

This file describes what the panel shows, the API behind it, and how access to
both is checked.

# Panel

`mcprig panel` serves the registry and a single-page dashboard from the same
binary. The UI is embedded (`web/`), has no build step, and runs with a strict
CSP: no inline styles, and one static login script allowed by hash.

![mcprig panel](../../design/ui/panel.png)

## What it shows

| area | contents |
| --- | --- |
| top bar | breadcrumbs `mcprig / <page or set>` (hidden on narrow screens, ≤640 px), the MCP endpoint of the open set with a copy button, the appearance menu — **theme** (Default or Windows 98) and the colour scheme of that theme — the interface language, a **Logout** button shown only in password modes (`password`, `proxy+password`) and hidden in `proxy`/`none`, and a static `admin` chip that is hidden on narrow screens |
| left rail | all sets as name plus `:port · state` and a state dot; **+ New set** |
| pages | **Overview** at `#/`, **Sets** at `#/sets`, **Statistics** at `#/stats/<period>`, **All servers** at `#/servers` and **Variables** at `#/vars`, as pills at the top of the content; a set keeps `#/set/<id>` and each of its tabs has its own address, so a reload, a back button and a shared link all land where they should |
| sets page | the list of sets at `#/sets`: name with `:port`, state, the number of servers and of keys; a row opens the set. An address that names no set — the bare `#/sets` or a route the panel does not know — lands here, not on the set that was open last; deleting the open set lands here too, not on a neighbour |
| host overview | what the daemon is serving right now: sets running and sets stopped, servers ok, not checked and failing, tools waiting for approval, calls and error rate over the last 7 days, and the size and retention of `/tool-out` as a dash — the API has no field for it, so the panel says so instead of guessing. Under the tiles: every set by last call with its state and the daemon's reason, and the latest calls of all sets; a row opens that set. A partial or failed call history keeps readable rows with a warning and shows `Calls are unavailable` instead of `No calls yet` when none could be read; KPIs keep their own error separately, and a language switch keeps both. On a phone each call reads as a card — time and status, set and server, tool and duration — while the sets list keeps its columns |
| set head | name, port chip, state badge, **Import / Export**, **Prompt**, **Restart**, **Start/Stop**, and the red **Delete set** that removes the set and its directory; under them the key prefix with its `key:<mark>` label and its **Copy key prefix** button (the label and tooltip say it copies the 8-character prefix), the number of servers and tools plus the `list_commands` weight (bytes, tokens) |
| tabs | **Overview**, **Servers**, **Keys**, **Tools**, **Search**, **Skills**, **Calls** and **Logs** of the open set, at `#/set/<id>`, `#/set/<id>/servers`, `…/keys`, `…/tools`, `…/search`, `…/skills`, `…/calls` and `…/logs`; an unknown tab opens **Overview**, a tab click adds a history entry, the back and forward buttons walk through the tabs, and on narrow screens opening a tab or a direct route scrolls the active tab into view |
| KPIs | calls, error rate, p50 and p95 of the selected set over the last 7 days, under the tiles of the set **Overview**. When the history cannot be read the tiles show dashes and a warning; a partial history keeps readable numbers with a warning, and a real zero is shown only after a complete successful read; a language switch keeps the error state |
| servers of the set, on the **Servers** tab | name with a second line (daemon error, isolation, description), type, health, tool count, last request, **Check**, **Log**, **Tools**, **Edit** and the **×** that detaches the server from the set; under the table sit the registry picker and **add to set** |
| all servers page | the whole registry of the host: name with the daemon's reason on the second line, type, health, tool count from the set catalog or the last **Check**, the sets the server belongs to, and **Check**, **Authorize**, **Log**, **Edit** and the **×** that deletes it from the registry; **Add server** sits in the head |
| import and export | the **Import / Export** dialog: the whole registry or one set as JSON, with **Download JSON** and **Copy**; import from a JSON file or a pasted `mcpServers` object — the preview names the servers that will be added, sets found in the file are skipped with a note (sets are made in the panel), and `env` and `headers` go out and come in as written; export also keeps `permissions` and `expose`, so a backup restores the policy. Import reloads the registry export afterwards and invalidates any in-flight registry export request, so a stale pre-import response cannot overwrite the post-import snapshot; while the registry loads or fails, both export buttons are disabled and the dialog note shows loading or the error |
| calls table | time, server, tool, client, milliseconds, status; search box and **errors only**. Meta-tools (`list_servers`, `list_commands`, `describe_commands`) appear here too, as server `mcprig`; a failure shows its reason next to the status, the full text in a tooltip. A set whose journal cannot be read shows `Calls are unavailable` with the reason, a partially readable history keeps its rows with a `Showing partial data` warning, and switching language keeps the error state; loading older calls merges `errors` and `unreachable` from every page, keeps readable rows, and a failed or partially readable page does not end the history or hide **Load older calls**; no matches in the loaded page say so and keep **Load older calls** |
| statistics page | the period (today, 7 days, 30 days, archive) in the hash (`#/stats/<period>`), and the server, tool, client and set filters in the query (`s-set`, `s-server`, `s-tool`, `s-client`; `s-set=all` means all sets, while `s-set=id:all` selects a legacy set whose id is `all`) with **reset**. Unavailable, loading, partial and truly empty history are different on screen: unread history shows `Data unavailable` with no numbers, partial history keeps readable numbers with the affected files listed, and switching language keeps that state. Reload, back and forward restore the filters, a shared link remembers the slice, and the old `mcprig.stats.*` localStorage keys are removed at startup. Totals and the series. The first answer arrives as soon as the sets are known, so a direct `#/stats/<period>` link is filled at once instead of waiting for the 15 s tick; the set filter follows the rail until chosen explicitly (see below) |
| variables page | every `${NAME}` your servers reference with whether a value is set and where it comes from, a form that writes a value, and the **×** that forgets it |
| logs tab | the log tail of the set with **refresh**; it is a tab, not a drawer, so the log keeps its place in the address `#/set/<id>/logs` |
| footer | the status bar: `M servers` of the registry, `mcprig <version>` and the time it was updated. The sets and how many are running are the line at the bottom of the left rail — `N sets · M running` |

Health is shown as it is: `Session OK`, `Failed` with the daemon's reason on
the second line, and `Not checked` for a server nothing has probed yet.
`Session OK` means the MCP session to the server opened, not that the
application behind it works: the badge does not call the server's tools, so an
application that fails its own calls still shows `Session OK`. While a
health answer is on its way the cell keeps a skeleton bar instead of guessing.
The badge of the all-servers page uses the same component and the same three
states; a server outside the open set stays **Not checked** until **Check**
probes it there, and a server of a stopped set says that the set is off.
The tool count of one server is not part of the health answer. A server of a
running set takes it from that set's catalog (`GET /api/sets/<id>/tools`: one
record per server × tool pair), so the **Tools** column shows the number as soon
as the set has listed its tools; **Check** replaces it with a live count of the
same server. A pair whose tool the live catalog no longer lists stays in the
record but is marked stale and hidden from the count, so the count follows the
catalog, not the history; the pair returns when the tool does, and a tool name
two servers both expose counts twice. A server of a stopped set, and
one no catalog knows, keeps `—`; the head of the set shows the total for the
whole set.

The browser title names what is open: `mcprig — Overview`, `mcprig — Sets` and
the like for other pages, `mcprig — set <name>` on a set, and with ` · <tab>`
when a tab other than **Overview** is open.

Everything on the page comes from the panel API below plus `GET /stats` of the
running sets. Nothing else is stored in the browser but the chosen theme, its
colour scheme and the interface language. Copy buttons use
`navigator.clipboard` when available and otherwise copy through a hidden
offscreen textarea with `document.execCommand('copy')`, so copying also works
on a plain-HTTP LAN panel; a failed copy still reports failure.

Each page carries one visible `h1` (`#host-h`, `#sets-h`, `#stats-h`,
`#all-srv-h` and `#vars-h` for the five pages; a set shows its name), the alert
bar `#errbar` is a `role="alert"` region, and the appearance menu is walked
from the keyboard with `ArrowUp`/`ArrowDown`; `Escape` closes it and returns
focus to its button. The status bar sits in the normal flow under the content,
not sticky, so it never covers the last row. On a narrow (390 px) screen the set
tabs and page pills scroll sideways with a visible thin scrollbar, the KPI
summary stays a two-column grid without wrapping, and a tool name in the
statistics table wraps instead of ending in an ellipsis.

## Demo mode

`?mock=1` on the panel URL runs the UI against `web/mock/*.json`: the same API
URLs the page asks for are answered from those files instead of `/api/…`
(`mockName` in `web/app.js`), so no registry, set or stats need to exist. The
files are embedded in the binary (`web/embed.go`) and served only under `mock/`
(`internal/manager/panel.go:36`), behind the same session check as the rest of
the panel.

It shows five sets — `main`, `demo`, `ops`, `dev` and `lab` — with servers,
health, calls, quarantine rows, logs and all four statistics periods. Everything
in them is fictional: names, ports, clients and numbers are made up, so a
screenshot or a walkthrough exposes nothing real. Writes — editing a server,
approving a descriptor, adding or forgetting a variable — are applied in memory
and vanish on reload; nothing reaches the registry. Statistics are computed in
the browser from the generated rows, so filters and periods behave like the
live ones. Approving a skill, one row at a time or with **approve all**, updates
the in-memory lock and turns the pending rows `ok`; the demo's OAuth
validation follows `config.ParseOAuth` field rules (object, `callbackPort`
0–65535, `clientId` for a secret, masked `***`), and the form shows the OAuth
fieldset only for `http` like the live form.

## Server editor

The **Edit** button of a row on the **All servers** page and the **Add server**
button of that page open a
form over the panel: name, description, transport, command (one argument per line) or
`url` and headers, working directory, `env`, `envAllow`, tags, the `enabled`
switch, three **expose** checkboxes (`resources`, `prompts`, `skills`), a
**skills directory** field with a **priority** select (`extension` by default, or
`dir`), an **OAuth** fieldset shown only for `http` — `disabled`, `callbackPort`,
`redirectUrl`, `clientId`, `clientSecret` and comma-separated `scopes` — and a
**sandbox** fieldset — `mode`, `onUnavailable`, `network`, `ro` and
`rw` (one path per line), `memoryMb`, `pids`, `tmpMb`, `timeoutSec`. It writes
through `POST /api/servers` and `PUT /api/servers/<name>`; a backend refusal is
shown in the form as its own text and the stored record stays untouched.

`headers` belongs to an http server: a static token goes there
(`Authorization: Bearer ${VAR}`) and does not turn OAuth off — the flow starts
when that server answers 401. `env` belongs to a stdio process and appears only
for that transport. `${VAR}` is the reference form in both fields. A
`{file:/abs/path}` reference is read only from `servers.json` on disk; the form
does not accept it and the backend refuses it
([configuration.md](configuration.md#secrets)).

With all three **expose** boxes unchecked the record carries no `expose` at
all: the MCP client sees that server's tools only. Checking them is the only
way to give the client its resources or prompts
([meta-tools.md](meta-tools.md#resources-and-prompts)) or to aggregate its
skills ([skills.md](skills.md#downstream-servers)); the same `skills` box is
what makes a nested set's skill appear in `skills/list` and be readable through
`read_resource` ([meta-tools.md](meta-tools.md#read_resource)); an unknown value never
comes from the form, but a hand-edited `registry.json` typo is refused by the
backend with `expose: неизвестный вид …`.

The **skills directory** field takes an absolute path or one relative to the
set's data directory; `${VAR}` is expanded and a `{file:…}` reference is refused.
The **priority** select chooses which source is served when the directory and the
**expose skills** box are both set: **extension** (the default) serves the
server's own skills, **dir** serves the files in the directory. The losing source
is neither read nor listed. A path inside the set, its ancestor,
`skills-downstream/` or `skills.lock.json` is refused, and the backend's text is
shown in the form like any other error
([configuration.md](configuration.md#servers),
[skills.md](skills.md#server-skills-from-a-directory-skillsdir)).

The same form is the only way to edit a `sandbox` block from the UI. Fields and
their meaning are in [configuration.md](configuration.md#sandbox); the panel
does not validate them itself — it shows what the backend answers, including
`sandbox: неизвестные поля: …`, `sandbox допустим только для stdio` and
`тег untrusted требует sandbox: сервер без изоляции не стартует`.

The **OAuth** fieldset is shown only for an `http` server. The block is saved
as a whole: with every field empty and **disabled** unchecked, an existing
server that had one sends `oauth: null` so the daemon removes the block, while
a new server sends nothing; a `stdio` server never sends `oauth` and its stored
record stays untouched. On edit a stored `clientSecret` is shown as `***`;
keeping `***` or leaving the field empty while another OAuth field is active
sends `***` back to keep the stored secret, and a new value replaces it. A
literal `***` on a new server is dropped, not stored as a secret. The backend API is
unchanged: `POST`/`PUT /api/servers` parses and may store an `oauth` block on a
`stdio` server, while the form never sends one and the authorization route
(`POST /api/sets/<set>/servers/<name>/authorize`) rejects a non-`http` server.

Each server row has a **Log** button: it opens a drawer with the set's log
filtered by that server's name plus the tail of the server process's own stderr
(`sets/<id>/serverlogs/<name>.log`). The tail survives a stop so the trace of a
crash stays readable, and it is cleared on the next start of the set; an automatic
restart after a crash appends to the same file under a new marker instead, so the
reason the server died is not wiped a second after it died. The drawer
reads `GET /api/sets/<id>/servers/<name>/logs?lines=200` and prints the lines as
text; a server that has neither shows `log is empty`, and a failed request keeps
the lines already shown and reports the reason above them. Every start writes a
`— запуск <date time> —` marker first, so a restart after a crash is told apart from
the first start; when the tail exists but cannot be read, the answer carries `error`
and the drawer prints it instead of pretending the server was silent. The set
lines come first and the process tail after them, so the two are not one merged
timeline; a line that names both the server and the access log appears twice.

The mask itself depends on the secret store. Resolving `${VAR}` for a server goes
through OpenBao → `env.json` → the process environment; a stored empty value is
a value and stops the chain, while only a missing key or an OpenBao `404` falls
through. The first log request
after a cold or unresponsive OpenBao can therefore take seconds, and an outage
longer than the store timeout leaves the value unresolved, so a key the process
already wrote stays visible — fail-open, not a leak of the store. The mask covers
`env` and `headers` values that are actual secrets — a secret-named key (split
into words on `_`, `-`, `.` and camelCase; `pass`, `passphrase`, `passcode`,
`pwd`, `pw`, `password`, `token`, `secret`, `key`, `auth`, `cookie`, `sig`,
`credential` and the like; glued ALL-CAPS suffixes included, with
`COMPASS`/`BYPASS`/`SURPASS`/`TRESPASS`/`WINDPASS` exempt and attribute names
like `AUTH_MODE`/`COOKIE_PATH` left visible) from 4 characters (scheme words
`token`/`basic`/`digest`/`bearer` included), credentials or secret query
parameters in a URL (password, token username/path segment including a UUID
username but not a UUID in the path, JDBC/opaque URLs with host and database
kept, malformed-URL raw fallback, short password masks the full URL),
scheme-less DSN (a short password masks the contextual `user:pass` pair, not
the bare word) and `key=value` connection-string passwords, cookie pairs and
`Authorization` schemes (a short `Bearer abc` masks the full line, not bare
`abc`), JWTs under benign names, or a random-token shape (UUID/host/IP
excluded) — plus what is substituted from `${VAR}` into `url`, `command` and
`cwd`; benign modes, paths, hosts, collection names and public URLs stay
visible, and a secret typed literally into `url` or `command` is not masked, so
use `${VAR}`. Standard cookie attributes (`Path`, `Domain`, `Expires`, `Max-Age`,
`SameSite`, `Secure`, `HttpOnly`, `Priority`, `Partitioned`) are not treated as
secrets and stay readable, while cookie pairs (normalized `name=value`) whose
pair or value is at least 4 characters, and the whole cookie string, are masked. A skill whose frontmatter repeats an explicit secret is refused,
not masked; benign frontmatter stays visible verbatim. It also masks the
server's OAuth `clientSecret` and stored access and refresh tokens — every
non-empty value regardless of length, including recent generations kept while
an in-flight request may still return an old token.

The **Tools** button of a row switches to the **Tools** tab with that server
picked in its **Server** filter
([meta-tools.md](meta-tools.md#descriptor-quarantine)): one line per server ×
tool pair with its state — `approved`, or `changed` in warning colour with an
**approve** button. It reads `GET /api/sets/<id>/tools` and keeps the server's entries;
**approve** sends `POST /api/sets/<id>/tools/approve` and the list is read
again, so the row turns `approved` on the spot. Until then the proxy refuses
that tool's calls. The tab shows what the set process wrote, so without a set
data directory (`MCPRIG_DATA_DIR`) every tool reads `approved`; entries of a
server removed from the set are pruned when the set config is rebuilt, and
entries of tools the server no longer lists are marked stale and hidden on the
next listing, so the tab keeps one row per live server × tool pair. A search
field (`#tools-q`) filters the list by tool or server name, case-insensitively,
and combines with the **Server** filter; opening the tab from a server's
**Tools** button resets the search as well. An empty catalog says `No tools yet`;
when the filters match nothing the tab says they match no tools and suggests
clearing the search or picking another server.

The **All servers** page shows isolation on the second line of a row: `bwrap`
when the sandbox is applied, `no isolation` in warning colour when
the block was requested but bubblewrap did not start (the daemon's full reason
is in the tooltip), and `config rejected` in error colour for a record with
`_configError`. A valid server without a `sandbox` block carries no marker. The
value comes from the same `isolation` field MCP clients see in `list_servers`.

The **Keys** tab lists key ids, creation and revocation dates and notes. It
shows only the 8-character prefix. When the set has a `profiles` block, the
issue form carries a **Profile** select (empty means no profile); one
`POST /api/sets/<id>/keys` carries both the label and the chosen profile as
`{"label":…,"profile":…}`, a `400` from the daemon (an unknown profile) is shown
in the tab itself and the form stays as it is, and every key row shows its
profile as a badge. A set without profiles keeps the form as it was. Switching the interface language keeps the selected profile; if that profile disappeared from the set (including when the set's `profiles` list became empty), the select keeps it as a disabled option with a warning, the warning survives a language switch, and issuing is refused until **no profile** or another profile is chosen explicitly or the form is reset. The label of
an existing key is edited in place: the row has a label field and a **Save**
button that appears once the value differs from the stored one; the panel sends
`PATCH /api/sets/<id>/keys/<key>` with `{"label":…}`, redraws the list and shows
a failed restart as its own warning rather than swallowing it. The daemon still
accepts `note` as the old name of `label`, for clients written before the rename;
the panel never sends it. A newly issued token is displayed once, and
so is the token of a newly created closed set: `POST /api/sets` returns it in
the `201` body — or in the error body when an `autostart` start failed — while
`GET /api/sets` never repeats it. Issuing a key neither
revokes the previous active key nor restarts the set: the new token reaches a
running set by reload, and the old one keeps working. Revoking the last active
key stops the set; revoking one of several leaves it running. A revoked key row
uses a dashed border and a struck-through name instead of lowered opacity, so
its text keeps WCAG AA contrast in every palette.

## All servers and variables

The **All servers** page lists the whole registry of the host, not the
composition of one set. A row carries the name with the daemon's reason of a
failure below it, the transport, the health badge, the tool count of the set
catalog or of the last **Check**, the sets the server belongs to and the
actions: **Check**
(`POST /api/servers/<name>/probe`), **Authorize** for a remote server that
answered `401`, **Log** of the open set, **Edit** and the **×** that deletes the
server from the registry — the dialog names the sets it leaves first. Deleting
from the registry is not the same as detaching from a set: the set composition
lives on the **Servers** tab.

The **Variables** page is where `${NAME}` gets its value. The list shows every
name your servers reference with `set` or `unset` and the source — `openbao`,
`file` or `env` — because the panel reads `GET /api/env`, which carries names,
the flag and the source and never a value. The form writes one with
`PUT /api/env/<NAME>`: name, value and store (`automatic` — OpenBao when it is
configured, the file otherwise — `OpenBao` or the file), and the **×** forgets
one everywhere with `DELETE /api/env/<NAME>` and no `store` parameter. Both
answers come back at once, and sets that use the variable restart in the
background; the page says which ones and adds a note when no server references
the name yet. A set that did not come back is named under the form as well: both
answers carry `reloadErrors`, one `set: reason` per set that failed, and the page
prints that line next to the restarted ones — a value that is stored but not
applied must not read as success. Only an invalid request is `400`: an empty value, a bad name, an unknown
`store`, or `OpenBao` without `BAO_ADDR`/`BAO_TOKEN`. A disk or OpenBao failure
is `500` with the cause in the body (the data-directory prefix stripped and the
sets' secrets masked) and the full context (path and cause, known secrets masked)
in the panel log. A write reaches disk
before it becomes the live value: a failure before the rename answers an error
and the previous value stays in force, so a later restart never loads a value
that was never stored. A DELETE that removed the OpenBao copy but could not
update `env.json` answers `500` with `partial: true`, `removed`, `source` and
`error` — the deletion is partial, not refused. A failure after the atomic
rename — the file was replaced but its directory fsync (`durability`) failed —
answers `500` with `partial: true` and `durabilityError`, reports `set`/`removed`,
keeps the new value live in memory and on disk and restarts the affected sets.
A non-string value in `env.json` is skipped with a warning in the panel log. A
written value is never read back: the panel cannot show it, and the page says so
under the list.

## Set composition

The servers table of the **Servers** tab is also the place where the set is
composed. **add to set** under the table offers the registry servers that are
not in the set yet, and the **×** at the end of a row detaches that server. Both
send `PUT /api/sets/<id>` with the whole `servers` list — never a diff — so one
request carries one intent; the panel then reads `GET /api/state` again and
redraws the head, the table and the picker. The request is quiet: a refusal
appears as text right under the block, not as a toast — and so does a save that
was written but not applied: an answer carrying `failed` (one entry: the set and
the reason) or `reloadError` puts that reason in the same line, because the edit
is in the registry and the running set does not have it.

A running set takes the change by reload ([reload](#reload-without-a-restart)): a
new server joins lazily and its tools appear after the first `list_commands` or
**Check** probe, a removed one loses its session and cache. The process is not
restarted — the hint under the picker says so, because a restart would drop the
connections of every other server in the set. The one exception is a server that
brings a `${VAR}` the set did not use before: the process environment is fixed at
start, so such an addition restarts the set (the panel names the variables in its
hint instead of promising a reload). An empty list is legal: the set
saves, starts and serves no tools; the panel says that in the same place instead
of blocking the save.

## Search tab

The **Search** tab holds the optional ranking layers over the set's
`search_tools` ([meta-tools.md](meta-tools.md#search_tools)). BM25F is always on
and has no switch: tool name ×3, server name ×2, description ×1, IDF over the
whole catalog. Without a `search` block a search stays lexical and makes no
network call; the layers below only add work and fall back to BM25F on any
failure. Fields, thresholds and the pipeline are in
[configuration.md](configuration.md#search).

| control | what it does | when to turn it on | default |
| --- | --- | --- | --- |
| **Dense layer** | adds cosine candidates from an embedding endpoint to the fused order | the words of a task rarely match the words of tool descriptions | off |
| embeddings endpoint | OpenAI-compatible base; the request goes to `{endpoint}/embeddings` | with the dense layer; the value is your embeddings service | empty |
| embeddings model | model name sent in the request body; the layer needs it | with the dense layer | empty |
| vector cache directory | keeps catalog vectors on disk, so a restart does not recompute them | the set restarts often and the first search must already be dense | empty — vectors live in memory only |
| **Deciding model (rerank)** | lets a model pick from the candidate list (up to 30, or 60 with dense) | tasks are ambiguous between several plausible tools | off |
| rerank endpoint | where the deciding call goes | your model is not served by the default endpoint | empty — `https://openrouter.ai/api/alpha/decisions` |
| rerank model | model name of the deciding call; the layer needs it | with the deciding model | empty |
| rerank key | `Authorization: Bearer` token for that call | the endpoint needs a key | empty |
| **prewarm** | connects the rest of the set on the first catalog request, three at a time | almost always; off keeps the host quiet and saves processes | on |
| idle_timeout | closes a server that has had no calls for that long | give a stateful upstream a larger value or `0` | `10m`; `0` disables the sweep |
| **autostart** | starts the set with the service on every start, even after a manual stop | the set must always be up, whatever happened before | off |
| **resume** | starts the set after a service restart only if it was running when the service stopped; a set stopped by hand stays down | the panel or the host restarts on a schedule and the working sets should come back | off |

`autostart` and `resume` are independent, and with both on `autostart` wins.
Saving either writes the set's registry entry and does not restart the set; a
registry written before 0.9.4 reads as both off, which is the 0.9.3 behaviour.

A layer's checkbox enables its fields; unchecking it greys them out and they are
not sent, so turning both layers off stores no `search` block at all. The form
will not save a layer without its model name, and an `idle_timeout` that is not
a Go duration (`90s`, `10m`, `1h` or `0`) is refused next to the save button.

**Save** sends `PUT /api/sets/<id>` with `search`, `prewarm`, `autostart`,
`resume` and `idle_timeout`.
The record goes into the set's registry entry; a running set applies it without
a restart, and a stopped set picks it up on its next start. If the process
refuses the change, its reason is shown in the form and the registry keeps the
edit. A partial `search` object is accepted: `vector_cache` alone is stored and
survives a partial update. Unsaved Search fields survive an interface language switch (they are cleared on save or when the set changes).

`rerank_key` is stored in the registry, and the form always leaves the field
empty: the placeholder says the key is stored, and saving an empty field keeps
the stored key instead of overwriting it. The set view the panel reads carries
the key masked as `***`, so the real token never reaches the browser.

`idle_timeout` takes a Go duration; `0` disables the sweep. The sweep closes the
downstream **session**, so a stateful upstream loses its state with it — serena
comes back without an activated project, playwright with a closed browser — and
the first call after a pause is slow. Give such a server a larger value or `0`.

## Skills tab

The **Skills** tab is the inventory of the set's own skills — the tree embedded
in the binary and the data directory on disk
([skills.md](skills.md#data-directory)) — and, below it, of the skills its
servers contribute: read from a server's `skillsDir` or served over the skills
extension. An embedded skill has no files here and is marked
read-only; a valid data-dir skill of the same name replaces its row, and the
counters say so. The inventory table uses fixed column widths, so a long
description or error wraps inside its cell and the row actions stay inside the
panel. The embedded `mcprig-usage` skill keeps its English description in MCP
and in its `SKILL.md`; the Russian interface shows a translated description for
that one row.

| control | what it does |
| --- | --- |
| skill list | name with an origin badge (`embedded` or `data dir`), description, number of resources, size and status; an invalid data-dir skill stays in the list with status **error** and its reason under the badge |
| counters | `embedded`, `data dir`, `server` (skills read from server directories), `downstream` (skills served over the extension), `pending` and `approved` (quarantine state) from the daemon's `counts`; a data-dir skill that replaces an embedded one counts as data dir and lowers `embedded`, and `dir: 0` means the directory is missing or empty — not an error |
| **new skill** | opens the editor with an empty form; the name becomes the directory and cannot change later |
| row actions | **edit** on a valid data-dir row and **delete** on any data-dir row — an invalid skill can only be deleted; embedded rows have no actions |
| **serve data-dir skills** | the `skills.enabled` toggle: off serves only the embedded skills, while the directory stays on disk and listed |
| warning line | the daemon's reason when the set's directory or a server's `skillsDir` cannot be read — above the table, never inside a row: a failed skill stays in the table with its own reason |

The list comes from `GET /api/sets/<id>/skills`, which answers
`{"enabled": …, "dir": …, "skills": [...], "counts": {"embedded": …, "dir": …,
"server": …, "downstream": …, "pending": …, "approved": …}, "errors": [...],
"lock": [...]}`. Each `skills` row carries
`origin` (`embedded`, `set` or `dir`) and `editable` (an embedded row is
read-only); a `dir` row also names its `server` and says whether it is `active`
(the source the set really reads when a priority picks one). Each `lock` row
carries `origin` (`copy` or `live`), `pending` and `source` (`dir` or
`extension` — the server's declared source, empty when it declares none). The
directory is read even while the toggle is off, so the table does not look empty
after a switch. The toggle sends `PUT /api/sets/<id>` with the whole `skills`
block — the panel returns the `dir` from its last read, because the object
replaces the block. A running set applies the change without a restart; a
stopped one picks it up on its next start. If the set refuses the reload, its
reason is shown in the form and the registry keeps the edit.

Skills read from a server's `skillsDir` appear in the same inventory under a
`dir: <server>` badge and are counted under `server`; `${VAR}` in the path is
expanded the way the set process expands it. A missing, unreadable or
unresolvable directory does not blank the table and gives no row: the server's
name and the reason go to the warning line above it, while the other server and
the embedded rows stay in place. A changed server manifest keeps the
`changed`/`pending` state and the **approve** button in the quarantine table
below, and **approve** is the same route, writing `approvedBy: "panel"`
([skills.md](skills.md#server-skills-from-a-directory-skillsdir)).

The editor takes `name` (create only), `description`, the `SKILL.md` body and
resources as one line per file — path, a Tab, then base64 bytes. Saving rebuilds
`SKILL.md` from name, description and body, writes the listed files and removes
files no longer listed: the whole resource set is replaced. The loader's limits
apply — name of 1–64 lowercase Unicode letters, numbers or non-consecutive
hyphens with no leading/trailing hyphen, description 1..1024 runes, at most 512
files including `SKILL.md`, at most 16 MiB in total, clean relative resource
paths without `?` or `#` —
and the request body is capped at 32 MiB because base64 inflates the total.
`approve` is reserved by the approval route and cannot be a name. A save is not
a cross-file transaction: files are written one at a time with `SKILL.md` last,
so a failed save keeps the previous manifest but can leave old and new resource
files mixed; the next save repairs it. A running set is reloaded without a
restart, a stopped one picks the change up on its next start. An API error keeps
the dialog open with the entered text and shows the daemon's message.

**Downstream skills (quarantine)** is the second table: one row per
`server/skill` recorded in `<dataDir>/sets/<id>/skills.lock.json`, the row
reading `approved` or `changed` in warning colour, with an origin badge (`copy`
when the approved manifest is on disk, `live` otherwise) and, on a changed row,
a `pending` badge. The server column carries the source badge — `dir: <server>`
or `extension: <server>` — and the **Digest** column shows the short manifest
hash with the full approved and seen hashes in its tooltip. The **approve**
button is on a changed row only — the new content is not served until then,
while the last approved copy stays in `skills`
([skills.md](skills.md#approved-copies)); **approve all** appears while any row
is pending and approves every changed row at once. **approve** sends
`POST /api/sets/<id>/skills/approve` with `{"server":…,"skill":…}` —
`{"all":true}` for **approve all** — the approval is written with
`approvedBy: "panel"` and a running set is reloaded synchronously: the answer
waits for confirmation within a 10 s total budget (the 3 s reload budget plus
7 s for the set lock and the configuration writes, so a concurrent start, stop
or restart holding the lock counts against it), the list is read again and the row turns `approved`. If
the set does not confirm the reload — refusal, failure, or the budget running
out — the answer stays `200`, the approval stays recorded in
`skills.lock.json`, and the panel shows the scrubbed `reloadError` in the
Skills error line; the server appends a hint that the approval is recorded and
the set has to be reloaded. A stopped set has nothing to reload and answers
without `reloadError`. Repeating **approve** on an already approved skill is
`409` (`нечего одобрять: …`), while `{"all":true}` with nothing changed
answers `200` with an empty `approved`; to apply a recorded approval, reload
the set with `POST /api/sets/<id>/reload` or restart it with the **Restart**
button (`POST /api/sets/<id>/restart`). The table shows what the set process
recorded, so a set without a data directory (`MCPRIG_DATA_DIR`) has no rows.

Files can still be added and changed on the host, and a reload (or the set's
next start) makes the set serve them. [skills.md](skills.md#validation-and-limits)
lists what a directory must contain to be served.

## Prompt for an agent

`POST /api/sets/<id>/prompt` builds one text out of three parts: an
introduction, the set's tools and the task. The body is
`{"task":"…","intro":"…","servers":["…"]}`; `intro` and `servers` are
optional. An empty `intro` becomes a short default paragraph, an empty `task`
is `400` with `задача не задана`, and `servers` narrows the list — a name that
is not in the set is `400` as well. The answer is `{"prompt":"…","notes":["…"]}`.

The tool list comes from the live catalog of a running set: names and
descriptions from `list_commands`, input schemas from `describe_commands`,
compacted to one-line JSON. The panel checks `isError` on those meta-tool
answers: a refusal's text goes to `notes` (`list_commands: …` or
`<server>: схемы недоступны: …`) instead of being decoded as data. A stopped
set, or one that did not answer, falls
back to the names `GET /api/sets/<id>/tools` reads from `tools.lock.json` and
says so in `notes`: `набор не запущен, схемы недоступны`. Entries marked stale
— tools the server no longer lists — are skipped, as in that endpoint. One schema is capped
at 4000 characters, the whole prompt at 64 KiB; both cuts are reported in
`notes`. The introduction and the task always stay whole; blocks of the tool
list are what gets dropped. Notes, descriptions and input schemas go through the same mask as in
`list_servers`; in a schema the secret is found even when JSON escapes its
special characters (`\"`, `\\`). Neither the set token nor a variable value
reaches the prompt.

**Prompt** in the head of the set opens the dialog: the task is required and
the button does nothing until it is filled, the introduction is optional (empty
means the default paragraph), and the servers of the set are listed as
checkboxes — none checked means the whole set. **Build** posts to the endpoint
above; the text comes back into a monospaced block with **copy** and
**download .md**, and every `note` is shown above it, prefixed with `notes:`. A
stopped set opens the same dialog and warns before the request that the text
will carry tool names without schemas, so the missing schemas are not a
surprise after **Build**.

## OAuth

A remote server that answers `401` shows **authorize** in its row on the **All
servers** page, as long as the server belongs to the open set. The button starts
the authorization-code flow inside the daemon
and draws a dialog with the link; the browser is the user's, so the panel never
waits for it in a request — the flow is started with
`POST /api/sets/<set>/servers/<name>/authorize` and its state is polled with
`GET /api/sets/<set>/servers/<name>/authorize/status`. A `GET` on the starting
route answers `405`: only the POST changes anything. Both routes check that the
server belongs to the set and has a `url`: a server that is not in it answers
`400` with `сервер X не входит в набор Y`, so the dialog shows why instead of
polling forever, and a wrong set or server name is `404`.

| item | value |
| --- | --- |
| redirect URI | `http(s)://<panel host>:<panel port>/oauth/callback` — `https` when the panel serves TLS itself, otherwise `http`; `MCPRIG_PUBLIC_URL` wins when set |
| callback route | public: the browser carries no panel session, `state` is the key; `state` is one-time — the first callback consumes it, a repeated or unknown state answers `400` with no success page, and a code that cannot be delivered to the waiting login answers `409` (`код авторизации уже обработан или вход завершён — начните вход заново`); the success page is shown only after delivery |
| token file | `<data dir>/sets/<set>/oauth.json`; a `null` entry counts as no token, and a corrupt or unreadable `oauth.json`/`oauth-clients.json` is logged with Warn and treated as no saved token; written only while the login's set instance is still current |
| after success | the set restarts itself, so the token is picked up — only when the same set instance is still current |
| give up after | 10 minutes |

The background login is bound to the set's current instance (`Set.Instance`),
not only to its id. Starting a login rechecks the instance and publishes
`pending` under the same per-set lock, so a delayed POST from an old instance
answers `404` and cannot overwrite a new instance's pending flow. Under that
lock the instance is checked before `oauth.OpenStore` (a stale login creates no
set directory and runs no `MkdirAll`/`ProtectFile`), `oauth.OpenStore` itself
runs inside the critical section so DELETE/CREATE waits for it, the check is
repeated after opening, and it is checked again before saving tokens or client
registration (`oauth.json` and `oauth-clients.json` are both guarded) and
before restarting the set. A login that finishes after the set was deleted and
recreated with the same id cannot write either token file or restart the new
set; it ends with an error. Flow state is keyed by the instance: the new set's
status is `idle` after DELETE/CREATE, completion of an old flow cannot overwrite
a new instance's pending flow, and the new set never inherits the old OAuth
account from a stale login.

The redirect address is the one the panel is opened at, so it must be reachable
from the browser. The built address brackets an IPv6 literal, replaces a
wildcard bind (`0.0.0.0`, `::`) with the LAN IPv4 address, and keeps a loopback
host (`127.0.0.1`, `::1`, `localhost`) on loopback; if no address can be
determined the flow reports an error. With `MCPRIG_TLS_CERT` and
`MCPRIG_TLS_KEY` set the panel serves https itself and the built address uses
`https`; `MCPRIG_PUBLIC_URL` still wins when set. An authorization server that refuses plain `http` for an
address that is not loopback (dynamic registration answers `invalid_redirect_uri`)
needs TLS in front of the panel; the flow itself is the same. `mcprig auth
--set <set> <server>` does the same thing from a terminal with a loopback
listener — see [cli.md](cli.md#auth).

The flow always requests a refresh token: when the provider metadata lists
`offline_access`, the MCP SDK adds it to the requested scopes even if `scopes`
does not name it. Keycloak only issues a refresh token when the user has the
`offline_access` role/scope; without it the token exchange fails (`Offline
tokens not allowed for the user or client`) — grant the role before pressing
**authorize** ([configuration.md](configuration.md#oauth)).

## Themes

Appearance has two independent axes, both switched from the one menu in the
header, without a reload: the **theme** is the look, the **colour scheme** is
what that look is painted in. `<html>` carries both — `data-theme` (`default` or
`win98`) and `data-palette`.

- `default` is the modern look with four schemes: dark (its default), light,
  Nord and Gruvbox, all on one set of CSS variables — colours, radii, the 4 px
  spacing step and the type scale.
- `win98` is the look of Windows 98: a navy title bar with the pixel logo and the
  three window buttons (decoration only — every action stays in the toolbar),
  square corners, two-tone bevels, MS Sans Serif at 11 px, a dotted focus
  rectangle inset 3 px, dark-blue selection, sunken white fields, folder tabs, a
  status bar of segments and grey scrollbars. Its rules live in `win98.css`,
  every selector under `html[data-theme="win98"]`. Four schemes share that
  geometry and change shades only (or, for High Contrast, lose them): Classic
  (`#c0c0c0` face, navy title bar), Slate (cool grey), Wheat (warm beige) and
  High Contrast (`#000` body and fields, `#fff` text and outlines, `#ffff00`
  accent and title bar text). Under `prefers-contrast: more` the bevels grow to
  3 px and the focus rectangle to 2 px in every scheme.

`theme.js` runs before first paint and sets both attributes; `themes.css` holds
the schemes — dark on `:root`, the rest under `html[data-palette="…"]`, and the
Win98 ones add the bevel tokens (`--w98-face`, `--w98-hi`, `--w98-lo`, …). The
appearance menu is built at runtime from `window.MCPRIG_THEMES` (theme and
scheme lists, defaults and label keys) — `index.html` holds only the empty
container — so the menu cannot drift from the applied schemes.
Choices are stored in `localStorage['mcprig.theme']` and `['mcprig.palette']`,
the scheme of the Win98 theme in `['mcprig.palette.win98']`, so each theme comes
back with the scheme it was left in. Names stored by earlier versions (`dark`,
`light`, `nord`, `gruvbox`, `mcprig`, `tokyo`, `solarized`) open as the `default`
theme with the same colours and no reload; an unknown value falls back to dark,
which lives on `:root`. The CSP is unchanged (no inline styles).

## Language

The interface speaks English and Russian. English is the default: the `EN`/`RU`
switch sits in the header next to the colour scheme, the choice is stored in
`localStorage['mcprig.lang']`, `<html lang>` follows it, and numbers and dates
are drawn by `Intl` in the current locale (`en-US`/`ru-RU`). Every panel string
lives in one `DICT` in `web/app.js`; `index.html` carries only the English values
and `data-i18n` keys. Strings that come from the daemon — a server error reason,
the `isolation` field, refusals shown in the form — are displayed as they are.

## Routes

Static panel files are served for `GET`/`HEAD` after authentication. The API
answers every refusal as JSON with `error`. Every panel API request body carries
a 5 s read deadline, so a slow-body client cannot hold a handler; the set
listener bounds request bodies at 10 s without cutting SSE responses or long MCP
calls. `400` is a request that cannot be
used as sent — a broken body, a missing field, an unknown name. `409` is the
state saying no to a valid request: the port is taken by another process or
another set, the set did not come up, the set has no active key, a `${VAR}` of
the set has no source ([secrets](configuration.md#secrets)), or all 8 browse
sessions are busy. A `POST /api/sets`
refused before its record exists — the port is taken — carries `error` alone; a
failed `autostart` answers with the set view, its `token` and `error`, and the
set stays in the registry stopped. Two independent flags decide whether a set
comes back with the service: `autostart` starts it on every service start, even
after a manual stop, and `resume` starts it only when the registry's last state
was `running` — a set stopped by hand stays down. When both are on, `autostart`
wins. Both are off by default, so a set without them behaves as in 0.9.3.
`resume` is returned by `GET /api/sets` and taken by `POST`/`PUT`;
`lastState` (`running`, `stopped` or empty for a registry written before
0.9.4) is service state the manager writes and never returns to a client.
`500` is an unclassified failure: the body
carries a generic line, never the cause, and the
cause goes to the panel log — `journalctl --user -u mcprig.service` under the
shipped unit, the panel's stdout in a foreground run — with known secrets
masked. A partial outcome — a
deleted set whose directory could not be removed, a secret removed from one
store only, a write committed but not durable — is `500` with `partial: true`
and the scrubbed cause in `error` along with `cleanupError` or
`durabilityError`, while the panel log gets the full context (paths and cause)
with known secrets masked. A durability
error on a set edit, start, reload or key revocation is not a `500`: the committed file is
already on disk, the operation continues, and the response/set view carries
`durabilityError` (scrubbed) while the log gets the full context (paths and
cause) with known secrets masked; the registry's
in-memory state follows the committed registry file. On key revocation the
applied revocation still delivers the new key list or stops the last-key set,
answers `200` with the usual fields and the scrubbed `durabilityError`, and logs
a WARN; an error before the registry commit remains a failed request that
applies nothing. Every client-visible error
field in these routes — `error`, `reason`, `reloadError`, `durabilityError`,
`cleanupError`, `failed` maps, `remoteError` and history `errors` — has the
absolute data-directory prefix stripped and the set's secrets masked (relative
paths and file names stay); the panel log and the set log keep the full context
(paths and cause) with known secrets masked.
In env routes, an explicitly known value shorter than 8 bytes (PUT/DELETE env,
an OpenBao pre-read) is not partially masked in the original text: the answer,
log, `remoteError` and `GET /api/env` replace the error detail with the generic
reason `*** детали ошибки скрыты (короткий секрет)`, so no original detail,
escaped or in-token form of the value is returned. Structured env answer fields
(`name`, `set`, `removed`, `source`, `partial`, `durabilityError`, `error`) and
log fields (`msg`, `name`, `source`, `status`, `err`) stay; values of 8 bytes or
more keep `***` masking with the full context of paths and cause. That 8-byte
rule is specific to env-route errors; the `env`/`headers` secret inventory
(prompt, browse, tools, skills, search) selects actual secrets — secret-named
values from 4 characters (passphrase, pw/pwd, glued ALL-CAPS suffixes and scheme
words `token`/`basic`/`digest`/`bearer` included; `AUTH_MODE`/`COOKIE_PATH`
attributes excluded), URL credentials (UUID username but not UUID path,
JDBC/opaque URLs with host and database kept), short DSN pairs and `Bearer`
lines without the bare word, DSN and connection-string passwords, token
usernames/path segments, cookie pairs and `Authorization` schemes, JWTs under
benign names, random-token shapes — and masks 4–7-character secrets only as
whole tokens, leaving benign values and values under 4 characters visible; a
skill frontmatter repeating an explicit secret is refused, not masked. Those
paths and OAuth keep their `***` masking in place without the generic
replacement.

| method and path | purpose |
| --- | --- |
| `GET /healthz` | public liveness probe |
| `GET /` | panel (redirects to `/login` when auth is on and there is no session) |
| `GET /login`, `POST /api/login`, `POST /api/logout` | session login |
| `GET /api/state` | servers, sets, `firstPort` and `version` of the running binary (the footer prints it) — the first paint; `authMode` is `none`, `proxy`, `password` or `proxy+password` (the panel shows **Logout** only for the two password modes). A set's `keyMark` is the label its primary key carries in the statistics: the key's label when it has one, otherwise `key:<mark>`; empty for an open set. `env`, `headers` and `oauth.clientSecret` values in these `servers` are masked as `***` when the key name is sensitive (`authorization`, `token`, `key`, `secret`, `password`, `passphrase`, `passcode`, `pwd`, `pw`, `credential` and compound or plural forms) or the value carries an explicit secret shape: a known token prefix (`sk-`, `ghp_`, `ghs_`, `glpat-`, `arc_`, `xoxb-`, `AKIA`, `eyJ`), credentials in an address (`scheme://user:pass@host` or a DSN `user:pass@host`) or a long high-entropy token. URLs without credentials, absolute paths, `host:port`, hostnames, IP addresses, numbers and plain words stay literal, while keys and map shape are preserved |
| `GET /api/sets`, `POST /api/sets` | list and create sets; a new closed set returns its token once in the `201` body. With `autostart`, a failed start answers the start's status instead — `409` for a port or state conflict, `500` otherwise — and the body still carries the set view, its `token` and an `error`; the set stays in the registry, stopped. A port named in the body and already taken by a process is refused earlier, before the record exists: `409` with `порт N занят процессом — выберите другой` and only `error` in the body — no set view, no token, nothing to stop. A set id is lowercase latin letters, digits, hyphen and underscore (`my-lab`); a name outside the pattern is `400` with that rule in the message — the backend no longer renames it silently, and a client-supplied `id` is `400` for the same reason. The id `all` is reserved for new sets (`400` with the reason); an existing registry record with id `all` still loads and can be updated. `POST` takes the independent flags `autostart` and `resume`; the answer carries `resume` (and `autostart`) and never `lastState` |
| `PUT /api/sets/<id>`, `DELETE /api/sets/<id>` | update and delete (stops it). Deletion is atomic with start, restart and a recreate of the same id: a start or restart that races the delete either runs and is stopped by it, or answers `404`, so the deleted set leaves no orphan process or occupied port; the delete holds the set lock through stop, directory removal and forgetting the process generation, so a new set with the same id is not torn down by the old delete and an old generation's forget leaves the new process alone. Each registry set carries an in-memory instance generation: a reload or STOP from an old snapshot answers `404`. A partially deleted set's leftovers, `oauth.json` included, are removed under the same lock before a new set with that id is published; that cleanup runs without holding the global registry lock, so reading the registry, reloading or revoking keys of other sets does not wait for it, and the validated id and port stay reserved with conflicts re-checked before publish; if that cleanup fails, creation answers `409` and the old OAuth store is not inherited. If the set directory cannot be removed, the set is deleted from the registry and stopped anyway, and the answer is `500` with `ok: false`, `partial: true`, `error` and `cleanupError`, naming the remaining `sets/<id>` directory and bearer key; paths under the data directory are stripped and the set's secrets masked. The edit is written before it is applied, so a failed apply is never a 500: a restart that did not come back is `failed` (`{"<id>":"<cause>"}`) next to the set view, and a process that refused a reload reports it in the view's `reloadError`, so the panel does not show a saved edit as lost. A committed `servers.json` write whose directory fsync failed keeps the edit and adds `durabilityError` (scrubbed) to the view. A change of `port`, or a new or changed `${VAR}` in any server field (including `env`, HTTP `headers` and `skillsDir`), restarts the set; `open` reaches the live listener by reload. A `token` in the body replaces the primary key and creates one when the set has no active key. `POST /api/sets` and `PUT /api/sets/<id>` reject `requestTimeout` and `healthMonitor` with `400`: they are not set fields but manager constants the manager writes into `servers.json` (see `architecture.md`). `GET /api/sets` and `GET /api/state` return `autostart` and `resume`; `lastState` is manager state and is never returned. Changing `autostart` or `resume` writes the registry and does not restart the set |
| `POST /api/sets/<id>/start`, `/stop`, `/restart` | lifecycle; the manual stop records `lastState: "stopped"` under the set lock, so a concurrent start is not overwritten |
| `POST /api/sets/<id>/reload` | apply `servers.json` without a restart: `{"reloaded":true,"generation":N,"applied":[…],"restartNeeded":[…],"error":"…","durabilityError":"…"}`. A stopped set answers `{"reloaded":false,"reason":"набор не запущен"}` and the file is written anyway; if the set was deleted or recreated with a new instance before the reload acquired the set lock, the answer is `404` and no set directory is recreated. Cancellation before the `servers.json` write returns the cancellation and writes nothing; once the write has committed, any error before the signal — cancellation, an unsupported signal, nonce/marker failure, `reload.request` write or `SIGHUP` failure — returns a committed outcome (`200` with `reloaded:false`, `restartNeeded: ["process"]`, error `конфигурация набора записана, но перезагрузка не применена: …`), never a bare cancellation or `500`, and does not roll back. An unconfirmed acknowledgement starts its error with `применение перезагрузки не подтверждено: …`. A non-empty `restartNeeded` or a set `error` gives `reloaded:false` with the cause in `reason`; a set that stopped between the running check and the reload, or a manager that is closing, answers `200` with `reloaded:false` and that cause, and `500` stays only for a failure before `servers.json` commits. On Windows `SIGHUP` cannot be delivered, so a reload of a running set writes the file, reports `restartNeeded: ["process"]` and answers `reloaded:false` with the reason — the config applies on the next start. A committed `servers.json`/`reload.request` write without confirmed durability still sends `SIGHUP` and waits for the ack, answering `200` with `durabilityError` (scrubbed) instead of `500`. The same `reloadBudget` bounds one snapshot of the set and its servers (a single bounded registry-lock acquire) before the set lock and the fresh snapshot under it, and a running set's runtime reread under that same deadline: when a registry write holds the registry lock past the operation deadline, the reload answers a bounded scrubbed `500` (`не удалось применить перезагрузку набора <id>: context deadline exceeded`) without rereading the registry or waiting on the registry lock again; the stopped branch builds `servers.json` from the snapshot's servers |
| `GET /api/sets/<id>/servers` | per-server health for one set |
| `GET /api/sets/<id>/logs?lines=N` | log tail (default 200 lines) |
| `GET /api/sets/<id>/servers/<name>/logs` | one downstream's log lines, oldest first: a `— запуск <date time> —` marker opens each run of the process, an unreadable tail or an unreadable set log adds `error` (joined when both fail; absent means the server simply wrote nothing and the set log was readable), and secrets of the set's servers are masked as `***` |
| `GET /api/sets/<id>/tools` | `{"tools":[…]}` — the set's descriptor records, one per server × tool pair: `server`, `tool`, `hash` (as the catalog serves it now), `approvedHash` and `state` (`ok`, `changed`); a pair whose tool the live catalog no longer lists is marked stale and hidden, so the count matches the live catalog; the record and its approval stay for the tool's return |
| `POST /api/sets/<id>/tools/approve` | approve the current descriptor: `{"server":"serena","tool":"find_symbol"}`, or `{"all":true}` for everything currently changed; answers `{"approved":["serena/find_symbol"]}`, empty when nothing needed it. The record is written with `approvedBy: "panel"` |
| `GET /api/sets/<id>/skills` | `{"enabled":…,"dir":…,"skills":[…],"counts":{"embedded":…,"dir":…,"server":…,"downstream":…,"pending":…,"approved":…},"errors":[…],"lock":[…]}` — the set's own inventory (embedded rows plus the data directory), the skills its servers contribute and the downstream quarantine records. A `skills` row carries `origin` (`embedded`, `set` or `dir`) and `editable` (false for embedded and for a server row), plus `server` and `active` on a `dir` row and the usual `name`, `description`, `uri`, `resources`, `size`, `error`; `errors` carries directory refusals only — a broken skill's reason is in that row's `error`; a server's entry is led by its name and absolute data-dir paths stripped. The path is validated with the canonical `skills.dir` rules, a containment check and an `os.Root` stat inside the set directory; the same open root then reads the directory without reopening the path, so a symlink swapped in between the check and the read cannot escape. An invalid or escaping value answers `400`, and a symlink that escapes is reported in `errors` and not read. A `lock` row carries `origin` (`copy` or `live`), `pending` and `source` (`dir` or `extension`) next to `server`, `skill`, `hash` (as the set saw it last), `approvedHash` and `state` (`ok`, `changed`) |
| `POST /api/sets/<id>/skills` | create a data-dir skill: `{"name":"my-skill","description":"…","body":"…","resources":[{"path":"notes.txt","contentBase64":"…"}]}` → `201` with `{"skill":"my-skill","saved":true,"reloaded":…}`; an existing name is `409`, a name that fails the rules — or `approve` — is `400`, and an unknown body field is `400` (`json: unknown field "…"`) instead of a silent drop. A mutation that loses the race with set deletion answers `404` (`набор <id> не найден`) and does not recreate the set directory. A running set is reloaded without a restart |
| `GET /api/sets/<id>/skills/<name>` | one data-dir skill for the editor: `{"name":…,"description":…,"body":…,"resources":[{"path":…,"contentBase64":…}]}`; an absent skill is `404`; a missing set directory and a missing skills directory are distinct `404` messages (`каталог набора <id> не найден` / `каталог скиллов <dir> не найден`) |
| `PUT /api/sets/<id>/skills/<name>` | replace that skill: same body without `name` (it is ignored — the URL name wins), resources replace the previous set, extra files are removed; `200` with `{"skill":…,"saved":true,"reloaded":…}`. Validation matches create, including the `400` on an unknown body field; an absent skill is `404`, and a mutation racing set deletion is `404` without recreating the directory. A resource path that would cross an existing file or directory of the skill tree is refused before writing with `409` and an explanatory message (self-conflicting new paths are `400`), leaving the old files intact |
| `DELETE /api/sets/<id>/skills/<name>` | remove the skill's directory; `200` with `{"skill":…,"saved":true,"deleted":true,"reloaded":…}`; an absent skill is `404`, and a mutation racing set deletion is `404` without recreating the directory. Deletion starts with a rename inside the root, so a skills directory that cannot be written answers `409` before any file is lost — on success the whole directory is gone. The `reloaded` flag and `reloadError` behave as on create |
| `POST /api/sets/<id>/skills/approve` | approve the current manifest of a downstream skill: `{"server":"sk-a","skill":"shared"}`, or `{"all":true}` for everything currently changed. The approval is recorded in `skills.lock.json` with `approvedBy: "panel"`, then a running set is reloaded synchronously and the response waits for its confirmation within the 10 s total budget (`approveReloadBudget` = the 3 s `reloadBudget` + 7 s, covering the whole wait including the set lock held by a concurrent start, stop or restart and the configuration writes; a cancelled wait does not start a new reload after returning; a reload that had already acquired the set lock and passed its context check may finish), while a stopped set has nothing to reload. Success answers `200` with `{"approved":["sk-a/shared"]}` (empty when `all` had nothing to approve) and omits `reloadError`; when the running set refused, failed or did not confirm the reload within the budget, the answer is still `200` with the recorded `approved` list and an additional scrubbed `reloadError` carrying the cause and a one-line hint that the approval is recorded and the set has to be reloaded (`…; одобрение записано в skills.lock.json; чтобы применить его, перезагрузите набор в панели или POST /api/sets/<id>/reload`; on budget expiry `применение перезагрузки не подтверждено: набор <id> не подтвердил перезагрузку за 10s (идёт параллельный запуск, остановка набора или запись конфигурации); …`). A single approve of an already approved skill is `409` `нечего одобрять: <server>/<skill> не менялся или неизвестен`; `{"all":true}` with nothing changed answers `200` with an empty `approved` and no reload |
| `POST /api/sets/<id>/prompt` | one text for an agent out of three parts: `{"task":"…","intro":"…","servers":["…"]}` → `{"prompt":"…","notes":["…"]}`. `intro` and `servers` are optional, an empty `task` is `400`; tools come from the live catalog with their input schemas, a stopped set falls back to the `tools.lock.json` names (stale entries skipped) and says so in `notes` |
| `POST /api/sets/<id>/keys` | issue a key; the response contains the only copy of the token. Earlier keys stay active, so issuing does not revoke the old one; the set serves up to 8 active keys, the ninth answers `409`. An optional `{"label":"hermes","profile":"reader"}` names and narrows the key to that profile of the set — an unknown name is `400` listing the profiles, a set without `profiles` is `400` with a hint to add the block. A running set gets the new key by reloading, not restarting; when the process did not apply it, the answer carries `reloadError` (and `restartError`, its older name) |
| `GET /api/sets/<id>/keys` | `{"keys":[…]}` — `id`, `label`, `profile`, `createdAt`, `revokedAt` of every key, revoked ones included; never a token or a hash |
| `DELETE /api/sets/<id>/keys/<keyID>` | revoke one key; the rest keep working. Revoking the last active key stops the set and the answer carries `stopped: true` and `activeKeys: 0`. When the registry rename succeeded but its directory fsync failed, the revocation still applies (key delivery to a running set or stopping the last-key set), the answer stays `200` with the usual fields (`ok`, `wasActive`, `stopped`, `activeKeys`, `key`, `set`) plus a scrubbed `durabilityError`, and a WARN is logged; a registry error before the commit fails the request and applies nothing |
| `PATCH /api/sets/<id>/keys/<keyID>` | sign a key: `{"label":"hermes"}` (`{"note":…}` still accepted); the label becomes the client's label in the statistics, an empty string clears it; a running set takes the label by reloading, not restarting, and a reload the set did not accept carries `reloadError` (`restartError` is its older name) |
| `GET /api/servers`, `POST /api/servers` | list and add downstream servers; the body takes `ServerEntry` fields; `set`/`sets` are `400` naming the flow: create or update the server, then `PUT /api/sets/<id>` with `{"servers":[…]}`; other unknown fields are still ignored. `env`, `headers` and `oauth.clientSecret` values in the answer are masked as `***` under the same rule as `/api/state`; on `PUT` the mask means keep the stored value and a masked key with no stored value is dropped; on `POST` the mask is dropped too, because a new server has no stored value to keep |
| `PUT /api/servers/<name>` | update; `set`/`sets` are `400` for the same reason, other unknown fields are still ignored. Running sets reload instead of restarting, and the answer carries `reloaded` (set ids, repeated as `restarted` for one release) plus `reloadErrors` (id → cause) when a process did not apply it |
| `DELETE /api/servers/<name>` | delete; running sets that use it are stopped, because the deleted server's session goes with it. Deleting the last server of a set leaves the set with an empty list — its key and port stay |
| `POST /api/servers/<name>/probe` | `initialize` + `tools/list`, 60 s budget, error text in the body; `tools/list` follows `nextCursor` up to 20 pages; a `nextCursor` longer than 4096 bytes is refused at once without sending it (`tools/list: страница N: слишком длинный nextCursor (> 4096 байт) — каталог неполон`), a repeated cursor is echoed shortened to 64 runes plus `…`, and a repeated cursor or a longer catalog is an error (`ok: false`), never a truncated full list; the server is prepared as the set would (`env`/`header` references only, sandbox defaults, the set's OAuth token), so **Check** and the set agree |
| `GET /api/calls?set=<id>&limit=<N>&before=<time>&before_seq=<n>&after=<time>&after_seq=<n>` | merged call tail of the running sets plus the on-disk history of the stopped ones; default 50, max 500; `before`/`after` are RFC3339 times bounding a row's `time` (strictly older / strictly newer, one at a time), and `before_seq`/`after_seq` break a tie between rows with that same time; a `*_seq` without its time, or without `set`, is `400`; for one running set it also carries `schema`; `unreachable` names sets whose history is unavailable, and `errors` carries `<set>: <reason>` for stopped sets' journal read failures (a running set's error text never leaves the panel). A stopped set with a partly readable journal still returns its readable rows and counters together with `unreachable` and `errors`; the panel shows the warning and `mcprig status` reports the error instead of zero tools |
| `GET /api/stats?set=<id\|*>&period=today\|7d\|30d\|archive&server=&tool=&client=&bucket=hour\|day\|month` | call history from disk: totals, series, per-tool, per-server and per-client breakdown, `bySet` for all sets; `set=*`, `set=all` or an empty `set` sums all sets (always with `bySet`), a single set is `set=id:<id>` including a legacy set `all` via `set=id:all`, and a bare id other than `all`/`*` still selects that set for compatibility; `unreachable` names sets without a history directory, `errors` lists history files that exist but could not be read or parsed (and directory stat failures), with partial data returned |
| `GET /api/env`, `PUT /api/env/<NAME>`, `DELETE /api/env/<NAME>` | variables: names, set flag and source only — never values; a write waits for the sets that use the variable to restart (up to 60 s, `restartTimeout`) and then answers, so `restarted` lists sets that really came back and a set that did not is named in `reloadErrors` (id → cause). Only validation is `400` (empty value, bad name, unknown store, OpenBao not configured); disk/OpenBao failures are `500` and logged. The write is persisted before it is applied: a failure before rename leaves the previous value in force and answers `500`; a write whose rename passed but directory fsync failed answers `500` with `partial: true` and `durabilityError`, keeps the new value live and restarts the sets; a delete that removed one store but not the other answers `500` with `partial: true`, `removed`, `source` and `error`. Error text in the answer has the data-directory prefix stripped and set secrets masked. A running set that would not start for want of a variable after the change is left untouched and named in `skipped` (`{set, reason, missing}`), still working on its previous environment; stopping the panel cancels the wait |
| `POST /api/import` | import an `mcpServers` object; returns `added` and `skipped` |
| `GET /api/export/registry`, `GET /api/export?set=<id>` | export the registry or one set; the export is literal by design — it is the operator's backup and must restore the registry as written, `env`, `headers` and `oauth.clientSecret` included |
| `POST /api/browse` | open a live session to a server for tool inspection; the `tools`, `resources` and `prompts` lists each follow `nextCursor` up to 20 pages; a `nextCursor` longer than 4096 bytes fails the listing at once without sending the cursor, a repeated cursor is echoed shortened to 64 runes plus `…`, and a repeated cursor or a longer list is a `502` listing failure, never a truncated catalog; a connect failure or a catalog-listing failure (`tools`, `resources`, `prompts`) answers `502`, while a list method the server does not implement counts as an empty catalog; when all 8 sessions are busy (none idle to evict) the ninth answers `409` and the new session is closed |
| `GET /api/browse/<id>`, `DELETE /api/browse/<id>` | read or close that session |
| `POST /api/browse/<id>/{tool,resource,prompt}` | call something in the browse session. When the tool was not in the catalog read at open, `tools/list` is re-read once under the call limit; a re-read failure keeps the quarantine refusal (`карантин неизвестен — вызов отклонён`) and masks the server's secrets as `***` in the error, and a long or cycling cursor fails the same way as on open |

A browse session obeys the server's `permissions` for tools the same way
`invoke_command` does; resources and prompts are not covered yet. Resource and
prompt answers mask the server's secrets in every MCP `Content` type and in
`ResourceContents` text, URI, MIME type and metadata; binary blobs stay
untouched.

### Reload without a restart

`POST /api/sets/<id>/reload` and an edit through `PUT /api/sets/<id>` write
`servers.json` and send `SIGHUP` to the set process alone — its stdio children
have no handler and must survive an edit of their neighbour. The process rereads
the file itself and answers with `reload.status` next to `servers.json` —
`{"nonce":"…","generation":N,"at":"RFC3339","applied":[…],"restartNeeded":[…],"error":"…"}`,
the generation growing on every attempt and the nonce repeating the one the
panel put into `reload.request` before the signal, so a late answer to an
earlier attempt is never taken for this one. The panel waits up to 3 s and
returns that answer as it is; that `reloadBudget` starts at handler entry and
covers the bounded registry snapshots of the set and its servers, the set-lock
wait, config write and ack — a registry read that reaches the deadline ends the
request with a bounded `500` without another registry lookup, and a stopped set
writes its file from the snapshot servers. For response and log scrubbing on
the error, durability, `reloadError`, `restartNeeded` and ack-timeout branches,
panel reload paths never call `Secrets.Resolve`/OpenBao and never read a fresh
`Store`: they use only the already obtained set/server snapshot and a
cached/local inventory (active cache, `env.json`, process env). A successful or
stopped reload and the pure deadline branches of the reload path (snapshot
timeout, set-lock timeout, runtime reread timeout and ack timeout without
diagnostic text) perform no secret resolution or OpenBao call, and the set-lock
timeout stays bounded within `reloadBudget`. A successful restart still resolves
`${VAR}` to start the process, and `PUT /api/env/<name>` and
`DELETE /api/env/<name>` check variable source presence (including OpenBao,
through the full `unresolvedEnvRefs`) before restarting, so a set with an
OpenBao-only value restarts instead of being skipped as «нет переменной». When
that cached inventory is incomplete for any referenced `${VAR}`, raw
error/durability text is replaced by the controlled reason `детали ошибки скрыты:
секреты набора недоступны без OpenBao` (never returned or logged raw). An ack
timeout stays `200` with `reloaded:false` and `применение перезагрузки не
подтверждено: …` (config already committed), and no network call runs under the
per-set lock. The same rules hold for every reload path — `PUT /api/sets/<id>`,
`PUT /api/servers/<name>`
(reload and environment restart), `PUT /api/env/<name>` and `DELETE /api/env/<name>`
(restart), skill approval and key issue/revoke through `reloadSetView`, and the
key-revoke durability warning:
error, durability, `reloadError`, `restartNeeded` and ack-timeout responses
never call `Secrets.Resolve`/OpenBao or a fresh `Store.Server`, scrub only from
the already obtained snapshot with cached/local inventory, and return the fixed
hidden reason when that inventory is incomplete; successful and stopped-no-error
reload paths resolve no secrets for scrubbing, while a successful restart
resolves `${VAR}` for process start and env `PUT`/`DELETE` check source presence
through the full `unresolvedEnvRefs` (including OpenBao) as above. Reload
error/durability logs for both
stopped and running sets are never raw — complete inventory logs scrubbed text
(`ScrubSecrets`, the host data-dir path stays for debugging) and incomplete
inventory logs the hidden reason, while responses strip the path. Applied without a restart are the set's servers
and their fields: an added server connects on its first call, a removed one has
its session closed, unchanged servers keep their sessions, changed `command`,
`cwd`, `url`, `env` and `sandbox` recreate that server alone, while
`permissions`, `enabled` and `description` update in place; `rateLimit`,
`profiles`, `search`, `prewarm` and `idle_timeout` come from the new file. A
call already in flight to the server being recreated fails with «сервер изменён
перезагрузкой конфига — вызов не выполнен,
повторите» instead of waiting for its old process. The transport is read only at
startup. An edit through `PUT /api/sets/<id>` of `port`, or a new `${VAR}` a new
server brings, restarts the set; `open` and a new active key reach the running
listener by reload; a hand edit of
`servers.json` touching `path`, `host` or `allowedHosts` comes back in
`restartNeeded`, and the set then has to be restarted by hand
(`POST /api/sets/<id>/restart`). `POST /api/sets/<id>/reload` never restarts
anything itself: a non-empty `restartNeeded` answers `reloaded:false` with that
reason. A server's `env` and `envAllow` are not reloaded either — the set's
environment is fixed at its start — so `PUT /api/servers/<name>` that touches
them restarts the sets using that server, and the answer lists them in
`reloaded` all the same.

A broken config is not applied: the process
stays on the previous one, and the cause arrives in `error` and in
`reload.status`. An unconfirmed acknowledgement keeps the cause in `error` and starts it with
`применение перезагрузки не подтверждено: …`: if `reload.status` could not be
read or parsed the answer says so and the panel logs it; an answer without the
expected nonce that carries an error has that error appended as `ответ без
метки: …`. Errors before the signal after `servers.json` committed are
committed outcomes (`reloaded:false`, `restartNeeded:["process"]`), not `500`. On the process side an unreadable `reload.request` or a
failed `reload.status` write is logged and appended to the answer's `error`,
so it is not mistaken for a timeout.

Set and server names must match `^[a-z0-9][a-z0-9_-]{0,63}$`. A set may have no
servers at all: it can be created and started before its first server, and then
only the meta-tools answer — `list_servers` returns an empty list. The key and
port outlive the server list, so removing its last server does not require
removing the set. In an update, `servers: []` clears the list and a missing
`servers` key leaves it untouched; `description: null` or `""` clears the stored
description while a missing key keeps it; a name repeated in the list is `400` —
`сервер "x" указан в наборе дважды` — because the set would open one server
twice and swap its keys. When `port` is not given the manager
allocates a free port from 9100–9199, and a given one must be free in the
system, otherwise `409` «порт N занят другим процессом». `token` in a create
body is ignored; a client-supplied `id` is `400`.

The set log tail is `<data-dir>/sets/<id>/mcprig.log`, rotating to `.log.1` at
5 MiB. A `lazy-mcp.log` inherited from the old proxy is renamed on the set's
first start, so the old tail stays visible in the panel. `GET /api/sets/<id>/logs`
reads that file and keeps no in-memory copy, so a panel restart loses nothing.
A failed rotation does not let the old file grow without a bound: its growth
stops at the 5 MiB ceiling, output beyond it is dropped, and the real cause is
shown in the set status `error`. Opening a fresh file is retried after another
5 MiB of skipped output — the same threshold as a size rotation, not on every
write. A successful retry writes the new lines to the new `.log`; output skipped
in between is lost.

`/api/calls` polls each running set's `/stats` with a 2 s timeout and its
registry key. The panel marks the request as its service call with two headers:
`X-MCPRig-Caller: panel` and `X-MCPRig-Service-Token: <per-set service token>`.
The claim alone earns nothing: the set compares the token in constant time and
returns the full snapshot — client labels and upstream error texts — only when
both match. A missing or wrong token, or a set with no token configured, gets
the redacted snapshot, its own calls are recorded in the statistics and audit,
and the set still starts and serves normally. The service token is generated by
the panel's registry per set, kept in `registry.json` and written into the set's
`servers.json` as `transport.serviceToken` (`0600`); key holders never receive
it (see [architecture.md](architecture.md)). A **running** set that does not answer is
listed in `unreachable`
by id, and its error text is not forwarded — the cause is written to the panel
log at Warn. A stopped set is not polled: its tail and counters come from the
raw journal on disk (see [Call history](#call-history)), so a missing directory
answers empty instead of landing in `unreachable`, while a journal file that
exists but cannot be read or parsed is listed in both `unreachable` and
`errors` (`<set>: <reason>`) instead of looking like zero calls.

Calls refused by a set's `rateLimit` are not in `calls` or `counters` — no
downstream call happened. The answer carries them separately: `throttled` (the
sum over the sets in the answer) and `throttledTools` (`server/tool` → count).
Both are absent until something is refused.

Pages go by the `(time, seq)` cursor: `before=<time>&before_seq=<n>` returns
calls strictly older than that pair, `after=<time>&after_seq=<n>` strictly
newer. Sending both `before` and `after` answers `400`, as does a value that is
not RFC3339 (nanoseconds are accepted). `seq` is the set's call number,
monotonic inside its process; rows with the same `time` as the boundary are
compared by it — a smaller `seq` is older for `before`, a larger one newer for
`after`. Send the `time` and `seq` of the last row of a page to get the next
one:

```
GET /api/calls?set=opencode&limit=100&before=2026-11-08T12:00:03.512Z&before_seq=1042
```

A `before_seq` or `after_seq` without its time answers `400`: a row without
`seq` (an older journal) cannot be told from its neighbour with the same time,
and a time-only cursor stays valid. A seq without `set` also answers `400`:
numbering is per set, so the merged answer without `set` is paged by time only,
and two calls with the same `time` at a page boundary are then a known limit —
the next page skips the second one. With the pair a boundary neither loses nor
repeats a row; without it a page never repeats one but can skip one.

The depth is bounded by the set's tail: a running set's `/stats` keeps its last
4096 calls, and a stopped set answers its 4096 newest journal rows (the manager
reads up to 8 MiB of a set's `/stats` for that tail), so a `before` past that
answers an empty list instead of older rows — anything deeper lives in
`/api/stats` only. A stopped set derives its `seq` from the raw journal — the
file's day ordinal and the row's line number — so a `seq` is stable across a set
restart and across midnight; the day's line number continues across its
segments. Raw segments are kept for the eight-day window and pruned by the
daily rotation. A cursor therefore holds across a restart and a day boundary; only
starting the set between pages switches the panel to the live recorder, whose
sequence is the process call number, not the journal position.

The calls table loads 100 rows and shows **Show more** under it. The button
sends the `time` and `seq` of the last row as `before` and `before_seq`, appends
the next page and hides itself when a page comes back short; after the first
press the panel stops its 5 s refresh, so loaded pages are not overwritten, and
shows **resume** next to the button — it reloads the first page and brings the
refresh back.

An answer with `?set=<id>` carries a `schema` field — what the set's tool list
costs in context: `schemaBytes` (the length of the JSON `list_commands` returns
for the whole set), `schemaTokens` (the same length divided by 4, rounded up)
and `tools` (tool count). The numbers come from the set's `/stats` snapshot,
i.e. its tool cache, with no calls to downstream servers. The merged answer
without `set` has no such field: the weight is per set. It is absent until the
set has filled its cache once, and a stopped set has none either — there is no
live snapshot to read. The panel prints it in the card head as
`list_commands`: `20 КБ · 5 067 ток · 22 инстр.`

## Call history

For a running set, the tail and counters of `/api/calls` live in its process
memory. A stopped set answers from the raw journal below instead: both cover
today plus the previous six days — the same window as `period=7d` of
`/api/stats` — with exact percentiles, and the panel returns the same full rows
for a stopped set as the proven live snapshot — client labels and error texts
included; redaction stays only in the set's own `/stats` for a caller that
cannot prove itself. Rows older than that window are left to `/api/stats` alone.

The history below is kept on disk by the process itself: for a set that is
`<data-dir>/sets/<id>/stats/`; for a standalone `serve`, `$MCPRIG_DATA_DIR/stats/`
when `MCPRIG_DATA_DIR` is set (container, systemd) and otherwise the directory of
the `servers.json` it was started with. Files are `0600`, the directory `0700`.

| file | contents | kept |
| --- | --- | --- |
| `raw-YYYY-MM-DD.jsonl`, `raw-YYYY-MM-DD.N.jsonl` | one line per call: `{time, client, server, tool, ms, failed, err}`; `err` is the failure reason, a single line of at most 300 bytes, absent on success. The first segment has no suffix; when it reaches 32 MiB the day continues in `.1`, `.2`, … segments of at most 32 MiB; the day's total across all segments is capped at 256 MiB, after which new lines are dropped, counted in `stats.dropped` and warned once per day — the budget is counted from the files on disk so a restart does not reset it | today plus the 7 days before it — all segments of each day |
| `day-YYYY-MM-DD.json` | per `(client, server, tool)`: `{client, server, tool, calls, failures, totalMs, hist, lastMs}` | up to 30 days |
| `month-YYYY-MM.json` | the same triples per day under `days` — a repeated fold overwrites a day instead of doubling it | always |

`hist` is a fixed histogram in milliseconds: `1, 2, 5, 10, 20, 50, 100, 200,
500, 1000, 2000, 5000, 10000, ∞`.

Rotation and cleanup run when the set starts and then once a day: a finished day
gets its day file built from all its raw segments, days older than 30 move into
their month file, and a day's raw segments are removed once the day is older than
`today − 7` (`internal/stats/history.go:35-36`), so the days' segments of the
eight-day window stay. A day whose raw journal cannot be read or whose day file
cannot be written keeps its raw segments (retention does not remove them), and
the rotation error is logged and returned instead of silently dropping data.
An existing day file is validated before its raw segments count as folded: a
corrupt or foreign-day file is rebuilt from the raw journal with a warning, and
if the rebuild fails the raw segments are kept and the error returned.
The `7d` period reads today plus the six days before it. Writing never blocks a
tool call: the line goes to a bounded channel served by one goroutine, and a
full channel drops the line; the day's size budget drops lines too. Both are
counted in `stats.dropped` in the set's `/stats`, and drain write errors on
shutdown are logged and returned by `Close`.

`GET /api/stats` answers one period:

```text
period=today    from 00:00 today       exact percentiles from raw, approximate=false
period=7d       last 7 calendar days   exact, approximate=false
period=30d      last 30 calendar days  from the histogram, approximate=true
period=archive  older than 30 days     from month files, approximate=true
```

`bucket=hour|day|month` picks the series step (default follows the period): today
and 7d answer hourly (or daily with `bucket=day`), 30d answers daily, archive
monthly. An unknown `bucket` is `400`. `server`, `tool` and `client` filter every part of the answer. `set=*`, `set=all` or no `set` sums all sets; a single set is `set=id:<id>`
(including `set=id:all` for a legacy set with id `all`); a bare id other than
`all` or `*` is still accepted for compatibility. Parsed history files are cached: a file is re-read
only when its `mtime` or size changes, so a repeated query for the same period
touches no disk; the cache is capped at 64 MiB by file size. The stopped-set
call tail streams raw segments newest to oldest with a bounded heap for its
`limit` instead of loading the whole window into memory. The answer is `period`, `from`, `to`, `approximate`,
`totals` and `series` (`{t, calls, failures, p50ms, p95ms}`), plus `tools`,
`servers` and `clients` breakdowns of the same shape. `set=*`, `set=all` or an empty `set` adds `bySet`:
`{set, calls, failures, totalMs}` per set with calls in the period, which the
set table shows without opening one; a set with no calls in the period is left
out rather than reported as zero. A single `set` answer has no `bySet`. The set
filter of the **Statistics** tab follows the rail until chosen explicitly: an
open statistics view shows the selected set and switching the set switches it
too, while a manual choice (including `s-set=all` for all sets and `s-set=id:all` for a legacy set with id `all`; the facet cache key uses the canonical API selector, so the aggregate and `id:all` do not collide) stays fixed in the URL across
reloads and rail switches; clicking the selected rail set returns the filter to
it. An answer also carries `errors` when a
history file exists but cannot be read or parsed (or a stats directory cannot be
stat-ed): the reasons are listed per set and file and the readable data is still
returned, so a broken journal is not shown as zero calls. A corrupt day file with raw segments on disk is read from raw with an explicit warning (30d and archive); archive also reads raw days old enough to be archived that have neither a month nor a usable day file, each day once with month over day over raw precedence. A set whose stats
directory is missing is listed in `unreachable` by id, with an empty answer
otherwise; an unknown set id is `404`.

## Health

| endpoint | response |
| --- | --- |
| `GET /healthz` (panel) | `{"status":"ok","sets":N}`, or `503` with `status: "degraded"` when an `autostart` set is not running |
| `GET /healthz` (set) | plain `ok` |
| `GET /stats` (set) | JSON snapshot for the panel; `Authorization` required unless the set is open |

The panel's own health view (`GET /api/sets/<id>/servers`) uses a 30 s load
budget — twice the set's 15 s probe timeout — so a set that is still warming is
not reported as `context deadline exceeded` for every server at once, and the
answer is cached for 15 s with a single-flight guard, so opening the dashboard
does not multiply probes across browser tabs. A `list_servers` answer with
`isError: true` becomes the error text instead of a JSON decode failure, and a
probe cancelled by the client (`context canceled`) is not cached as a failure.

Both panel health endpoints are public so a container or systemd check can use
them without credentials. The panel's `/healthz` contains no set names.

A set starting or stopping, and a server turning unhealthy, each write one line
to the panel's stdout (`набор <id>: запущен|остановлен`, `набор <id>: сервер
<name> unhealthy`), which systemd collects. An unhealthy transition is logged
only when the state changes, not on every health poll. The same poll runs in the
background every 30 s for every running set, so lines appear even with no panel
open. The same 30 s tick sweeps browse sessions idle past their 15-minute TTL,
closing them instead of waiting for the next browse open.

## Access

Modes come from `MCPRIG_PASSWORD`, `MCPRIG_PROXY_SECRET` and `MCPRIG_AUTH=off`;
see [cli.md](cli.md#panel). `MCPRIG_AUTH=off` wins over a configured password or
proxy secret: the mode is `none`, while `MCPRIG_PROXY_SECRET` still enables the
trusted-proxy header rules. The panel serves https itself when
`MCPRIG_TLS_CERT` and `MCPRIG_TLS_KEY` are set; otherwise put it behind a
reverse proxy, or keep it on loopback.

```text
none      MCPRIG_AUTH=off (wins over password and proxy secret)
password  MCPRIG_PASSWORD or MCPRIG_PASSWORD_HASH
proxy     MCPRIG_PROXY_SECRET + MCPRIG_USER_HEADER
both      password and proxy secret
```

An `MCPRIG_PROXY_SECRET` shorter than 32 characters logs a warning at startup
but does not refuse to start.

With password auth the panel sets `mcp_session` (HMAC-SHA256, 12 h, `HttpOnly`,
`SameSite=Lax`, `Secure` over TLS) and keeps sessions in memory. The cookie is
`Secure` whenever `MCPRIG_PUBLIC_URL` is `https` or the panel has its own
certificate, not only when the request arrived over TLS — a TLS reverse proxy
hands the process plain http, and the cookie must not leak then. Login is
limited to 5 failures per minute per IP and runs at most two scrypt hashes at a
time (the rest wait; past 8 pending the login answers `429`).
`POST /api/login` answers `400` when `user` or `password` is empty (`401` is
reserved for a wrong password). The login body is capped at 1 MiB before the
password is checked (larger bodies answer `413`), its read deadline is 5 s, and
a malformed, empty or multipart login counts as a failed attempt toward the
limit (`429` with `Retry-After` once blocked); multipart is rejected as an empty
login without writing temporary files. An unauthenticated `GET /` redirects to
`/login`, keeping a non-root local path in `?next=`; `/ui` and `/ui/` still go
to `/login`. API calls get
`401 {"error":"нужна авторизация","login":true}`.

The `/login` page is server-rendered HTML whose CSP allows one static script by
its sha256 hash; the script copies the browser's `#fragment` into the hidden
`next` field before submit, so a deep link survives password login. `next` from
the form field or query is accepted only as a local absolute path (no scheme,
host, protocol-relative `//`, backslash or control characters; query and
fragment allowed) and anything else becomes `/`. A successful form post
redirects with `303` to that validated `next`, and an authenticated `GET /login`
redirects to it too. The page follows `prefers-color-scheme` for its dark or
light palette unless
`?theme=dark|light` forces one, sets `<html lang>` from `?lang=en|ru` or
`Accept-Language` (`q` values count, Russian wins a tie), and has `EN`/`RU` and
theme links that preserve the other query parameters plus hidden `lang` and
`theme` fields so a form POST stays in them. The page has a skip link to
`<main>`, `role="alert"` on error text, visible `:focus-visible` outlines and
44 px fields and button. All form failures — empty field `400`, bad form `400`,
oversized body `413`, wrong credentials `401`, busy scrypt queue and per-IP
limit `429` with `Retry-After` — answer localized HTML on that page; JSON clients
keep the JSON errors and the same statuses. When password login is off (proxy
only or `MCPRIG_AUTH=off`), `GET /login` still answers `404`, but renders a
localized explanation page saying password sign-in is disabled and access is
checked via the proxy secret, instead of a bare Not Found.

`POST /api/logout` is POST-only (`GET` answers `405` with `Allow: POST`), clears
the session and expires the cookie, and carries the usual write `Origin` check
for a cookie-authenticated request. The top bar shows **Logout** only when
`/api/state` `authMode` is `password` or `proxy+password` (the combined mode is
listed as `both` in the table of modes; `authMode` names it `proxy+password`).
After Logout the panel clears its DOM, state, issued-key display and sensitive
export data before replacing the history entry (`location.replace('/login')`),
so Back never shows cached panel data; expired sessions run the same cleanup.

In the browser an expired session is its own screen, not an error line: a `401`
from `get()`/`send()` or a response carrying `{"login":true}` stops the state
and health/polling timers, closes open dialogs and clears their inputs, drops
the old sets, servers, keys and rail, and replaces the content with
`Session expired — sign in again` / `Сессия истекла — войдите снова` and a
**Sign in** link to `/login`. No raw `HTTP 401` is shown; late responses and
clicks after expiry are ignored, and switching the interface language
re-renders that message in the new language. The panel does not request
`/login` itself, so `MCPRIG_AUTH=off` is unaffected.

Proxy auth accepts a request when the user header (`Remote-User` by default)
is non-empty and `x-mcp-proxy-secret` matches `MCPRIG_PROXY_SECRET` in constant
time. Both modes can be combined; either one is enough to pass. Wrong
non-empty proxy-secret attempts are limited to 10 per minute per client IP. For
this limiter only, `X-Forwarded-For` is trusted only when the socket peer is
explicitly listed in `MCPRIG_TRUSTED_PROXIES`: loopback alone is not trusted, so
a loopback peer outside the list has its header ignored and all its failures
share the socket bucket. With a listed peer the header is walked from right to
left, trusted proxy addresses are skipped, and the first untrusted address is
the client; an empty or all-trusted chain falls back to the socket peer, a
malformed entry is untrusted rather than skipped (the map is bounded at 1024
addresses), and a peer outside the list has its header ignored entirely. The
login limit and the client address for forwarded headers keep their own rule:
`X-Forwarded-For` is accepted from loopback or a listed proxy once the request
carries a valid proxy secret. The proxy must overwrite or append
`X-Forwarded-For` and strip any client-supplied `x-mcp-proxy-secret`; a
pass-through proxy lets a client choose its proxy-secret limiter key. While an
IP's window is full, any request from it carrying a non-empty
`x-mcp-proxy-secret` gets `429` with `Retry-After` until the window ends before
the secret is compared — even a correct secret waits, and a wrong one does not
increment the counter; requests from other client IPs are not blocked by
someone else's attempts, and requests without that header keep normal routes,
host and session behaviour. Trusted-proxy checks share the same limiter and
count one attempt per request. Clients behind one NAT share a bucket, so a
guesser on the same address can briefly lock that address until the window
ends, including requests with a valid secret; another client behind the same
proxy is unaffected.

Writes (`POST`/`PUT`/`DELETE`) are rejected when `Sec-Fetch-Site` is
`cross-site`, when `Origin` does not match `Host`, or when the body is not
JSON. A cookie-authenticated write must also carry `Origin`: without it the
request gets `403` "не хватает заголовка Origin" — a browser sends it on every such
request, a forged one from another site does not. A request that carries
`Sec-Fetch-Site` without `Origin`: browsers always send both. `Origin: null` is
an unknown source — a sandboxed frame, a `file://` page, a client that is not a
browser; the only ambient authority such a request could abuse is the session
cookie, so it is refused only when the cookie is there and passes otherwise.
Header-based proxy auth and login (`POST /api/login`, no cookie yet) are exempt
from the `Origin` checks: a failed login grants nothing.

`Origin` is compared in full — scheme, host and port; `MCPRIG_ALLOWED_HOSTS` is
not a list of sources (it names the panel itself). `X-Forwarded-Proto`,
`X-Forwarded-Host` and `X-Forwarded-For` are trusted only when
`MCPRIG_PROXY_SECRET` is set, the request carries `x-mcp-proxy-secret` equal to it
(compared in constant time), *and* the peer is loopback or listed in
`MCPRIG_TRUSTED_PROXIES` (an IP or a CIDR, comma-separated): a trusted proxy
makes an `https` request count as secure and a forwarded host count as the
panel's public name, so an `https` Origin matches. For the proxy-secret limiter
above, only an explicitly listed peer counts; loopback alone does not.
From any other peer the headers are ignored — otherwise any client could claim
`https` and spoof the check, or step around the login limit by naming a fresh
`X-Forwarded-For`. A value that parses as neither an IP nor a CIDR refuses the
start with the offending entry named.
Trust is given to an address, so list the proxy alone (a `/32` where you can) and
keep the panel port reachable by nothing else: anyone who can open the panel from
a trusted address also controls those headers. The proxy itself must append or
overwrite `X-Forwarded-For` (`$proxy_add_x_forwarded_for` in nginx, not
`$http_x_forwarded_for`); with a pass-through value the login limit counts
whatever the client sent, and a client can pick another address for the
proxy-secret limiter or rotate its own to avoid it. With several proxies in the
chain, each trusted hop appends its peer and every proxy address or CIDR is
listed in `MCPRIG_TRUSTED_PROXIES` (or kept on loopback for header trust; the
proxy-secret limiter still needs the socket peer listed), otherwise a proxy
address is taken as the client. It must also overwrite or strip any
client-supplied `x-mcp-proxy-secret` before adding its own, so the header is
never client-controlled and wrong guesses count only where they come from.
With an `http` panel behind a trusted proxy, browser writes are rejected because
the request counts as `https` — set `MCPRIG_PUBLIC_URL=https://…` to match what
the browser sees.

The OAuth redirect is taken from `MCPRIG_PUBLIC_URL` alone when set
(`<publicUrl>/oauth/callback`, path prefix kept); without it the panel builds it
from `MCPRIG_HOST` and `MCPRIG_PORT` — with `https` when the panel serves TLS
itself (both `MCPRIG_TLS_CERT` and `MCPRIG_TLS_KEY` set), otherwise `http` —
bracketing an IPv6 literal, replacing a wildcard host with the LAN IPv4 address,
keeping loopback on loopback, and the forwarded headers play no part. Register the redirect with your identity
provider as the panel prints it — `mcprig doctor` shows the effective value.

`Host` must be in `MCPRIG_ALLOWED_HOSTS`; an empty list means loopback only.

## See also

- [cli.md#panel](cli.md#panel) — how to start the panel and set its access mode.
- [configuration.md](configuration.md) — the servers and sets the panel edits.
- [meta-tools.md](meta-tools.md) — the counters and the call history source.
- [troubleshooting.md](troubleshooting.md) — 401 and 403 from the panel.

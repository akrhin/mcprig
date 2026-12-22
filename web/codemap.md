# web/

## Responsibility

The panel's whole front end, carried inside the binary and served from memory: a
single-page dashboard for the registry (servers, sets, keys, variables, call
history) with no build step, no framework and no dependencies
(`web/app.js:1-9`). `web/embed.go` is the only Go file here; it exists so the
panel runs from one executable (`web/embed.go:1-3`).

Files: `index.html` (1209 lines, markup and dialog skeletons, the `titlebar`
strip of the Win98 theme included), `app.js` (6334, all behaviour),
`app.css` (1151, layout/components, colour only via tokens,
`web/app.css:1-8`), `themes.css` (302, colour schemes of both themes, the bevel
tokens of the four Win98 schemes included), `win98.css` (462, the Win98 look,
every rule under `html[data-theme="win98"]`, `prefers-contrast: more`
included), `theme.js` (42, pre-paint theme, palette and language),
`favicon.svg`, `mock/*.json` (demo data).

## Design

**No framework, one closure, one state object.** `app.js` is an IIFE with
`'use strict'` (`web/app.js:10-11`); everything lives in the `st` literal
(`web/app.js:1305-1352`) — sets, servers, selected set id, health, calls, KPI,
stats filters, dialog state, keys/calls pagination guards, tools search
(`toolsQuery`) and the session-expired flag (`expired`). Persisted browser
state is `mcprig.theme`, `mcprig.palette`, `mcprig.palette.win98`,
`mcprig.lang`, `mcprig.rail` and the statistics filters
`mcprig.stats.{server,tool,client}`
(`web/app.js:1344-1345,5673,5764-5766,5831,5894-5904,6304`;
`web/theme.js:1-42`).

**Screens.** The address is the state: `pageOf()` maps the hash to a page
(`#/` host, `#/sets`, `#/stats/<period>`, `#/set/<id>[/<tab>]`, `#/servers`,
`#/vars`, `web/app.js:1280`), `routeOf()` adds the set and its tab
(`:1291`, unknown tab to overview, `#/sets` with no set is the list),
`applyPage()` shows one page and repaints the page nav (`:2411`). On load the
address is read once into the initial state (`routeOf()` at `:1304`), so the first
`loadState()` renders that set (`st.boot`); afterwards `route()` follows every
`hashchange` (`web/app.js:5799,5814`).
`setTab()` pushes `#/set/<id>/<tab>` (`:4872`), `select()` pushes the set
address and opens the set page on an explicit choice (rail click, create,
delete of the open set) even from the host overview (`:2734`);
`setHash()` builds it (`:2790`), `setTitle()` names the page (`:2795`).
The set list at `#/sets` is `renderSetsList()` (`:2377`), the host overview
`refreshHost()`/`renderHostCalls()` (`:2959`, `:3111`). Set head `#phead`,
tabs `#tabs` with eight buttons (`web/index.html:315,316-323`) and the panels
`#tab-overview|#tab-servers|#tab-keys|#tab-tools|#tab-search|#tab-skills|#tab-calls|#tab-logs`
(`web/index.html:326,358,393,427,460,532,589,627`), rail `#rail` (`web/index.html:30-60`),
statusbar `web/index.html:838-845`. Pages: host `#page-host:192`, sets
`#page-sets:252`, statistics `#page-stats:643`, all servers `#page-servers:781`,
variables `#page-vars:807`. Six `<dialog>`s: server editor `srv-dlg:851`, server
log `srvlog-dlg:1020`, OAuth `auth-dlg:1043`, import/export `io-dlg:1068`,
skill editor `skill-dlg:1121`, prompt `prompt-dlg:1159`; keys and tools are tabs
of the set, not dialogs.

**The tool count of a row has two sources, the fresh one wins.** A probe of the
row's own server fills `st.probeTools` (`probeServer`, `POST
/api/servers/<name>/probe`, `web/app.js:2709`); without one, `toolCount()`
(`web/app.js:2696`) reads the catalog of a running set that holds the
server — `GET /api/sets/<id>/tools` (`tools.lock.json`), counted per `server`
and fetched once per set open by `ensureSetTools()` into `st.setTools`
(`web/app.js:2678`). A stopped set, and a server no catalog knows, keeps
`—`. The count is not part of the health answer, which is why the column has a
source of its own.

**The set header's TOOLS counter** (`#meta-tools`, painted by `renderHead`
`web/app.js:2806`) reads `st.calls.schema.tools` of `GET /api/calls`; while the history is paged and the
first page is not reloaded, the 5 s tick calls `refreshSchema()` (`web/app.js:3742`) — the same call with
`limit=1`, copying only `schema` — so the counter does not freeze (`web/app.js:6322`).

**The Skills tab is an inventory with an editor.** `loadSkills()`
(`web/app.js:5031`) reads `GET /api/sets/<id>/skills`, `renderSkills()`
(`web/app.js:5049`) paints six counters (`embedded`, `dir`, `server`,
`downstream`, `pending`, `approved`) and name, description, resources, size,
origin badge and status — a server-`skillsDir` row (`origin` `dir`) carries the
server name and a `sourceIgnored` badge when `SkillsPriority` makes it the
losing source, an invalid skill keeps its row with `error` under the badge; the
embedded `mcprig-usage` row shows `skills.mcprigUsageDesc` from the panel
dictionary (EN equals `SKILL.md`, RU translated) without changing the MCP
description —
and `saveSkills()` (`web/app.js:5266`) sends the whole `skills` block
(`enabled` plus the `dir` remembered from the last read, because the object
replaces the block) through `PUT /api/sets/<id>`. Embedded rows are read-only;
`set` rows get edit/delete through `openSkill`/`saveSkill`/`deleteSkill`
(`web/app.js:5334,5373,5420`), and the save button stays disabled until the
detail read succeeds. The downstream table is separate: copy/live origin and a
pending marker, approved one row at a time; `#skills-table` and
`#skills-lock-table` use `table-layout: fixed` with fixed percentage columns so
a long error or description wraps inside its cell. The list is refreshed on every load
of the tab, not by the state tick. Demo data: `mock/skills.json` (`mockSkills`,
`web/app.js:1518`); `mockSend` also applies `POST …/skills/approve` one row or
`{all:true}` in memory.

**Rendering is manual DOM with keyed reconciliation.** `el()` builds nodes
(`web/app.js:1356`); `sync(box, items, key, make, fill)` keeps a
`Map` on the container, patches existing rows in place, inserts new ones, drops
the rest (`web/app.js:1467`). Every render function goes through it, so a 5 s
tick does not destroy scroll position, focus or an open menu. The statistics
chart is drawn by hand as SVG (`renderSeries`, `web/app.js:4769`), recomputed on
resize (`web/app.js:5817`).

**Startup flags sit on the Search tab.** `renderSearch` (`web/app.js:4909`)
paints `autostart` and `resume` from the set view next to `prewarm`,
`saveSearch` (`web/app.js:4951`) sends both in the same `PUT /api/sets/<id>`,
and the creation form `#addform` sends them on create (`web/app.js:6174-6175`).
Neither flag restarts a running set: they live in the registry and apply at the
next start. `resume` starts a set only when the manager's `lastState` is
`running`; that field never reaches the browser.

**i18n** is one `DICT` with `en`/`ru` (`web/app.js:20-1031`), `t()` with `{name}`
substitution (`web/app.js:1234-1240`), Russian plurals via `PLURAL`/`word()`
(`web/app.js:1213-1232`), static markup translated by walking `data-i18n*`
attributes (`applyStatic`, `web/app.js:1256-1270`), numbers and dates through
cached `Intl` formatters (`web/app.js:1246-1254`). `index.html` holds English
text plus keys. `relang()` (`web/app.js:5615`) re-applies static labels and
re-renders data; after session expiry it re-renders the expired screen instead.

**Themes: two independent axes.** `data-theme` is the look — `default` or
`win98`, rules for the second in `win98.css` — and `data-palette` is its colour
scheme. `theme.js` runs before first paint (`web/index.html:13`) and sets both
on `<html>`; it also migrates a pre-0.6.4 `mcprig.theme` value (`dark`,
`light`, `nord`, `gruvbox`, `mcprig`/`tokyo`, `solarized`, unknown) into
`theme=default` plus that palette, and remembers the last palette of each theme
(`web/theme.js:2-42`). Schemes in `themes.css`: dark on `:root`, then
`html[data-palette="light"|"nord"|"gruvbox"]` (`web/themes.css:46,77,109`), and
the four Win98 ones (`w98`, `w98-cool`, `w98-warm`, `w98-hc`,
`web/themes.css:145,184,223,265`) which add the bevel tokens
`--w98-face/hi/lo/dk/field/sel/title`; `w98-hc` paints them black, white and
yellow and swaps the select arrow to a light one (`web/win98.css:430-436`).
The menu flips either axis and stores both (`web/app.js:5889-5908`);
`ArrowUp`/`ArrowDown` walk the visible items (`web/app.js:5910-5922`) and
`Escape` closes the menu and returns focus to `#theme-btn` (`:5704-5705`,
`closeThemeMenu` at `:5872-5876`).
`prefers-contrast: more` thickens bevels to 3 px in any scheme
(`web/win98.css:439-443`).

**Accessibility: skip-link and 40 px touch targets.** The skip-link
`<a class="skip" href="#content">` (`web/index.html:17`, `web/app.css:112-118`)
is focusable above the viewport and slides in on `:focus`; its click handler
prevents the hash navigation and moves focus to `main#content`, keeping the
SPA route (`web/app.js:5649-5657`). In the Win98 theme the compact desktop
controls stay 21–24 px, but at `max-width: 859px` the scheme lifts interactive
targets to 40 px (`web/win98.css:445-462`).

**API layer.** `get()` (`web/app.js:1592-1629`): `fetch` with
`credentials: 'same-origin'`, `Accept: application/json`; `404` becomes `null`,
a `401` or a body with `login: true` throws `sessionErr()`, any other non-ok
throws `t('err.http', {status, path})`, a network failure throws `err.offline`.
`send()` (`web/app.js:1633-1650`) posts JSON, sends `{}` for an empty POST,
treats `401` or `login: true` as `sessionErr()`, reads `data.error` on failure
and calls `fail()` unless `quiet`. `sessionErr()` calls `expireSession()`
(`web/app.js:2210`), which stops the timers, closes dialogs, clears inputs and
old data/rail/statusbar, and replaces `#content` with `#session-expired` and a
link to `/login`; `fail()` (`web/app.js:2268`) suppresses errors once expired,
and `route()`, renderers, loaders and `relang()` guard on `st.expired`. There is
no CSRF token in JS: CSRF is checked server-side from `Origin`/`Sec-Fetch-Site`
plus a JSON-only body rule (`internal/manager/api.go:950,998`), the session is an
`HttpOnly`, `SameSite=Lax` cookie `mcp_session` (`internal/manager/auth.go:612-621`).

**Demo mode.** `?mock=1` sets `MOCK` (`web/app.js:13`); `mockName()` maps a path
to a JSON file (`web/app.js:1495`), `mockSend` mutates an in-memory copy,
`mockStats` recomputes slices from call rows so filters match the daemon
(`web/app.js:1730`, `:2095`). `mockCallsPage` (`web/app.js:1562`)
mirrors the live call cursor: `limit`, `before`, and `before_seq` when two rows
share a timestamp — the same pair `loadMoreCalls` (`web/app.js:3756`) sends.
`mockServersOut`/`mockServer`/`mockServerErr` (`web/app.js:1701,1709,1662`)
mask `oauth.clientSecret` as `***` and validate the OAuth shape like the daemon.

**Search on the Tools tab.** `#tools-q` (`web/index.html:440`) filters
`renderTools()` (`web/app.js:4406`) by tool or server name, case-insensitively,
combined with the **Server** filter; `openTools()` (`web/app.js:4453`) sets the
server filter and resets the query.

## Flow

1. `theme.js` sets theme and `lang`; deferred `app.js` then boots: `applyStatic`,
   title, rail, theme menu, page, tab, period, `loadState`
   (`web/app.js:6305-6316`).
2. `loadState()` (`web/app.js:2286`) = `GET /api/state` → `st.sets`,
   `st.servers`, `st.version`; renders chrome, rail, registry, filters; picks the
   URL's set or the first one (stale answers dropped by `stateSeq`), and
   `select()` (`web/app.js:2734`) fires `loadHealth`, `loadCalls`, `loadLog`,
   `loadTools`.
3. Authorization is outside the SPA: unauthenticated `GET /` redirects to
   `/login`, `POST /api/login` sets the cookie
   (`internal/manager/api.go:648,650,773`; `auth.go:605-616`).
4. Polling: `every(ms, fn)` with `document.hidden` and `st.expired` guards
   (`web/app.js:6302`); state 5 s, health + calls 5 s (skipped while a second
   calls page is open), set log 10 s while running and only on the logs tab,
   `/api/stats` 15 s on the statistics tab with `refreshHost()` on the host page,
   `/api/env` 30 s (`web/app.js:6317-6333`); health also has a 15 s server-side
   cache (`internal/manager/health.go:24`).
5. Operator action: `act()` (`web/app.js:5487`) disables the button, `POST`s
   `/api/sets/<id>/{start,stop,restart}` (route `internal/manager/api.go:864`)
   and restores the label. The POST body
   is not authoritative — callers re-read `loadState()`/`loadHealth()` and the
   `render*` functions paint the new truth from `st`.
6. Dialogs write and then re-read: keys — issue `POST …/keys`
   (`web/app.js:6212`), sign `PATCH …/keys/<id>` with `{label}`
   (`:5601`; it leaves `st.busy` alone so the host tick cannot swallow the
   save), revoke `DELETE` (`:6250`), with `restartError`/`reloadError` as an
   inline warning; server editor `POST /api/servers` / `PUT /api/servers/<name>`
   prints a backend refusal in the form (`srvErr`, `web/app.js:3376`); OAuth —
   `startAuth` (`web/app.js:3346`) opens the dialog and calls
   `startAuthRequest` (`web/app.js:3330`), which posts
   `…/servers/<n>/authorize`; a rejected POST (5xx/network) shows the error in
   `#auth-note` and `#errbar` and retries after 3 s while the dialog stays open
   (`scripts/acceptance/gui-phase4.cjs` scenario O3); the calls table is wrapped
   in `.table-scroll` (`web/index.html:599`) with `overflow-x: auto`
   (`web/app.css:512`), covered by scenario Z4 at 768 px RU dark/light; `pollAuth` reads
   `…/authorize/status` every 1.5 s (3 s after a network error) until the flow
   leaves `pending` (`web/app.js:3317-3345`).
7. Results reach the DOM only through the render functions, all reading `st`:
   `renderRail:2432`, `renderSetServers:2506`, `renderHead:2806`,
   `renderCalls:4051`, `renderLog:4243`, `renderServers:3170`,
   `renderStats:4610`.
8. A read failure is shown, not swallowed: `loadLog` puts `data.error` into
   `#log-err` under `t('log.fail')` (`web/app.js:4232`), `loadSrvLog` says
   "gone" when the panel answers `404` (`data === null`) and otherwise prints the
   reason (`web/app.js:4303-4311`), and `refreshHost` keeps `null` for a failed
   set, so the host tiles show a dash instead of zero (`web/app.js:2959`,
   `tileWord` at `:2904`).

## Integration

`web.FS()` (`web/embed.go:16`) wraps `//go:embed index.html app.css themes.css
win98.css app.js theme.js favicon.svg mock/*.json` (`web/embed.go:10`), demo data included.
`internal/manager` takes it once (`panelFS`, `internal/manager/panel.go:16`) and
`servePanel` (`panel.go:30-115`) answers `GET`/`HEAD` only, flat file names or a
`mock/` prefix (`panel.go:38`), whitelisted extensions (`panel.go:18-23`),
`text/html` with the strict CSP (`panel.go:13-14,50`), `Cache-Control: no-cache`;
it runs from `ServeHTTP` after the host and auth checks
(`internal/manager/api.go:632`).

The API is a regex route table (`buildRoutes`, `internal/manager/api.go:809-872`,
dispatched by `serveRoute` `:873`). Endpoints the UI actually calls: `/api/state`,
`/api/sets[/<id>]`, `/api/sets/<id>/{start,stop,restart,servers,keys,
keys/<key>,logs,tools,tools/approve,skills,skills/approve,prompt,
servers/<n>/authorize,servers/<n>/authorize/status,servers/<n>/logs}`,
`/api/servers[/<name>]`, `/api/servers/<name>/probe`, `/api/calls?set&limit&before`,
`/api/stats?set&period&bucket&server&tool&client`, `/api/env[/<NAME>]`,
`/api/import`, `/api/export[/registry]`. Unused by the panel: `/api/browse*`
(`api.go:825`), `/api/sets/<id>/reload`, `GET /api/sets` and
`GET /api/sets/<id>/keys` (keys come inside `setView` of `/api/state`).

`mock/*.json` feeds `?mock=1`: `state`, `env`, `calls`, `logs`, `tools`, and one
health file per set id — `set-<id>-servers.json` for demo, dev, lab, main, ops
(`web/app.js:1500`), plus `skills` for the set's tab.
The demo is documented in `docs/en/panel.md:74-94`.

# web/

## Responsibility

The panel's whole front end, carried inside the binary and served from memory: a
single-page dashboard for the registry (servers, sets, keys, variables, call
history) with no build step, no framework and no dependencies
(`web/app.js:1-9`). `web/embed.go` is the only non-test Go file here; it exists so the
panel runs from one executable (`web/embed.go:1-3`). Static tests `web/*_test.go`
(including `ui_audit_markup_test.go` and `ui_audit_behavior_test.go`) read
`web.FS()` and assert markup/JS contracts.

Files: `index.html` (1151 lines, markup and dialog skeletons, the `titlebar`
strip of the Win98 theme included), `app.js` (6788, all behaviour),
`app.css` (1150, layout/components, colour only via tokens,
`web/app.css:1-8`), `themes.css` (302, colour schemes of both themes, the bevel
tokens of the four Win98 schemes included), `win98.css` (466, the Win98 look,
every rule under `html[data-theme="win98"]`, `prefers-contrast: more`
included), `theme.js` (57, pre-paint theme, palette and language; publishes
the single `window.MCPRIG_THEMES` table with schemes and menu label keys the
menu builds from),
`favicon.svg`, `mock/*.json` (demo data).

## Design

**No framework, one closure, one state object.** `app.js` is an IIFE with
`'use strict'` (`web/app.js:10-11`); everything lives in the `st` literal
(`web/app.js:1299-1346`) — sets, servers, selected set id, health, calls, KPI,
stats filters, dialog state, keys/calls pagination guards, tools search
(`toolsQuery`) and the session-expired flag (`expired`). Persisted browser
state is `mcprig.theme`, `mcprig.palette`, `mcprig.palette.win98`,
`mcprig.lang`, `mcprig.rail` (`web/theme.js:1-57`, `web/app.js:6158-6285`);
the statistics filters are not stored in localStorage anymore — they live in
the query URL (`s-set`, `s-server`, `s-tool`, `s-client`), and the legacy
`mcprig.stats.*` keys are deleted on boot (`web/app.js:6748-6751`).

**Screens.** The address is the state: `pageOf()` maps the hash to a page
(`#/` host, `#/sets`, `#/stats/<period>`, `#/set/<id>[/<tab>]`, `#/servers`,
`#/vars`, `web/app.js:1273`), `routeOf()` adds the set and its tab
(`:1284`, unknown tab to overview, unknown/empty period to `today`, `#/sets`
with no set is the list), `applyPage()` shows one page and repaints the page
nav (`:2425`). On load the address is read once into the initial state
(`routeOf()` at `:1284`, read into state at `:1298`), so the first `loadState()` renders that set
(`st.boot`); afterwards `route()` (`:6101`) follows every `hashchange`
(`web/app.js:6118`) and a `popstate` listener (`:6121`) restores query
filters on history traversal. For statistics `route()` calls
`syncStatsFromUrl(false)` and `setPeriod(r.period, true)` before `applyPage()`;
`setPeriod()` (`:4673`) normalizes the period, writes the canonical
`#/stats/<period>` with `history.replaceState()`, and owns the single stats
load (no double request). The Calls and Tools filters (`q`, `err`, `tool`,
`tq`) mirror the query string via `querySet()`/`queryGet()` (`:5884`, `:5894`)
with `history.replaceState()` without touching the hash route. The statistics
filters (`s-set`, `s-server`, `s-tool`, `s-client`; `s-set=all` for all sets)
use the same query mechanism through `statsToUrl()`/`syncStatsFromUrl()`
(`:5911`, `:5926`): initial state reads them from the URL, changes and reset
write/remove them, invalid facets clear them from the address, and an explicit
`s-set` is not overwritten by the automatic first-set selection
(`select()` at `:2749`).
`setTab()` pushes `#/set/<id>/<tab>` (`:5026`), `select()` pushes the set
address and opens the set page on an explicit choice (rail click, create,
delete of the open set) even from the host overview (`:2749`);
`setHash()` builds it (`:2814`), `setTitle()` names the page (`:2819`).
The set list at `#/sets` is `renderSetsList()` (`:2391`), the host overview
`refreshHost()`/`renderHostCalls()` (`:2985`, `:3137`). Set head `#phead:216`,
tabs `#tabs` with eight buttons (`web/index.html:258`) and the panels
`#tab-overview|#tab-servers|#tab-keys|#tab-tools|#tab-search|#tab-skills|#tab-calls|#tab-logs`
(`:269`), rail `#rail` (`web/index.html:32`),
statusbar `web/index.html:780-787`. Pages: host `#page-host:135`, sets
`#page-sets:195`, statistics `#page-stats:586`, all servers `#page-servers:723`,
variables `#page-vars:749`. Six `<dialog>`s: server editor `srv-dlg:793`, server
log `srvlog-dlg:962`, OAuth `auth-dlg:985`, import/export `io-dlg:1010`,
skill editor `skill-dlg:1063`, prompt `prompt-dlg:1101`; keys and tools are tabs
of the set, not dialogs. The chart SVG is `#chart:617`.

**The tool count of a row has two sources, the fresh one wins.** A probe of the
row's own server fills `st.probeTools` (`probeServer`, `POST
/api/servers/<name>/probe`, `web/app.js:2724`); without one, `toolCount()`
(`web/app.js:2711`) reads the catalog of a running set that holds the
server — `GET /api/sets/<id>/tools` (`tools.lock.json`), counted per `server`
and fetched once per set open by `ensureSetTools()` into `st.setTools`
(`web/app.js:2693`). A stopped set, and a server no catalog knows, keeps
`—`. The count is not part of the health answer, which is why the column has a
source of its own.

**The set header's TOOLS counter** (`#meta-tools`, painted by `renderHead`
`web/app.js:2830`) reads `st.calls.schema.tools` of `GET /api/calls`; while the history is paged and the
first page is not reloaded, the 5 s tick calls `refreshSchema()` (`web/app.js:3800`) — the same call with
`limit=1`, copying only `schema` — so the counter does not freeze (`web/app.js:6776`).

**The Skills tab is an inventory with an editor.** `loadSkills()`
(`web/app.js:5209`) reads `GET /api/sets/<id>/skills`, `renderSkills()`
(`web/app.js:5227`) paints six counters (`embedded`, `dir`, `server`,
`downstream`, `pending`, `approved`) and name, description, resources, size,
origin badge and status — a server-`skillsDir` row (`origin` `dir`) carries the
server name and a `sourceIgnored` badge when `SkillsPriority` makes it the
losing source, an invalid skill keeps its row with `error` under the badge; the
embedded `mcprig-usage` row shows `skills.mcprigUsageDesc` from the panel
dictionary (EN equals `SKILL.md`, RU translated) without changing the MCP
description —
and `saveSkills()` (`web/app.js:5444`) sends the whole `skills` block
(`enabled` plus the `dir` remembered from the last read, because the object
replaces the block) through `PUT /api/sets/<id>`. Embedded rows are read-only;
`set` rows get edit/delete through `openSkill`/`saveSkill`/`deleteSkill`
(`web/app.js:5512,5551,5598`), and the save button stays disabled until the
detail read succeeds. The downstream table is separate: copy/live origin and a
pending marker, approved one row at a time; `#skills-table` and
`#skills-lock-table` use `table-layout: fixed` with fixed percentage columns so
a long error or description wraps inside its cell. `approveSkill`/`approveAllSkills`
(`web/app.js:5415-5455`) always re-read `loadSkills().then(...)` and show a
non-empty `reloadError` from `POST …/skills/approve` in `#skills-err` via
`apiErrText`; transport/HTTP errors keep going to `.catch` with
`skills.approveFail` (the synchronous reload has a 10 s server budget; the panel
shows the scrubbed reason and the hint to reload/restart the set). The list is refreshed on every load
of the tab, not by the state tick. Demo data: `mock/skills.json` (`mockSkills`,
`web/app.js:1531`); `mockSend` also applies `POST …/skills/approve` one row or
`{all:true}` in memory.

**P6 UI state and honest errors.** `st` keeps `authMode` from `/api/state`; the
top bar shows `#logout` only for `password`/`proxy+password` and posts
`/api/logout` before going to `/login`. `keyProfile` survives language switches
(`fillKeyProfiles(set, reset)` keeps the selection and marks a vanished profile as
a disabled option; submit refuses until another is chosen), and unsaved Search
fields are saved/restored around `relang()` (cleared on save or set change).
`callsErr`/`kpiErr`/`st.st.err` keep history errors across language switches and
set changes: KPIs, Calls and Statistics render unavailable/loading/partial states
with `stats.unavailable`/`stats.partial`/`calls.unreachTitle`/`calls.partial`,
keep readable rows/numbers and show a real zero only after a complete read.
Import reloads the registry export (`loadIoRegistry`, export buttons disabled
while loading/failing); loaded-calls no-match keeps `calls.more`; Tools
distinguish `tools.emptyTitle` from `tools.noMatchTitle`; copy-key uses
`head.copyKey` ("Copy key prefix"); `applyTab(name, reveal)` scrolls the active
tab into view on routes/setTab. Statistics use `set=*` for all sets and
`s-set=id:all` for a legacy `all` set, while `s-set=all` still means all sets;
`mockStats` treats `q.set === '*'` as all sets.

**Rendering is manual DOM with keyed reconciliation.** `el()` builds nodes
(`web/app.js:1350`); `sync(box, items, key, make, fill)` keeps a
`Map` on the container, patches existing rows in place, inserts new ones, drops
the rest (`web/app.js:1461`). Render functions use it, so a 5 s tick does not
destroy scroll position, focus or an open menu. `renderCalls()` (`:4109`)
rebuilds rows manually with unique keys (`c.seq` or a field tuple plus
occurrence suffix), keeping open `.call-err.is-open` details, `aria-expanded`
and focus on the same cell; `renderHostCalls()` (`:3137`) keys include `c.seq`
or the row index so equal-looking calls do not collapse. The statistics chart
is drawn by hand as SVG (`renderSeries`, `web/app.js:4903`), recomputed on
resize (`web/app.js:6128`); its data are described by the hidden
`<p class="sr" id="chart-desc">` summary (`stats.chartDesc`) referenced via
`aria-describedby` (no `aria-label` override on the SVG).

**Startup flags sit on the Search tab.** `renderSearch` (`web/app.js:5084`)
paints `autostart` and `resume` from the set view next to `prewarm`,
`saveSearch` (`web/app.js:5127`) sends both in the same `PUT /api/sets/<id>`,
and the creation form `#addform` sends them on create (`web/app.js:6604-6605`).
Neither flag restarts a running set: they live in the registry and apply at the
next start. `resume` starts a set only when the manager's `lastState` is
`running`; that field never reaches the browser.

**i18n** is one `DICT` with `en`/`ru` (`web/app.js:20-1075`), `t()` with `{name}`
substitution (`web/app.js:1226-1232`), Russian plurals via `PLURAL`/`word()`
(`web/app.js:1205-1224`), static markup translated by walking `data-i18n*`
attributes (`applyStatic`, `web/app.js:1248-1262`), numbers and dates through
cached `Intl` formatters (`web/app.js:1234-1246`). `index.html` holds English
text plus keys. `relang()` (`web/app.js:5834`) re-applies static labels and
re-renders data including Tools (`fillToolsServers`/`renderTools`), Search
(`renderSearch`), the open server log and the Logs tab; after session expiry it
re-renders the expired screen instead.

**Themes: two independent axes.** `data-theme` is the look — `default` or
`win98`, rules for the second in `win98.css` — and `data-palette` is its colour
scheme. `theme.js` runs before first paint (`web/index.html:15`) and sets both
on `<html>`; it also migrates a pre-0.6.4 `mcprig.theme` value (`dark`,
`light`, `nord`, `gruvbox`, `mcprig`/`tokyo`, `solarized`, unknown) into
`theme=default` plus that palette, and remembers the last palette of each theme
(`web/theme.js:2-57`). `theme.js` publishes the single table
`window.MCPRIG_THEMES = { key, pkey, alias, schemes, first, schemeKey, labels }`
(`web/theme.js:33-36`); `app.js` reads it instead of keeping local copies
(`var THEMES = window.MCPRIG_THEMES || {}`, `web/app.js:6148`) for the menu,
scheme keys, fallbacks and i18n label keys. `index.html` keeps only an empty
`#theme-menu` role=menu container (`web/index.html:91`); `buildThemeMenu()`
(`web/app.js:6191`) generates every `role=menuitemradio` button, its swatch
(`.sw`, CSS-coloured by `data-palette-opt`/`data-theme-opt`), `.menu-check` and
`data-family` group from `MCPRIG_THEMES.schemes` and `MCPRIG_THEMES.labels`
(EN/RU names via DICT). Schemes in `themes.css`: dark on `:root`, then
`html[data-palette="light"|"nord"|"gruvbox"]` (`web/themes.css:46,77,109`), and
the four Win98 ones (`w98`, `w98-cool`, `w98-warm`, `w98-hc`,
`web/themes.css:145,184,223,265`) which add the bevel tokens
`--w98-face/hi/lo/dk/field/sel/title`; `w98-hc` paints them black, white and
yellow and swaps the select arrow to a light one (`web/win98.css:435-437`).
The menu flips either axis and stores both (`web/app.js:6254-6285`);
`ArrowUp`/`ArrowDown` walk the visible items and
`Escape` closes the menu and returns focus to `#theme-btn`
(`closeThemeMenu` at `:6248`).
`prefers-contrast: more` thickens bevels to 3 px in any scheme
(`web/win98.css:444-448`).

**Accessibility: skip-link, 44 px touch targets, off-canvas rail.** The skip-link
`<a class="skip" href="#content">` (`web/index.html:17`, `web/app.css:88-94`)
is focusable above the viewport and slides in on `:focus`; its click handler
prevents the hash navigation and moves focus to `main#content`, keeping the
SPA route (`web/app.js:5947-5953`). Touch targets are 44 px in the default theme
(`web/app.css:150-152,460-462`); in Win98 the compact desktop controls stay
21–24 px, but at `max-width: 1024px` or pointer coarse the scheme lifts
interactive targets to 44 px (`web/win98.css:454-466`).
On narrow screens the rail is an off-canvas drawer: when closed at
`max-width: 859px` it gets `inert` and `aria-hidden` (`syncRailInert`), an open
rail traps Tab/Shift+Tab and Escape or the backdrop closes it returning focus to
`#rail-open`; above 859 px the rail stays visible and is never inert, and the
mobile `#rail-toggle` is hidden and a no-op. `#add-toggle` keeps
`aria-expanded` in sync with `#addform` (`setAddOpen`), `#copy` is disabled
without a URL and named by its visible text (no conflicting `aria-label`),
`.set-item` names match its visible `name :port · state`, `#key-copy` switches
to `head.noKey` without a key, Search validation focuses the field and sets
`aria-invalid`, and create/save forms guard `st.busy` against a double POST.

**Revoked keys and legacy copy fallback.** A revoked `.keyitem[data-revoked="true"]`
keeps full-opacity text and uses a dashed border with a struck-through name
(`web/app.css:759-763`, `web/win98.css:385`) instead of `opacity`; `copyText()`
falls back to `legacyCopy()` — a temporary off-screen `textarea.copy-sink` plus
`document.execCommand('copy')`, restoring focus and selection and returning the
command result — when the Clipboard API is unavailable or rejects
(`web/app.js:6308-6375`, `web/app.css:82-86`).

**API layer.** `get()` (`web/app.js:1605-1642`): `fetch` with
`credentials: 'same-origin'`, `Accept: application/json`; `404` becomes `null`,
a `401` or a body with `login: true` throws `sessionErr()`, any other non-ok
throws `t('err.http', {status, path})`, a network failure throws `err.offline`.
`send()` (`web/app.js:1646`) posts JSON, sends `{}` for an empty POST,
treats `401` or `login: true` as `sessionErr()`, reads `data.error` on failure
and calls `fail()` unless `quiet`. `sessionErr()` calls `expireSession()`
(`web/app.js:2223`), which stops the timers, closes dialogs, clears inputs and
old data/rail/statusbar, and replaces `#content` with `#session-expired` and a
link to `/login`; `fail()` (`web/app.js:2281`) suppresses errors once expired,
and `route()`, renderers, loaders and `relang()` guard on `st.expired`. There is
no CSRF token in JS: CSRF is checked server-side from `Origin`/`Sec-Fetch-Site`
plus a JSON-only body rule (`internal/manager/api.go:950,999`), the session is an
`HttpOnly`, `SameSite=Lax` cookie `mcp_session` (`internal/manager/auth.go:667-676`).

**Demo mode.** `?mock=1` sets `MOCK` (`web/app.js:13`); `mockName()` maps a path
to a JSON file (`web/app.js:1508`), `mockSend` mutates an in-memory copy,
`mockStats` recomputes slices from call rows so filters match the daemon
(`web/app.js:2108`). `mockCallsPage` (`web/app.js:1575`)
mirrors the live call cursor: `limit`, `before`, and `before_seq` when two rows
share a timestamp — the same pair `loadMoreCalls` (`web/app.js:3814`) sends.
`mockServersOut`/`mockServer`/`mockServerErr` (`web/app.js:1714,1722,1675`)
mask `oauth.clientSecret` as `***` and validate the OAuth shape like the daemon.

**Search on the Tools tab.** `#tools-q` (`web/index.html:440`) filters
`renderTools()` (`web/app.js:4520`) by tool or server name, case-insensitively,
combined with the **Server** filter; `openTools()` (`web/app.js:4567`) sets the
server filter and resets the query.

- **R4 UI (2026-12-31).** `st.keyProfileMissing` (`web/app.js:1332`) survives
  `profiles: []` and language switches: `fillKeyProfiles` keeps the vanished
  profile as a disabled option with `#keys-warn` and blocks POST until an
  explicit no-profile/other choice or reset. Host/Calls keep `callsErr`/
  `callsUnreachable`/`callsErrors` separate from KPI errors (`renderHostCalls`
  `web/app.js:3273`), `loadCalls`/`loadMoreCalls` (`:3936,3981`) merge
  `errors`/`unreachable` across pages and keep the button on bad/empty pages.
  `logout` (`:7200`) calls `expireSession` (`:2262`) before
  `location.replace('/login')` and clears DOM/state/issued key/export data;
  `invalidateIoRegistry` (`:4156`) and sequence checks drop stale export
  responses after import. `statsSetParam` (`:4874`) sends `set=*` for aggregate
  and `set=id:all` for a legacy set; facet cache keys use the canonical
  selector.

## Flow

1. `theme.js` sets theme and `lang`; deferred `app.js` then boots: restores
   rail preference and URL filter query, removes legacy `mcprig.stats.*` keys,
   builds the theme menu from `window.MCPRIG_THEMES`, `applyStatic`, title,
   rail, `applyThemeMenu`, normalizes period (`setPeriod` before `applyPage`),
   page, tab, `loadState` (`web/app.js:6747-6788`).
2. `loadState()` (`web/app.js:2299`) = `GET /api/state` → `st.sets`,
   `st.servers`, `st.version`; renders chrome, rail, registry, filters; picks the
   URL's set or the first one (stale answers dropped by `stateSeq`), and
   `select()` (`web/app.js:2749`) fires `loadHealth`, `loadCalls`, `loadLog`,
   `loadTools`.
3. Authorization is outside the SPA: unauthenticated `GET /` redirects to
   `/login`, `POST /api/login` sets the cookie
   (`internal/manager/api.go:647-649,774`; `auth.go:667-676`).
4. Polling: `every(ms, fn)` with `document.hidden` and `st.expired` guards
   (`web/app.js:6745`); state 5 s, health + calls 5 s (skipped while a second
   calls page is open), set log 10 s while running and only on the logs tab,
   `/api/stats` 15 s on the statistics tab with `refreshHost()` on the host page,
   `/api/env` 30 s only when the Variables page is shown (`web/app.js:6771-6787`);
   health also has a 15 s server-side cache (`internal/manager/health.go:24`).
5. Operator action: `act()` (`web/app.js:5704`) disables the button, `POST`s
   `/api/sets/<id>/{start,stop,restart}` (route `internal/manager/api.go:802`)
   and restores the label. The POST body
   is not authoritative — callers re-read `loadState()`/`loadHealth()` and the
   `render*` functions paint the new truth from `st`.
6. Dialogs write and then re-read: keys — issue `POST …/keys`
   (`web/app.js:6647`), sign `PATCH …/keys/<id>` with `{label}`
   (`:5820`; it leaves `st.busy` alone so the host tick cannot swallow the
   save), revoke `DELETE` (`:6690`), with `restartError`/`reloadError` as an
   inline warning; server editor `POST /api/servers` / `PUT /api/servers/<name>`
   prints a backend refusal in the form (`srvErr`, `web/app.js:3419`); OAuth —
   `startAuth` (`web/app.js:3389`) opens the dialog and calls
   `startAuthRequest` (`web/app.js:3373`), which posts
   `…/servers/<n>/authorize`; a rejected POST (5xx/network) shows the error in
   `#auth-note` and `#errbar` and retries after 3 s while the dialog stays open
   (`scripts/acceptance/gui-phase4.cjs` scenario O3); the calls table is wrapped
   in `.table-scroll` (`web/index.html:599`) with `overflow-x: auto`
   (`web/app.css:502`), covered by scenario Z4 at 768 px RU dark/light; `pollAuth` reads
   `…/authorize/status` every 1.5 s (3 s after a network error) until the flow
   leaves `pending` (`web/app.js:3360-3371`).
7. Results reach the DOM only through the render functions, all reading `st`:
   `renderRail:2446`, `renderSetServers:2521`, `renderHead:2830`,
   `renderCalls:4109`, `renderLog:4343`, `renderServers:3205`,
   `renderStats:4732`.
8. A read failure is shown, not swallowed: `loadLog` puts `data.error` into
   `#log-err` under `t('log.fail')` (`web/app.js:4323`), `loadSrvLog` says
   "gone" when the panel answers `404` (`data === null`) and otherwise prints the
   reason (`web/app.js:4406`), and `refreshHost` keeps `null` for a failed
   set, so the host tiles show a dash instead of zero (`web/app.js:2985`,
   `tileWord` at `:2930`).

## Integration

`web.FS()` (`web/embed.go:16`) wraps `//go:embed index.html app.css themes.css
win98.css app.js theme.js favicon.svg mock/*.json` (`web/embed.go:10`), demo data included.
`internal/manager` takes it once (`panelFS`, `internal/manager/panel.go:16`) and
`servePanel` (`panel.go:28-59`) answers `GET`/`HEAD` only, flat file names or a
`mock/` prefix (`panel.go:36`), whitelisted extensions (`panel.go:18-24`),
`text/html` with the strict CSP (`panel.go:13-14,50`), `Cache-Control: no-cache`;
it runs from `ServeHTTP` after the host and auth checks
(`internal/manager/api.go:632`).

The API is a regex route table (`buildRoutes`, `internal/manager/api.go:809-871`,
dispatched by `serveRoute` `:874`). Endpoints the UI actually calls: `/api/state`,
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

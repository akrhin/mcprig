# web/

## Responsibility

The panel's whole front end, carried inside the binary and served from memory: a
single-page dashboard for the registry (servers, sets, keys, variables, call
history) with no build step, no framework and no dependencies
(`web/app.js:1-9`). `web/embed.go` is the only Go file here; it exists so the
panel runs from one executable (`web/embed.go:1-3`).

Files: `index.html` (1172 lines, markup and dialog skeletons, the `titlebar`
strip of the Win98 theme included), `app.js` (5996, all behaviour),
`app.css` (1106, layout/components, colour only via tokens,
`web/app.css:1-8`), `themes.css` (302, colour schemes of both themes, the bevel
tokens of the four Win98 schemes included), `win98.css` (459, the Win98 look,
every rule under `html[data-theme="win98"]`, `prefers-contrast: more`
included), `theme.js` (42, pre-paint theme, palette and language),
`favicon.svg`, `mock/*.json` (demo data).

## Design

**No framework, one closure, one state object.** `app.js` is an IIFE with
`'use strict'` (`web/app.js:10-11`); everything lives in the `st` literal
(`web/app.js:1269-1310`) — sets, servers, selected set id, health, calls, KPI,
stats filters, dialog state, keys/calls pagination guards. Persisted browser
state is `mcprig.theme`, `mcprig.palette`, `mcprig.palette.win98`,
`mcprig.lang`, `mcprig.rail` and the statistics filters
`mcprig.stats.{server,tool,client}` (`web/app.js:1302-1303,5445-5447`).

**Screens.** The address is the state: `pageOf()` maps the hash to a page
(`#/` host, `#/sets`, `#/stats/<period>`, `#/set/<id>[/<tab>]`, `#/servers`,
`#/vars`, `web/app.js:1244`), `routeOf()` adds the set and its tab
(`:1255`, unknown tab to overview, `#/sets` with no set is the list),
`applyPage()` shows one page and repaints the page nav (`:2221`). On load the
address is read once into the initial state (`routeOf()` at `:1268`), so the first
`loadState()` renders that set (`st.boot`); afterwards `route()` follows every
`hashchange` (`:5494`).
`setTab()` pushes `#/set/<id>/<tab>` (`:4576`), `select()` pushes the set
address and opens the set page on an explicit choice (rail click, create,
delete of the open set) even from the host overview (`:2541`);
`setHash()` builds it (`:2596`), `setTitle()` names the page (`:2601`).
The set list at `#/sets` is `renderSetsList()` (`:2188`), the host overview
`refreshHost()`/`renderHostCalls()` (`:2760`, `:2908`). Set head `#phead`,
tabs `#tabs` with eight buttons (`web/index.html:315,316-323`) and the panels
`#tab-overview|#tab-servers|#tab-keys|#tab-tools|#tab-search|#tab-skills|#tab-calls|#tab-logs`
(`web/index.html:326,358,393,427,455,527,584,620`), rail `#rail` (`web/index.html:30-60`),
statusbar `web/index.html:829-836`. Pages: host `#page-host:192`, sets
`#page-sets:252`, statistics `#page-stats:634`, all servers `#page-servers:772`,
variables `#page-vars:798`. Five `<dialog>`s: server editor `srv-dlg:842`, server
log `srvlog-dlg:967`, OAuth `auth-dlg:990`, import/export `io-dlg:1015`, prompt
`prompt-dlg:1106`; keys and tools are tabs of the set, not dialogs.

**The tool count of a row has two sources, the fresh one wins.** A probe of the
row's own server fills `st.probeTools` (`probeServer`, `POST
/api/servers/<name>/probe`, `web/app.js:2516`); without one, `toolCount()`
(`web/app.js:2503`) reads the catalog of a running set that holds the
server — `GET /api/sets/<id>/tools` (`tools.lock.json`), counted per `server`
and fetched once per set open by `ensureSetTools()` into `st.setTools`
(`web/app.js:2485`). A stopped set, and a server no catalog knows, keeps
`—`. The count is not part of the health answer, which is why the column has a
source of its own.

**The set header's TOOLS counter** (`#meta-tools`, painted by `renderHead`
`web/app.js:2611`) reads `st.calls.schema.tools` of `GET /api/calls`; while the history is paged and the
first page is not reloaded, the 5 s tick calls `refreshSchema()` (`web/app.js:3477`) — the same call with
`limit=1`, copying only `schema` — so the counter does not freeze (`web/app.js:5984`).

**The Skills tab is an inventory with an editor.** `loadSkills()`
(`web/app.js:4732`) reads `GET /api/sets/<id>/skills`, `renderSkills()`
(`web/app.js:4749`) paints six counters (`embedded`, `dir`, `server`,
`downstream`, `pending`, `approved`) and name, description, resources, size,
origin badge and status — a server-`skillsDir` row (`origin` `dir`) carries the
server name and a `sourceIgnored` badge when `SkillsPriority` makes it the
losing source, an invalid skill keeps its row with `error` under the badge —
and `saveSkills()` (`web/app.js:4964`) sends the whole `skills` block
(`enabled` plus the `dir` remembered from the last read, because the object
replaces the block) through `PUT /api/sets/<id>`. Embedded rows are read-only;
`set` rows get edit/delete through `openSkill`/`saveSkill`/`deleteSkill`
(`web/app.js:5032,5071,5118`), and the save button stays disabled until the
detail read succeeds. The downstream table is separate: copy/live origin and a
pending marker, approved one row at a time. The list is refreshed on every load
of the tab, not by the state tick. Demo data: `mock/skills.json` (`mockSkills`,
`web/app.js:1476`).

**Rendering is manual DOM with keyed reconciliation.** `el()` builds nodes
(`web/app.js:1314`); `sync(box, items, key, make, fill)` keeps a
`Map` on the container, patches existing rows in place, inserts new ones, drops
the rest (`web/app.js:1425`). Every render function goes through it, so a 5 s
tick does not destroy scroll position, focus or an open menu. The statistics
chart is drawn by hand as SVG (`web/app.js:4462`), recomputed on resize
(`web/app.js:5497-5503`).

**Startup flags sit on the Search tab.** `renderSearch` (`web/app.js:4611`)
paints `autostart` and `resume` from the set view next to `prewarm`,
`saveSearch` (`web/app.js:4652`) sends both in the same `PUT /api/sets/<id>`,
and the creation form `#addform` sends them on create (`web/app.js:5823`).
Neither flag restarts a running set: they live in the registry and apply at the
next start. `resume` starts a set only when the manager's `lastState` is
`running`; that field never reaches the browser.

**i18n** is one `DICT` with `en`/`ru` (`web/app.js:20-995`), `t()` with `{name}`
substitution (`web/app.js:1198-1204`), Russian plurals via `PLURAL`/`word()`
(`web/app.js:1177-1189`), static markup translated by walking `data-i18n*`
attributes (`web/app.js:1222-1234`), numbers and dates through cached `Intl`
formatters (`web/app.js:1206-1219`). `index.html` holds English text plus keys.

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
The menu flips either axis and stores both (`web/app.js:5569-5594`).
`prefers-contrast: more` thickens bevels to 3 px in any scheme
(`web/win98.css:439-443`).

**API layer.** `get()` (`web/app.js:1550-1583`): `fetch` with
`credentials: 'same-origin'`, `Accept: application/json`; `404` becomes `null`,
any other non-ok throws `t('err.http', {status, path})`, a network failure throws
`err.offline`. `send()` (`web/app.js:1584-1600`) posts JSON, sends `{}` for an
empty POST, reads `data.error` on failure and calls `fail()` unless `quiet`.
There is no 401 branch and no CSRF token in JS: an expired session arrives as a
plain `HTTP 401` error line, while the server redirects navigations to `/login`
(`internal/manager/api.go:490-495`); CSRF is checked server-side from
`Origin`/`Sec-Fetch-Site` plus a JSON-only body rule
(`internal/manager/api.go:762-815`), the session is an `HttpOnly`,
`SameSite=Lax` cookie `mcp_session` (`internal/manager/auth.go:496-505`).

**Demo mode.** `?mock=1` sets `MOCK` (`web/app.js:13`); `mockName()` maps a path
to a JSON file (`web/app.js:1453`), `mockSend` mutates an in-memory copy,
`mockStats` recomputes slices from call rows so filters match the daemon
(`web/app.js:1651`, `:1982`). `mockCallsPage` (`web/app.js:1520`)
mirrors the live call cursor: `limit`, `before`, and `before_seq` when two rows
share a timestamp — the same pair `loadMoreCalls` (`web/app.js:3490`) sends.

## Flow

1. `theme.js` sets theme and `lang`; deferred `app.js` then boots: `applyStatic`,
   title, rail, theme menu, page, tab, period, `loadState`
   (`web/app.js:5966-5978`).
2. `loadState()` = `GET /api/state` → `st.sets`, `st.servers`, `st.version`;
   renders chrome, rail, registry, filters; picks the URL's set or the first one
   (`web/app.js:2100`, stale answers dropped by `stateSeq`), and `select()` fires `loadHealth`, `loadCalls`,
   `loadLog`, `loadTools` (`web/app.js:2541`).
3. Authorization is outside the SPA: unauthenticated `GET /` redirects to
   `/login`, `POST /api/login` sets the cookie (`internal/manager/api.go:457-470`,
   `:490-495`).
4. Polling: `every(ms, fn)` with `document.hidden` guard (`web/app.js:5964`);
   state 5 s, health + calls 5 s (skipped while a second calls page is open), set
   log 10 s while running and only on the logs tab, `/api/stats` 15 s on the
   statistics tab with `refreshHost()` on the host page, `/api/env`
   30 s (`web/app.js:5979-5997`); health also has a 15 s server-side cache
   (`internal/manager/health.go:21-22`).
5. Operator action: `act()` disables the button, `POST`s
   `/api/sets/<id>/{start,stop,restart}` and restores the label
   (`web/app.js:5185`, route `internal/manager/api.go:674`). The POST body
   is not authoritative — callers re-read `loadState()`/`loadHealth()` and the
   `render*` functions paint the new truth from `st`.
6. Dialogs write and then re-read: keys — issue `POST …/keys` (`:5874`), sign
   `PATCH …/keys/<id>` with `{label}` (`:5297`; it leaves `st.busy` alone so
   the host tick cannot swallow the save), revoke `DELETE` (`:5912`), with
   `restartError`/`reloadError` as an inline warning; server editor
   `POST /api/servers` / `PUT /api/servers/<name>` prints a backend refusal in
   the form (`web/app.js:3309`); OAuth — `startAuth` posts
   `…/servers/<n>/authorize`, `pollAuth` reads `…/authorize/status` every 1.5 s
   (3 s after a network error) until the flow leaves `pending` (`web/app.js:3110`).
7. Results reach the DOM only through the render functions, all reading `st`:
   `renderRail:2241`, `renderSetServers:2314`, `renderHead:2611`,
   `renderCalls:3781`, `renderLog:3969`, `renderServers:2964`,
   `renderStats:4319`.
8. A read failure is shown, not swallowed: `loadLog` puts `data.error` into
   `#log-err` under `t('log.fail')` (`web/app.js:3958`), `loadSrvLog` says
   "gone" when the panel answers `404` (`data === null`) and otherwise prints the
   reason (`:4030`), and `refreshHost` keeps `null` for a failed set, so the
   host tiles show a dash instead of zero (`web/app.js:2760`,
   `tileWord` at `:2706`).

## Integration

`web.FS()` (`web/embed.go:16`) wraps `//go:embed index.html app.css themes.css
win98.css app.js theme.js favicon.svg mock/*.json` (`web/embed.go:10`), demo data included.
`internal/manager` takes it once (`panelFS`, `internal/manager/panel.go:16`) and
`servePanel` (`panel.go:28-57`) answers `GET`/`HEAD` only, flat file names or a
`mock/` prefix (`panel.go:36`), whitelisted extensions (`panel.go:18-24`),
`text/html` with the strict CSP (`panel.go:13-14,50`), `Cache-Control: no-cache`;
it runs from `ServeHTTP` after the host and auth checks
(`internal/manager/api.go:476`).

The API is a regex route table (`internal/manager/api.go:619-681`, dispatched by
`serveRoute` `:684`). Endpoints the UI actually calls: `/api/state`,
`/api/sets[/<id>]`, `/api/sets/<id>/{start,stop,restart,servers,keys,
keys/<key>,logs,tools,tools/approve,skills,prompt,servers/<n>/authorize,
servers/<n>/authorize/status,servers/<n>/logs}`, `/api/servers[/<name>]`,
`/api/servers/<name>/probe`, `/api/calls?set&limit&before`, `/api/stats?set&period
&bucket&server&tool&client`, `/api/env[/<NAME>]`, `/api/import`,
`/api/export[/registry]`. Unused by the panel: `/api/browse*` (`api.go:635-639`),
`/api/sets/<id>/reload`, `GET /api/sets` and `GET /api/sets/<id>/keys` (keys come
inside `setView` of `/api/state`).

`mock/*.json` feeds `?mock=1`: `state`, `env`, `calls`, `logs`, `tools`,
`stats-{today,7d,30d,archive}`, and one health file per set id —
`set-<id>-servers.json` for demo, dev, lab, main, ops (`web/app.js:1458`),
plus `skills` for the set's tab.
The demo is documented in `docs/en/panel.md:60-76`.

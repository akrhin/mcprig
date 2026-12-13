# web/

## Responsibility

The panel's whole front end, carried inside the binary and served from memory: a
single-page dashboard for the registry (servers, sets, keys, variables, call
history) with no build step, no framework and no dependencies
(`web/app.js:1-9`). `web/embed.go` is the only Go file here; it exists so the
panel runs from one executable (`web/embed.go:1-3`).

Files: `index.html` (1188 lines, markup and dialog skeletons, the `titlebar`
strip of the Win98 theme included), `app.js` (6256, all behaviour),
`app.css` (1151, layout/components, colour only via tokens,
`web/app.css:1-8`), `themes.css` (302, colour schemes of both themes, the bevel
tokens of the four Win98 schemes included), `win98.css` (459, the Win98 look,
every rule under `html[data-theme="win98"]`, `prefers-contrast: more`
included), `theme.js` (42, pre-paint theme, palette and language),
`favicon.svg`, `mock/*.json` (demo data).

## Design

**No framework, one closure, one state object.** `app.js` is an IIFE with
`'use strict'` (`web/app.js:10-11`); everything lives in the `st` literal
(`web/app.js:1301-1347`) — sets, servers, selected set id, health, calls, KPI,
stats filters, dialog state, keys/calls pagination guards. Persisted browser
state is `mcprig.theme`, `mcprig.palette`, `mcprig.palette.win98`,
`mcprig.lang`, `mcprig.rail` and the statistics filters
`mcprig.stats.{server,tool,client}` (`web/app.js:1339-1340,5699-5701`).

**Screens.** The address is the state: `pageOf()` maps the hash to a page
(`#/` host, `#/sets`, `#/stats/<period>`, `#/set/<id>[/<tab>]`, `#/servers`,
`#/vars`, `web/app.js:1276`), `routeOf()` adds the set and its tab
(`:1287`, unknown tab to overview, `#/sets` with no set is the list),
`applyPage()` shows one page and repaints the page nav (`:2475`). On load the
address is read once into the initial state (`routeOf()` at `:1300`), so the first
`loadState()` renders that set (`st.boot`); afterwards `route()` follows every
`hashchange` (`:5748`).
`setTab()` pushes `#/set/<id>/<tab>` (`:4830`), `select()` pushes the set
address and opens the set page on an explicit choice (rail click, create,
delete of the open set) even from the host overview (`:2795`);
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

**Startup flags sit on the Search tab.** `renderSearch` (`web/app.js:4865`)
paints `autostart` and `resume` from the set view next to `prewarm`,
`saveSearch` (`web/app.js:4652`) sends both in the same `PUT /api/sets/<id>`,
and the creation form `#addform` sends them on create (`web/app.js:5823`).
Neither flag restarts a running set: they live in the registry and apply at the
next start. `resume` starts a set only when the manager's `lastState` is
`running`; that field never reaches the browser.

**i18n** is one `DICT` with `en`/`ru` (`web/app.js:20-1228`), `t()` with `{name}`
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

**API layer.** `get()` (`web/app.js:1597-1630`): `fetch` with
`credentials: 'same-origin'`, `Accept: application/json`; `404` becomes `null`,
any other non-ok throws `t('err.http', {status, path})`, a network failure throws
`err.offline`. `send()` (`web/app.js:1634-1650`) posts JSON, sends `{}` for an
empty POST, reads `data.error` on failure and calls `fail()` unless `quiet`.
There is no 401 branch and no CSRF token in JS: an expired session arrives as a
plain `HTTP 401` error line, while the server redirects navigations to `/login`
(`internal/manager/api.go:490-495`); CSRF is checked server-side from
`Origin`/`Sec-Fetch-Site` plus a JSON-only body rule
(`internal/manager/api.go:760-811`), the session is an `HttpOnly`,
`SameSite=Lax` cookie `mcp_session` (`internal/manager/auth.go:496-505`).

**Self-update lives in the status bar, next to the version it changes.**
`#f-version` already showed the release, so the block is a sibling cluster
`#upd` placed before it inside `.statusbar .right` (`web/index.html:836-850`):
a hidden badge (`#upd-badge`: `t('upd.available')` + the `latest` number in
`.mono`), a pulsing dot and a `role="status"` note for everything in flight or
failed, and two `btn-xs` buttons — `#upd-apply` (hidden until an update is actually
available) and `#upd-check`, whose label is an inner span so `applyStatic` can
translate it without eating the inline arrow `svg` (`data-i18n-title`/`-aria`
keep the button named when the text is hidden on phones). `.right` became a `div`
for this block: `win98.css:391-400` frames `.right > span` with `nowrap` and
`overflow: hidden`, which would clip the cluster. Styles are one section of tokens
(`web/app.css:843-873`: badge pill on `--accent-soft`, `upd-pop` on arrival,
`pulse` dot, `--err`/`--ok` notes, `upd-spin` while `aria-busy`); on the phone the
row wraps and `renderUpdate` sets `.upd-wide` to give badge or note a full line
(`web/app.css:1035-1050`), since `:has` is used nowhere in the CSS and the
150 px cluster cannot share 360 px with the version tail.
State is `st.upd` (`web/app.js:1309`), painted by `renderUpdate`
(`web/app.js:2262-2290`) from inside `renderChrome` — that is what makes
`relang()` translate the note and keeps the badge in step with `st.version`.
`GET /api/update` is read once at boot by `loadUpdate(manual)`
(`web/app.js:2336`), silent on failure because an older build has no such
endpoint; `checkUpdate` posts `…/check` and, when the POST itself fails, falls
back to a manual `loadUpdate` so a missing endpoint reads as "this build does not
answer about updates" instead of `HTTP 404` (`web/app.js:2350-2368`). `applyUpdate`
confirms in words (`t('upd.confirm')`), posts `…/apply` and then *polls*, because
the process re-execs and the response may never arrive: `pollUpdate` asks
`/api/update` every 2 s for 30 tries, accepts `current === target` (or any change
from `st.upd.from`), ends on `error`, and with no answer at all reloads the page —
which is also how a dropped session (401 / network) recovers (`web/app.js:2388-2419`).
`updDone` moves `st.version` and calls `loadState()`, since the sets restarted with
the panel. A failed check clears the stored answer before showing the reason
(`updFail`), so a stale `available: true` can never survive an error. `?mock=1`
answers both endpoints from `mockUpdate` (`web/app.js:1492-1500`) and applies by
moving `current` to `latest`.

## Flow

1. `theme.js` sets theme and `lang`; deferred `app.js` then boots: `applyStatic`,
   title, rail, theme menu, page, tab, period, `loadState`
   (`web/app.js:6221-6236`).
2. `loadState()` = `GET /api/state` → `st.sets`, `st.servers`, `st.version`;
   renders chrome, rail, registry, filters; picks the URL's set or the first one
   (`web/app.js:2163`, stale answers dropped by `stateSeq`), and `select()` fires `loadHealth`, `loadCalls`,
   `loadLog`, `loadTools` (`web/app.js:2541`).
3. Authorization is outside the SPA: unauthenticated `GET /` redirects to
   `/login`, `POST /api/login` sets the cookie (`internal/manager/api.go:457-470`,
   `:490-495`).
4. Polling: `every(ms, fn)` with `document.hidden` guard (`web/app.js:6218`);
   state 5 s, health + calls 5 s (skipped while a second calls page is open), set
   log 10 s while running and only on the logs tab, `/api/stats` 15 s on the
   statistics tab with `refreshHost()` on the host page, `/api/env`
   30 s (`web/app.js:6238-6256`); health also has a 15 s server-side cache
   (`internal/manager/health.go:21-22`).
5. Operator action: `act()` disables the button, `POST`s
   `/api/sets/<id>/{start,stop,restart}` and restores the label
   (`web/app.js:5439`, route `internal/manager/api.go:674`). The POST body
   is not authoritative — callers re-read `loadState()`/`loadHealth()` and the
   `render*` functions paint the new truth from `st`.
6. Dialogs write and then re-read: keys — issue `POST …/keys` (`:6128`), sign
   `PATCH …/keys/<id>` with `{label}` (`:5551`; it leaves `st.busy` alone so
   the host tick cannot swallow the save), revoke `DELETE` (`:6166`), with
   `restartError`/`reloadError` as an inline warning; server editor
   `POST /api/servers` / `PUT /api/servers/<name>` prints a backend refusal in
   the form (`web/app.js:3573`); OAuth — `startAuth` posts
   `…/servers/<n>/authorize`, `pollAuth` reads `…/authorize/status` every 1.5 s
   (3 s after a network error) until the flow leaves `pending` (`web/app.js:3377`).
7. Results reach the DOM only through the render functions, all reading `st`:
   `renderRail:2495`, `renderSetServers:2568`, `renderHead:2865`,
   `renderCalls:4035`, `renderLog:4223`, `renderServers:3218`,
   `renderStats:4573`.
8. A read failure is shown, not swallowed: `loadLog` puts `data.error` into
   `#log-err` under `t('log.fail')` (`web/app.js:4211`), `loadSrvLog` says
   "gone" when the panel answers `404` (`data === null`) and otherwise prints the
   reason (`:4283`), and `refreshHost` keeps `null` for a failed set, so the
   host tiles show a dash instead of zero (`web/app.js:3014`,
   `tileWord` at `:2960`).

## Integration

`web.FS()` (`web/embed.go:16`) wraps `//go:embed index.html app.css themes.css
win98.css app.js theme.js favicon.svg mock/*.json` (`web/embed.go:10`), demo data included.
`internal/manager` takes it once (`panelFS`, `internal/manager/panel.go:16`) and
`servePanel` (`panel.go:28-57`) answers `GET`/`HEAD` only, flat file names or a
`mock/` prefix (`panel.go:36`), whitelisted extensions (`panel.go:18-24`),
`text/html` with the strict CSP (`panel.go:13-14,50`), `Cache-Control: no-cache`;
it runs from `ServeHTTP` after the host and auth checks
(`internal/manager/api.go:476`).

The API is a regex route table (`internal/manager/api.go:617-679`, dispatched by
`serveRoute` `:684`). Endpoints the UI actually calls: `/api/state`,
`/api/sets[/<id>]`, `/api/sets/<id>/{start,stop,restart,servers,keys,
keys/<key>,logs,tools,tools/approve,skills,prompt,servers/<n>/authorize,
servers/<n>/authorize/status,servers/<n>/logs}`, `/api/servers[/<name>]`,
`/api/servers/<name>/probe`, `/api/calls?set&limit&before`, `/api/stats?set&period
&bucket&server&tool&client`, `/api/env[/<NAME>]`, `/api/import`,
`/api/export[/registry]`. Unused by the panel: `/api/browse*` (`api.go:635-639`),
`/api/sets/<id>/reload`, `GET /api/sets` and `GET /api/sets/<id>/keys` (keys come
inside `setView` of `/api/state`).

`mock/*.json` feeds `?mock=1`: `state`, `env`, `calls`, `logs`, `tools`, and one
health file per set id — `set-<id>-servers.json` for demo, dev, lab, main, ops
(`web/app.js:1505`), plus `skills` for the set's tab.
The demo is documented in `docs/en/panel.md:60-76`.

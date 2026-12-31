/*
  mcprig — панель. Vanilla JS, без зависимостей.
  Данные: /api/state и /api/calls выбранного набора — 5 с, health — 5 с,
  /api/stats — 15 с (пока открыта вкладка), лог — по кнопке и 10 с, /api/env — 30 с;
  скрытая вкладка не опрашивается, листаемую историю вызовов опрос не перезаписывает.
  Каркас: три региона со своим скроллом (рельс, основная область, панель деталей),
  поэтому страница не растягивается и горизонтальной прокрутки у окна нет.
  ?mock=1 — единственная отладочная ветка: те же URL читаются из web/mock/*.json.
*/
(function () {
  'use strict';

  var MOCK = new URLSearchParams(location.search).get('mock') === '1';
  var $ = function (id) { return document.getElementById(id); };

  /* ---------- язык ----------
     Все пользовательские строки — в DICT: английский по умолчанию, русский
     переключателем в шапке. Выбор живёт в localStorage, <html lang> следует за ним. */

  var DICT = {
    en: {
      'title.panel': 'mcprig',
      'title.set': 'mcprig — set {name}',
      'a11y.skip': 'Skip to content',
      'top.lang': 'Language',
      'top.logout': 'Logout',
      'top.theme': 'Appearance',
      'theme.group': 'Theme',
      'theme.scheme': 'Color scheme',
      'theme.scheme98': 'Windows 98 scheme',
      'theme.default': 'Default',
      'theme.win98': 'Windows 98',
      'pal.dark': 'Dark',
      'pal.light': 'Light',
      'pal.nord': 'Nord',
      'pal.gruvbox': 'Gruvbox',
      'pal.w98': 'Classic',
      'pal.w98cool': 'Slate',
      'pal.w98warm': 'Wheat',
      'pal.w98hc': 'High contrast',
      'top.updatedLabel': 'updated',
      'rail.title': 'Sets',
      'rail.open': 'Open the set list',
      'rail.collapse': 'Collapse the set list',
      'rail.expand': 'Expand the set list',
      'rail.empty': 'no sets',
      'rail.add': 'New set',
      'rail.name': 'name',
      'rail.port': 'port',
      'rail.create': 'create',
      'rail.sum': '{n} {setsW} · {r} running',
      'common.cancel': 'cancel',
      'common.save': 'save',
      'common.close': 'close',
      'common.done': 'done',
      'empty.title': 'No sets yet',
      'empty.p': 'A set is one MCP endpoint with its own port, servers and keys.',
      'empty.add': 'Create the first set',
      'head.endpoint': 'Endpoint',
      'head.copy': 'copy',
      'head.copied': 'copied',
      'head.copyFail': 'failed',
      'head.key': 'Key',
      'head.keyOpen': 'set is open',
      'head.copyKey': 'Copy key prefix',
      'head.noKey': 'no key',
      'head.schemaTip': "how much context the set's tool list costs",
      'head.schemaLabel': 'Tools schema',
      'head.keyMarkTip': "the mark this key shows up under in the statistics: its note, or the key: fingerprint when it has none",
      'head.servers': 'Servers',
      'head.tools': 'Tools',
      'head.start': 'Start',
      'head.restart': 'Restart',
      'head.stop': 'Stop',
      'head.stopped': 'set stopped',
      'head.exited': 'process exited (code {code})',
      'head.exitCode': 'exit code {code}',
      'head.restarts': 'restarts: {n}',
      'tabs.overview': 'Overview',
      'tabs.servers': 'Servers',
      'tabs.keys': 'Keys',
      'tabs.tools': 'Tools',
      'tabs.calls': 'Calls',
      'tabs.logs': 'Logs',
      'tabs.search': 'Search',
      'tabs.skills': 'Skills',
      'search.title': 'Search',
      'search.sub': 'search_tools always ranks the whole catalog with BM25F. The layers below are optional: each adds work and falls back to BM25F on any failure.',
      'search.always': 'BM25F is always on — tool name ×3, server name ×2, description ×1, IDF over the whole catalog. There is nothing to switch here.',
      'search.dense': 'Dense layer',
      'search.denseOn': 'embed the catalog and add cosine candidates',
      'search.denseHelp': 'Turn on when the words of a task rarely match the tool descriptions. The catalog text leaves this host for the embeddings endpoint, and the first search after a restart pays for the vectors unless a cache directory is set. Off: lexical search only, no network call.',
      'search.embEndpoint': 'embeddings endpoint',
      'search.embModel': 'embeddings model',
      'search.vectorCache': 'vector cache directory',
      'search.vectorCachePh': 'empty — memory only',
      'search.vectorCacheHelp': 'Catalog vectors on disk, so a restart does not recompute them. A stale cache is replaced by the catalog fingerprint; deleting the directory is safe.',
      'search.rerank': 'Deciding model (rerank)',
      'search.rerankOn': 'let a model pick from the candidate list',
      'search.rerankHelp': 'Turn on for tasks that are ambiguous between several plausible tools. Every search pays one model call and its latency; exact name lookups gain nothing. Off: the fused order is final.',
      'search.rerankEndpoint': 'rerank endpoint',
      'search.rerankModel': 'rerank model',
      'search.rerankKey': 'rerank key',
      'search.rerankKeyPh': 'stored — leave empty to keep',
      'search.rerankKeyHelp': 'The token is kept in the registry and shown as *** afterwards; leaving the field empty keeps the stored one.',
      'search.runtime': 'Runtime',
      'search.prewarm': 'warm the rest of the catalog on the first client contact',
      'search.prewarmHelp': 'Brings up the other servers in the background, three at a time, so the first list_commands does not wait for every child. Off: a server is dialled only by the call that needs it.',
      'search.idle': 'idle_timeout',
      'search.idlePh': '10m',
      'search.idleHelp': 'Go duration (90s, 10m, 1h); 0 disables the sweep. A server without calls for this long is closed and dialled again on the next call. A stateful upstream loses its session — give it a larger value.',
      'search.apply': "Saved to the set's registry entry and applied without a restart; a stopped set picks it up on its next start.",
      'set.autostart': 'autostart — always start with the service',
      'set.autostartHelp': 'Start the set on every service start, even after a manual stop. When both flags are on, autostart wins.',
      'set.resume': 'resume — start only if it was running',
      'set.resumeHelp': 'Start the set after a service restart only if it was running when the service stopped; a set stopped by hand stays down.',
      'search.saved': 'saved — the set applied it without a restart',
      'search.savedStopped': 'saved — the stopped set picks it up on its next start',
      'search.badIdle': 'idle_timeout must be a Go duration such as 90s, 10m or 1h, or 0',
      'search.denseNeedsModel': 'a dense layer needs an embeddings model',
      'search.rerankNeedsModel': 'a deciding model needs a rerank model name',
      'skills.title': 'Skills',
      'skills.sub': 'The set serves its embedded skills and the skills of <dataDir>/sets/<id>/skills. Embedded ones are read-only; only data-dir skills are edited here.',
      'skills.enabled': 'serve data-dir skills',
      'skills.enabledHelp': 'Off: only the embedded skills of the set are served. A running set picks the change up without a restart.',
      'skills.thName': 'Name',
      'skills.thDesc': 'Description',
      'skills.thResources': 'Resources',
      'skills.thSize': 'Size',
      'skills.thState': 'Status',
      'skills.countEmbedded': 'embedded',
      'skills.countDir': 'data dir',
      'skills.countDownstream': 'downstream',
      'skills.countServer': 'servers',
      'skills.countPending': 'pending',
      'skills.countApproved': 'approved',
      'skills.originEmbedded': 'embedded',
      'skills.originSet': 'data dir',
      'skills.originDir': 'dir: {server}',
      'skills.originExtension': 'extension: {server}',
      'skills.readOnly': 'read-only: served by the proxy itself',
      'skills.originCopy': 'copy',
      'skills.originLive': 'live',
      'skills.sourceIgnored': 'ignored: extension wins by priority',
      'skills.pending': 'update awaits approval',
      'skills.ok': 'ok',
      'skills.mcprigUsageDesc': 'Use the mcprig MCP proxy: list_servers, list_commands, invoke_command, invoke_many, search_tools.',
      'skills.invalid': 'error',
      'skills.empty': 'No data-dir skills yet',
      'skills.embeddedNote': 'The embedded skills above are served by the proxy; add a skill under <dataDir>/sets/<id>/skills to extend the inventory.',
      'skills.fail': 'could not load the skill list',
      'skills.lockTitle': 'Downstream skills (quarantine)',
      'skills.thServer': 'Server',
      'skills.thSkill': 'Skill',
      'skills.thDigest': 'Digest',
      'skills.changed': 'changed',
      'skills.approve': 'approve',
      'skills.approveAll': 'approve all',
      'skills.approveFail': 'could not approve the skill',
      'skills.digestTitle': 'approved: {approved} · seen: {seen}',
      'skills.lockEmpty': 'No downstream skills recorded yet',
      'skills.saved': 'saved — the set applied it without a restart',
      'skills.savedStopped': 'saved — the stopped set picks it up on its next start',
      'skills.new': 'new skill',
      'skills.edit': 'edit',
      'skills.delete': 'delete',
      'skills.formNew': 'New skill',
      'skills.formEdit': 'Edit {name}',
      'skills.formSub': 'Written to the set’s skills directory; a running set picks it up without a restart.',
      'skills.fName': 'name',
      'skills.nameHelp': 'Lowercase letters, digits and dashes; the name cannot be changed later.',
      'skills.fDescription': 'description',
      'skills.fBody': 'SKILL.md body · markdown',
      'skills.fResources': 'resources · one per line',
      'skills.resourcesHelp': 'Each line is path + Tab + base64; saving replaces the whole resource set.',
      'skills.resFormat': 'resource line {line}: need path + Tab + base64',
      'skills.delConfirm': 'Delete skill {name}? Its directory is removed from the set.',
      'skills.savedEdit': 'saved — skill {name} is applied',
      'skills.deleted': 'deleted — skill {name} is gone',
      'col.set': 'Set',
      'nav.label': 'Panel pages',
      'nav.host': 'Overview',
      'nav.sets': 'Sets',
      'nav.stats': 'Statistics',
      'nav.servers': 'All servers',
      'nav.vars': 'Variables',
      'host.title': 'Host',
      'host.sub': 'what this daemon is serving right now',
      'host.sets': 'Sets needing attention',
      'host.latest': 'Latest calls',
      'host.running': '{w} running',
      'host.stopped': '{w} stopped',
      'host.srvOk': '{w} ok',
      'host.srvUnchecked': 'not checked',
      'host.srvFailed': '{w} failing',
      'host.pending': '{w} to approve',
      'host.calls': '{w} · 7 days',
      'host.up': 'up for',
      'host.thState': 'State',
      'host.callsEmpty': 'Calls appear here as soon as a set serves.',
      'host.tooloutHelp': 'The proxy has no API for the size of /tool-out or how long it keeps files, so the panel leaves them out.',
      'reg.title': 'All servers',
      'reg.count': '{n} {serversW} in the registry',
      'reg.thSets': 'In sets',
      'reg.inNone': 'not attached',
      'reg.hint': 'Health comes from the check of a running set; a server outside every set stays unchecked until you press Check here. An OAuth sign-in happens in the set the server belongs to.',
      'reg.emptyTitle': 'The registry is empty',
      'reg.emptyText': 'A server is one MCP endpoint: a local command or a remote URL. Sets take their members from here.',
      'vars.title': 'Variables',
      'vars.note': 'The names your servers reference as ${NAME}. A value is written here and handed to the set process at start; the panel never reads one back.',
      'vars.name': 'name',
      'vars.value': 'value',
      'vars.store': 'store',
      'vars.storeAuto': 'automatic',
      'vars.storeFile': 'file on this host',
      'vars.needName': 'name: latin letters, digits and _, not starting with a digit',
      'vars.needValue': 'the value cannot be empty',
      'vars.saved': 'value saved for {name} · {source}',
      'vars.savedUnref': '{name} is saved; OpenBao values are listed only when a server references them',
      'vars.unused': 'not used by any server',
      'vars.forgot': '{name} forgotten',
      'vars.restarted': 'restarted: {list}',
      'vars.skippedOne': '{set} stays on its old value: {what}',
      'vars.skippedMissing': 'missing {names}',
      'vars.reloadWarn': 'the value is applied, but the set did not restart: {err}',
      'vars.del': 'forget the value',
      'vars.delConfirm': 'Forget {name}? A running set keeps the value it started with; only sets that no longer need it restart.',
      'vars.honest': 'Values live in OpenBao or in a file only this host can read: the panel shows a name, whether it is set and where it comes from, never a value. A name saved here stays in the list even when no server mentions it, marked as unused.',
      'kpi.calls': 'calls · 7 days',
      'kpi.errRate': 'error rate',
      'kpi.p50': 'p50',
      'kpi.p95': 'p95',
      'setSrv.title': 'Servers',
      'setSrv.add': 'Add server',
      'setSrv.note': '{h} healthy · {f} failed · {u} not checked',
      'setSrv.checking': 'checking {n} {serversW}…',
      'setSrv.thServer': 'Server',
      'setSrv.thType': 'Type',
      'setSrv.thState': 'Health',
      'setSrv.thTools': 'Tools',
      'setSrv.thLast': 'Last call',
      'setSrv.thAct': 'Actions',
      'setSrv.toolsTip': 'tool count comes from the set catalog; a check confirms it live',
      'setSrv.lastTip': 'from the last 100 calls',
      'setSrv.emptyTitle': 'This set has no servers',
      'setSrv.emptyText': 'Servers live in the host registry; attach one to give this set tools to serve.',
      'setSrv.attachLabel': 'Add a registry server to this set',
      'setSrv.attach': 'add to set',
      'setSrv.attachNone': 'every server in the registry is already in this set',
      'setSrv.composeHelp': 'The list is saved at once. A running set applies the change without a restart, and a removed server loses its session. An empty set starts and serves no tools.',
      'setSrv.removeTip': 'detach {name} from the set — the server stays in the registry',
      'setSrv.emptyWarn': 'the set has no servers now: it starts, but serves no tools',
      'setSrv.reloadWarn': 'saved, but the running set did not apply it: {err}',
      'tail.thTime': 'Time',
      'tail.thServer': 'Server',
      'tail.thTool': 'Tool',
      'tail.thMs': 'ms',
      'tail.thStatus': 'Status',
      'tail.empty': 'No calls yet',
      'calls.search': 'Search calls',
      'calls.ph': 'tool or client',
      'calls.onlyErr': 'errors only',
      'calls.thClient': 'Client',
      'calls.unavailable': 'call metrics are unavailable',
      'calls.unreachTitle': 'Calls are unavailable',
      'calls.unreachText': 'The call journal could not be read: {why}',
      'calls.partial': 'Showing partial data: {why}',
      'calls.of': '{n} of {m}',
      'calls.noMatch': 'no matches in the loaded calls',
      'calls.bad': 'error',
      'calls.ok': 'ok',
      'calls.emptyText': 'Requests appear here as soon as the set serves.',
      'calls.noMatchText': 'Older calls may match — load more below, or clear the search / uncheck “errors only”.',
      'calls.more': 'Load older calls',
      'calls.paused': 'auto-refresh paused',
      'calls.resume': 'resume',
      'stats.today': 'Today',
      'stats.7d': '7 days',
      'stats.30d': '30 days',
      'stats.archive': 'Archive',
      'stats.period': 'period',
      'stats.set': 'set',
      'stats.allSets': 'all sets',
      'stats.server': 'server',
      'stats.tool': 'tool',
      'stats.client': 'client',
      'stats.all': 'all',
      'stats.reset': 'reset',
      'stats.approxTip': 'from the histogram',
      'stats.requests': 'Calls',
      'stats.ok': 'ok',
      'stats.errors': 'errors',
      'stats.meta': '{calls} {callsW} · {errors} errors · p50 {p50} · p95 {p95}',
      'stats.topTools': 'Top tools',
      'stats.byServer': 'Top servers',
      'stats.bySet': 'By set',
      'stats.byClient': 'Top clients',
      'stats.thTool': 'Tool',
      'stats.thServer': 'Server',
      'stats.thSet': 'Set',
      'stats.thClient': 'Client',
      'stats.thCalls': 'Calls',
      'stats.thErr': 'Err',
      'stats.thP50': 'p50',
      'stats.thP95': 'p95',
      'stats.thShare': 'Share',
      'stats.noData': 'no data in this period',
      'stats.noPerSet': 'No per-set data',
      'stats.noSets': 'per-set traffic appears when every set is selected',
      'stats.noClients': 'no client data in this period',
      'stats.emptyStrong': 'No calls in this period',
      'stats.emptyFilters': 'the filters narrowed the sample to zero — reset them or widen the period',
      'stats.emptyPeriod': 'no calls in the period “{p}”',
      'stats.emptyPeriod2': 'This set recorded no calls in the selected period.',
      'stats.resetFilters': 'Reset filters',
      'stats.unreach': 'no response: {list}',
      'stats.stopped': 'not running: {list}',
      'stats.historyErr': 'history files could not be read: {list}',
      'stats.unavailable': 'Data unavailable',
      'stats.loading': 'Loading history…',
      'stats.unavailableWhy': 'The history could not be read — no reliable totals are available.',
      'stats.partial': 'Showing partial data: {list}',
      'stats.fail': 'the stats request failed: {msg}',
      'stats.more': '{n} more — narrow the filter',
      'stats.colTip': '{label} · {n} calls',
      'stats.colTipErr': '{label} · {n} calls, {err} errors',
      'stats.chartDesc': 'Requests chart for {range}: {calls} calls, {ok} ok, {err} errors; peak {peak} at {peakAt}.',
      'side.server': 'server',
      'form.sub': 'Changes apply to the host registry and take effect on the next set restart.',
      'form.description': 'description',
      'form.transport': 'transport',
      'form.stdio': 'stdio — local process',
      'form.http': 'http — remote endpoint',
      'form.command': 'command · one argument per line',
      'form.cwd': 'working directory',
      'form.headers': 'headers · K: V',
      'form.headersHelp': 'HTTP only. A static token goes here (Authorization: Bearer ${VAR}); it does not disable OAuth — the flow starts when the server answers 401.',
      'form.env': 'env · KEY=value',
      'form.envHelp': 'stdio only. Variables for the server process, not HTTP auth. ${VAR} comes from the secret chain.',
      'form.envAllow': 'envAllow · one per line',
      'form.tags': 'tags · comma separated',
      'form.enabled': 'enabled',
      'form.expose': 'expose',
      'form.exposeHint': 'Surfaces the MCP client may read. Without them the client sees the server\u2019s tools only.',
      'form.exposeResources': 'expose resources',
      'form.exposePrompts': 'expose prompts',
      'form.exposeSkills': 'expose skills',
      'form.skillsDir': 'skills directory',
      'form.skillsDirHelp': 'Absolute path or a path relative to the set directory; ${VAR} is expanded; no quotes needed; ~ is not expanded.',
      'form.skillsPriority': 'skills source',
      'form.priorityDefault': 'extension when both are set',
      'form.priorityExtension': 'extension',
      'form.priorityDir': 'directory',
      'form.sandbox': 'sandbox',
      'form.sandboxHint': 'mode bwrap | none · onUnavailable deny | warn | allow · network none | allow · empty means the default',
      'form.oauth': 'OAuth',
      'form.oauthHint': 'HTTP servers only. The whole block is saved together: clearing every field and leaving disabled off removes it. An empty secret on an existing server keeps the stored one.',
      'form.oauthDisabled': 'disabled — never start OAuth for this server',
      'form.oauthPort': 'callbackPort',
      'form.oauthRedirect': 'redirectUrl',
      'form.oauthClientId': 'clientId',
      'form.oauthClientSecret': 'clientSecret',
      'form.oauthSecretPh': 'secret — empty keeps stored on edit',
      'form.oauthScopes': 'scopes · comma separated',
      'form.unset': 'not set',
      'form.ro': 'ro · one per line',
      'form.rw': 'rw · one per line',
      'form.delete': 'delete server',
      'form.editing': 'server · {name}',
      'form.new': 'new server',
      'form.create': 'create',
      'form.deleteConfirm': 'Delete server {name} from the host registry? Used by: {sets}. The tools it brings go with it.',
      'form.deleteEmpty': 'Left without servers: {empty} — such a set starts, but offers no tools.',
      'form.deleteStops': 'These running sets will stop: {sets}.',
      'form.deleteFree': 'Delete server {name} from the host registry? No set uses it.',
      'env.empty': 'no variables',
      'env.set': 'set',
      'env.unset': 'not set',
      'log.tail': 'log tail of the set',
      'log.refresh': 'refresh',
      'log.empty': 'log is empty',
      'log.fail': 'could not read the log file',
      'srvlog.sub': 'the set lines that mention this server, then the tail of the server process itself',
      'srvlog.title': 'Log · {server} · {set}',
      'srvlog.fail': 'could not load the log',
      'srvlog.gone': 'the set or the server no longer exists',
      'srv.tools': 'tools',
      'tools.all': 'all servers',
      'tools.sub': 'one row per server × tool pair — a changed descriptor waits for your approval',
      'tools.thTool': 'Tool',
      'tools.thState': 'State',
      'tools.thAct': 'Actions',
      'tools.emptyTitle': 'No tools yet',
      'tools.empty': 'this set has not listed any tools yet',
      'tools.noMatchTitle': 'No tools match the filters',
      'tools.noMatchText': "Clear the search or choose another server to see the rest of this set's catalog.",
      'tools.ok': 'approved',
      'tools.changed': 'changed',
      'tools.approve': 'approve',
      'tools.fail': 'could not load the tool list',
      'tools.approveFail': 'could not approve the tool',
      'tools.search': 'search',
      'tools.ph': 'tool or server',
      'keys.sub': 'A key authenticates one client. It is shown once, right after it is created.',
      'keys.newLabel': 'New key label',
      'keys.profile': 'Profile',
      'keys.profileNone': 'no profile',
      'keys.profileHelp': 'A profile limits the key to the rules the set lists under that name.',
      'keys.profileGone': 'Profile {name} is no longer available — choose a profile again',
      'keys.profileIs': 'profile: {name}',
      'keys.noteFor': 'Note for key {id}',
      'keys.notePh': 'note',
      'keys.note': 'Only whoever issued a token knows it: the panel shows the first 8 characters. Revoking a key takes effect without restarting the set.',
      'keys.issue': 'issue a key',
      'keys.once': 'Copy this key now — it is not shown again',
      'keys.copy': 'Copy key',
      'keys.revokeConfirm': 'Revoke key {id}? If it is active, the set stops.',
      'keys.revoke': 'revoke',
      'keys.revoked': 'revoked {date}',
      'keys.active': 'active',
      'keys.restartWarn': 'the note is saved, but the set did not restart: {err}',
      'keys.revokedStopped': 'the key is revoked and the set stopped — start it again',
      'keys.revoking': 'revoking the key and stopping the set…',
      // Выдача ключа перезапускает набор: без подсказки кнопка просто замирает на секунды.
      'keys.issuing': 'issuing the key and reloading the set…',
      'status.running': 'running',
      'status.failed': 'failed',
      'status.stopped': 'stopped',
      'iso.okTip': 'bwrap sandbox applied',
      'iso.none': 'no isolation',
      'iso.rejected': 'config rejected',
      'iso.rejectedTip': "config rejected: the server won't start",
      'unit.b': 'B',
      'unit.kb': 'KB',
      'unit.tokens': 'tok',
      'unit.h': 'h',
      'unit.m': 'm',
      'unit.ms': '{n} ms',
      'schema.line': '{bytes} · {tokens} {tok}',
      'srv.edit': 'edit',
      'srv.check': 'check',
      'srv.log': 'log',
      'srv.authorize': 'authorize',
      'auth.title': 'OAuth authorization',
      'auth.waiting': 'Open the link in a browser — the panel waits for the redirect. The set restarts by itself once the token is saved.',
      'auth.link': 'authorization link',
      'auth.open': 'open link',
      'auth.copy': 'copy link',
      'auth.copied': 'link copied',
      'srv.setOff': 'set {name} is not running',
      'srv.unchecked': 'not checked',
      'srv.noResponse': 'no response',
      'srv.healthy': 'Session OK',
      'srv.healthyTip': 'the MCP session opened; the application behind the server may still fail its own calls',
      'srv.failed': 'Failed',
      'srv.probeFail': 'probe failed',
      'srv.notFound': 'server {name} is not in the registry',
      'srv.reloadWarn': 'saved, but running sets did not apply the change: {err}',
      'srv.tryStart': 'Start & check',
      'srv.tryStartTip': 'the set is stopped: the check starts the server for a moment, so a running server answers while the set stays down',
      'srv.probeTip': 'the probe starts the server for a moment: the host registry holds no process between calls',
      'srv.probeOk': 'answers, not started',
      'srv.probeOkTip': 'the check started the server for a moment and it answered; the set itself is still stopped',
      'set.del': 'Delete set',
      'set.delConfirm': 'Delete set {name}? Its keys and its call history go with it; the servers stay in the host registry.',
      'io.open': 'Import / Export',
      'io.title': 'Import and export',
      'io.sub': 'The host registry as JSON, one set on its own, or servers copied from another client.',
      'io.export': 'Export',
      'io.registry': 'Whole registry',
      'io.download': 'Download JSON',
      'io.copy': 'Copy',
      'io.regNote': '{serversW} · {setsW} · env and headers go out as written in the registry',
      'io.regLoading': 'loading the registry…',
      'io.regFail': 'could not load the registry: {msg}',
      'io.set': 'One set',
      'io.setHelp': 'The servers of the set only, in the shape other clients read. Keys and history stay here.',
      'io.importL': 'Import',
      'io.file': 'JSON file',
      'io.text': 'or paste the JSON',
      'io.ph': '{ "mcpServers": { "x": { "command": "npx", "args": ["-y", "pkg"] } } }',
      'io.importHelp': 'Servers from Claude Desktop and Cursor go in as they are, and so does a registry file. A server already in the registry stays as it is; sets are not imported.',
      'io.peek': '{n} {serversW} to import: {list}',
      'io.peekSets': '{n} {setsW} in the file: sets are made in the panel, so they cannot be imported',
      'io.peekNone': 'no servers in this JSON',
      'io.badJson': 'not JSON: {err}',
      'io.badShape': 'expected the mcpServers object of another client or a registry file',
      'io.doImport': 'import',
      'io.added': 'added: {list}',
      'io.skipped': 'not imported: {list}',
      'io.noNew': 'nothing new: every server is already in the registry',
      'io.fail': 'import failed: {msg}',
      'io.noData': 'the panel returned no registry',
      'prompt.open': 'Prompt',
      'prompt.title': 'Prompt for an agent',
      'prompt.sub': 'One text — an introduction, the set’s tools with their schemas and the task. Copy it to the agent.',
      'prompt.parts': 'Parts',
      'prompt.task': 'Task',
      'prompt.taskPh': 'what the agent has to do with these tools',
      'prompt.intro': 'Introduction · optional',
      'prompt.introPh': 'who the agent is and how it should behave',
      'prompt.introHelp': 'Empty — a short default paragraph about the set is used.',
      'prompt.servers': 'Servers · all when none is chosen',
      'prompt.noServers': 'The set has no servers — the text will list no tools.',
      'prompt.build': 'Build',
      'prompt.result': 'Ready text',
      'prompt.copy': 'copy',
      'prompt.download': 'download .md',
      'prompt.stopped': 'The set is not running: the text gets tool names from the saved list only, without schemas.',
      'prompt.notesLabel': 'notes',
      'prompt.fail': 'could not build the prompt: {msg}',
      'prompt.taskRequired': 'A task is required: the text is built around it.',
      'err.offline': 'no connection to the daemon',
      'err.http': 'HTTP {status} · {path}',
      'err.session': 'Session expired — sign in again',
      'err.signIn': 'Sign in',
      // демо-реестр повторяет правила internal/registry, но говорит на языке панели
      'mock.name': 'name: lowercase latin letters, digits, - and _',
      'mock.exists': 'server {name} already exists',
      'mock.httpUrl': 'http requires url',
      'mock.httpCmd': 'http cannot have a command',
      'mock.stdioCmd': 'stdio requires a command',
      'mock.stdioUrl': 'stdio cannot have a url',
      'mock.sandboxStdio': 'sandbox is only for stdio',
      'mock.sandboxFields': 'sandbox: unknown fields: {list}',
      'mock.untrusted': 'tag untrusted needs a sandbox: a server without isolation will not start',
      'mock.exposeKind': 'expose: unknown kind "{kind}" (allowed {list})',
      'mock.noServer': 'no server {name}',
      'mock.noSet': 'no set {id}',
      'mock.oauthObject': 'oauth must be an object',
      'mock.oauthPort': 'oauth.callbackPort must be an integer from 0 to 65535',
      'mock.oauthSecretId': 'oauth.clientSecret requires oauth.clientId',
      'mock.oauthHttp': 'OAuth is supported for remote servers only (transport: http)',
      'add.nameRequired': 'a name is required',
      'add.nameInvalid': 'name: lowercase latin letters, digits, hyphen and underscore only',
      'busy.wait': 'an operation is in progress — try again in a moment'
    },
    ru: {
      'title.panel': 'mcprig',
      'title.set': 'mcprig — набор {name}',
      'a11y.skip': 'Перейти к содержимому',
      'top.lang': 'Язык',
      'top.logout': 'Выйти',
      'top.theme': 'Оформление',
      'theme.group': 'Тема',
      'theme.scheme': 'Цветовая схема',
      'theme.scheme98': 'Схема Windows 98',
      'theme.default': 'Обычная',
      'theme.win98': 'Windows 98',
      'pal.dark': 'Тёмная',
      'pal.light': 'Светлая',
      'pal.nord': 'Nord',
      'pal.gruvbox': 'Gruvbox',
      'pal.w98': 'Классическая',
      'pal.w98cool': 'Холодная серая',
      'pal.w98warm': 'Тёплая бежевая',
      'pal.w98hc': 'Высокая контрастность',
      'top.updatedLabel': 'обновлено',
      'rail.title': 'Наборы',
      'rail.open': 'Открыть список наборов',
      'rail.collapse': 'Свернуть список наборов',
      'rail.expand': 'Развернуть список наборов',
      'rail.empty': 'наборов нет',
      'rail.add': 'Новый набор',
      'rail.name': 'имя',
      'rail.port': 'порт',
      'rail.create': 'Создать',
      'rail.sum': '{n} {setsW} · запущено {r}',
      'common.cancel': 'Отмена',
      'common.save': 'Сохранить',
      'common.close': 'Закрыть',
      'common.done': 'Готово',
      'empty.title': 'Наборов пока нет',
      'empty.p': 'Набор — это одна точка входа MCP со своим портом, серверами и ключами.',
      'empty.add': 'Создать первый набор',
      'head.endpoint': 'Адрес',
      'head.copy': 'Копировать',
      'head.copied': 'скопировано',
      'head.copyFail': 'не удалось скопировать адрес',
      'head.key': 'Ключ',
      'head.keyOpen': 'вход без ключа',
      'head.copyKey': 'Копировать префикс ключа',
      'head.noKey': 'ключа нет',
      'head.schemaTip': 'сколько контекста стоит перечень инструментов набора',
      'head.schemaLabel': 'Схема инструментов',
      'head.keyMarkTip': 'метка ключа набора в статистике: его подпись, а если подписи нет — отпечаток key:',
      'head.servers': 'Серверов',
      'head.tools': 'Инструментов',
      'head.start': 'Запустить',
      'head.restart': 'Перезапустить',
      'head.stop': 'Остановить',
      'head.stopped': 'набор остановлен',
      'head.exited': 'процесс завершился (код {code})',
      'head.exitCode': 'код выхода {code}',
      'head.restarts': 'автоперезапусков: {n}',
      'tabs.overview': 'Обзор',
      'tabs.servers': 'Серверы',
      'tabs.keys': 'Ключи',
      'tabs.tools': 'Инструменты',
      'tabs.calls': 'Вызовы',
      'tabs.logs': 'Лог',
      'tabs.search': 'Поиск',
      'tabs.skills': 'Скиллы',
      'search.title': 'Поиск',
      'search.sub': 'search_tools всегда ранжирует весь каталог через BM25F. Слои ниже необязательны: каждый добавляет работу и при любом отказе возвращается к BM25F.',
      'search.always': 'BM25F включён всегда — имя инструмента ×3, имя сервера ×2, описание ×1, IDF по всему каталогу. Переключать здесь нечего.',
      'search.dense': 'Плотный слой',
      'search.denseOn': 'эмбеддить каталог и добавлять кандидатов по косинусу',
      'search.denseHelp': 'Включайте, когда слова задачи редко совпадают с описаниями инструментов. Текст каталога уходит с этого хоста на endpoint эмбеддингов, а первый поиск после рестарта платит за векторы, если не задан каталог кэша. Выключено: только лексический поиск, без сетевых вызовов.',
      'search.embEndpoint': 'endpoint эмбеддингов',
      'search.embModel': 'модель эмбеддингов',
      'search.vectorCache': 'каталог кэша векторов',
      'search.vectorCachePh': 'пусто — только в памяти',
      'search.vectorCacheHelp': 'Векторы каталога на диске: рестарт не пересчитывает их. Устаревший кэш заменяется по отпечатку каталога; удалить каталог безопасно.',
      'search.rerank': 'Решающая модель (rerank)',
      'search.rerankOn': 'пусть модель выбирает из списка кандидатов',
      'search.rerankHelp': 'Включайте для задач, где неясно между несколькими правдоподобными инструментами. Каждый поиск платит один вызов модели и его задержку; точному поиску по имени это ничего не даёт. Выключено: объединённый порядок окончателен.',
      'search.rerankEndpoint': 'endpoint реранка',
      'search.rerankModel': 'модель реранка',
      'search.rerankKey': 'ключ реранка',
      'search.rerankKeyPh': 'сохранён — оставьте пустым, чтобы не менять',
      'search.rerankKeyHelp': 'Токен хранится в реестре и дальше показывается как ***; пустое поле оставляет сохранённый.',
      'search.runtime': 'Режим работы',
      'search.prewarm': 'греть остальной каталог по первому контакту клиента',
      'search.prewarmHelp': 'Поднимает остальные серверы в фоне, по три за раз, чтобы первый list_commands не ждал каждый дочерний процесс. Выключено: сервер поднимается только вызовом, которому он нужен.',
      'search.idle': 'idle_timeout',
      'search.idlePh': '10m',
      'search.idleHelp': 'Длительность Go (90s, 10m, 1h); 0 выключает свип. Сервер без вызовов дольше этого закрывается и поднимается снова следующим вызовом. Stateful-upstream теряет сессию — дайте ему больше.',
      'search.apply': 'Сохраняется в записи набора в реестре и применяется без перезапуска; остановленный набор возьмёт это при следующем старте.',
      'set.autostart': 'autostart — поднимать при каждом старте сервиса',
      'set.autostartHelp': 'Поднимать набор при каждом старте сервиса, даже после ручной остановки. Если включены оба, autostart главнее.',
      'set.resume': 'resume — поднимать, только если работал',
      'set.resumeHelp': 'Поднять набор после перезапуска сервиса, только если он работал в момент остановки; остановленный вручную остаётся лежать.',
      'search.saved': 'сохранено — набор применил без перезапуска',
      'search.savedStopped': 'сохранено — остановленный набор возьмёт это при следующем старте',
      'search.badIdle': 'idle_timeout — длительность Go, например 90s, 10m или 1h, либо 0',
      'search.denseNeedsModel': 'плотному слою нужна модель эмбеддингов',
      'search.rerankNeedsModel': 'решающей модели нужно имя модели реранка',
      'skills.title': 'Скиллы',
      'skills.sub': 'Набор отдаёт встроенные скиллы и скиллы из <dataDir>/sets/<id>/skills. Встроенные — только чтение; здесь правятся только скиллы каталога.',
      'skills.enabled': 'отдавать скиллы из каталога данных',
      'skills.enabledHelp': 'Выключено: отдаются только встроенные скиллы набора. Работающий набор применяет изменение без перезапуска.',
      'skills.thName': 'Имя',
      'skills.thDesc': 'Описание',
      'skills.thResources': 'Ресурсы',
      'skills.thSize': 'Размер',
      'skills.thState': 'Состояние',
      'skills.countEmbedded': 'вшитые',
      'skills.countDir': 'каталог набора',
      'skills.countDownstream': 'нижестоящие',
      'skills.countServer': 'серверы',
      'skills.countPending': 'ждут одобрения',
      'skills.countApproved': 'одобрены',
      'skills.originEmbedded': 'вшитый',
      'skills.originSet': 'каталог',
      'skills.originDir': 'каталог: {server}',
      'skills.originExtension': 'расширение: {server}',
      'skills.readOnly': 'только чтение: отдаёт сам прокси',
      'skills.originCopy': 'копия',
      'skills.originLive': 'живой',
      'skills.sourceIgnored': 'не читается: приоритет у расширения',
      'skills.pending': 'обновление ждёт одобрения',
      'skills.ok': 'ок',
      'skills.mcprigUsageDesc': 'Прокси mcprig: list_servers, list_commands, invoke_command, invoke_many, search_tools.',
      'skills.invalid': 'ошибка',
      'skills.empty': 'В каталоге набора пока нет скиллов',
      'skills.embeddedNote': 'Вшитые скиллы выше отдаёт сам прокси; чтобы расширить инвентарь, добавьте скилл в <dataDir>/sets/<id>/skills.',
      'skills.fail': 'не удалось получить список скиллов',
      'skills.lockTitle': 'Скиллы нижестоящих серверов (карантин)',
      'skills.thServer': 'Сервер',
      'skills.thSkill': 'Скилл',
      'skills.thDigest': 'Хеш',
      'skills.changed': 'изменился',
      'skills.approve': 'Одобрить',
      'skills.approveAll': 'Одобрить все',
      'skills.approveFail': 'не удалось одобрить скилл',
      'skills.digestTitle': 'одобрен: {approved} · увиден: {seen}',
      'skills.lockEmpty': 'Нижестоящие скиллы ещё не записаны',
      'skills.saved': 'сохранено — набор применил без перезапуска',
      'skills.savedStopped': 'сохранено — остановленный набор возьмёт это при следующем старте',
      'skills.new': 'новый скилл',
      'skills.edit': 'править',
      'skills.delete': 'удалить',
      'skills.formNew': 'Новый скилл',
      'skills.formEdit': 'Правка {name}',
      'skills.formSub': 'Пишется в каталог скиллов набора; работающий набор подхватит без перезапуска.',
      'skills.fName': 'имя',
      'skills.nameHelp': 'Строчные буквы, цифры и дефисы; позже имя не меняется.',
      'skills.fDescription': 'описание',
      'skills.fBody': 'тело SKILL.md · markdown',
      'skills.fResources': 'ресурсы · по строке',
      'skills.resourcesHelp': 'Каждая строка — путь + Tab + base64; сохранение заменяет набор ресурсов целиком.',
      'skills.resFormat': 'строка ресурса {line}: нужен путь + Tab + base64',
      'skills.delConfirm': 'Удалить скилл {name}? Его каталог исчезнет из набора.',
      'skills.savedEdit': 'сохранено — скилл {name} применён',
      'skills.deleted': 'удалено — скилла {name} больше нет',
      'col.set': 'Набор',
      'nav.label': 'Страницы панели',
      'nav.host': 'Обзор',
      'nav.sets': 'Наборы',
      'nav.stats': 'Статистика',
      'nav.servers': 'Все серверы',
      'nav.vars': 'Переменные',
      'host.title': 'Хост',
      'host.sub': 'что демон обслуживает прямо сейчас',
      'host.sets': 'Наборы, требующие внимания',
      'host.latest': 'Последние вызовы',
      'host.running': '{w} в работе',
      'host.stopped': '{w} не в работе',
      'host.srvOk': '{w} в порядке',
      'host.srvUnchecked': 'не проверено',
      'host.srvFailed': '{w} с ошибкой',
      'host.pending': '{w} на подтверждение',
      'host.calls': '{w} за 7 дней',
      'host.up': 'без перезапуска',
      'host.thState': 'Состояние',
      'host.callsEmpty': 'Вызовы появятся, как только набор начнёт отвечать.',
      'host.tooloutHelp': 'У прокси нет API про размер /tool-out и срок хранения файлов, поэтому панель их не показывает.',
      'reg.title': 'Все серверы',
      'reg.count': '{n} {serversW} в реестре',
      'reg.thSets': 'В наборах',
      'reg.inNone': 'не в наборе',
      'reg.hint': 'Здоровье — это проверка запущенного набора; сервер вне наборов остаётся непроверенным, пока не нажать «Проверить» здесь. Вход через OAuth делается в наборе, куда сервер входит.',
      'reg.emptyTitle': 'Реестр пуст',
      'reg.emptyText': 'Сервер — одна точка MCP: локальная команда или удалённый адрес. Наборы берут состав отсюда.',
      'vars.title': 'Переменные',
      'vars.note': 'Имена, которые серверы упоминают как ${NAME}. Значение пишется здесь и уходит процессу набора при старте; обратно панель его не читает.',
      'vars.name': 'имя',
      'vars.value': 'значение',
      'vars.store': 'хранилище',
      'vars.storeAuto': 'автоматически',
      'vars.storeFile': 'файл на этом хосте',
      'vars.needName': 'имя: латинские буквы, цифры и _, не с цифры',
      'vars.needValue': 'значение не может быть пустым',
      'vars.saved': 'значение {name} сохранено · {source}',
      'vars.savedUnref': 'значение {name} сохранено; значения OpenBao видны, только когда сервер на них ссылается',
      'vars.unused': 'не используется ни одним сервером',
      'vars.forgot': 'значение {name} забыто',
      'vars.restarted': 'перезапущены: {list}',
      'vars.skippedOne': '{set} остался на прежнем значении: {what}',
      'vars.skippedMissing': 'нет переменной {names}',
      'vars.reloadWarn': 'значение применено, но набор не перезапустился: {err}',
      'vars.del': 'забыть значение',
      'vars.delConfirm': 'Забыть {name}? Работающий набор остаётся со значением, с которым запустился; перезапускаются только наборы, которым это значение больше не нужно.',
      'vars.honest': 'Значения живут в OpenBao или в файле, который читает только этот хост: видно имя, стоит ли значение и откуда оно берётся, — но не само значение. Имя, сохранённое здесь, остаётся в списке, даже если его не упоминает ни один сервер, — с пометкой «не используется».',
      'kpi.calls': 'вызовов · 7 дней',
      'kpi.errRate': 'доля ошибок',
      'kpi.p50': 'p50',
      'kpi.p95': 'p95',
      'setSrv.title': 'Серверы',
      'setSrv.add': 'Добавить сервер',
      'setSrv.note': 'здоровых {h} · со сбоем {f} · без проверки {u}',
      'setSrv.checking': 'проверяем серверы: {n}…',
      'setSrv.thServer': 'Сервер',
      'setSrv.thType': 'Тип',
      'setSrv.thState': 'Здоровье',
      'setSrv.thTools': 'Инструментов',
      'setSrv.thLast': 'Последний вызов',
      'setSrv.thAct': 'Действия',
      'setSrv.toolsTip': 'число инструментов — из каталога набора, проверка уточняет вживую',
      'setSrv.lastTip': 'по последним 100 вызовам',
      'setSrv.emptyTitle': 'В наборе нет серверов',
      'setSrv.emptyText': 'Серверы живут в реестре хоста; подключите один, чтобы у набора появились инструменты.',
      'setSrv.attachLabel': 'добавить в набор сервер из реестра',
      'setSrv.attach': 'добавить в набор',
      'setSrv.attachNone': 'все серверы реестра уже в наборе',
      'setSrv.composeHelp': 'Состав сохраняется сразу. Запущенный набор применит правку без перезапуска, снятый сервер потеряет соединение. Пустой набор стартует, но инструментов не отдаёт.',
      'setSrv.removeTip': 'убрать {name} из набора — сервер останется в реестре',
      'setSrv.emptyWarn': 'набор остался без серверов: стартует, но инструментов не отдаёт',
      'setSrv.reloadWarn': 'сохранено, но работающий набор не применил правку: {err}',
      'tail.thTime': 'Время',
      'tail.thServer': 'Сервер',
      'tail.thTool': 'Инструмент',
      'tail.thMs': 'мс',
      'tail.thStatus': 'Статус',
      'tail.empty': 'вызовов пока нет',
      'calls.search': 'Поиск вызовов',
      'calls.ph': 'инструмент или клиент',
      'calls.onlyErr': 'только ошибки',
      'calls.thClient': 'Клиент',
      'calls.unavailable': 'метрики вызовов недоступны',
      'calls.unreachTitle': 'Вызовы недоступны',
      'calls.unreachText': 'Журнал вызовов не прочитан: {why}',
      'calls.partial': 'Показаны неполные данные: {why}',
      'calls.of': '{n} из {m}',
      'calls.noMatch': 'среди загруженных вызовов совпадений нет',
      'calls.bad': 'ошибка',
      'calls.ok': 'ок',
      'calls.emptyText': 'Вызовы появятся здесь, как только набор начнёт их принимать.',
      'calls.noMatchText': 'Среди старых вызовов совпадения могут быть — нажмите «Показать ещё» ниже или сбросьте поиск и «только ошибки».',
      'calls.more': 'Загрузить более старые',
      'calls.paused': 'автообновление приостановлено',
      'calls.resume': 'возобновить',
      'stats.today': 'Сегодня',
      'stats.7d': '7 дней',
      'stats.30d': '30 дней',
      'stats.archive': 'Архив',
      'stats.period': 'период',
      'stats.set': 'набор',
      'stats.allSets': 'все наборы',
      'stats.server': 'сервер',
      'stats.tool': 'инструмент',
      'stats.client': 'клиент',
      'stats.all': 'все',
      'stats.reset': 'Сбросить',
      'stats.approxTip': 'по гистограмме',
      'stats.requests': 'Вызовы',
      'stats.ok': 'ок',
      'stats.errors': 'ошибки',
      'stats.meta': '{calls} {callsW} · ошибок {errors} · p50 {p50} · p95 {p95}',
      'stats.topTools': 'Топ инструментов',
      'stats.byServer': 'Топ серверов',
      'stats.bySet': 'По наборам',
      'stats.byClient': 'Топ клиентов',
      'stats.thTool': 'Инструмент',
      'stats.thServer': 'Сервер',
      'stats.thSet': 'Набор',
      'stats.thClient': 'Клиент',
      'stats.thCalls': 'Вызовов',
      'stats.thErr': 'Ошибок',
      'stats.thP50': 'p50',
      'stats.thP95': 'p95',
      'stats.thShare': 'Доля',
      'stats.noData': 'за период данных нет',
      'stats.noPerSet': 'Нет данных по наборам',
      'stats.noSets': 'разбивка по наборам видна при выборе всех наборов',
      'stats.noClients': 'за период данных по клиентам нет',
      'stats.emptyStrong': 'За период вызовов нет',
      'stats.emptyFilters': 'фильтры сузили выборку до нуля — сбросьте их или расширьте период',
      'stats.emptyPeriod': 'за период «{p}» вызовов нет',
      'stats.emptyPeriod2': 'за выбранный период набор не записал вызовов',
      'stats.resetFilters': 'Сбросить фильтры',
      'stats.unreach': 'нет ответа: {list}',
      'stats.stopped': 'набор не запущен: {list}',
      'stats.historyErr': 'файлы истории не прочитаны: {list}',
      'stats.unavailable': 'Данные недоступны',
      'stats.loading': 'Загрузка истории…',
      'stats.unavailableWhy': 'Историю не удалось прочитать — достоверных итогов нет.',
      'stats.partial': 'Показаны неполные данные: {list}',
      'stats.fail': 'запрос статистики не удался: {msg}',
      'stats.more': 'ещё {n} — сузьте фильтр',
      'stats.colTip': '{label} · вызовов {n}',
      'stats.colTipErr': '{label} · вызовов {n}, ошибок {err}',
      'stats.chartDesc': 'График запросов за {range}: вызовов {calls}, успешных {ok}, ошибок {err}; пик {peak} в {peakAt}.',
      'side.server': 'сервер',
      'form.sub': 'Изменения попадают в реестр хоста и действуют после перезапуска набора.',
      'form.description': 'описание',
      'form.transport': 'транспорт',
      'form.stdio': 'stdio — локальный процесс',
      'form.http': 'http — удалённый сервер по URL',
      'form.command': 'команда · один аргумент на строку',
      'form.cwd': 'рабочий каталог',
      'form.headers': 'заголовки · K: V',
      'form.headersHelp': 'Только для http. Статический токен пишется здесь (Authorization: Bearer ${VAR}); OAuth он не выключает — поток стартует, когда сервер отвечает 401.',
      'form.env': 'env · KEY=value',
      'form.envHelp': 'Только для stdio. Переменные процесса сервера, не HTTP-авторизация. ${VAR} берётся из цепочки секретов.',
      'form.envAllow': 'envAllow · по одному на строку',
      'form.tags': 'теги · через запятую',
      'form.enabled': 'включён',
      'form.expose': 'отдавать клиенту',
      'form.exposeHint': 'Что клиент MCP читает у этого сервера. Без этого он видит только инструменты.',
      'form.exposeResources': 'отдавать ресурсы',
      'form.exposePrompts': 'отдавать промпты',
      'form.exposeSkills': 'отдавать скиллы',
      'form.skillsDir': 'каталог скиллов',
      'form.skillsDirHelp': 'Абсолютный путь или путь от каталога набора; ${VAR} раскрывается; кавычки не нужны; ~ не раскрывается.',
      'form.skillsPriority': 'источник скиллов',
      'form.priorityDefault': 'расширение, если заданы оба',
      'form.priorityExtension': 'расширение',
      'form.priorityDir': 'каталог',
      'form.sandbox': 'песочница',
      'form.sandboxHint': 'mode bwrap | none · onUnavailable deny | warn | allow · network none | allow · пусто — значение по умолчанию',
      'form.oauth': 'OAuth',
      'form.oauthHint': 'Только для http. Блок сохраняется целиком: если очистить все поля и снять disabled, он удаляется. Пустой секрет у существующего сервера сохраняет прежний.',
      'form.oauthDisabled': 'выключен — не запускать OAuth для этого сервера',
      'form.oauthPort': 'callbackPort',
      'form.oauthRedirect': 'redirectUrl',
      'form.oauthClientId': 'clientId',
      'form.oauthClientSecret': 'clientSecret',
      'form.oauthSecretPh': 'секрет — пусто сохраняет прежний при правке',
      'form.oauthScopes': 'scopes · через запятую',
      'form.unset': 'не задано',
      'form.ro': 'ro · по одному на строку',
      'form.rw': 'rw · по одному на строку',
      'form.delete': 'Удалить сервер',
      'form.editing': 'сервер · {name}',
      'form.new': 'новый сервер',
      'form.create': 'Создать',
      'form.deleteConfirm': 'Удалить сервер {name} из реестра хоста? Используется в: {sets}. Инструменты, которые он даёт, уйдут вместе с ним.',
      'form.deleteEmpty': 'Без него пустым останется: {empty} — такой набор запускается, но инструментов не даёт.',
      'form.deleteStops': 'Сейчас остановятся работающие наборы: {sets}.',
      'form.deleteFree': 'Удалить сервер {name} из реестра хоста? Он не используется ни в одном наборе.',
      'env.empty': 'переменных нет',
      'env.set': 'задана',
      'env.unset': 'не задана',
      'log.tail': 'хвост лога набора',
      'log.refresh': 'Обновить',
      'log.empty': 'лог пуст',
      'log.fail': 'не удалось прочитать файл журнала',
      'srvlog.sub': 'строки набора с именем сервера, затем хвост stderr самого процесса',
      'srvlog.title': 'Лог · {server} · {set}',
      'srvlog.fail': 'не удалось получить лог',
      'srvlog.gone': 'набора или сервера уже нет',
      'srv.tools': 'Инструменты',
      'tools.all': 'все серверы',
      'tools.sub': 'строка на пару «сервер × инструмент» — изменившийся дескриптор ждёт вашего одобрения',
      'tools.thTool': 'Инструмент',
      'tools.thState': 'Состояние',
      'tools.thAct': 'Действия',
      'tools.emptyTitle': 'Инструментов пока нет',
      'tools.empty': 'набор ещё не показывал инструментов',
      'tools.noMatchTitle': 'Под фильтры инструменты не попали',
      'tools.noMatchText': 'Сбросьте поиск или выберите другой сервер, чтобы увидеть остальной каталог набора.',
      'tools.ok': 'одобрен',
      'tools.changed': 'изменился',
      'tools.approve': 'Одобрить',
      'tools.fail': 'не удалось получить список инструментов',
      'tools.approveFail': 'не удалось одобрить инструмент',
      'tools.search': 'поиск',
      'tools.ph': 'инструмент или сервер',
      'keys.sub': 'Ключ даёт доступ одному клиенту. Он показывается один раз — сразу после создания.',
      'keys.newLabel': 'Подпись нового ключа',
      'keys.profile': 'Профиль',
      'keys.profileNone': 'без профиля',
      'keys.profileHelp': 'Профиль ограничивает ключ правилами, которые набор перечисляет под этим именем.',
      'keys.profileGone': 'Профиль {name} больше недоступен — выберите профиль заново',
      'keys.profileIs': 'профиль: {name}',
      'keys.noteFor': 'Подпись для ключа {id}',
      'keys.notePh': 'подпись',
      'keys.note': 'Токен знает только тот, кто его выпустил: панель показывает первые 8 символов. Отзыв ключа действует без перезапуска набора.',
      'keys.issue': 'Выпустить ключ',
      'keys.once': 'Скопируйте ключ сейчас — он больше не покажется',
      'keys.copy': 'Скопировать ключ',
      'keys.revokeConfirm': 'Отозвать ключ {id}? Если он активен, набор остановится.',
      'keys.revoke': 'Отозвать',
      'keys.revoked': 'отозван {date}',
      'keys.active': 'активен',
      'keys.restartWarn': 'подпись сохранена, но набор не перезапустился: {err}',
      'keys.revokedStopped': 'ключ отозван, набор остановлен — запустите его заново',
      'keys.revoking': 'отзываем ключ и останавливаем набор…',
      'keys.issuing': 'выдаём ключ и перезапускаем набор…',
      'status.running': 'работает',
      'status.failed': 'сбой',
      'status.stopped': 'остановлен',
      'iso.okTip': 'песочница включена',
      'iso.none': 'без песочницы',
      'iso.rejected': 'конфигурация отклонена',
      'iso.rejectedTip': 'конфигурация отклонена — сервер не запустится',
      'unit.b': 'Б',
      'unit.kb': 'КБ',
      'unit.tokens': 'токенов',
      'unit.h': 'ч',
      'unit.m': 'м',
      'unit.ms': '{n} мс',
      'schema.line': '{bytes} · {tokens} {tok}',
      'srv.edit': 'Изменить',
      'srv.check': 'Проверить',
      'srv.log': 'Лог',
      'srv.authorize': 'Авторизовать',
      'auth.title': 'Войти через OAuth',
      'auth.waiting': 'Откройте ссылку в браузере — панель ждёт возврата. После сохранения токена набор перезапустится сам.',
      'auth.link': 'ссылка авторизации',
      'auth.open': 'открыть ссылку',
      'auth.copy': 'скопировать ссылку',
      'auth.copied': 'ссылка скопирована',
      'srv.setOff': 'набор {name} не запущен',
      'srv.unchecked': 'не проверен',
      'srv.noResponse': 'нет ответа',
      'srv.healthy': 'Сессия ок',
      'srv.healthyTip': 'MCP-сессия открылась; приложение за сервером может по-прежнему падать на своих вызовах',
      'srv.failed': 'Сбой',
      'srv.probeFail': 'проверка не удалась',
      'srv.notFound': 'сервер {name} не найден в реестре',
      'srv.reloadWarn': 'сохранено, но работающие наборы не применили правку: {err}',
      'srv.tryStart': 'Проверить запуск',
      'srv.tryStartTip': 'набор остановлен: проверка поднимет процесс сервера на время — сервер ответит, а набор останется остановленным',
      'srv.probeTip': 'проверка поднимает процесс сервера на время: между вызовами реестр хоста процесс не держит',
      'srv.probeOk': 'отвечает, не запущен',
      'srv.probeOkTip': 'проверка подняла сервер на время, он ответил; сам набор по-прежнему остановлен',
      'set.del': 'Удалить набор',
      'set.delConfirm': 'Удалить набор {name}? Вместе с ним уйдут его ключи и история вызовов; серверы останутся в реестре хоста.',
      'io.open': 'Импорт и экспорт',
      'io.title': 'Импорт и экспорт',
      'io.sub': 'Реестр хоста в JSON, один набор отдельно или серверы, взятые из другого клиента.',
      'io.export': 'Экспорт',
      'io.registry': 'Весь реестр',
      'io.download': 'Скачать JSON',
      'io.copy': 'Скопировать',
      'io.regNote': '{serversW} · {setsW} · env и headers выгружаются так, как записаны в реестре',
      'io.regLoading': 'загружаем реестр…',
      'io.regFail': 'не удалось загрузить реестр: {msg}',
      'io.set': 'Один набор',
      'io.setHelp': 'Только серверы набора, в форме, которую читают другие клиенты. Ключи и история остаются здесь.',
      'io.importL': 'Импорт',
      'io.file': 'Файл JSON',
      'io.text': 'или вставьте JSON',
      'io.ph': '{ "mcpServers": { "x": { "command": "npx", "args": ["-y", "pkg"] } } }',
      'io.importHelp': 'Серверы из Claude Desktop и Cursor принимаются как есть, файл реестра — тоже. Сервер, который уже есть в реестре, остаётся как был; наборы не импортируются.',
      'io.peek': 'к импорту {n} {serversW}: {list}',
      'io.peekSets': 'наборов в файле: {n} — наборы делаются в панели, поэтому не импортируются',
      'io.peekNone': 'в этом JSON нет серверов',
      'io.badJson': 'это не JSON: {err}',
      'io.badShape': 'ожидался объект mcpServers другого клиента или файл реестра',
      'io.doImport': 'Импортировать',
      'io.added': 'добавлены: {list}',
      'io.skipped': 'не добавлены: {list}',
      'io.noNew': 'нового нет: все эти серверы уже в реестре',
      'io.fail': 'импорт не удался: {msg}',
      'io.noData': 'панель не отдала реестр',
      'prompt.open': 'Промт',
      'prompt.title': 'Промт для агента',
      'prompt.sub': 'Один текст: вводная, инструменты набора со схемами и задача. Скопируйте его агенту.',
      'prompt.parts': 'Части',
      'prompt.task': 'Задача',
      'prompt.taskPh': 'что агент должен сделать этими инструментами',
      'prompt.intro': 'Вводная · необязательно',
      'prompt.introPh': 'кто агент и как себя вести',
      'prompt.introHelp': 'Пусто — подставится короткий вводный абзац о наборе.',
      'prompt.servers': 'Серверы · без выбора — все',
      'prompt.noServers': 'В наборе нет серверов — в тексте не будет инструментов.',
      'prompt.build': 'Собрать',
      'prompt.result': 'Готовый текст',
      'prompt.copy': 'копировать',
      'prompt.download': 'скачать .md',
      'prompt.stopped': 'Набор остановлен: в текст попадут только имена инструментов из сохранённого списка, без схем.',
      'prompt.notesLabel': 'примечания',
      'prompt.fail': 'не удалось собрать промт: {msg}',
      'prompt.taskRequired': 'Нужна задача: текст собирается вокруг неё.',
      'err.offline': 'панель не отвечает — проверьте, запущен ли mcprig',
      'err.http': 'HTTP {status} · {path}',
      'err.session': 'Сессия истекла — войдите снова',
      'err.signIn': 'Войти',
      'mock.name': 'name: строчные латинские буквы, цифры, - и _',
      'mock.exists': 'сервер {name} уже есть',
      'mock.httpUrl': 'http требует url',
      'mock.httpCmd': 'http не может иметь command',
      'mock.stdioCmd': 'stdio требует command',
      'mock.stdioUrl': 'stdio не может иметь url',
      'mock.sandboxStdio': 'sandbox допустим только для stdio',
      'mock.sandboxFields': 'sandbox: неизвестные поля: {list}',
      'mock.untrusted': 'тег untrusted требует sandbox: сервер без изоляции не стартует',
      'mock.exposeKind': 'expose: неизвестный вид "{kind}" (допустимо {list})',
      'mock.noServer': 'нет сервера {name}',
      'mock.noSet': 'нет набора {id}',
      'mock.oauthObject': 'oauth должен быть объектом',
      'mock.oauthPort': 'oauth.callbackPort должен быть целым числом от 0 до 65535',
      'mock.oauthSecretId': 'oauth.clientSecret требует oauth.clientId',
      'mock.oauthHttp': 'OAuth поддерживается только у удалённого сервера (transport: http)',
      'add.nameRequired': 'Укажите имя набора',
      'add.nameInvalid': 'имя: только строчные латинские буквы, цифры, дефис и подчёркивание',
      'busy.wait': 'идёт операция — повторите через мгновение'
    }
  };

  // Ошибки API приходят от демона по-русски: при en известные строки
  // переводятся здесь, неизвестные новые и произвольный runtime.error сервера
  // проходят как есть (страницу входа рисует Go, её тексты сюда не попадают).
  var API_ERR_EN = {
    'внутренняя ошибка — повторите; если повторяется, смотрите лог панели': 'internal error — try again; if it repeats, see the panel log',
    'внутренняя ошибка, подробности в логе': 'internal error, see the log for details',
    'метод не разрешён': 'method not allowed',
    'нужна авторизация': 'authorization required',
    'запрос пришёл с чужого сайта — откройте панель по её адресу': 'the request came from a foreign site — open the panel at its own address',
    'Origin: null не принимается — откройте панель по её адресу': 'Origin: null is not accepted — open the panel at its own address',
    'origin не совпадает с хостом': 'origin does not match the host',
    'не хватает заголовка Origin': 'the Origin header is missing',
    'браузерный запрос без Origin — отказ': 'a browser request without Origin is refused',
    'тело запроса должно быть JSON': 'the request body must be JSON',
    'не удалось прочитать тело запроса': 'could not read the request body',
    'тело запроса больше 1 МБ': 'the request body is over 1 MB',
    'тело запроса больше 32 МБ': 'the request body is over 32 MB',
    'нужен объект mcpServers': 'an mcpServers object is required',
    'нужен параметр set': 'the set parameter is required',
    'entry: ожидался объект сервера': 'entry: expected a server object',
    'entry: нужно имя сервера': 'entry: a server name is required',
    'нужен server или entry': 'server or entry is required',
    'нужно имя инструмента': 'a tool name is required',
    'нужен uri': 'a uri is required',
    'нужно имя промпта': 'a prompt name is required',
    'ожидался JSON-объект': 'expected a JSON object',
    'неверные данные реестра': 'invalid registry data',
    'имя набора: строчные латинские буквы, цифры, дефис и подчёркивание': 'set name: lowercase latin letters, digits, hyphen and underscore',
    'token: ожидался токен строкой': 'token: expected a token string',
    'идентификатор набора не годится для пути': 'the set id cannot be used as a path',
    'имя скилла выходит за каталог набора': 'the skill name escapes the set directory',
    'скилл вне лимитов загрузчика': 'the skill is outside the loader limits',
    'описание и тело должны быть в UTF-8': 'description and body must be UTF-8',
    'OpenBao не настроен: нужны BAO_ADDR и BAO_TOKEN': 'OpenBao is not configured: BAO_ADDR and BAO_TOKEN are required',
    'store: допустимо local или openbao': 'store: local or openbao only',
    'секрет не найден': 'secret not found',
    'нужны server и skill или all: true': 'server and skill, or all: true, are required',
    'менеджер остановлен — перезапустите mcprig': 'the manager is stopped — restart mcprig',
    'требуется вход — авторизуйте сервер в наборе на панели': 'sign-in required — authorize the server in the set on the panel',
    'токен сохранён': 'token saved',
    'сервер подключился без OAuth — токен не понадобился': 'the server connected without OAuth — no token was needed',
    'набор не запущен, схемы недоступны': 'the set is not running, schemas are unavailable',
    'часть инструментов взята из tools.lock.json: схемы недоступны': 'some tools were taken from tools.lock.json: schemas are unavailable',
    'у набора нет активного ключа — каталог недоступен': 'the set has no active key — the catalog is unavailable',
    'набор не найден': 'set not found',
    'набор не запущен': 'the set is not running',
    'набор не запущен: нет активного ключа — конфигурация не собрана, выдайте ключ': 'the set is not running: there is no active key — the configuration was not built, issue a key',
    'задача не задана': 'the task is not set',
    'у набора нет активного ключа': 'the set has no active key',
    'нет в ответе list_servers': 'missing from the list_servers response'
  };

  var API_ERR_RULES = [
    [/^набор (.+) не найден$/, 'set $1 not found'],
    [/^сервер (.+) не найден в наборе (.+)$/, 'server $1 not found in set $2'],
    [/^сервер (.+) не найден$/, 'server $1 not found'],
    [/^нет ключа (.+) у набора (.+)$/, 'no key $1 in set $2'],
    [/^нет ключа (.+)$/, 'no key $1'],
    [/^секрет (.+) не найден: секрет не найден$/, 'secret $1 not found'],
    [/^сервер (.+) уже есть в наборе$/, 'server $1 is already in the set'],
    [/^сервер (.+) уже есть$/, 'server $1 already exists'],
    [/^сервер (.+) указан в наборе дважды$/, 'server $1 is listed twice in the set'],
    [/^набор (.+) уже есть$/, 'set $1 already exists'],
    [/^id набора (.+) не подходит под шаблон (.*)$/, 'set id $1 does not match the pattern $2'],
    [/^в реестре нет серверов: (.*)$/, 'there are no servers in the registry: $1'],
    [/^порт (\d+) занят другим процессом — возможно, это набор от прежней панели.*$/, 'port $1 is taken by another process — possibly a set left by a previous panel; stop it or choose another port'],
    [/^порт (\d+) занят набором (.+)$/, 'port $1 is taken by set $2'],
    [/^порт (\d+) занят процессом.*$/, 'port $1 is taken by another process'],
    [/^порт (\d+) не слушает — набор не поднялся$/, 'port $1 is not listening — the set did not come up'],
    [/^свободных портов в диапазоне (\d+)[–-](\d+) нет — освободите порт или смените диапазон$/, 'no free port in range $1-$2 — free a port or change the range'],
    [/^у набора (.+) нет активного ключа.*$/, 'set $1 has no active key — issue a new one'],
    [/^у набора (.+) уже (\d+) действующих ключей.*$/, 'set $1 already has $2 active keys — revoke one'],
    [/^у набора (.+) нет профилей — задайте profiles в записи набора$/, 'set $1 has no profiles — set profiles in the set entry'],
    [/^неизвестный профиль (.+); доступны: (.*)$/, 'unknown profile $1; available: $2'],
    [/^нужен перезапуск: (.*)$/, 'restart required: $1'],
    [/^перезапуск не дождался: (.*)$/, 'restart timed out: $1'],
    [/^набор (.+) не запущен — нажмите «Запустить»$/, 'set $1 is not running — press "Start"'],
    [/^набор не ответил за (.+)$/, 'the set did not answer within $1'],
    [/^переменная (.+): источник не найден \(OpenBao, env\.json, окружение\) — (.*); набор (.+) не запущен$/, 'variable $1: source not found (OpenBao, env.json, environment) — $2; set $3 is not running'],
    [/^переменная (.+): источник не найден \(OpenBao, env\.json, окружение\); набор (.+) не запущен$/, 'variable $1: source not found (OpenBao, env.json, environment); set $2 is not running'],
    [/^токен сохранён; перезапуск набора не удался: (.*)$/, function (m, tail) { return 'token saved; the set restart failed: ' + apiErrText(tail); }],
    [/^сервер подключился без OAuth — токен не понадобился; перезапуск набора не удался: (.*)$/, function (m, tail) { return 'the server connected without OAuth — no token was needed; the set restart failed: ' + apiErrText(tail); }],
    [/^каталог набора недоступен: (.*)$/, 'the set catalog is unavailable: $1'],
    [/^list_commands: ответ не разобран: (.*)$/, 'list_commands: the response could not be parsed: $1'],
    [/^(.+): список не разобран$/, '$1: the list could not be parsed'],
    [/^набор падал (\d+) раз, последний код (\d+)$/, 'the set crashed $1 times, last exit code $2'],
    [/^(.+): обязательное поле — заполните его$/, '$1: required field'],
    [/^command: ожидалась строка или массив строк$/, 'command: expected a string or an array of strings'],
    [/^(.+): ожидалась строка$/, '$1: expected a string'],
    [/^(.+): ожидался объект$/, '$1: expected an object'],
    [/^(.+): ожидался массив строк$/, '$1: expected an array of strings'],
    [/^(.+): ожидалось true или false$/, '$1: expected true or false'],
    [/^sandbox: неизвестные поля: (.*)$/, 'sandbox: unknown fields: $1'],
    [/^в имени допустимы строчные латинские буквы, цифры, дефис и подчёркивание$/, 'the name allows lowercase latin letters, digits, hyphen and underscore'],
    [/^транспорт: только stdio или http$/, 'transport: only stdio or http'],
    [/^нужен ровно один из них: command\[\] или url$/, 'exactly one is required: command[] or url'],
    [/^для транспорта stdio нужен command\[\]$/, 'stdio transport needs command[]'],
    [/^для транспорта http нужен url$/, 'http transport needs url'],
    [/^cwd допустим только для транспорта stdio$/, 'cwd is allowed for stdio transport only'],
    [/^порт должен быть целым числом в диапазоне (\d+)[–-](\d+)$/, 'port must be an integer in range $1-$2'],
    [/^idle_timeout: (.+) — нужна длительность Go, например 10m или 0$/, 'idle_timeout: $1 — needs a Go duration, e.g. 10m or 0'],
    [/^(\w+): "([^"]*)" — нужна длительность Go, например 10m или 0$/, '$1: "$2" needs a Go duration, for example 10m or 0'],
    [/OAuth поддерживается только у удалённого сервера.*$/, 'OAuth is supported for a remote server only (transport: http)'],
    [/^skills\.dir: (.+) выходит за каталог набора$/, 'skills.dir: $1 is outside the set directory'],
    [/^skills\.dir (.+): обратный слэш не допускается$/, 'skills.dir $1: backslash is not allowed'],
    [/^skills\.dir (.+): нужен относительный путь$/, 'skills.dir $1: a relative path is required'],
    [/^skills\.dir (.+): «\.» и «\.\.» не допускаются$/, 'skills.dir $1: "." and ".." are not allowed'],
    [/^skills\.dir (.+): путь должен быть очищен$/, 'skills.dir $1: the path must be clean'],
    [/^skills\.dir (.+): (.*)$/, 'skills.dir $1: $2'],
    [/^имя скилла "(.+)": нужно (.*)$/, 'skill name "$1": must be $2'],
    [/^имя (.+): нужно (.*)$/, 'name $1: must be $2'],
    [/^имя (.+) зарезервировано маршрутом одобрения$/, 'name $1 is reserved by the approval route'],
    [/^описание: длина (\d+) вне (\d+)\.\.(\d+)$/, 'description: length $1 is outside $2..$3'],
    [/^ресурсов (\d+): допустимо не больше (\d+) с SKILL\.md$/, 'resources: $1, at most $2 with SKILL.md'],
    [/^путь ресурса (.+) повторяется$/, 'resource path $1 is repeated'],
    [/^путь ресурса (.+) выходит за каталог скилла$/, 'resource path $1 is outside the skill directory'],
    [/^размер скилла (\d+) байт превышает (\d+)$/, 'skill size $1 bytes exceeds $2'],
    [/^(.+) должен начинаться с frontmatter$/, '$1 must start with frontmatter'],
    [/^(.+): frontmatter не закрыт$/, '$1: frontmatter is not closed'],
    [/^скилл (.+) не найден в каталоге набора$/, 'skill $1 not found in the set catalog'],
    [/^скилл (.+) уже есть в каталоге набора$/, 'skill $1 is already in the set catalog'],
    [/^скилл (.+) вне лимитов загрузчика: скилл вне лимитов загрузчика$/, 'skill $1 is outside the loader limits'],
    [/^скилл (.+) вне лимитов загрузчика: скилл вне лимитов загрузчика: файлов больше (\d+)$/, 'skill $1 is outside the loader limits: files exceed $2'],
    [/^скилл (.+) вне лимитов загрузчика: скилл вне лимитов загрузчика: суммарный размер больше (\d+) байт$/, 'skill $1 is outside the loader limits: total size exceeds $2 bytes'],
    [/^скилл вне лимитов загрузчика: файлов больше (\d+)$/, 'the skill is outside the loader limits: files exceed $1'],
    [/^скилл вне лимитов загрузчика: суммарный размер больше (\d+) байт$/, 'the skill is outside the loader limits: total size exceeds $1 bytes'],
    [/^(скилл|каталог скилла|запись скилла|очистка скилла|удаление скилла) (.+): не найдено$/, 'skill $2: not found'],
    [/^каталог скиллов: не найдено$/, 'skill catalog: not found'],
    [/^(скилл|каталог скилла|запись скилла|очистка скилла|удаление скилла) (.+): нет доступа$/, 'skill $2: access denied'],
    [/^каталог скиллов: нет доступа$/, 'skill catalog: access denied'],
    [/^(скилл|каталог скилла|запись скилла|очистка скилла|удаление скилла) (.+): путь выходит за каталог набора \(симлинк\)$/, 'skill $2: the path escapes the set directory (symlink)'],
    [/^каталог скиллов: путь выходит за каталог набора \(симлинк\)$/, 'skill catalog: the path escapes the set directory (symlink)'],
    [/^(.+): путь выходит за каталог набора \(симлинк\)$/, '$1: the path escapes the set directory (symlink)'],
    [/^(.+): нет доступа$/, '$1: access denied'],
    [/^(.+): не найдено$/, '$1: not found'],
    [/^нечего одобрять: (.+) не менялся или неизвестен$/, 'nothing to approve: $1 did not change or is unknown'],
    [/^нечего одобрять: (.*)$/, 'nothing to approve: $1'],
    [/^не удалось создать временный файл для (.+)$/, 'could not create a temporary file for $1'],
    [/^переменная \$\{(.+)\} — служебная, её нельзя подставлять в сервер$/, 'variable ${$1} is reserved and cannot be substituted into a server'],
    [/^ссылка \{file:…\} в (.+) отклонена: файл читается с диска; подключите секрет через \$\{VAR\}$/, 'the file reference in $1 is rejected: the file is read from disk; connect a secret via ${VAR}'],
    [/^(.+): ссылка \{file:…\} не поддерживается — подключите секрет через \$\{VAR\}$/, '$1: the file reference is not supported — connect a secret via ${VAR}'],
    [/^переменная (.+): имя должно быть вида A-Za-z_$/, 'variable $1: the name must look like A-Za-z_'],
    [/^нет переменной (.+)$/, 'no variable $1'],
    [/^поле (.+) не может быть пустым$/, 'field $1 cannot be empty'],
    [/^хост (.+) не разрешён — добавьте его в MCPRIG_ALLOWED_HOSTS$/, 'host $1 is not allowed — add it to MCPRIG_ALLOWED_HOSTS'],
    [/^не удалось записать конфигурацию набора (.+): (.*)$/, 'could not write the configuration of set $1: $2'],
    [/^не удалось собрать конфигурацию набора (.+): (.*)$/, 'could not build the configuration of set $1: $2'],
    [/^не удалось открыть лог набора (.+): (.*)$/, 'could not open the log of set $1: $2'],
    [/^не удалось запустить набор (.+): (.*)$/, 'could not start set $1: $2'],
    [/^не удалось собрать метку перезагрузки набора (.+): (.*)$/, 'could not build the reload marker of set $1: $2'],
    [/^не удалось записать запрос перезагрузки набора (.+): (.*)$/, 'could not write the reload request of set $1: $2'],
    [/^не удалось послать SIGHUP: (.*)$/, 'could not send SIGHUP: $1'],
    [/^резервная копия реестра: (.*)$/, 'registry backup: $1'],
    [/^перезапуск набора (.+) не прошёл: порт (\d+) занят \(демо\)$/, 'the restart of set $1 failed: port $2 is taken (demo)'],
    [/^набор (.+) не поднялся: порт (\d+) не слушает$/, 'set $1 did not come up: port $2 is not listening'],
    [/^сервер (.+) не входит в набор (.+)$/, 'server $1 is not part of set $2']
  ];

  function apiErrText(msg) {
    if (lang === 'ru' || !msg) { return msg; }
    if (Object.prototype.hasOwnProperty.call(API_ERR_EN, msg)) { return API_ERR_EN[msg]; }
    for (var i = 0; i < API_ERR_RULES.length; i++) {
      var re = API_ERR_RULES[i][0];
      if (!re.test(msg)) { continue; }
      if (typeof API_ERR_RULES[i][1] === 'function') {
        return msg.replace(re, API_ERR_RULES[i][1]);
      }
      return msg.replace(re, API_ERR_RULES[i][1]);
    }
    return msg;
  }

  var LANG_KEY = 'mcprig.lang';
  var lang = 'en';
  try {
    var savedLang = localStorage.getItem(LANG_KEY);
    if (savedLang === 'ru' || savedLang === 'en') { lang = savedLang; }
  } catch (e) { /* приватный режим */ }

  // склонения: у ru три формы, у en две — ради «1 набор» против «5 наборов»
  var PLURAL = {
    set: { en: ['set', 'sets'], ru: ['набор', 'набора', 'наборов'] },
    server: { en: ['server', 'servers'], ru: ['сервер', 'сервера', 'серверов'] },
    call: { en: ['call', 'calls'], ru: ['вызов', 'вызова', 'вызовов'] },
    tool: { en: ['tool', 'tools'], ru: ['инструмент', 'инструмента', 'инструментов'] },
    client: { en: ['client', 'clients'], ru: ['клиент', 'клиента', 'клиентов'] },
    line: { en: ['line', 'lines'], ru: ['строка', 'строки', 'строк'] },
    key: { en: ['key', 'keys'], ru: ['ключ', 'ключа', 'ключей'] },
    skill: { en: ['skill', 'skills'], ru: ['скилл', 'скилла', 'скиллов'] }
  };

  function word(n, kind) {
    // неизвестный род — не повод ронять рендер: отдаём само слово
    if (!PLURAL[kind]) { return kind; }
    var f = PLURAL[kind][lang];
    if (lang !== 'ru') { return n === 1 ? f[0] : f[1]; }
    if (n % 10 === 1 && n % 100 !== 11) { return f[0]; }
    if (n % 10 >= 2 && n % 10 <= 4 && (n % 100 < 12 || n % 100 > 14)) { return f[1]; }
    return f[2];
  }

  function t(k, v) {
    var s = (DICT[lang] && DICT[lang][k]) || DICT.en[k] || k;
    if (!v) { return s; }
    return s.replace(/\{(\w+)\}/g, function (m, name) {
      return v[name] == null ? m : String(v[name]);
    });
  }

  // числа и даты — через Intl: разделители и порядок частей следуют языку
  var LOCALE = { en: 'en-US', ru: 'ru-RU' };
  var FMT = {};

  function fmtCached(key, opts) {
    var id = lang + '|' + key;
    return FMT[id] || (FMT[id] = new Intl.DateTimeFormat(LOCALE[lang], opts));
  }

  function numFmt(opts) {
    var id = lang + '|n|' + JSON.stringify(opts || {});
    return FMT[id] || (FMT[id] = new Intl.NumberFormat(LOCALE[lang], opts || {}));
  }

  function applyStatic() {
    document.documentElement.setAttribute('lang', lang);
    [].forEach.call(document.querySelectorAll('[data-i18n]'), function (n) {
      n.textContent = t(n.dataset.i18n);
    });
    [].forEach.call(document.querySelectorAll('[data-i18n-aria]'), function (n) {
      n.setAttribute('aria-label', t(n.dataset.i18nAria));
    });
    [].forEach.call(document.querySelectorAll('[data-i18n-title]'), function (n) {
      n.setAttribute('title', t(n.dataset.i18nTitle));
    });
    [].forEach.call(document.querySelectorAll('[data-i18n-ph]'), function (n) {
      n.setAttribute('placeholder', t(n.dataset.i18nPh));
    });
  }

  /* ---------- страницы панели ----------
     Адрес называет открытую страницу и то, что на ней открыто: #/ — обзор
     хоста, #/sets — наборы, #/set/<id>/<вкладка> — вкладка набора,
     #/stats/<период> — срез, #/servers и #/vars — остальное. Неизвестная
     вкладка — обзор набора, неизвестный адрес — список наборов: ссылка не
     должна вести в пустоту. */
  var TABS = ['overview', 'servers', 'keys', 'tools', 'search', 'skills', 'calls', 'logs'];
  var PERIODS = ['today', '7d', '30d', 'archive'];

  function pageOf(hash) {
    if (hash === '' || hash === '#' || /^#\/$/.test(hash)) { return 'host'; }
    if (/^#\/set\/[^/]+/.test(hash) || /^#\/sets(\/|$)/.test(hash)) { return 'sets'; }
    if (/^#\/stats\//.test(hash)) { return 'stats'; }
    if (/^#\/servers$/.test(hash)) { return 'servers'; }
    if (/^#\/vars$/.test(hash)) { return 'vars'; }
    return 'sets';
  }

  // один разбор адреса на всех: страница, набор и вкладка достаются из hash
  // одинаково — и на старте, и на hashchange, и когда hash пишет сама панель
  function routeOf(hash) {
    var h = hash || '';
    var m = /^#\/set\/([^/?#]+)(?:\/([^/?#]+))?/.exec(h);
    if (m) {
      var tab = m[2] || 'overview';
      return { page: 'sets', set: m[1], tab: TABS.indexOf(tab) < 0 ? 'overview' : tab };
    }
    var s = /^#\/stats\/([a-z0-9]+)/.exec(h);
    if (s) { return { page: 'stats', period: PERIODS.indexOf(s[1]) >= 0 ? s[1] : 'today' }; }
    if (/^#\/stats\//.test(h)) { return { page: 'stats', period: 'today' }; }
    return { page: pageOf(h) };
  }

  // набор и вкладка из адреса выбираются сразу, данные подтягивает первый /api/state
  var link = routeOf(location.hash);
  var st = {
    sets: [], servers: [], sel: link.set || null,
    health: null, calls: null, kpi: null, env: null, logKey: '', logLines: null, logErr: '', errTimer: 0, busy: false, boot: !!link.set,
    callsErr: '', kpiErr: '', keyProfile: '', keyProfileMissing: false, searchDraft: null, authMode: undefined,
    version: '',
    // issuedKey — ключ, показанный в плашке «показывается один раз»: плашку
    // гасит только его отзыв, чужой отзыв её не трогает
    issuedKey: '',
    // probe — доказательства строки «Проверить»: они свежее кэша health (15 с)
    probeTools: {}, probeHealth: {}, healthBusy: false,
    // setTools — каталог набора по серверам (id → {сервер: сколько инструментов})
    setTools: {},
    tab: link.tab || 'overview', page: link.page, railPref: '',
    // list — страница «Наборы» без набора в адресе: показывается список, а не обзор
    list: link.page === 'sets' && !link.set,
    // host — что показать на обзоре хоста: серверы по каждому набору и
    // дескрипторы инструментов, ожидающие подтверждения
    host: {
      servers: null, pending: null, busy: false, at: '',
      calls: [], callsErr: '', callsUnreachable: [], callsErrors: [],
      kpi: null, kpiErr: ''
    },
    // tools — дескрипторы выбранного набора целиком; toolsFilter — выбранный сервер,
    // toolsQuery — поиск по имени инструмента и сервера
    tools: null, toolsFilter: '', toolsQuery: '',
    // expired — сессия панели кончилась: данные скрыты, опрос остановлен
    expired: false,
    // skills — ответ GET /api/sets/<id>/skills выбранного набора: состав,
    // переключатель и ошибки каталога; null — ещё не загружен или отказ
    skills: null,
    // mock — состояние демо-реестра, правки в нём живут до перезагрузки;
    // srvEditing/srvReturn — какая строка открыта в форме и куда вернётся фокус
    mock: null, mockEnv: null, srvEditing: '', srvReturn: null,
    // исходный OAuth правимого сервера: по нему пустой блок снимается, а
    // маска секрета на PUT остаётся «оставить сохранённый»
    srvOauth: false, srvSecret: false,
    // skillEditing — имя скилла в форме правки ('' — создание), skillReturn — куда вернуть фокус
    skillEditing: '', skillReturn: null,
    // skillLoaded — форма правки дождалась тела и ресурсов; до этого сохранение запрещено
    skillLoaded: false,
    // фильтры статистики живут в query-адресе рядом с периодом в hash: ссылка
    // помнит срез, reload/«назад»/«вперёд» его восстанавливают; s-set=all — все наборы
    st: {
      period: link.period || 'today', set: statsSetFromUrl(),
      setFixed: queryGet('s-set') !== '',
      server: queryGet('s-server'), tool: queryGet('s-tool'), client: queryGet('s-client'),
      seq: 0, data: null, facets: null, facetKey: '', err: ''
    },
    // paged — открыта вторая страница вызовов: тикер её не перезаписывает.
    // callsSeq — номер загрузки первой страницы: ответ догрузки из прошлого
    // окна отбрасывается, иначе он допишется в уже заменённый список
    callsMore: { paged: false, busy: false, full: false, err: '' }, callsSeq: 0
  };

  /* ---------- мелочи ---------- */

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) { n.className = cls; }
    if (text != null) { n.textContent = String(text); }
    return n;
  }

  // isolation из list_servers/health: bwrap — норма, «без изоляции: причина» —
  // предупреждение, «нет: конфиг отвергнут» — ошибка. Поля нет — маркера нет.
  function isoOf(v) {
    if (!v) { return null; }
    if (v === 'bwrap') { return { cls: 'iso-ok', label: 'bwrap', title: t('iso.okTip') }; }
    // префиксы приходят из бэкенда по-русски: это контракт поля isolation, а не текст панели
    if (v.indexOf('без изоляции') === 0) { return { cls: 'iso-warn', label: t('iso.none'), title: v }; }
    if (v.indexOf('нет:') === 0) { return { cls: 'iso-err', label: t('iso.rejected'), title: t('iso.rejectedTip') }; }
    return { cls: 'iso-warn', label: v, title: v };
  }

  function fmtN(v) { return v == null || v === '' ? '—' : numFmt().format(Number(v)); }

  function fmtBytes(v) {
    if (v == null) { return '—'; }
    if (v < 10240) { return fmtN(v) + ' ' + t('unit.b'); }
    return fmtN(Math.round(v / 1024)) + ' ' + t('unit.kb');
  }

  // schemaLine — вес list_commands набора: байты и токены. Число инструментов
  // стоит рядом отдельным полем (#meta-tools), второй раз его не печатаем.
  function schemaLine(s) {
    if (!s) { return '—'; }
    return t('schema.line', {
      bytes: fmtBytes(s.schemaBytes), tokens: fmtN(s.schemaTokens),
      tok: t('unit.tokens')
    });
  }

  // проценты — Intl: ставит "4.8%" в английском и "4,8 %" в русском; пробел перед знаком убираем
  function pct(fail, all) {
    if (!all) { return '—'; }
    return numFmt({ style: 'percent', minimumFractionDigits: 1, maximumFractionDigits: 1 }).format(fail / all).replace(/\s+%/, '%');
  }

  function mins(n) { return (n < 10 ? '0' : '') + n; }

  // время и даты — Intl: у ru dd.mm.yyyy и 24-часовой вид, у en свои разделители
  function clock(iso) {
    var d = iso ? new Date(iso) : new Date();
    if (isNaN(d.getTime())) { return '—'; }
    return fmtCached('clock', { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' }).format(d);
  }

  function hm(ms) {
    return fmtCached('hm', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(new Date(ms));
  }

  // хвост вызовов переходит через сутки: у не-сегодняшней строки день важнее секунд
  function clockAt(v) {
    var d = new Date(v);
    if (isNaN(d.getTime())) { return '—'; }
    var n = new Date();
    if (d.getFullYear() === n.getFullYear() && d.getMonth() === n.getMonth() && d.getDate() === n.getDate()) {
      return clock(v);
    }
    return fmtCached('clockAt', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(d);
  }

  function day(iso) {
    var d = new Date(iso);
    if (isNaN(d.getTime())) { return '—'; }
    return fmtCached('day', { day: '2-digit', month: '2-digit', year: 'numeric' }).format(d);
  }

  // подпись месячного столбца в «Архиве»: MM.YYYY
  function mon(iso) {
    var d = new Date(iso);
    if (isNaN(d.getTime())) { return '—'; }
    return fmtCached('mon', { month: '2-digit', year: 'numeric' }).format(d);
  }

  function uptime(set) {
    var from = set.runtime && set.runtime.startedAt;
    if (!set.runtime || !set.runtime.running || !from) { return '—'; }
    var s = Math.max(0, (Date.now() - new Date(from).getTime()) / 1000);
    var h = Math.floor(s / 3600), m = Math.floor(s % 3600 / 60);
    return h ? h + ' ' + t('unit.h') + ' ' + mins(m) + ' ' + t('unit.m') : m + ' ' + t('unit.m');
  }

  function setState(set) {
    var r = (set && set.runtime) || {};
    if (r.running) { return { cls: 'ok', text: t('status.running') }; }
    if (r.error || (r.exitCode != null && r.exitCode > 0)) { return { cls: 'err', text: t('status.failed') }; }
    return { cls: 'warn', text: t('status.stopped') };
  }

  function ms(v) { return v == null ? '—' : t('unit.ms', { n: fmtN(v) }); }

  // Строка таблицы вызовов: пара «колонка, класс». data-col нужен узкому экрану —
  // там запись читается сверху вниз, а не подпись-значение вразнобой.
  function callRow(cols) {
    var tr = el('tr');
    cols.forEach(function (c) {
      var td = tr.appendChild(el('td'));
      if (c[1]) { td.className = c[1]; }
      td.dataset.col = c[0];
    });
    return tr;
  }

  /* ---------- синхронизация списков ---------- */

  // Обновляет узлы по ключу: существующие правятся на месте, лишние убираются.
  function sync(box, items, key, make, fill) {
    var map = box.__map || (box.__map = new Map());
    var seen = new Set();
    items.forEach(function (item, i) {
      var k = key(item, i);
      seen.add(k);
      var node = map.get(k);
      if (!node) { node = make(item); map.set(k, node); }
      fill(node, item, i);
      var cur = box.children[i];
      if (cur !== node) { box.insertBefore(node, cur || null); }
    });
    map.forEach(function (node, k) {
      if (!seen.has(k)) { box.removeChild(node); map.delete(k); }
    });
  }

  function show(node, on) { if (node) { node.hidden = !on; } }

  // после удаления строки фокус — на соседнюю строку или осмысленный запасной
  // элемент, а не в body
  function focusRowAfter(body, index, selector, fallback) {
    if (body) {
      var rows = [].slice.call(body.children);
      var order = [];
      for (var i = Math.max(0, index); i < rows.length; i++) { order.push(rows[i]); }
      for (var j = Math.min(index - 1, rows.length - 1); j >= 0; j--) { order.push(rows[j]); }
      for (var k = 0; k < order.length; k++) {
        var node = order[k].querySelector(selector);
        if (node && !node.hidden && !node.disabled && node.offsetParent !== null) {
          node.focus();
          return;
        }
      }
    }
    if (fallback && fallback.focus) { fallback.focus(); }
  }

  // Карта «{id: причина}» из ответа — одной строкой: так приходят reloadErrors и failed.
  function reloadReason(m) {
    if (!m) { return ''; }
    return Object.keys(m).filter(function (k) { return m[k]; })
      .map(function (k) { return k + ': ' + apiErrText(m[k]); }).join('; ');
  }

  /* ---------- сеть ---------- */

  function mockName(path) {
    if (path.indexOf('/api/state') === 0) { return 'state'; }
    if (path.indexOf('/api/env') === 0) { return 'env'; }
    // у каждого набора свой health: иначе статусы соседей переезжают между наборами
    var m = /^\/api\/sets\/([^/]+)\/servers$/.exec(path);
    if (m) { return 'set-' + m[1] + '-servers'; }
    if (/\/logs/.test(path)) { return 'logs'; }
    if (path.indexOf('/api/calls') === 0) { return 'calls'; }
    return 'state';
  }

  // Карантин в демо: файл читается один раз, дальше состояние живёт в st.mockTools,
  // иначе кнопка «Одобрить» в демо ничего бы не меняла.
  function mockTools() {
    if (!st.mockTools) {
      st.mockTools = fetch('mock/tools.json', { credentials: 'same-origin' })
        .then(function (r) { return r.json(); });
    }
    return st.mockTools.then(function (d) { return { tools: d.tools || [] }; });
  }

  // Скиллы в демо: список из файла, а переключатель — из записи набора в st.mock,
  // иначе PUT менял бы ответ, а следующий GET снова отдавал бы прежнее значение.
  function mockSkills(path) {
    if (!st.mockSkills) {
      st.mockSkills = fetch('mock/skills.json', { credentials: 'same-origin' })
        .then(function (r) { return r.json(); });
    }
    var m = /^\/api\/sets\/([^/]+)\/skills(?:\/([^/]+))?$/.exec(path);
    var id = decodeURIComponent(m[1]);
    var name = m[2] ? decodeURIComponent(m[2]) : '';
    return st.mockSkills.then(function (d) {
      var set = st.mock && st.mock.sets.filter(function (s) { return s.id === id; })[0];
      var sc = (set && set.skills) || {};
      if (name) {
        // В демо тело и ресурсы живут в памяти после первой правки; у скиллов
        // из файла тело пустое, но форма открывается и сохраняется как живая.
        if (!st.mockSkillDocs) { st.mockSkillDocs = {}; }
        var key = id + '/' + name;
        if (st.mockSkillDocs[key]) { return st.mockSkillDocs[key]; }
        var row = (d.skills || []).filter(function (r) {
          return r.name === name && r.origin === 'set';
        })[0];
        if (!row) { throw new Error(t('skills.fail') + ' · ' + name); }
        st.mockSkillDocs[key] = { name: name, description: row.description || '', body: '', resources: [] };
        return st.mockSkillDocs[key];
      }
      return {
        enabled: sc.enabled !== false, dir: d.dir || 'skills', skills: d.skills || [],
        counts: d.counts, errors: d.errors || [], lock: d.lock || []
      };
    });
  }

  // Переменные в демо: файл читается один раз, дальше список живёт в st.mockEnv,
  // иначе PUT/DELETE меняли бы ответ, а следующий GET снова отдавал бы файл.
  function mockEnv() {
    if (!st.mockEnv) {
      st.mockEnv = fetch('mock/' + mockName('/api/env') + '.json', { credentials: 'same-origin' })
        .then(function (r) { return r.json(); });
    }
    return st.mockEnv;
  }

  // Демо повторяет контракт /api/calls: limit и курсор (before, before_seq;
  // строго раньше). Иначе «Показать ещё» в демо нечего показать, а адрес
  // запроса расходится с живым.
  function mockCallsPage(data, path) {
    var q = new URLSearchParams(path.split('?')[1] || '');
    var limit = parseInt(q.get('limit'), 10) || 0;
    var before = q.get('before');
    var beforeSeq = parseInt(q.get('before_seq'), 10) || 0;
    var id = q.get('set');
    var rows = data.calls || [];
    // демон отдаёт строки одного набора, значит и режем окно после сужения
    if (id) { rows = rows.filter(function (r) { return !r.set || r.set === id; }); }
    if (before) {
      var edge = new Date(before).getTime();
      rows = rows.filter(function (r) {
        var t = new Date(r.time).getTime();
        if (t !== edge) { return t < edge; }
        return beforeSeq > 0 && (r.seq || 0) < beforeSeq;
      });
    }
    data.calls = limit > 0 ? rows.slice(0, limit) : rows;
  }

  // Демон отдаёт строки, где имя сервера стоит отдельным словом, — мок так же:
  // граница слова у него wordByte, а точка в ней тоже буква (serena.mcp ≠ serena).
  function mockServerLog(data, path) {
    var m = /\/servers\/([^/]+)\/logs(\?|$)/.exec(path);
    if (!m) { return; }
    var name = decodeURIComponent(m[1]).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    var re = new RegExp('(^|[^A-Za-z0-9_.-])' + name + '([^A-Za-z0-9_.-]|$)');
    data.logs = (data.logs || []).filter(function (l) { return re.test(l); });
  }

  function get(path) {
    if (MOCK) {
      // реестр в демо-режиме живёт в памяти: правка должна быть видна сразу
      if (st.mock && path.indexOf('/api/state') === 0) {
        return Promise.resolve(Object.assign({}, st.mock, { servers: mockServersOut() }));
      }
      // список карантина в демо живёт в памяти: одобрение должно быть видно сразу
      if (/^\/api\/sets\/[^/]+\/tools$/.test(path)) { return mockTools(); }
      // скиллы в демо: переключатель живёт в записи набора, список — в файле
      if (/^\/api\/sets\/[^/]+\/skills(?:\/[^/]+)?$/.test(path)) { return mockSkills(path); }
      // переменные в демо живут в памяти: PUT/DELETE должны менять список сразу
      if (path.indexOf('/api/env') === 0) { return mockEnv(); }
      // срезы считаются из строк, а не читаются готовым файлом: иначе фильтры
      // в демо не на что влиять и цифры врут
      if (path.indexOf('/api/stats') === 0) { return Promise.resolve(mockStats(path)); }
    }
    // запрос мока сохраняет query — в сети видно тот же before, что ушёл бы демону
    var qs = path.indexOf('?') > 0 ? path.slice(path.indexOf('?')) : '';
    var url = MOCK ? 'mock/' + mockName(path) + '.json' + qs : path;
    return fetch(url, { credentials: 'same-origin', headers: { Accept: 'application/json' } })
      .catch(function () { throw new Error(t('err.offline')); })
      .then(function (r) {
        if (r.status === 401) { throw sessionErr(); }
        if (r.status === 404) { return null; }
        if (!r.ok) { throw new Error(t('err.http', { status: r.status, path: path })); }
        return r.json();
      })
      .then(function (d) {
        if (d && d.login === true) { throw sessionErr(); }
        if (MOCK && d && path.indexOf('/api/state') === 0 && !st.mock) { st.mock = d; }
        if (MOCK && d && path.indexOf('/api/calls') === 0) { mockCallsPage(d, path); }
        if (MOCK && d && /\/servers\/[^/]+\/logs/.test(path)) { mockServerLog(d, path); }
        if (MOCK && d && path.indexOf('/api/state') === 0 && st.mock) {
          return Object.assign({}, d, { servers: mockServersOut() });
        }
        return d;
      });
  }

  // quiet — у действия своя строка ошибки рядом с кнопкой, и верхняя плашка
  // сказала бы то же второй раз
  function send(method, path, body, quiet) {
    if (MOCK) { return mockSend(method, path, body); }
    return fetch(path, {
      method: method,
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
      body: body ? JSON.stringify(body) : method === 'POST' ? '{}' : undefined
    }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (data) {
        if (r.status === 401 || (data && data.login === true)) { throw sessionErr(); }
        if (!r.ok) { throw new Error(apiErrText(data.error || ('HTTP ' + r.status))); }
        return data;
      });
    }).catch(function (e) {
      if (!quiet) { fail(e.message || String(e)); }
      throw e;
    });
  }

  /* ---------- мок: запись в реестр ----------
     Демо-режим отвечает как реестр: иначе редактор говорит «сохранено» про
     сервер, который настоящий демон отверг бы. Правила повторяют
     internal/registry (имя, транспорт) и internal/config (песочница, теги). */

  var MOCK_SANDBOX_KEYS = ['mode', 'onUnavailable', 'ro', 'rw', 'network', 'memoryMb', 'pids', 'timeoutSec'];
  var MOCK_EXPOSE_KINDS = ['resources', 'prompts', 'skills'];

  // Отказ демо-реестра — ключ словаря и значения, а не готовая строка: панель
  // повторяет правила internal/registry, но говорит на языке интерфейса.
  function mockServerErr(inp, name, exists) {
    if (!/^[a-z0-9][a-z0-9_-]*$/.test(name)) { return { k: 'mock.name' }; }
    if (exists) { return { k: 'mock.exists', v: { name: name } }; }
    var http = inp.transport === 'http';
    if (http && !inp.url) { return { k: 'mock.httpUrl' }; }
    if (http && inp.command && inp.command.length) { return { k: 'mock.httpCmd' }; }
    if (!http && !(inp.command && inp.command.length)) { return { k: 'mock.stdioCmd' }; }
    if (!http && inp.url) { return { k: 'mock.stdioUrl' }; }
    if (http && inp.sandbox) { return { k: 'mock.sandboxStdio' }; }
    if (inp.sandbox) {
      var extra = Object.keys(inp.sandbox).filter(function (k) { return MOCK_SANDBOX_KEYS.indexOf(k) < 0; });
      if (extra.length) { return { k: 'mock.sandboxFields', v: { list: extra.join(', ') } }; }
    }
    if ((inp.tags || []).indexOf('untrusted') >= 0 && !inp.sandbox) {
      return { k: 'mock.untrusted' };
    }
    if (!http && inp.oauth && typeof inp.oauth === 'object' && Object.keys(inp.oauth).length) {
      return { k: 'mock.oauthHttp' };
    }
    if (inp.oauth !== undefined && inp.oauth !== null) {
      if (typeof inp.oauth !== 'object' || Array.isArray(inp.oauth)) { return { k: 'mock.oauthObject' }; }
      var oa = inp.oauth;
      if (oa.callbackPort !== undefined && oa.callbackPort !== null &&
        (typeof oa.callbackPort !== 'number' || !isFinite(oa.callbackPort) ||
          Math.floor(oa.callbackPort) !== oa.callbackPort || oa.callbackPort < 0 || oa.callbackPort > 65535)) {
        return { k: 'mock.oauthPort' };
      }
      if (oa.clientSecret && !oa.clientId) { return { k: 'mock.oauthSecretId' }; }
    }
    // та же строгость, что у config.Check: опечатка не должна молча значить «не отдавать»
    var bad = (inp.expose || []).filter(function (k) { return MOCK_EXPOSE_KINDS.indexOf(k) < 0; });
    if (bad.length) {
      return { k: 'mock.exposeKind', v: { kind: bad[0], list: MOCK_EXPOSE_KINDS.join(', ') } };
    }
    return null;
  }

  // Демо-реестр не отдаёт сохранённый секрет OAuth наружу: форма правки видит
  // ту же маску "***", что и у настоящего демона.
  function mockServersOut() {
    return (st.mock.servers || []).map(function (s) {
      if (!s.oauth || !s.oauth.clientSecret) { return s; }
      var oa = Object.assign({}, s.oauth, { clientSecret: '***' });
      return Object.assign({}, s, { oauth: oa });
    });
  }

  function mockServer(name, body) {
    var http = body.transport === 'http';
    var srv = { name: name, transport: http ? 'http' : 'stdio', enabled: body.enabled !== false };
    if (body.description) { srv.description = body.description; }
    if (http) { srv.url = body.url || ''; } else { srv.command = body.command || []; }
    if (!http && body.cwd) { srv.cwd = body.cwd; }
    if (body.headers && Object.keys(body.headers).length) { srv.headers = body.headers; }
    if (body.env && Object.keys(body.env).length) { srv.env = body.env; }
    if (body.envAllow && body.envAllow.length) { srv.envAllow = body.envAllow; }
    if (body.tags && body.tags.length) { srv.tags = body.tags; }
    if (body.expose && body.expose.length) { srv.expose = body.expose; }
    if (body.sandbox && !http) { srv.sandbox = body.sandbox; }
    if (body.oauth && Object.keys(body.oauth).length) {
      var oa = Object.assign({}, body.oauth);
      if (oa.disabled === false) { delete oa.disabled; }
      if (oa.clientSecret === '***') { delete oa.clientSecret; }
      if (Object.keys(oa).length) { srv.oauth = oa; }
    }
    return srv;
  }

  function mockSend(method, path, body) {
    // Одобрение в демо пишет текущий хэш в запись — как демон, только в памяти.
    var am = /^\/api\/sets\/([^/]+)\/tools\/approve$/.exec(path);
    if (am && method === 'POST' && st.mockTools) {
      return st.mockTools.then(function (d) {
        var rows = (d && d.tools) || [];
        var approved = [];
        rows.forEach(function (row) {
          var one = body && body.server && row.server === body.server && row.tool === body.tool;
          if (!one && !(body && body.all)) { return; }
          if (row.state !== 'changed') { return; }
          row.approvedHash = row.hash;
          row.state = 'ok';
          approved.push(row.server + '/' + row.tool);
        });
        return { approved: approved };
      });
    }
    // Одобрение скиллов в демо: та же запись, что делает демон, только в памяти.
    var ska = /^\/api\/sets\/([^/]+)\/skills\/approve$/.exec(path);
    if (ska && method === 'POST') {
      if (!st.mockSkills) {
        mockSkills('/api/sets/' + encodeURIComponent(decodeURIComponent(ska[1])) + '/skills');
      }
      return st.mockSkills.then(function (d) {
        var lock = (d && d.lock) || [];
        var approved = [];
        lock.forEach(function (row) {
          var one = body && body.server && row.server === body.server && row.skill === body.skill;
          if (!one && !(body && body.all)) { return; }
          if (!row.pending) { return; }
          row.pending = false;
          row.state = 'ok';
          row.approvedHash = row.hash;
          approved.push(row.server + '/' + row.skill);
        });
        if (approved.length) {
          d.counts = d.counts || {};
          d.counts.pending = lock.filter(function (r) { return r.pending; }).length;
          d.counts.approved = lock.filter(function (r) { return !r.pending; }).length;
        }
        approved.sort();
        return { approved: approved };
      });
    }
    // Скиллы демо: создание, правка и удаление живут в памяти, иначе форма была
    // бы декорацией, а следующий GET отдавал бы файл.
    var sm = /^\/api\/sets\/([^/]+)\/skills(?:\/([^/]+))?$/.exec(path);
    if (sm && sm[2] !== 'approve' && (method === 'POST' || method === 'PUT' || method === 'DELETE')) {
      var sid = decodeURIComponent(sm[1]);
      var sname = sm[2] ? decodeURIComponent(sm[2]) : '';
      return mockSkills('/api/sets/' + encodeURIComponent(sid) + '/skills').then(function (d) {
        d.skills = d.skills || [];
        d.counts = d.counts || { embedded: 0, dir: 0, downstream: 0 };
        st.mockSkillDocs = st.mockSkillDocs || {};
        var key = sid + '/' + sname;
        if (method === 'POST') {
          var freshName = String((body && body.name) || '');
          var dup = d.skills.filter(function (r) { return r.name === freshName; })[0];
          if (dup && dup.origin === 'set') { throw new Error(apiErrText('скилл ' + freshName + ' уже есть в каталоге набора')); }
          if (dup) { d.counts.embedded = Math.max(0, d.counts.embedded - 1); }
          d.skills.push({
            name: freshName, description: (body && body.description) || '',
            origin: 'set', editable: true, resources: 1 + ((body && body.resources) || []).length,
            size: 0, uri: 'skill://mcprig/' + freshName + '/SKILL.md'
          });
          d.counts.dir += 1;
          st.mockSkillDocs[sid + '/' + freshName] = {
            name: freshName, description: (body && body.description) || '',
            body: (body && body.body) || '', resources: (body && body.resources) || []
          };
          return { skill: freshName, saved: true, reloaded: true };
        }
        var row = d.skills.filter(function (r) { return r.name === sname && r.origin === 'set'; })[0];
        if (!row) { throw new Error(apiErrText('скилл ' + sname + ' не найден в каталоге набора')); }
        if (method === 'DELETE') {
          d.skills = d.skills.filter(function (r) { return !(r.name === sname && r.origin === 'set'); });
          d.counts.dir = Math.max(0, d.counts.dir - 1);
          delete st.mockSkillDocs[key];
          return { skill: sname, saved: true, deleted: true, reloaded: true };
        }
        row.description = (body && body.description) || '';
        row.resources = 1 + ((body && body.resources) || []).length;
        st.mockSkillDocs[key] = {
          name: sname, description: (body && body.description) || '',
          body: (body && body.body) || '', resources: (body && body.resources) || []
        };
        return { skill: sname, saved: true, reloaded: true };
      });
    }
    // Состав набора: демо тоже правит его, иначе правка в панели ничем бы не
    // отличалась от сохранённой и таблица врала бы о наборе.
    var tm = /^\/api\/sets\/([^/]+)$/.exec(path);
    if (tm && method === 'PUT' && st.mock) {
      var tset = st.mock.sets.filter(function (s) { return s.id === decodeURIComponent(tm[1]); })[0];
      if (tset && body && Array.isArray(body.servers)) { tset.servers = body.servers.slice(); }
      // переключатель скиллов демо тоже сохраняет: следующий GET читает запись
      if (tset && body && body.skills) { tset.skills = Object.assign({}, tset.skills, body.skills); }
      // ответ как у живой правки: вид набора, а при неудавшемся рестарте рядом
      // failed (internal/manager/api.go, apiSetPut) — в state.json этого поля нет
      var tfail = tset && tset.id === 'lab'
        ? { failed: { lab: 'перезапуск набора lab не прошёл: порт 9108 занят (демо)' } } : null;
      return Promise.resolve(tset && Object.assign({}, tset, tfail) || {});
    }
    // Промт собирается и в демо: пустой ответ показал бы в диалоге «undefined».
    var pm = /^\/api\/sets\/([^/]+)\/prompt$/.exec(path);
    if (pm && method === 'POST' && st.mock) {
      var pset = st.mock.sets.filter(function (s) { return s.id === decodeURIComponent(pm[1]); })[0];
      var use = (body && body.servers && body.servers.length ? body.servers : (pset && pset.servers) || []);
      var head = ((body && body.intro) || 'Ты работаешь с MCP-набором ' + decodeURIComponent(pm[1]) + ' (mcprig).') +
        '\n\n## Инструменты\n';
      var tools = use.map(function (n) { return '\n### ' + n + '\n\n(демо: инструменты не запрошены)\n'; }).join('');
      var out = head + (use.length ? tools : '\n(серверов нет)\n') + '\n## Задача\n\n' + ((body && body.task) || '') + '\n';
      return Promise.resolve({ prompt: out, notes: ['демо: схемы инструментов не запрашиваются'] });
    }
    // Выдача ключа: демо проверяет профиль теми же словами, что демон
    // (internal/manager/api.go, keyProfileOf), и показывает новый ключ сразу.
    var km = /^\/api\/sets\/([^/]+)\/keys$/.exec(path);
    if (km && method === 'POST' && st.mock) {
      var want = String((body && body.profile) || '').trim();
      var kset = st.mock.sets.filter(function (s) { return s.id === decodeURIComponent(km[1]); })[0];
      var names = (kset && kset.profiles) || [];
      if (want && names.indexOf(want) < 0) {
        var msg = apiErrText(names.length
          ? 'неизвестный профиль ' + want + '; доступны: ' + names.slice().sort().join(', ')
          : 'у набора ' + decodeURIComponent(km[1]) + ' нет профилей — задайте profiles в записи набора');
        fail(msg);
        return Promise.reject(new Error(msg));
      }
      var fresh = { id: 'k_' + kset.id + '_' + (kset.keys.length + 1), createdAt: new Date().toISOString() };
      if (want) { fresh.profile = want; }
      kset.keys.push(fresh);
      return Promise.resolve({ token: 'demo_' + fresh.id, key: fresh, set: kset });
    }
    // Подпись ключа в демо тоже сохраняется: иначе выданный ключ тут же
    // терял бы метку, которую панель только что отправила.
    var nm = /^\/api\/sets\/([^/]+)\/keys\/([^/]+)$/.exec(path);
    if (nm && method === 'PATCH' && st.mock) {
      var nset = st.mock.sets.filter(function (s) { return s.id === decodeURIComponent(nm[1]); })[0];
      var keyID = decodeURIComponent(nm[2]);
      (nset ? nset.keys : []).forEach(function (k) {
        if (k.id === keyID) { k.label = String((body && body.label) || ''); }
      });
      return Promise.resolve({ ok: true });
    }
    // Переменная в демо меняется по-настоящему: PUT пишет значение, DELETE убирает
    // строку, и следующий loadEnv отдаёт изменённый список (иначе страница врала бы).
    var em = /^\/api\/env\/([A-Za-z_][A-Za-z0-9_]*)$/.exec(path);
    if (em && (method === 'PUT' || method === 'DELETE')) {
      var envName = em[1];
      return mockEnv().then(function (d) {
        d.vars = d.vars || [];
        var row = d.vars.filter(function (v) { return v.name === envName; })[0];
        if (method === 'DELETE') {
          // ответ как у apiEnvDelete: removed и source — откуда ушло значение
          var had = !!row && !!row.set;
          var was = (row && row.source) || '';
          // строка остаётся, только если на имя ссылается сервер: у сохранённого
          // без ссылок живой /api/env после забывания строку больше не отдаёт
          if (row && row.used === false) {
            d.vars = d.vars.filter(function (v) { return v.name !== envName; });
          } else if (row) { row.set = false; row.source = ''; }
          return { name: envName, removed: had, source: was, restarted: [], reloadErrors: row && row.reloadErrors };
        }
        // source — из store тела, как storeName в secrets.go: local и пусто → file
        var from = String((body && (body.store || body.source)) || 'file');
        var source = from === 'local' || from === 'automatic' ? 'file' : from;
        if (row) { row.set = true; row.source = source; }
        else { d.vars.push({ name: envName, set: true, used: false, source: source }); }
        return { name: envName, set: true, source: source, restarted: [], reloadErrors: row && row.reloadErrors };
      });
    }
    // Жизненный цикл и удаление набора: демо меняет строку, иначе кнопка
    // выглядит мёртвой — глухой ok на такое действие хуже отказа.
    var lf = /^\/api\/sets\/([^/]+)(?:\/(start|stop|restart|reload))?$/.exec(path);
    if (lf && st.mock && (lf[2] || method === 'DELETE')) {
      var sid = decodeURIComponent(lf[1]);
      var one = st.mock.sets.filter(function (s) { return s.id === sid; })[0];
      if (!one) {
        fail(t('mock.noSet', { id: sid }));
        return Promise.reject(new Error(t('mock.noSet', { id: sid })));
      }
      if (!lf[2]) {
        st.mock.sets = st.mock.sets.filter(function (s) { return s.id !== sid; });
        return Promise.resolve({ ok: true });
      }
      var rt = one.runtime || (one.runtime = { id: one.id, port: one.port });
      if (lf[2] === 'stop') {
        rt.running = false;
        delete rt.pid;
      } else {
        // start/restart/reload: набор оживает и получает свежий startedAt — на
        // строке видно, что действие прошло
        rt.running = true;
        rt.pid = rt.pid || 30000 + (sid.length * 7);
        rt.startedAt = new Date().toISOString();
        delete rt.error;
        delete rt.exitCode;
        delete rt.restarts;
      }
      return Promise.resolve({ ok: true, running: rt.running, port: rt.port });
    }
    var m = /^\/api\/servers(?:\/([^/]+))?$/.exec(path);
    if (!m || !st.mock) { return Promise.resolve({ ok: true, ms: 14, tools: [] }); }
    // у POST имя приходит в теле, у PUT/DELETE — в пути
    var name = m[1] ? decodeURIComponent(m[1]) : String((body && body.name) || '');
    var has = function (n) {
      return st.mock.servers.some(function (s) { return s.name === n; });
    };
    var err = null;
    if (method === 'DELETE') {
      if (!has(name)) { err = { k: 'mock.noServer', v: { name: name } }; }
    } else if (method === 'PUT' && !has(name)) {
      err = { k: 'mock.noServer', v: { name: name } };
    } else {
      err = mockServerErr(body || {}, name, method === 'POST' && has(name));
    }
    if (err) {
      var why = t(err.k, err.v);
      fail(why);
      return Promise.reject(new Error(why));
    }
    if (method === 'DELETE') {
      st.mock.servers = st.mock.servers.filter(function (s) { return s.name !== name; });
      st.mock.sets.forEach(function (s) {
        s.servers = (s.servers || []).filter(function (n) { return n !== name; });
      });
    } else {
      if (method === 'POST') {
        st.mock.servers.push(mockServer(name, body || {}));
      } else {
        // PUT сливает тело с записью, как mergeServer в бэкенде: null и пустой
        // массив снимают поле, отсутствующее в теле поле остаётся
        var old = st.mock.servers.filter(function (s) { return s.name === name; })[0];
        var patch = Object.assign({}, old, body || {});
        if (old && body && body.oauth && typeof body.oauth === 'object' && old.oauth) {
          if (body.oauth.clientSecret === '***') {
            patch.oauth = Object.assign({}, body.oauth, { clientSecret: old.oauth.clientSecret });
          } else if (body.oauth.clientSecret === '' || body.oauth.clientSecret == null) {
            patch.oauth = Object.assign({}, body.oauth, { clientSecret: old.oauth.clientSecret });
          }
        }
        st.mock.servers = st.mock.servers.map(function (s) {
          return s.name === name ? mockServer(name, patch) : s;
        });
      }
    }
    return Promise.resolve({ ok: true, restarted: [], stopped: [] });
  }

  /* ---------- мок: статистика ----------
     Те же строки, что в raw-*.jsonl, и та же сводка, что в internal/stats:
     окно периода, корзины ряда, разрезы, перцентили (точные до недели, по
     гистограмме в 30 днях и архиве). */

  var MOCK_HIST = [1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 2000, 5000, 10000];
  var MOCK_CLIENTS = ['opencode/2.2.6', 'openclaw/0.9.1', 'hermes/1.2'];
  // серверы и инструменты — из состава мок-наборов: фильтр не должен предлагать
  // имя, которого нет ни в одном срезе
  var MOCK_TOOLS = {
    main: [['serena', ['find_symbol', 'find_referencing_symbols']], ['socraticode', ['codebase_search']],
      ['xerj', ['xerj_search']], ['context7', ['resolve-library-id', 'query-docs']], ['tavily', ['web_search']],
      ['playwright', ['browser_navigate', 'browser_take_screenshot']], ['raven', ['audit_page', 'score_page']],
      ['designer-skill', ['dispatch_intent', 'anti_slop_checklist']], ['gitea', ['list_issues']],
      ['portainer', ['docker_ps']], ['open-design', ['get_project']]],
    demo: [['fetch', ['fetch']], ['time', ['get_current_time']], ['memory', ['create_entities']],
      ['context7', ['query-docs']]],
    ops: [['fs', ['read_file', 'list_directory']], ['fetch', ['fetch']], ['gitea', ['list_pulls']]],
    dev: [['memory', ['read_graph', 'search_nodes']], ['context7', ['query-docs']], ['fs', ['read_file']]],
    lab: [['memory', ['search_nodes']], ['context7', ['resolve-library-id']]]
  };
  var MOCK_WEIGHT = [['main', 55], ['demo', 15], ['ops', 12], ['dev', 12], ['lab', 6]];
  var mockRows = null;

  // 120 дней истории: короче — архив пуст, длиннее — браузер считает впустую
  function mockRowsOf() {
    if (mockRows) { return mockRows; }
    var seed = 20261108;
    // mulberry32: демо обязано быть одинаковым при каждой перезагрузке, иначе
    // цифры прыгают на пустом месте и это выглядит как баг. Обычный LCG на
    // double теряет младшие биты (произведение не влезает в 53 бита)
    var rnd = function () {
      seed = (seed + 0x6D2B79F5) >>> 0;
      var t = seed;
      t = Math.imul(t ^ (t >>> 15), t | 1);
      t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
      return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
    var pick = function (a) { return a[Math.floor(rnd() * a.length) % a.length]; };
    var now = Date.now();
    var rows = new Array(12000);
    for (var i = 0; i < rows.length; i++) {
      var w = rnd() * 100, set = MOCK_WEIGHT[0][0], acc = 0;
      for (var k = 0; k < MOCK_WEIGHT.length; k++) {
        acc += MOCK_WEIGHT[k][1];
        if (w < acc) { set = MOCK_WEIGHT[k][0]; break; }
      }
      var pair = pick(MOCK_TOOLS[set]);
      // латентность логнормальная с редким тяжёлым хвостом: p50 и p95 видно на глаз
      var ms = Math.round(Math.exp(4 + rnd() * 2.6) * (rnd() < 0.04 ? 5 : 1));
      rows[i] = {
        time: new Date(now - Math.floor(rnd() * 120 * 864e5)).toISOString(),
        set: set,
        server: pair[0],
        tool: pick(pair[1]),
        client: pick(MOCK_CLIENTS),
        ms: ms,
        failed: rnd() < 0.04
      };
    }
    mockRows = rows;
    return rows;
  }

  function mockHistIndex(ms) {
    for (var i = 0; i < MOCK_HIST.length; i++) { if (ms <= MOCK_HIST[i]) { return i; } }
    return MOCK_HIST.length;
  }

  function mockHistMid(i) {
    if (i >= MOCK_HIST.length) {
      var top = MOCK_HIST[MOCK_HIST.length - 1] + 1;
      return top + Math.floor(top / 2);
    }
    var lo = i > 0 ? MOCK_HIST[i - 1] + 1 : 0;
    return Math.floor((lo + MOCK_HIST[i]) / 2);
  }

  function mockAccum() { return { calls: 0, failures: 0, totalMs: 0, exact: [], hist: [] }; }

  function mockAdd(acc, r, approx) {
    acc.calls++;
    acc.totalMs += r.ms;
    if (r.failed) { acc.failures++; }
    if (approx) {
      var i = mockHistIndex(r.ms);
      acc.hist[i] = (acc.hist[i] || 0) + 1;
    } else {
      acc.exact.push(r.ms);
    }
  }

  function mockPercentile(acc, q, approx) {
    if (!acc.calls) { return 0; }
    if (approx) {
      var rank = Math.floor(q * (acc.calls - 1)), cum = 0;
      for (var i = 0; i < acc.hist.length; i++) {
        cum += acc.hist[i] || 0;
        if (cum > rank) { return mockHistMid(i); }
      }
      return mockHistMid(MOCK_HIST.length);
    }
    var xs = acc.exact.slice().sort(function (a, b) { return a - b; });
    return xs[Math.floor(q * (xs.length - 1))];
  }

  function mockRow(acc, approx) {
    return {
      calls: acc.calls,
      failures: acc.failures,
      p50ms: mockPercentile(acc, 0.5, approx),
      p95ms: mockPercentile(acc, 0.95, approx)
    };
  }

  function mockStats(path) {
    var q = {};
    (path.split('?')[1] || '').split('&').forEach(function (kv) {
      if (!kv) { return; }
      var i = kv.indexOf('=');
      if (i < 0) { q[kv] = ''; } else { q[kv.slice(0, i)] = decodeURIComponent(kv.slice(i + 1)); }
    });
    var period = q.period || 'today';
    var approx = period === '30d' || period === 'archive';
    var step = q.bucket === 'month' ? 'month' : q.bucket === 'day' ? 'day'
      : period === '30d' ? 'day' : period === 'archive' ? 'month' : 'hour';

    var now = new Date();
    var day = function (shift) {
      return new Date(now.getFullYear(), now.getMonth(), now.getDate() - (shift || 0)).getTime();
    };
    // окна как в QueryHistory: неделя и месяц включительно, архив — всё до них
    var from = period === 'today' ? day(0) : period === '7d' ? day(6) : period === '30d' ? day(29) : 0;
    var to = period === 'archive' ? day(29) : now.getTime();
    var start = function (t) {
      var d = new Date(t);
      if (step === 'hour') { return new Date(d.getFullYear(), d.getMonth(), d.getDate(), d.getHours()).toISOString(); }
      if (step === 'day') { return new Date(d.getFullYear(), d.getMonth(), d.getDate()).toISOString(); }
      return new Date(d.getFullYear(), d.getMonth(), 1).toISOString();
    };

    var totals = mockAccum(), series = {}, tools = {}, servers = {}, clients = {}, sets = {};
    var first = 0;
    var at = function (map, key) { return map[key] || (map[key] = mockAccum()); };

    mockRowsOf().forEach(function (r) {
      var t = Date.parse(r.time);
      if (t < from || t > to) { return; }
      // bySet считается до фильтров среза: колонка в таблице наборов показывает
      // все наборы, а не открытый
      mockAdd(at(sets, r.set), r, false);
      if (q.server && r.server !== q.server) { return; }
      if (q.tool && r.tool !== q.tool) { return; }
      if (q.client && r.client !== q.client) { return; }
      // set=all и set=* — все наборы; id:<id> — явный набор, включая legacy all
      var sel = q.set || '';
      var explicit = sel !== '' && sel !== '*' && sel !== 'all';
      var setId = sel.indexOf('id:') === 0 ? sel.slice(3) : sel;
      if (explicit && r.set !== setId) { return; }
      if (!first || t < first) { first = t; }
      mockAdd(totals, r, approx);
      mockAdd(at(tools, r.server + '\u0000' + r.tool), r, approx);
      mockAdd(at(servers, r.server), r, approx);
      mockAdd(at(clients, r.client), r, approx);
      mockAdd(at(series, start(t)), r, approx);
    });

    var list = function (map, key) {
      return Object.keys(map).sort().map(function (k) {
        var row = mockRow(map[k], approx);
        row[key] = k;
        return row;
      });
    };
    var toolRows = Object.keys(tools).map(function (k) {
      var parts = k.split('\u0000');
      var row = mockRow(tools[k], approx);
      row.server = parts[0];
      row.tool = parts[1];
      return row;
    }).sort(function (a, b) {
      if (a.server !== b.server) { return a.server < b.server ? -1 : 1; }
      return a.tool < b.tool ? -1 : a.tool > b.tool ? 1 : 0;
    });

    return {
      period: period,
      from: new Date(first || from).toISOString(),
      to: new Date(to).toISOString(),
      approximate: approx,
      totals: mockRow(totals, approx),
      series: Object.keys(series).sort().map(function (t) {
        var row = mockRow(series[t], approx);
        row.t = t;
        return row;
      }),
      tools: toolRows,
      servers: list(servers, 'server'),
      clients: list(clients, 'client'),
      bySet: Object.keys(sets).sort().map(function (k) {
        return { set: k, calls: sets[k].calls, failures: sets[k].failures, totalMs: sets[k].totalMs };
      }),
      unreachable: []
    };
  }

  /* ---------- плашка ошибки ---------- */

  // общий такт держит st.busy: клик в это окно раньше молча пропадал
  function busyNote() { fail(t('busy.wait')); }

  // клик по «Запустить» сразу после создания набора попадал в такт и терялся:
  // ждём до 4 с, и только потом говорим, что занято
  function whenFree(fn, tries) {
    tries = tries || 0;
    if (!st.busy) { return fn(); }
    if (tries >= 40) { return busyNote(); }
    setTimeout(function () { whenFree(fn, tries + 1); }, 100);
  }

  // Текст единственной плашки истёкшей сессии: перерисовывается и при смене
  // языка после истечения, когда остальная оболочка уже не собирается.
  function renderExpired() {
    var sec = $('session-expired');
    if (!sec) { return; }
    var h = sec.querySelector('h1');
    if (h) { h.textContent = t('err.session'); }
    var a = sec.querySelector('a');
    if (a) { a.textContent = t('err.signIn'); }
    document.title = t('title.panel') + ' — ' + t('err.session');
  }

  // Сессия кончилась: старые данные убираются, опрос больше не идёт, открытые
  // диалоги закрываются, а в оболочке не остаётся наборов/серверов/ключа.
  function expireSession() {
    if (st.expired) { return; }
    st.expired = true;
    clearTimeout(st.errTimer);
    clearTimeout(authPoll);
    closeAuth();
    ioRegSeq++;
    ioData = null; ioRegBusy = false; ioRegErr = '';
    promptText = ''; promptNotes = [];
    st.sets = []; st.servers = []; st.sel = null;
    st.health = null; st.calls = null; st.kpi = null; st.env = null;
    st.callsErr = ''; st.kpiErr = '';
    st.callsMore = { paged: false, busy: false, full: false, err: '' };
    st.tools = null; st.skills = null; st.mock = null; st.mockEnv = null;
    st.st.data = null; st.st.facets = null; st.st.seq = 0; st.st.err = '';
    st.probeTools = {}; st.probeHealth = {}; st.setTools = {};
    st.host = {
      servers: null, pending: null, busy: false, at: '',
      calls: [], callsErr: '', callsUnreachable: [], callsErrors: [],
      kpi: null, kpiErr: ''
    };
    st.issuedKey = ''; st.srvEditing = ''; st.skillEditing = '';
    st.keyProfile = ''; st.keyProfileMissing = false; st.searchDraft = null;
    st.srvOauth = false; st.srvSecret = false; st.logKey = '';
    var newKey = $('new-key'); if (newKey) { newKey.textContent = ''; }
    var bar = $('errbar');
    if (bar) { bar.hidden = true; }
    // открытые диалоги не должны остаться поверх истёкшей сессии; значения
    // полей (секреты, тексты импорта) затираются вместе с закрытием
    [].forEach.call(document.querySelectorAll('dialog'), function (d) {
      if (d.open) { try { d.close(); } catch (e) { /* уже закрыт */ } }
    });
    [].forEach.call(document.querySelectorAll('dialog input, dialog textarea'), function (n) {
      if (n.type === 'checkbox' || n.type === 'radio') { n.checked = false; } else { n.value = ''; }
    });
    if (!document.documentElement.classList.contains('session-expired-shell')) {
      document.documentElement.classList.add('session-expired-shell');
    }
    show($('rail'), false);
    var rs = $('rail-sets'); if (rs) { rs.replaceChildren(); }
    var rc = $('rail-count'); if (rc) { rc.textContent = ''; }
    var sb = document.querySelector('.statusbar'); if (sb) { sb.hidden = true; }
    var sc = $('scrim'); if (sc) { sc.hidden = true; }
    var ro = $('rail-open'); if (ro) { ro.hidden = true; }
    var crumb = $('crumb-set'); if (crumb) { crumb.textContent = '—'; }
    var ep = $('endpoint'); if (ep) { ep.textContent = '—'; }
    show($('copy'), false);
    show($('logout'), false);
    if (!$('theme-menu').hidden) { closeThemeMenu(false); }
    var box = $('content');
    if (!box) { return; }
    var sec = el('section', 'block session-expired');
    sec.id = 'session-expired';
    sec.setAttribute('role', 'alert');
    sec.appendChild(el('h1', '', t('err.session')));
    var row = sec.appendChild(el('p', 'session-expired-act'));
    var link = row.appendChild(el('a', 'btn btn-primary', t('err.signIn')));
    link.href = '/login';
    box.replaceChildren(sec);
    document.title = t('title.panel') + ' — ' + t('err.session');
  }

  function sessionErr() {
    expireSession();
    var e = new Error(t('err.session'));
    e.session = true;
    return e;
  }

  function fail(msg, err) {
    if ((err && err.session) || st.expired) { return; }
    if (err && window.console) { console.error(err); }
    var bar = $('errbar');
    if (!bar) { return; }
    $('errbar-msg').textContent = msg;
    show(bar, true);
    clearTimeout(st.errTimer);
    st.errTimer = setTimeout(function () { show(bar, false); }, 12000);
  }

  /* ---------- /api/state ---------- */

  // Ответы /api/state ходят внахлёст (такт и действие после правки): без счётчика
  // более старый ответ, пришедший позже, откатывал состояние назад — выданный
  // ключ или подпись пропадали из панели до следующего такта.
  var stateSeq = 0;

  function loadState() {
    if (st.expired) { return Promise.resolve(); }
    var seq = ++stateSeq;
    return get('/api/state').then(function (data) {
      // применяется только последний запрос: каждый новый loadState() поднимает
      // stateSeq, так что дропнутый ответ уже перекрыт более свежим
      if (seq !== stateSeq || st.expired) { return; }
      if (!data) { return; }
      st.sets = data.sets || [];
      st.servers = data.servers || [];
      st.version = data.version || '';
      st.authMode = data.authMode;
      renderChrome();
      renderRail();
      renderServers(st.health);
      fillFilters();
      var ids = st.sets.map(function (s) { return s.id; });
      if (st.list) { st.sel = null; }
      else if (ids.indexOf(st.sel) === -1) { select(ids[0] || null); }
      // прямая ссылка на #/set/<id>[/tab] и F5: набор уже выбран из адреса, но
      // его данные (здоровье, вызовы, каталог, профили ключей) никто не просил
      else if (st.boot) { st.boot = false; select(st.sel, true); }
      // на прямом адресе статистики первый loadStats() уходил вхолостую (наборов
      // ещё нет) — добираем, как только состояние известно
      if (st.page === 'stats' && !st.st.facets && !st.st.seq) { loadStats(); }
      else {
        renderHead();
        renderSetServers();
        // такт — единственное место, где обновление приходит само: без этого
        // список ключей жил до переключения вкладки, и отзыв ключа (он
        // проставляется через несколько секунд после остановки набора) не
        // появлялся в открытой панели
        if (st.tab === 'keys') { renderKeys(current()); fillKeyProfiles(current()); }
        // каталог инструментов собирается, пока набор стартует: пустая таблица
        // на открытой вкладке сама не наполнялась
        var cur = current();
        if (st.tab === 'tools' && !(st.tools || []).length && cur && cur.runtime && cur.runtime.running) {
          loadTools();
        }
      }
      // обзор хоста собирается из того же /api/state, поэтому живёт с ним в такте
      if (st.page === 'host') { refreshHost(); }
    }).catch(function (e) { fail(e.message, e); });
  }

  // Шапка метрик не несёт: наборы и запущенные — в рейле, серверы реестра — в статусбаре.
  function renderChrome() {
    if (st.expired) { return; }
    applyAuthMode(st.authMode);
    var none = st.sets.length === 0;
    $('status-counts').textContent = fmtN(st.servers.length) + ' ' + word(st.servers.length, 'server');
    $('f-updated').textContent = clock();
    // точку-разделитель рисует CSS у «обновлено»: в тексте версии она оставалась
    // висеть в конце строки, когда статусбар переносился на узком экране
    $('f-version').textContent = st.version ? 'mcprig ' + st.version : '—';
    $('rail-count').textContent = fmtN(st.sets.length);
    // шапка набора и его вкладки — только на странице набора: на списке и на
    // соседних страницах тот же набор ни к чему
    var onSets = st.page === 'sets' && !st.list;
    show($('empty-state'), none && (st.list || onSets || st.page === 'host'));
    show($('rail-empty'), none);
    // без наборов список пуст: там уже стоит общий экран «наборов нет»
    show($('sets-list'), !none && st.page === 'sets' && st.list);
    show($('phead'), !none && onSets);
    show($('tabs'), !none && onSets);
    if (st.list) { renderSetsList(); }
    // на списке наборов панели вкладок не показываются вовсе: полотно списка
    // не должно тащить под собой обзор последнего выбранного набора
    applyTab(none || st.list ? null : st.tab);
    renderCrumb();
    setTitle();
    var set = current();
    var url = set ? 'http://' + (location.hostname || '127.0.0.1') + ':' + set.port + '/mcp' : '—';
    $('endpoint').textContent = url;
    // имя кнопки собирается из видимого содержимого (Endpoint … copy) — aria-label
    // не ставим, иначе он расходится с видимым текстом; копировать нечего без набора
    var copyBtn = $('copy');
    copyBtn.disabled = !set || url === '—';
    copyBtn.title = copyBtn.disabled ? '' : url;
    if (none) { renderKpis(null); renderSetServers(); }
    // обзор хоста собирается из того же /api/state, поэтому живёт с ним в одном такте
    if (st.page === 'host') { renderHost(); }
  }

  // Крошка называет то, что открыто: набор — на его странице, иначе страницу
  function renderCrumb() {
    if (st.expired) { return; }
    var set = current();
    $('crumb-set').textContent = st.page !== 'sets' ? t('nav.' + st.page)
      : st.list ? t('nav.sets') : set ? (set.name || set.id) : '—';
  }

  // Список наборов: страница «Наборы» отвечает на вопрос «какие наборы есть»,
  // обзор хоста — на вопрос «что на этой машине происходит». Цифры — из /api/state.
  function renderSetsList() {
    if (st.expired) { return; }
    var rows = st.sets.slice().sort(function (a, b) {
      return (a.name || a.id) < (b.name || b.id) ? -1 : 1;
    });
    $('sets-note').textContent = cnt(st.sets.length, 'set');
    sync($('sets-body'), rows, function (s) { return s.id; },
      function () {
        var tr = el('tr');
        tr.appendChild(el('td', 'cell-name'));
        tr.appendChild(el('td'));
        tr.appendChild(el('td', 'num'));
        tr.appendChild(el('td', 'num'));
        return tr;
      },
      function (tr, s) {
        var tds = tr.children;
        var nm = tds[0];
        nm.textContent = '';
        nm.dataset.label = t('col.set');
        var a = nm.appendChild(el('a', '', s.name || s.id));
        a.href = setHash(s.id, '');
        a.appendChild(el('span', 'cell-port', ' :' + s.port));
        tds[1].dataset.label = t('host.thState');
        tds[1].textContent = '';
        paintBadge(tds[1].appendChild(el('span', 'badge')), setState(s));
        tds[2].dataset.label = t('head.servers');
        tds[2].textContent = fmtN((s.servers || []).length);
        tds[3].dataset.label = t('tabs.keys');
        tds[3].textContent = fmtN((s.keys || []).length);
      });
  }

  // Переключение страницы: адрес уже сменён ссылкой или hashchange
  function applyPage(name) {
    if (st.expired) { return; }
    st.page = name;
    show($('page-host'), name === 'host');
    show($('page-sets'), name === 'sets');
    show($('page-stats'), name === 'stats');
    show($('page-servers'), name === 'servers');
    show($('page-vars'), name === 'vars');
    [].forEach.call(document.querySelectorAll('#pagenav .segbtn'), function (a) {
      if (a.dataset.page === name) { a.setAttribute('aria-current', 'page'); } else { a.removeAttribute('aria-current'); }
    });
    if (name === 'servers') { renderServers(st.health); }
    if (name === 'vars') { loadEnv(); }
    // срез и обзор показываются только на своей странице: их запросы не нужны
    // остальным, а после возврата цифры должны быть свежими
    if (name === 'stats') { fillFilters(); statsToUrl(); }
    if (name === 'host') { refreshHost(); }
    renderChrome();
  }

  // Рейл: личность набора и состояние. Цифр трафика здесь нет — они в наборе.
  function renderRail() {
    if (st.expired) { return; }
    sync($('rail-sets'), st.sets, function (s) { return s.id; },
      function () {
        var b = el('button', 'set-item');
        b.type = 'button';
        var body = b.appendChild(el('span', 'set-body'));
        body.appendChild(el('span', 'set-name'));
        body.appendChild(el('span', 'set-sub'));
        var state = b.appendChild(el('span', 'state'));
        state.appendChild(el('span', 'dot'));
        return b;
      },
      function (b, s) {
        var state = setState(s);
        var name = s.name || s.id;
        var on = s.id === st.sel;
        b.dataset.id = s.id;
        if (on) { b.setAttribute('aria-current', 'true'); } else { b.removeAttribute('aria-current'); }
        b.querySelector('.set-name').textContent = name;
        b.querySelector('.set-sub').textContent = ':' + s.port + ' · ' + state.text;
        b.querySelector('.state').className = 'state' + (state.cls === 'ok' ? ' state-running'
          : state.cls === 'err' ? ' state-failed' : ' state-stopped');
        // имя совпадает с видимым: name :port · state (F1 label-content-name)
        b.setAttribute('aria-label', name + ' :' + s.port + ' · ' + state.text);
      });
    var running = st.sets.filter(function (s) { return s.runtime && s.runtime.running; }).length;
    $('rail-sum').textContent = t('rail.sum', {
      n: fmtN(st.sets.length), setsW: word(st.sets.length, 'set'), r: fmtN(running)
    });
    show($('rail-sum'), st.sets.length > 0);
  }

  function healthy(h) { return !!(h && h.healthy === true && !h.unknown); }

  // Три честных состояния и «не проверено»: пустое здоровье — не «ок».
  // probed — ответ проверки у остановленного набора: проверка поднимает процесс,
  // и её результат иначе пропадал бы бесследно
  function badgeState(h, running, name, probed) {
    if (!running) {
      if (probed && h) {
        return h.healthy === false
          ? { cls: 'badge-err', text: t('srv.failed') }
          : { cls: 'badge-ok', text: t('srv.probeOk') };
      }
      return { cls: 'badge-unknown', text: t('srv.setOff', { name: name }), hollow: true };
    }
    if (!h) { return { cls: 'badge-unknown', text: t('srv.unchecked'), hollow: true }; }
    if (h.healthy === false) { return { cls: 'badge-err', text: t('srv.failed') }; }
    if (h.unknown) { return { cls: 'badge-unknown', text: t('srv.unchecked'), hollow: true }; }
    return { cls: 'badge-ok', text: t('srv.healthy'), tip: t('srv.healthyTip') };
  }

  // Один бейдж здоровья на обе таблицы — строка и реестр: цвет и текст живут здесь.
  // cls приходит и как «ok» (setState), и как «badge-ok» (badgeState) — сводим к одному.
  function paintBadge(node, st8) {
    node.className = 'badge ' + (st8.cls.indexOf('badge-') === 0 ? st8.cls : 'badge-' + st8.cls);
    node.replaceChildren(el('span', 'dot' + (st8.hollow ? ' dot-hollow' : '')),
      document.createTextNode(st8.text));
    if (st8.tip) { node.title = st8.tip; } else { node.removeAttribute('title'); }
  }

  // Последний вызов по серверу — из того же хвоста, что и вкладка «Вызовы».
  function lastByServer() {
    var map = {};
    ((st.calls && st.calls.calls) || []).forEach(function (c) {
      var at = new Date(c.time).getTime();
      if (!c.server || isNaN(at)) { return; }
      if (!map[c.server] || map[c.server] < at) { map[c.server] = at; }
    });
    return map;
  }

  /* ---------- серверы набора ---------- */

  function renderSetServers() {
    if (st.expired) { return; }
    renderSetTiles();
    var set = current();
    var names = (set && set.servers) || [];
    var setNm = set ? (set.name || set.id) : '';
    var running = !!(set && set.runtime && set.runtime.running);
    var health = (st.health && st.health.servers) || [];
    var last = lastByServer();
    var rows = names.map(function (name) {
      return {
        name: name,
        srv: st.servers.filter(function (s) { return s.name === name; })[0] || null,
        health: st.probeHealth[name] || health.filter(function (x) { return x.name === name; })[0] || null
      };
    });
    var ok = rows.filter(function (r) { return healthy(r.health); }).length;
    var bad = rows.filter(function (r) { return r.health && r.health.healthy === false; }).length;
    var un = rows.length - ok - bad;
    $('set-srv-note').textContent = st.healthBusy && running
      ? t('setSrv.checking', { n: fmtN(rows.length), serversW: word(rows.length, 'server') })
      : running ? t('setSrv.note', { h: fmtN(ok), f: fmtN(bad), u: fmtN(un) })
        : t('srv.setOff', { name: setNm });
    show($('set-srv-empty'), rows.length === 0);
    sync($('set-srv-body'), rows, function (r) { return r.name; },
      function () {
        var tr = el('tr');
        var nm = tr.appendChild(el('td', 'cell-name'));
        nm.dataset.label = t('setSrv.thServer');
        nm.appendChild(el('span', 'sv-name'));
        nm.appendChild(el('span', 'cell-sub'));
        var ty = tr.appendChild(el('td'));
        ty.dataset.label = t('setSrv.thType');
        ty.appendChild(el('span', 'chip'));
        var stc = tr.appendChild(el('td'));
        stc.dataset.label = t('setSrv.thState');
        stc.appendChild(el('span', 'badge badge-unknown'));
        var tools = tr.appendChild(el('td', 'num'));
        tools.dataset.label = t('setSrv.thTools');
        tools.title = t('setSrv.toolsTip');
        var when = tr.appendChild(el('td', 'cell-time hide-sm'));
        when.dataset.label = t('setSrv.thLast');
        when.title = t('setSrv.lastTip');
        var act = tr.appendChild(el('td', 'cell-actions'));
        var check = act.appendChild(el('button', 'btn btn-xs'));
        check.type = 'button';
        check.dataset.check = '';
        var log = act.appendChild(el('button', 'btn btn-xs'));
        log.type = 'button';
        log.dataset.log = '';
        var toolsBtn = act.appendChild(el('button', 'btn btn-xs'));
        toolsBtn.type = 'button';
        toolsBtn.dataset.tools = '';
        var edit = act.appendChild(el('button', 'btn btn-xs'));
        edit.type = 'button';
        edit.dataset.edit = '';
        var del = act.appendChild(el('button', 'ghost-icon icon-xs'));
        del.type = 'button';
        del.dataset.del = '';
        del.innerHTML = '<svg class="od-icon ico-16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg>';
        return tr;
      },
      function (tr, row) {
        var h = row.health;
        tr.dataset.name = row.name;
        tr.querySelector('.sv-name').textContent = row.name;
        tr.children[0].title = (h && h.error) || row.name;
        var iso = isoOf(h && h.isolation);
        var err = (h && h.healthy === false && h.error) || '';
        var sub = tr.querySelector('.cell-sub');
        // вторая строка: причина отказа (текст демона, не перевод) → изоляция → описание
        sub.textContent = err || (iso ? iso.label : '') || (row.srv && row.srv.description) || '';
        sub.hidden = !sub.textContent;
        sub.title = err || (iso ? iso.title : '') || '';
        sub.className = 'cell-sub' + (err || (iso && iso.cls !== 'iso-ok') ? ' cell-iso' : '');
        var srv = row.srv;
        tr.querySelector('.chip').textContent =
          (srv && srv.transport) || (srv && srv.command ? 'stdio' : srv && srv.url ? 'http' : '—');
        var badge = tr.querySelector('.badge');
        if (st.healthBusy && running) {
          badge.className = 'badge badge-unknown';
          badge.replaceChildren(el('span', 'skel'));
        } else {
          var probed = st.probeHealth && st.probeHealth[row.name];
          var st8 = badgeState(h, running, setNm, probed);
          paintBadge(badge, st8);
          var why = (h && h.error) || (probed && !running ? t('srv.probeOkTip') : '');
          if (why) { badge.title = why; }
        }
        // у остановленного набора инструментов нет, до проверки число
        // неизвестно: прочерк приглушённым — он не равен нулю и не загадка
        var tc = toolCount(row.name);
        var tcell = tr.children[3];
        tcell.textContent = !running || tc == null ? '—' : fmtN(tc);
        tcell.classList.toggle('is-muted', tcell.textContent === '—');
        tr.children[4].textContent = last[row.name] ? clockAt(last[row.name]) : '—';
        var check = tr.querySelector('[data-check]');
        // У остановленного набора проверка поднимает процесс: кнопка называет
        // действие тем, что оно делает, а не тем, как оно выглядит.
        check.textContent = running ? t('srv.check') : t('srv.tryStart');
        check.title = running ? '' : t('srv.tryStartTip');
        check.dataset.check = row.name;
        var log = tr.querySelector('[data-log]');
        log.textContent = t('srv.log');
        log.dataset.log = row.name;
        var toolsBtn = tr.querySelector('[data-tools]');
        toolsBtn.textContent = t('srv.tools');
        toolsBtn.dataset.tools = row.name;
        var edit = tr.querySelector('[data-edit]');
        edit.textContent = t('srv.edit');
        edit.dataset.edit = row.name;
        var del = tr.querySelector('[data-del]');
        del.innerHTML = '<svg class="od-icon ico-16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg>';
        del.dataset.del = row.name;
        del.title = t('setSrv.removeTip', { name: row.name });
        del.setAttribute('aria-label', del.title);
      });
    fillAttach();
  }

  // Свободные серверы реестра — те, кого в наборе ещё нет: чужое имя демон
  // отверг бы, а список из одного набора в другой не переносится.
  function fillAttach() {
    var set = current();
    var inSet = (set && set.servers) || [];
    var sel = $('srv-attach');
    var keep = sel.value;
    sel.replaceChildren();
    var free = st.servers.filter(function (s) { return inSet.indexOf(s.name) < 0; });
    free.forEach(function (s) {
      var opt = sel.appendChild(el('option', '', s.name));
      opt.value = s.name;
    });
    if (free.some(function (s) { return s.name === keep; })) { sel.value = keep; }
    show($('srv-compose'), free.length > 0);
    show($('srv-attach-none'), free.length === 0);
  }

  function setSrvErr(msg) {
    var box = $('srv-compose-err');
    box.textContent = msg || '';
    show(box, !!msg);
  }

  // Состав уходит полным списком: демон разбирает тело как patch, и именно
  // полное поле делает правку одной операцией, без чтения текущего состава.
  function saveSetServers(btn, names) {
    var set = current();
    if (!set) { return; }
    if (st.busy) { return whenFree(function () { saveSetServers(btn, names); }); }
    st.busy = true;
    if (btn) { btn.disabled = true; }
    setSrvErr('');
    send('PUT', '/api/sets/' + encodeURIComponent(set.id), { servers: names }, true)
      .then(function (r) {
        return loadState().then(function () {
          // failed — правка закоммичена, а рестарт набора не прошёл: причина та же,
          // что у reloadError, поэтому одна ветка и один текст
          var why = reloadReason(r && r.failed) || apiErrText(r && r.reloadError);
          if (why) { setSrvErr(t('setSrv.reloadWarn', { err: why })); }
          // пустой набор законен, но «нет инструментов» — не то, что видно по таблице
          else if (!names.length) { setSrvErr(t('setSrv.emptyWarn')); }
        });
      })
      .catch(function (e) { setSrvErr(e.message); })
      .then(function () { st.busy = false; if (btn) { btn.disabled = false; } });
  }

  // Каталог набора помнит, сколько инструментов даёт каждый его сервер
  // (tools.lock.json): счётчик строки берётся оттуда, а проверка уточняет его
  // живым опросом. Впустую при недоступном каталоге не ходим: одна попытка на
  // открытие набора, прочерк честнее нуля.
  function ensureSetTools(id) {
    if (st.setTools[id]) { return st.setTools[id]; }
    st.setTools[id] = {};
    get('/api/sets/' + encodeURIComponent(id) + '/tools').then(function (data) {
      if (!st.setTools[id]) { return; }
      var counts = {};
      ((data && data.tools) || []).forEach(function (row) {
        counts[row.server] = (counts[row.server] || 0) + 1;
      });
      st.setTools[id] = counts;
      renderSetServers();
      renderHost();
    }).catch(function () { st.setTools[id] = {}; });
    return st.setTools[id];
  }

  // Число инструментов сервера: свежая проба сильнее каталога, каталог —
  // любого запущенного набора, где сервер стоит.
  function toolCount(name) {
    if (st.probeTools[name] != null) { return st.probeTools[name]; }
    var sets = st.sets || [];
    for (var i = 0; i < sets.length; i++) {
      var s = sets[i];
      if (!(s.runtime && s.runtime.running) || (s.servers || []).indexOf(name) < 0) { continue; }
      var counts = ensureSetTools(s.id);
      if (counts[name] != null) { return counts[name]; }
    }
    return null;
  }

  // Одна проба на оба списка: из неё же берётся число инструментов строки.
  function probeServer(name, btn) {
    if (btn) { btn.disabled = true; }
    return send('POST', '/api/servers/' + encodeURIComponent(name) + '/probe').then(function (r) {
      var before = ((st.health && st.health.servers) || []).filter(function (x) { return x.name === name; })[0];
      if (r.ok) {
        st.probeTools[name] = (r.tools || []).length;
        st.probeHealth[name] = { name: name, healthy: true, isolation: before && before.isolation };
      } else {
        st.probeHealth[name] = { name: name, healthy: false, error: apiErrText(r.error || t('srv.noResponse')) };
      }
      renderSetServers();
      renderServers(st.health);
      if (!r.ok) { fail(t('srv.probeFail') + ' · ' + apiErrText(r.error || t('srv.noResponse'))); }
    }).catch(function (e) {
      fail(e.message, e);
    }).then(function () { if (btn) { btn.disabled = false; } });
  }

  function current() {
    for (var i = 0; i < st.sets.length; i++) {
      if (st.sets[i].id === st.sel) { return st.sets[i]; }
    }
    return null;
  }

  function select(id, force) {
    if (st.expired) { return; }
    if (id === st.sel && !force) {
      // клик по уже выбранному набору возвращает к нему статистику, если фильтр увели руками
      if (st.st.set !== (id || '')) {
        st.st.set = id || '';
        st.st.setFixed = true;
        if (statsUrlActive()) { statsToUrl(); }
        fillFilters();
        if (st.page === 'stats') { loadStats(); }
      }
      renderHead();
      return;
    }
    // форма сервера привязана к списку прежнего набора — закрываем без возврата фокуса
    closeSrv(false);
    st.list = false;
    st.sel = id;
    setDelErr('');
    st.health = null;
    st.calls = null;
    st.callsErr = '';
    st.callsMore = { paged: false, busy: false, full: false, err: '' };
    st.kpi = null;
    st.kpiErr = '';
    st.keyProfile = '';
    st.keyProfileMissing = false;
    st.searchDraft = null;
    st.probeTools = {};
    st.probeHealth = {};
    st.setTools = {};
    st.skills = null;
    st.healthBusy = false;
    st.logKey = '';
    // статистика идёт за рельсом: свой фильтр набора начинается с текущего,
    // ручной выбор в списке фильтра живёт до следующего переключения набора;
    // явный s-set из адреса не перебиваем автовыбором первого набора при загрузке
    if (!(st.st.setFixed && !force)) {
      if (st.st.set !== (id || '')) {
        st.st.set = id || '';
        if (statsUrlActive()) { statsToUrl(); }
      }
      if (force) { st.st.setFixed = true; }
    }
    // Адрес повторяет открытое: набор и его вкладку. Осознанный выбор (клик в
    // рейле, создание набора, сосед после удаления) открывает страницу набора,
    // даже если панель стояла на обзоре хоста; автовыбор первого набора на
    // #/sets и загрузка на #/ адрес не переписывают.
    if (id && (force || location.hash.indexOf('#/set/') === 0)) {
      if (st.page !== 'sets') { applyPage('sets'); }
      var next = setHash(id, st.tab);
      if (location.hash !== next) { history.pushState(null, '', next); }
    }
    setTitle();
    renderRail();
    // шапка и вкладки прятались на списке наборов — возвращаем их вместе с выбором
    renderChrome();
    // после смены набора вкладка показывает уже его данные: плитки, список, лог
    afterTab(st.tab);
    renderSetServers();
    renderHead();
    renderServers(null);
    renderCalls(null);
    renderKpis(null);
    renderLog([]);
    fillFilters();
    if (st.page === 'sets' && !st.list) { revealActiveTab(); }
    // на #/stats/today набор известен только после /api/state: без этой строки
    // страница ждала пятнадцатисекундного тика и показывала пустоту
    if (st.page === 'stats') { loadStats(); }
    if (id) { loadHealth(); loadCalls(); loadLog(); loadTools(); }
  }

  // адрес набора: обзор — короткая ссылка (#/set/x), остальные вкладки названы явно
  function setHash(id, tab) {
    return '#/set/' + id + (tab && tab !== 'overview' ? '/' + tab : '');
  }

  // заголовок окна называет страницу, а набор — только на его странице
  function setTitle() {
    if (st.expired) { document.title = t('title.panel') + ' — ' + t('err.session'); return; }
    var set = st.page === 'sets' && !st.list ? current() : null;
    if (set) {
      var tab = st.tab && st.tab !== 'overview' ? ' · ' + t('tabs.' + st.tab) : '';
      document.title = t('title.set', { name: (set.name || set.id) + tab });
      return;
    }
    document.title = t('title.panel') + ' — ' + t('nav.' + st.page);
  }

  function renderHead() {
    if (st.expired) { return; }
    var set = current();
    if (!set) {
      show($('set-error'), false);
      $('k-calls').textContent = $('k-err').textContent = $('k-p50').textContent = $('k-p95').textContent = '—';
      $('schema').textContent = '—';
      $('meta-tools').textContent = '—';
      show($('key-mark'), false);
      return;
    }
    var state = setState(set);
    var name = set.name || set.id;
    $('set-name').textContent = name;
    renderCrumb();
    $('set-port').textContent = ':' + set.port;
    $('set-state').className = 'badge ' + (state.cls === 'ok' ? 'badge-ok'
      : state.cls === 'err' ? 'badge-err' : 'badge-warn');
    $('set-state-t').textContent = state.text;
    $('endpoint').textContent = 'http://' + (location.hostname || '127.0.0.1') + ':' + set.port + '/mcp';
    // только префикс: токена в панели нет и быть не может
    $('key').textContent = set.keyPrefix ? set.keyPrefix + '…'
      : (set.open ? t('head.keyOpen') : t('head.noKey'));
    // «копировать» работает только когда есть что копировать:
    // у открытого набора в #key лежит фраза состояния, а не ключ
    var keyBtn = $('key-copy'), hasKey = !!set.keyPrefix;
    keyBtn.disabled = !hasKey;
    keyBtn.dataset.i18nTitle = hasKey ? 'head.copyKey' : 'head.noKey';
    keyBtn.title = t(keyBtn.dataset.i18nTitle);
    keyBtn.dataset.i18nAria = keyBtn.dataset.i18nTitle;
    keyBtn.setAttribute('aria-label', t(keyBtn.dataset.i18nAria));
    $('keys-count').textContent = cnt((set.keys || []).length, 'key');
    // метка основного ключа — ровно та строка, что печатает статистика
    var mark = $('key-mark');
    show(mark, !!set.keyMark);
    mark.textContent = set.keyMark || '';
    $('meta-servers').textContent = fmtN((set.servers || []).length);
    var schema = (st.calls && st.calls.schema) || null;
    $('meta-tools').textContent = schema ? fmtN(schema.tools) : '—';
    $('schema').textContent = schemaLine(schema);
    var running = !!(set.runtime && set.runtime.running);
    // Stop — главное действие запущенного набора; перезапуск рядом и тише
    $('run').textContent = running ? t('head.stop') : t('head.start');
    $('run').className = running ? 'btn' : 'btn btn-primary';
    show($('restart'), running);

    var r = set.runtime || {};
    var bad = !r.running && (r.error || (r.exitCode != null && r.exitCode > 0));
    show($('set-error'), !!bad);
    if (bad) {
      $('set-error-h').textContent = r.error ? t('head.stopped') : t('head.exited', { code: r.exitCode });
      var lines = [];
      // текст ошибки процесса даёт демон: панель его не переводит
      if (r.error) { lines.push(r.error); }
      if (r.exitCode != null) { lines.push(t('head.exitCode', { code: r.exitCode })); }
      if (r.restarts) { lines.push(t('head.restarts', { n: r.restarts })); }
      $('set-error-d').textContent = lines.join(' · ');
    }
  }

  // Полоса KPI — срез самого набора за 7 дней: не счётчики процесса, которые после
  // рестарта начинаются с нуля, и не «сегодня», которое обнуляется в полночь.
  function loadKpi() {
    if (st.expired) { return Promise.resolve(); }
    if (!st.sel) { renderKpis(null); return; }
    var id = st.sel;
    return get('/api/stats?set=' + encodeURIComponent(statsSetParam(id)) + '&period=7d&bucket=day')
      .then(function (data) {
        if (id !== st.sel || st.expired) { return; }
        st.kpiErr = '';
        st.kpi = data || null;
        renderKpis(st.kpi);
      })
      .catch(function (e) {
        if (id === st.sel && !st.expired) {
          st.kpi = null;
          st.kpiErr = e.message || String(e);
          renderKpis(null);
        }
        fail(e.message, e);
      });
  }

  function renderKpis(data) {
    if (st.expired) { return; }
    var tot = data && data.totals;
    var unreach = (data && data.unreachable) || [];
    var errs = (data && data.errors) || [];
    var bad = unreach.length > 0 || errs.length > 0;
    var err = st.kpiErr || '';
    // Пустой ответ при ошибке истории — не ноль: прочерк вместо выдуманного нуля.
    var usable = !!tot && !err && !(bad && !tot.calls);
    $('k-calls').textContent = usable ? fmtN(tot.calls) : '—';
    $('k-err').textContent = usable && tot.calls ? pct(tot.failures, tot.calls) : '—';
    $('k-p50').textContent = usable && tot.calls ? ms(tot.p50ms) : '—';
    $('k-p95').textContent = usable && tot.calls ? ms(tot.p95ms) : '—';
    var warn = $('kpi-warn');
    if (warn) {
      var msg = '';
      if (err) { msg = t('stats.unavailable') + ' · ' + t('stats.fail', { msg: err }); }
      else if (bad) {
        var sets = problemSets(unreach, errs, st.sel || '').join(', ');
        msg = usable ? t('stats.partial', { list: sets || '?' })
          : t('stats.unavailable') + (sets ? ' — ' + sets : '');
      }
      warn.textContent = msg;
      show(warn, !!msg);
    }
    // прочерк бледнее цифры: пустая полоса не притворяется нулём
    [].forEach.call(document.querySelectorAll('#kpis .kpi'), function (k) {
      var n = k.querySelector('.kpi-num');
      n.classList.toggle('is-muted', !usable || n.textContent === '—');
    });
  }

  /* ---------- обзор набора ----------
     Плитки отвечают на «всё ли в порядке» и ведут туда, где это разбирается
     по частям. Значения — из того же health и того же карантина, что и вкладки. */

  function tile(id, v) {
    var n = $(id);
    if (n) { n.textContent = v; }
  }

  // подпись плитки склоняется по числу: «1 набор в работе», «4 набора в работе»;
  // у неизвестного числа (—) остаётся форма множественного
  function tileWord(id, key, n, kind) {
    var num = $(id);
    var label = num && num.parentElement.querySelector('.tile-label');
    // неизвестное число не превращается в «0 tools to approve»: подпись без него
    if (label) {
      label.textContent = n == null
        ? t(key).replace(/\{w\}\s*/, '')
        : t(key, { w: word(Number(n), kind) });
    }
  }

  // беда видна без чтения подписи: цвет и полоса приходят из CSS
  function badTile(id, on) {
    var num = $(id);
    if (num) { num.closest('.tile').classList.toggle('is-bad', !!on); }
  }

  function renderSetTiles() {
    if (st.expired) { return; }
    var set = current();
    var rows = (st.health && st.health.servers) || null;
    var ok = 0, failed = 0, rest = 0;
    if (rows) {
      rows.forEach(function (h) {
        if (healthy(h)) { ok++; } else if (h && h.healthy === false) { failed++; } else { rest++; }
      });
    }
    tile('t-ok', rows ? fmtN(ok) : '—');
    tile('t-unchecked', rows ? fmtN(rest) : '—');
    tile('t-failed', rows ? fmtN(failed) : '—');
    tile('t-keys', set ? fmtN((set.keys || []).length) : '—');
    tile('t-pending', st.tools ? fmtN(pendingTools(st.tools)) : '—');
    tile('t-up', set ? uptime(set) : '—');
    tileWord('t-ok', 'host.srvOk', rows ? ok : 0, 'server');
    tileWord('t-failed', 'host.srvFailed', rows ? failed : 0, 'server');
    tileWord('t-pending', 'host.pending', st.tools ? pendingTools(st.tools) : 0, 'tool');
    badTile('t-failed', !!rows && failed > 0);
  }

  /* ---------- обзор хоста ----------
     Отвечает на «что происходит на этой машине», а не «какие есть наборы»:
     наборы, серверы, трафик и самое свежее. Прочерк в плитке означает «демон
     такого поля не отдаёт», а не ноль — догадку в число не превращаем. */

  var HOST_CALLS = 200;
  var HOST_SHOWN = 12;

  // сервер может стоять в нескольких наборах: «ошибка» старше «ок», потому что
  // окно одного набора не должно затирать провал, который видел другой
  function hostServerState(map, name, v) {
    var prev = map[name];
    if (prev === 'failed' || (prev === 'ok' && v !== 'failed')) { return; }
    map[name] = v;
  }

  function refreshHost() {
    if (st.expired) { return Promise.resolve(); }
    // не чаще раза в 8 с: снимок хоста — это N запросов, а /api/state идёт каждые 5
    if (st.host.busy) { return; }
    if (!st.sets.length && !st.servers.length) { return; }
    if (st.host.at && Date.now() - Date.parse(st.host.at) < 8000) { return; }
    st.host.busy = true;
    var sets = st.sets.slice();
    var live = sets.filter(function (s) { return s.runtime && s.runtime.running; });
    // Отказ отдаётся как null, а не как пустой список: «не знаем» и «нет ни
    // одного» — разные числа на плитке, прочерк против нуля.
    var jobs = live.map(function (s) {
      return get('/api/sets/' + encodeURIComponent(s.id) + '/servers')
        .then(function (d) { return (d && d.servers) || []; }).catch(function () { return null; });
    }).concat(sets.map(function (s) {
      return get('/api/sets/' + encodeURIComponent(s.id) + '/tools')
        .then(function (d) { return (d && d.tools) || []; }).catch(function () { return null; });
    })).concat([
      get('/api/stats?set=*&period=7d&bucket=day')
        .then(function (d) { return d ? { data: d } : { err: t('calls.unavailable') }; })
        .catch(function (e) { return { err: e.message || String(e) }; }),
      get('/api/calls?limit=' + HOST_CALLS)
        .then(function (d) { return d ? { data: d } : { err: t('calls.unavailable') }; })
        .catch(function (e) { return { err: e.message || String(e) }; })
    ]);
    return Promise.all(jobs).then(function (out) {
      if (st.expired) { st.host.busy = false; return; }
      var map = {}, pending = 0, i = 0;
      for (; i < live.length; i++) {
        (out[i] || []).forEach(function (h) {
          if (!h || !h.name) { return; }
          hostServerState(map, h.name, healthy(h) ? 'ok' : h.healthy === false ? 'failed' : 'unknown');
        });
      }
      for (; i < live.length + sets.length; i++) { pending += pendingTools(out[i]); }
      // хоть один отказ — общее число подтверждений неизвестно, а не «0 на подтверждение»
      var pendingKnown = out.slice(live.length, live.length + sets.length).every(function (v) { return v !== null; });
      var stats = out[i], calls = out[i + 1];
      // карта серверов неполная, если хоть один набор не ответил: тогда плитки
      // здоровья показывают прочерк, а не счёт по случайной половине
      var mapKnown = out.slice(0, live.length).every(function (v) { return v !== null; });
      st.host.servers = mapKnown ? map : null;
      st.host.pending = pendingKnown ? pending : null;
      // Call-ошибки и partial-флаги храним отдельно от KPI/статистики: отказ
      // /api/calls не должен выглядеть «вызовов пока нет» или затирать уже
      // показанные строки.
      var statsErr = stats && stats.err ? stats.err : '';
      var statsData = stats && !statsErr ? stats.data : null;
      st.host.kpi = statsData;
      st.host.kpiErr = statsData ? '' : (statsErr || t('calls.unavailable'));
      var callsData = calls && !calls.err ? calls.data : null;
      if (calls && !calls.err && callsData) {
        st.host.calls = callsData.calls || [];
        st.host.callsUnreachable = callsData.unreachable || [];
        st.host.callsErrors = callsData.errors || [];
        st.host.callsErr = '';
      } else {
        st.host.callsErr = (calls && calls.err) || t('calls.unavailable');
      }
      st.host.at = new Date().toISOString();
      st.host.busy = false;
      renderHost();
    }).catch(function (e) {
      st.host.busy = false;
      if (!st.expired) { fail(e.message, e); }
    });
  }

  function renderHost() {
    if (st.expired) { return; }
    var sets = st.sets || [];
    var running = 0;
    sets.forEach(function (s) { if (s.runtime && s.runtime.running) { running++; } });
    tile('h-running', fmtN(running));
    tile('h-stopped', fmtN(sets.length - running));
    var map = st.host.servers, ok = 0, failed = 0, rest = 0;
    (st.servers || []).forEach(function (s) {
      var v = map && map[s.name];
      if (v === 'ok') { ok++; } else if (v === 'failed') { failed++; } else { rest++; }
    });
    tile('h-ok', map ? fmtN(ok) : '—');
    tile('h-unchecked', map ? fmtN(rest) : '—');
    tile('h-failed', map ? fmtN(failed) : '—');
    tile('h-pending', st.host.pending == null ? '—' : fmtN(st.host.pending));
    var hk = st.host.kpi;
    var htot = hk && hk.totals;
    var hbad = !!(hk && ((hk.unreachable || []).length || (hk.errors || []).length));
    var husable = !!htot && !(hbad && !htot.calls);
    tile('h-calls', husable ? fmtN(htot.calls) : '—');
    tile('h-err', husable && htot.calls ? pct(htot.failures, htot.calls) : '—');
    // плитка «выгрузки /tool-out» снята: размера и срока хранения API не отдаёт,
    // а прочерк в общей сетке читался как ноль. Пояснение — в подсказке статусбара
    tileWord('h-running', 'host.running', running, 'set');
    tileWord('h-stopped', 'host.stopped', sets.length - running, 'set');
    tileWord('h-ok', 'host.srvOk', map ? ok : null, 'server');
    tileWord('h-failed', 'host.srvFailed', map ? failed : null, 'server');
    tileWord('h-pending', 'host.pending', st.host.pending, 'tool');
    tileWord('h-calls', 'host.calls', husable ? htot.calls : null, 'call');
    badTile('h-failed', !!map && failed > 0);
    badTile('h-err', !!(husable && htot.calls && htot.failures));
    [].forEach.call(document.querySelectorAll('#host-tiles .tile-num'), function (n) {
      n.classList.toggle('is-muted', n.textContent === '—');
    });
    var notes = [];
    var kerr = st.host.kpiErr || '';
    if (kerr) {
      notes.push(t('stats.unavailable') + ' · ' + t('stats.fail', { msg: kerr }));
    } else if (hbad) {
      var hsets = problemSets(hk.unreachable || [], hk.errors || [], '').join(', ');
      notes.push(husable ? t('stats.partial', { list: hsets || '?' }) : t('stats.unavailable'));
    }
    var cp = hostCallsProblem();
    if (cp.err) {
      notes.push(t('calls.unavailable') + (cp.err === t('calls.unavailable') ? '' : ' · ' + cp.err));
    }
    if (cp.partial) {
      notes.push(t('calls.partial', { why: cp.why || '?' }));
    }
    var hostNote = st.host.at ? clock(st.host.at) : '';
    if (notes.length) { hostNote += (hostNote ? ' · ' : '') + notes.join(' · '); }
    $('host-calls-note').textContent = hostNote;
    renderHostSets();
    renderHostCalls();
  }

  // последний вызов по набору — из того же хвоста, что и таблица ниже
  function lastBySet() {
    var map = {};
    (st.host.calls || []).forEach(function (c) {
      var at = new Date(c.time).getTime();
      if (!c.set || isNaN(at)) { return; }
      if (!map[c.set] || map[c.set] < at) { map[c.set] = at; }
    });
    return map;
  }

  function renderHostSets() {
    if (st.expired) { return; }
    var map = lastBySet();
    // обзор хоста отвечает на вопрос «что требует внимания», полный список
    // наборов живёт на своей странице: дублировать его здесь незачем
    var rows = (st.sets || []).filter(function (s) {
      return !(s.runtime && s.runtime.running);
    }).sort(function (a, b) {
      var x = map[a.id] || 0, y = map[b.id] || 0;
      if (x !== y) { return y - x; }
      return (a.name || a.id) < (b.name || b.id) ? -1 : 1;
    });
    // нечего показать — блока нет: пустая таблица на обзоре только занимает экран
    show($('host-sets-sec'), rows.length > 0);
    sync($('host-sets-body'), rows, function (s) { return s.id; },
      function () {
        var tr = el('tr');
        tr.appendChild(el('td', 'cell-name'));
        tr.appendChild(el('td'));
        tr.appendChild(el('td', 'cell-time'));
        return tr;
      },
      function (tr, s) {
        var tds = tr.children;
        var nm = tds[0];
        nm.textContent = '';
        nm.dataset.label = t('col.set');
        var a = nm.appendChild(el('a', '', s.name || s.id));
        a.href = setHash(s.id, '');
        a.appendChild(el('span', 'cell-port', ' :' + s.port));
        var stc = setState(s);
        var state = tds[1];
        state.dataset.label = t('host.thState');
        state.textContent = '';
        paintBadge(state.appendChild(el('span', 'badge')), stc);
        // причина простоя — рядом с состоянием, а не в подсказке; нажатие
        // раскрывает её целиком, как и причину провала вызова
        var why = s.runtime && s.runtime.error;
        if (why) {
          var note = state.appendChild(el('span', 'cell-reason'));
          note.textContent = why;
          note.title = why;
          note.tabIndex = 0;
          note.setAttribute('role', 'button');
          note.setAttribute('aria-expanded', 'false');
        }
        var last = map[s.id];
        var time = tds[2];
        time.dataset.label = t('setSrv.thLast');
        time.textContent = last ? clockAt(new Date(last).toISOString()) : '—';
        time.title = last ? day(new Date(last).toISOString()) + ' ' + clock(new Date(last).toISOString()) : '';
      });
  }

  function hostCallsProblem() {
    var err = st.host.callsErr || '';
    var unreach = st.host.callsUnreachable || [];
    var errs = st.host.callsErrors || [];
    var partial = unreach.length > 0 || errs.length > 0;
    var why = [];
    if (err) { why.push(err); }
    ([]).concat(errs, unreach).forEach(function (v) { if (v) { why.push(v); } });
    return { err: err, partial: partial, why: why.join('; ') };
  }

  function renderHostCalls() {
    if (st.expired) { return; }
    var rows = (st.host.calls || []).slice(0, HOST_SHOWN);
    var cp = hostCallsProblem();
    var empty = $('host-calls-empty');
    show(empty, rows.length === 0);
    if (empty) {
      var failed = rows.length === 0 && !!(cp.err || cp.partial);
      var et = empty.querySelector('.empty-title');
      var ex = empty.querySelector('.empty-text');
      if (et) { et.textContent = failed ? t('calls.unreachTitle') : t('tail.empty'); }
      if (ex) {
        ex.textContent = failed
          ? (cp.why && cp.why !== t('calls.unavailable')
            ? t('calls.unreachText', { why: cp.why }) : t('calls.unavailable'))
          : t('host.callsEmpty');
      }
    }
    // seq различает вызовы с одинаковым временем; без seq — кортеж полей плюс
    // счётчик повторов (без индекса i: новый вызов в начале не меняет ключи)
    var seen = {};
    sync($('host-calls-body'), rows, function (c) {
      var base = c.time + '|' + (c.set || '') + '|' + (c.server || '') + '|' +
        (c.tool || '') + '|' + (c.client || '') + '|' + (c.ms || 0) + '|' + (c.failed ? 1 : 0);
      if (c.seq != null) { return 's' + c.seq + '|' + base; }
      var n = seen[base] = (seen[base] || 0) + 1;
      return 'n' + base + '#' + n;
    },
      function () {
        return callRow([['time', 'cell-time'], ['set', ''], ['server', 'cell-name'],
          ['tool', ''], ['ms', 'num'], ['status', '']]);
      },
      function (tr, c) {
        var tds = tr.children;
        tds[0].dataset.label = t('tail.thTime');
        tds[0].textContent = clockAt(c.time);
        tds[0].title = day(c.time) + ' ' + clock(c.time);
        tds[1].dataset.label = t('col.set');
        tds[1].textContent = '';
        var a = tds[1].appendChild(el('a', '', c.set || '—'));
        a.href = setHash(c.set || '', 'calls');
        tds[2].dataset.label = t('tail.thServer');
        tds[2].textContent = c.server || '—';
        tds[3].dataset.label = t('tail.thTool');
        tds[3].textContent = c.tool || '—';
        tds[4].dataset.label = t('tail.thMs');
        tds[4].className = 'num' + (c.ms > 1000 ? ' slow' : '');
        tds[4].textContent = fmtN(c.ms);
        tds[5].dataset.label = t('tail.thStatus');
        tds[5].textContent = '';
        var badge = tds[5].appendChild(el('span', 'badge ' + (c.failed ? 'badge-err' : 'badge-ok')));
        badge.appendChild(el('span', 'dot'));
        badge.appendChild(document.createTextNode(c.failed ? t('calls.bad') : t('calls.ok')));
        badge.title = c.error || '';
      });
  }

  function loadHealth() {
    if (st.expired) { return Promise.resolve(); }
    if (!st.sel) { return; }
    var id = st.sel;
    // скелетон только когда здоровья ещё нет: тикер каждые 5 с не должен мигать
    if (!st.health) {
      st.healthBusy = true;
      renderSetServers();
    }
    return get('/api/sets/' + encodeURIComponent(id) + '/servers').then(function (data) {
      if (id !== st.sel || st.expired) { return; }
      st.health = data;
      st.healthBusy = false;
      renderSetServers();
      renderServers(data);
    }).catch(function (e) {
      if (st.expired) { return; }
      st.healthBusy = false;
      renderSetServers();
      fail(e.message, e);
    });
  }

  /* ---------- реестр хоста (страница «Все серверы») ---------- */

  function renderServers(health) {
    if (st.expired) { return; }
    var set = current();
    var inSet = (set && set.servers) || [];
    var hs = (health && health.servers) || [];
    // список — общий реестр хоста, а не состав набора: новый сервер виден сразу,
    // наборы, куда он входит, живут отдельной колонкой
    var rows = st.servers.map(function (s) {
      var h = hs.filter(function (x) { return x.name === s.name; })[0] || null;
      var mine = inSet.indexOf(s.name) >= 0;
      // здоровье и статус набора — у своего набора, иначе у первого, где сервер стоит:
      // иначе «не проверен» врёт про сервер остановленного набора
      var own = mine ? set : setsOf(s.name)[0] || null;
      return {
        name: s.name, srv: s, health: h, mine: mine, sets: setsOf(s.name),
        own: own ? (own.name || own.id) : '',
        ownRunning: !!(own && own.runtime && own.runtime.running)
      };
    });
    $('srv-note').textContent = t('reg.count', {
      n: fmtN(rows.length), serversW: word(rows.length, 'server')
    });
    show($('servers-empty'), rows.length === 0);
    sync($('servers'), rows, function (r) { return r.name; },
      function () {
        var tr = el('tr');
        var nm = tr.appendChild(el('td', 'cell-name'));
        nm.dataset.label = t('setSrv.thServer');
        nm.appendChild(el('span', 'sv-name'));
        nm.appendChild(el('span', 'cell-sub'));
        var ty = tr.appendChild(el('td'));
        ty.dataset.label = t('setSrv.thType');
        ty.appendChild(el('span', 'chip'));
        var hc = tr.appendChild(el('td'));
        hc.dataset.label = t('setSrv.thState');
        hc.appendChild(el('span', 'badge badge-unknown'));
        var tc = tr.appendChild(el('td', 'num'));
        tc.dataset.label = t('setSrv.thTools');
        tc.title = t('setSrv.toolsTip');
        var sc = tr.appendChild(el('td', 'cell-sets'));
        sc.dataset.label = t('reg.thSets');
        sc.appendChild(el('span'));
        var act = tr.appendChild(el('td', 'cell-actions'));
        var check = act.appendChild(el('button', 'btn btn-xs'));
        check.type = 'button';
        check.dataset.check = '';
        var auth = act.appendChild(el('button', 'btn btn-xs'));
        auth.type = 'button';
        auth.dataset.authorize = '';
        var log = act.appendChild(el('button', 'btn btn-xs'));
        log.type = 'button';
        log.dataset.log = '';
        var edit = act.appendChild(el('button', 'btn btn-xs'));
        edit.type = 'button';
        edit.dataset.edit = '';
        var del = act.appendChild(el('button', 'ghost-icon icon-xs'));
        del.type = 'button';
        del.dataset.del = '';
        return tr;
      },
      function (tr, row) {
        var srv = row.srv;
        var h = row.health;
        tr.dataset.name = row.name;
        tr.querySelector('.sv-name').textContent = row.name;
        var iso = isoOf(h && h.isolation);
        var sub = tr.querySelector('.cell-sub');
        // причина ошибки приходит от демона по-русски — её не переводим
        var note = h && h.healthy === false ? (h.error || t('srv.noResponse'))
          : iso ? iso.label : (srv.description || '');
        sub.textContent = note || '';
        sub.hidden = !note;
        sub.title = (h && h.error) || '';
        sub.className = 'cell-sub' + (h && h.healthy === false ? ' cell-iso' : '');
        tr.querySelector('.chip').textContent =
          srv.transport || (srv.command ? 'stdio' : srv.url ? 'http' : '—');
        // Здоровье знает только проверка: своя (строка «Проверить») или проверка
        // набора, в котором сервер стоит. Вне набора он честно непроверен.
        var probed = st.probeHealth[row.name];
        var badge = tr.querySelector('.badge');
        // статус набора своей строки: у запущенного набора проверка даёт
        // «Сессия ок», у остановленного — «отвечает, не запущен», как в таблице набора
        paintBadge(badge, probed
          ? badgeState(probed, row.ownRunning, row.own, true)
          : badgeState(h, row.ownRunning, row.own));
        // Причина проверки важнее подсказки здорового бейджа, но не стирает её.
        var whyBadge = (probed && probed.error) || (h && h.error) || (probed ? t('srv.probeOkTip') : '');
        if (whyBadge) { badge.title = whyBadge; }
        var tc2 = toolCount(row.name);
        tr.children[3].textContent = tc2 != null ? fmtN(tc2) : '—';
        var setsCell = tr.querySelector('.cell-sets span');
        setsCell.textContent = row.sets.length
          ? row.sets.map(function (s) { return s.name || s.id; }).join(', ')
          : t('reg.inNone');
        var check = tr.querySelector('[data-check]');
        check.textContent = t('srv.check');
        // проверка поднимает процесс на время: об этом должен знать тот, кто жмёт
        check.title = t('srv.probeTip');
        check.dataset.check = row.name;
        // вход по OAuth — у удалённого сервера набора: локальному он не нужен,
        // а вход идёт в наборе, поэтому только для текущего
        var auth = tr.querySelector('[data-authorize]');
        var canAuth = row.mine && !!srv.url;
        auth.hidden = !canAuth;
        auth.textContent = t('srv.authorize');
        auth.dataset.authorize = canAuth ? row.name : '';
        // лог — хвост лога набора: сервер вне наборов своего лога не имеет
        var log = tr.querySelector('[data-log]');
        log.hidden = row.sets.length === 0;
        log.textContent = t('srv.log');
        log.dataset.log = row.name;
        log.dataset.set = row.sets.length ? row.sets[0].id : '';
        var edit = tr.querySelector('[data-edit]');
        edit.textContent = t('srv.edit');
        edit.dataset.edit = row.name;
        var del = tr.querySelector('[data-del]');
        del.innerHTML = '<svg class="od-icon ico-16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg>';
        del.dataset.del = row.name;
        del.title = t('form.delete');
        del.setAttribute('aria-label', del.title);
      });
  }

  /* ---------- вход по OAuth ----------
     Панель отдаёт ссылку в браузер человека и принимает код на /oauth/callback:
     вход идёт в демоне, а не в запросе клиента, поэтому состояние читается
     опросом, а не ожиданием одного долгого ответа. */

  var authFlow = null;
  var authPoll = 0;

  function authPath(id, name) {
    return '/api/sets/' + encodeURIComponent(id) + '/servers/' + encodeURIComponent(name) + '/authorize';
  }

  // открываем и копируем только http/https: javascript:, data: и прочее — мимо
  function safeHttpUrl(v) {
    try {
      var u = new URL(v);
      return u.protocol === 'http:' || u.protocol === 'https:' ? v : '';
    } catch (e) { return ''; }
  }

  function showAuth(v) {
    v = v || {};
    var pending = v.state === 'pending' || v.state === 'idle';
    var link = safeHttpUrl(v.url || '');
    $('auth-note').textContent = pending ? t('auth.waiting') : apiErrText(v.message || '');
    show($('auth-link-row'), !!link);
    show($('auth-open'), !!link);
    show($('auth-copy'), !!link);
    if (link) { $('auth-link').value = link; }
    return pending;
  }

  function pollAuth() {
    var flow = authFlow;
    if (!flow || st.expired) { return; }
    clearTimeout(authPoll);
    get(authPath(flow.id, flow.name) + '/status').then(function (v) {
      if (authFlow !== flow || st.expired) { return; }
      if (showAuth(v)) { authPoll = setTimeout(pollAuth, 1500); }
      else if (v && v.state === 'ok') { setTimeout(loadHealth, 1500); }
    }).catch(function () {
      if (authFlow === flow && !st.expired) { authPoll = setTimeout(pollAuth, 3000); }
    });
  }

  function startAuthRequest(flow) {
    send('POST', authPath(flow.id, flow.name), {}, true).then(function (v) {
      if (authFlow !== flow || st.expired) { return; }
      showAuth(v);
      pollAuth();
    }).catch(function (err) {
      if (authFlow !== flow || st.expired) { return; }
      var msg = (err && err.message) || t('err.offline');
      showAuth({ state: 'error', message: msg });
      fail(msg);
      authPoll = setTimeout(function () {
        if (authFlow === flow && !st.expired) { startAuthRequest(flow); }
      }, 3000);
    });
  }

  function startAuth(name) {
    if (st.expired) { return; }
    var set = current();
    if (!set) { return; }
    clearTimeout(authPoll);
    var flow = { id: set.id, name: name };
    authFlow = flow;
    $('auth-server').textContent = name;
    $('auth-link').value = '';
    showAuth({ state: 'pending' });
    var dlg = $('auth-dlg');
    if (typeof dlg.showModal === 'function' && !dlg.open) { dlg.showModal(); }
    startAuthRequest(flow);
  }

  function closeAuth() {
    authFlow = null;
    clearTimeout(authPoll);
    var dlg = $('auth-dlg');
    if (dlg.open) { dlg.close(); }
  }

  /* ---------- редактор сервера ----------
     Реестр общий для хоста, сервер правится там же, где список: форма накрывает
     панель. Отдельный экран в узком дровере потерял бы и набор, и контекст. */

  function srvForm() { return $('srvform'); }

  // Ошибка живёт в форме, у кнопки, которая её вызвала: верхняя плашка при
  // открытом диалоге остаётся за ним, а длинная форма прокручивает ошибку из вида.
  function srvErr(msg) {
    var box = $('srv-err');
    box.textContent = msg || '';
    show(box, !!msg);
    if (msg) { box.focus({ preventScroll: true }); box.scrollIntoView({ block: 'nearest' }); }
  }

  // закрытие: фокус возвращается на кнопку, которая форму открыла
  function closeSrv(back) {
    var dlg = $('srv-dlg');
    if (!dlg.open) { return; }
    dlg.close();
    var target = back === false ? null : st.srvReturn;
    st.srvReturn = null;
    if (target && document.contains(target) && target.offsetParent !== null) { target.focus(); }
    else if (back !== false) { $('srv-add').focus(); }
  }

  function srvWhen() {
    var f = srvForm();
    var t = f.elements.transport.value;
    [].forEach.call(f.querySelectorAll('[data-when]'), function (node) {
      node.hidden = node.dataset.when !== t;
    });
  }

  // Приоритет источников нужен, только когда задан каталог: без пути источник
  // один — расширение сервера.
  function srvPriorityWhen() {
    var on = !!(srvForm().elements.skillsDir.value || '').trim();
    $('sf-priority-wrap').hidden = !on;
  }

  function fillSrv(srv) {
    var f = srvForm();
    var v = function (n, val) { f.elements[n].value = val == null ? '' : String(val); };
    v('name', srv ? srv.name : '');
    f.elements.name.readOnly = !!srv;
    v('description', srv && srv.description);
    f.elements.transport.value = (srv && srv.transport === 'http') ? 'http' : 'stdio';
    v('command', srv && srv.command ? srv.command.join('\n') : '');
    v('cwd', srv && srv.cwd);
    v('url', srv && srv.url);
    v('headers', srv && srv.headers ? Object.keys(srv.headers).map(function (k) {
      return k + ': ' + srv.headers[k];
    }).join('\n') : '');
    v('env', srv && srv.env ? Object.keys(srv.env).map(function (k) {
      return k + '=' + srv.env[k];
    }).join('\n') : '');
    v('envAllow', srv && srv.envAllow ? srv.envAllow.join('\n') : '');
    v('tags', srv && srv.tags ? srv.tags.join(', ') : '');
    f.elements.enabled.checked = !srv || srv.enabled !== false;
    var ex = (srv && srv.expose) || [];
    f.elements.exposeResources.checked = ex.indexOf('resources') >= 0;
    f.elements.exposePrompts.checked = ex.indexOf('prompts') >= 0;
    f.elements.exposeSkills.checked = ex.indexOf('skills') >= 0;
    v('skillsDir', srv && srv.skillsDir);
    v('skillsPriority', srv && srv.skillsPriority);
    srvPriorityWhen();
    var sb = (srv && srv.sandbox) || {};
    v('sbMode', sb.mode);
    v('sbOnUnavailable', sb.onUnavailable);
    v('sbNetwork', sb.network);
    v('sbRo', sb.ro ? sb.ro.join('\n') : '');
    v('sbRw', sb.rw ? sb.rw.join('\n') : '');
    v('sbMemoryMb', sb.memoryMb);
    v('sbPids', sb.pids);
    v('sbTmpMb', sb.tmpMb);
    v('sbTimeoutSec', sb.timeoutSec);
    var oa = (srv && srv.oauth) || {};
    st.srvOauth = !!(srv && srv.oauth);
    st.srvSecret = !!(srv && srv.oauth && srv.oauth.clientSecret);
    f.elements.oauthDisabled.checked = !!oa.disabled;
    v('oauthCallbackPort', oa.callbackPort == null ? '' : oa.callbackPort);
    v('oauthRedirectUrl', oa.redirectUrl);
    v('oauthClientId', oa.clientId);
    v('oauthClientSecret', oa.clientSecret);
    v('oauthScopes', oa.scopes ? oa.scopes.join(', ') : '');
    srvWhen();
  }

  function linesOf(text) {
    return (text || '').split('\n').map(function (s) { return s.trim(); })
      .filter(function (s) { return s; });
  }

  function mapOf(text, sep) {
    var out = {};
    linesOf(text).forEach(function (line) {
      var i = line.indexOf(sep);
      if (i > 0) { out[line.slice(0, i).trim()] = line.slice(i + 1).trim(); }
    });
    return out;
  }

  function collectSrv() {
    var f = srvForm();
    var val = function (n) { return (f.elements[n].value || '').trim(); };
    var transport = f.elements.transport.value === 'http' ? 'http' : 'stdio';
    var out = { name: val('name'), transport: transport, enabled: f.elements.enabled.checked };
    if (val('description')) { out.description = val('description'); }
    if (transport === 'http') {
      out.url = val('url');
      var headers = mapOf(val('headers'), ':');
      if (Object.keys(headers).length) { out.headers = headers; }
    } else {
      out.command = linesOf(val('command'));
      if (val('cwd')) { out.cwd = val('cwd'); }
    }
    var env = mapOf(val('env'), '=');
    if (Object.keys(env).length) { out.env = env; }
    var allow = linesOf(val('envAllow'));
    if (allow.length) { out.envAllow = allow; }
    var tags = val('tags').split(',').map(function (s) { return s.trim(); })
      .filter(function (s) { return s; });
    if (tags.length) { out.tags = tags; }
    // null, а не пропуск: PUT сливает тело с записью, и снятая галочка иначе
    // оставила бы прежний expose на месте
    var ex = [];
    if (f.elements.exposeResources.checked) { ex.push('resources'); }
    if (f.elements.exposePrompts.checked) { ex.push('prompts'); }
    if (f.elements.exposeSkills.checked) { ex.push('skills'); }
    out.expose = ex.length ? ex : null;
    // null снимает поле: mergeServer удаляет ключ на null, как и у expose.
    // Приоритет без пути не значит ничего и тоже снимается.
    var skdir = val('skillsDir');
    out.skillsDir = skdir || null;
    out.skillsPriority = (skdir && val('skillsPriority')) || null;
    // песочница живёт только у stdio: у http её нет по контракту
    if (transport === 'stdio') {
      var sb = {};
      if (val('sbMode')) { sb.mode = val('sbMode'); }
      if (val('sbOnUnavailable')) { sb.onUnavailable = val('sbOnUnavailable'); }
      if (val('sbNetwork')) { sb.network = val('sbNetwork'); }
      var ro = linesOf(val('sbRo'));
      var rw = linesOf(val('sbRw'));
      if (ro.length) { sb.ro = ro; }
      if (rw.length) { sb.rw = rw; }
      [['sbMemoryMb', 'memoryMb'], ['sbPids', 'pids'], ['sbTmpMb', 'tmpMb'], ['sbTimeoutSec', 'timeoutSec']]
        .forEach(function (pair) {
          var n = parseInt(val(pair[0]), 10);
          if (!isNaN(n)) { sb[pair[1]] = n; }
        });
      if (Object.keys(sb).length) { out.sandbox = sb; }
    }
    // OAuth живёт только у http (internal/manager/oauth.go): у stdio блок
    // не шлём вовсе — mergeServer сохранит запись как есть. На http форма
    // полностью описывает объект, поэтому активный блок отправляется целиком
    // (disabled: false тоже), а очищенный у существующего сервера снимается
    // через null — mergeServer удалит ключ.
    if (transport === 'http') {
      var oaDisabled = !!f.elements.oauthDisabled.checked;
      var oaPort = val('oauthCallbackPort');
      var oaRedirect = val('oauthRedirectUrl');
      var oaId = val('oauthClientId');
      var oaSecret = String(f.elements.oauthClientSecret.value || '').trim();
      var oaScopes = val('oauthScopes').split(',').map(function (s) { return s.trim(); })
        .filter(function (s) { return s; });
      var oaActive = oaDisabled || oaPort !== '' || oaRedirect !== '' || oaId !== '' ||
        oaSecret !== '' || oaScopes.length > 0;
      if (oaActive) {
        var oa = { disabled: oaDisabled };
        if (oaPort !== '') {
          var oaPortN = parseInt(oaPort, 10);
          if (!isNaN(oaPortN)) { oa.callbackPort = oaPortN; }
        }
        if (oaRedirect) { oa.redirectUrl = oaRedirect; }
        if (oaId) { oa.clientId = oaId; }
        // маска "***" и пустое поле у существующего сервера сохраняют секрет
        // (keepMaskedOAuth); новый сервер литеральные "***" секретом не получает
        if (oaSecret && oaSecret !== '***') { oa.clientSecret = oaSecret; }
        else if (st.srvEditing && st.srvOauth && st.srvSecret) { oa.clientSecret = '***'; }
        if (oaScopes.length) { oa.scopes = oaScopes; }
        out.oauth = oa;
      } else if (st.srvEditing && st.srvOauth) {
        out.oauth = null;
      }
    }
    return out;
  }

  function openSrv(name) {
    var srv = name ? st.servers.filter(function (s) { return s.name === name; })[0] : null;
    if (name && !srv) { fail(t('srv.notFound', { name: name })); return; }
    st.srvEditing = name || '';
    st.srvReturn = document.activeElement;
    fillSrv(srv);
    srvErr('');
    $('srv-del').hidden = !name;
    $('srvform-h').textContent = name ? t('form.editing', { name: name }) : t('form.new');
    $('srv-save').textContent = name ? t('common.save') : t('form.create');
    var dlg = $('srv-dlg');
    if (typeof dlg.showModal === 'function' && !dlg.open) { dlg.showModal(); }
    // у существующего сервера имя не редактируется — фокус на описании
    srvForm().elements[srv ? 'description' : 'name'].focus();
  }

  function saveSrv(e) {
    e.preventDefault();
    if (st.busy) { return busyNote(); }
    var body = collectSrv();
    var editing = st.srvEditing;
    var btn = $('srv-save');
    st.busy = true;
    btn.disabled = true;
    srvErr('');
    // текст ошибки даёт бэкенд: он точнее любого предсказания в браузере
    send(editing ? 'PUT' : 'POST', editing ? '/api/servers/' + encodeURIComponent(editing) : '/api/servers', body)
      .then(function (r) {
        st.srvReloadErrors = (r && r.reloadErrors) || null;
        return loadState();
      })
      // loadState перерисовывает наборы и шапку, но не список правой панели
      .then(function () { renderServers(st.health); })
      .then(function () {
        // Правка записана, но работающие наборы её не применили: форма
        // остаётся открытой с причиной, а не закрывается молча.
        if (st.srvReloadErrors) {
          srvErr(t('srv.reloadWarn', { err: reloadReason(st.srvReloadErrors) }));
          return;
        }
        closeSrv();
      })
      .catch(function (err) { srvErr(err.message); })
      .then(function () { st.busy = false; btn.disabled = false; });
  }

  // Наборы, где стоит сервер: confirm называет их поимённо — «исчезнет из наборов»
  // человеку ничего не говорит о том, что именно он теряет.
  function setsOf(name) {
    return st.sets.filter(function (s) { return (s.servers || []).indexOf(name) >= 0; });
  }

  // Что будет с наборами при удалении сервера — один текст на форму и на список
  function deleteText(name) {
    var affected = setsOf(name);
    var sets = affected.map(function (s) { return s.name || s.id; });
    // набор, где он единственный: после удаления в нём не останется ни одного сервера
    var empty = affected.filter(function (s) { return (s.servers || []).length === 1; })
      .map(function (s) { return s.name || s.id; });
    // работающий набор переживёт удаление сервера только остановкой: об этом
    // confirm молчал, и набор «сам» переставал отвечать
    var stops = affected.filter(function (s) { return s.runtime && s.runtime.running; })
      .map(function (s) { return s.name || s.id; });
    return !sets.length
      ? t('form.deleteFree', { name: name })
      : t('form.deleteConfirm', { name: name, sets: sets.join(', ') })
        + (empty.length ? ' ' + t('form.deleteEmpty', { empty: empty.join(', ') }) : '')
        + (stops.length ? ' ' + t('form.deleteStops', { sets: stops.join(', ') }) : '');
  }

  function delSrv() {
    var name = st.srvEditing;
    if (!name || st.busy) { return busyNote(); }
    if (!window.confirm(deleteText(name))) { return; }
    var btn = $('srv-del');
    st.busy = true;
    btn.disabled = true;
    srvErr('');
    send('DELETE', '/api/servers/' + encodeURIComponent(name), null, true)
      .then(function () { return loadState(); })
      .then(function () { renderServers(st.health); })
      .then(function () {
        closeSrv(false);
        $('srv-add').focus();
      })
      .catch(function (err) { srvErr(err.message); })
      .then(function () { st.busy = false; btn.disabled = false; });
  }

  // то же удаление из списка реестра: ошибка уходит в плашку над содержимым
  function delServerRow(name, btn) {
    if (!name || st.busy) { return busyNote(); }
    if (!window.confirm(deleteText(name))) { return; }
    var body = $('servers');
    var row = btn && btn.closest('tr');
    var idx = row && row.parentNode === body ? [].slice.call(body.children).indexOf(row) : -1;
    st.busy = true;
    if (btn) { btn.disabled = true; }
    var ok = false;
    send('DELETE', '/api/servers/' + encodeURIComponent(name), null, true)
      .then(function () { return loadState(); })
      .then(function () {
        ok = true;
        renderServers(st.health);
        renderSetServers();
      })
      .catch(function (e) { fail(e.message, e); })
      .then(function () {
        st.busy = false;
        if (btn) { btn.disabled = false; }
        if (ok) {
          focusRowAfter(body, idx < 0 ? body.children.length : idx,
            '[data-check], [data-edit]', $('srv-new'));
        }
      });
  }

  /* ---------- удаление набора ----------
     Набор — это его ключи, история и каталог: серверы живут в реестре хоста и
     переживают его. Демон снимает набор с порта до удаления файлов. */

  function setDelErr(msg) {
    var box = $('set-del-err');
    box.textContent = msg || '';
    show(box, !!msg);
    if (msg) { box.focus({ preventScroll: true }); box.scrollIntoView({ block: 'nearest' }); }
  }

  function delSet() {
    var set = current();
    if (!set || st.busy) { return busyNote(); }
    var name = set.name || set.id;
    if (!window.confirm(t('set.delConfirm', { name: name }))) { return; }
    var btn = $('set-del');
    var wasSel = st.sel === set.id;
    st.busy = true;
    btn.disabled = true;
    setDelErr('');
    // удалили открытый набор — сразу к списку: иначе loadState успевает выбрать
    // соседа, записать его в адрес и мигнуть чужой панелью, а «назад» со списка
    // ведёт на набор, который человек не выбирал
    if (wasSel) { st.list = true; st.sel = null; history.pushState(null, '', '#/sets'); }
    send('DELETE', '/api/sets/' + encodeURIComponent(set.id), null, true)
      .then(function () { return loadState(); })
      .catch(function (err) {
        // отказ (ключ, порт, 500) возвращает человека в набор: иначе он уже на
        // списке, плашка ошибки спрятана в шапке набора и причина теряется
        if (wasSel) {
          st.sel = set.id;
          st.list = false;
          applyPage('sets');
          var back = setHash(set.id, st.tab);
          if (location.hash !== back) { history.pushState(null, '', back); }
        }
        fail(err.message, err);
        setDelErr(err.message);
      })
      .then(function () { st.busy = false; btn.disabled = false; });
  }

  var CALLS_PAGE = 100;

  // ответ по одному набору строк `set` не несёт; мок отдаёт общий файл — сужаем сами
  function callsOf(data, id) {
    if (!data) { return data; }
    var mine = function (r) { return !r.set || r.set === id; };
    data.calls = (data.calls || []).filter(mine);
    data.counters = (data.counters || []).filter(mine);
    return data;
  }

  function uniqStrings(list) {
    var out = [];
    (list || []).forEach(function (v) { if (v && out.indexOf(v) < 0) { out.push(v); } });
    return out;
  }

  // низ таблицы вызовов: кнопка «ещё» на полной странице, пометка о паузе — после
  // догрузки. Обе живут в одной строке, поэтому она видна, если видна хоть одна.
  function syncCallsMore() {
    var full = st.callsMore.full, paused = st.callsMore.paged;
    show($('calls-more'), full);
    show($('calls-pause'), paused);
    show($('calls-more-row'), full || paused);
  }

  function loadCalls() {
    if (st.expired) { return Promise.resolve(); }
    if (!st.sel) { return; }
    var id = st.sel, seq = ++st.callsSeq;
    st.callsMore.paged = false;
    st.callsMore.err = '';
    return get('/api/calls?set=' + encodeURIComponent(id) + '&limit=' + CALLS_PAGE).then(function (data) {
      if (id !== st.sel || seq !== st.callsSeq || st.expired) { return; }
      st.callsErr = '';
      st.calls = callsOf(data, id);
      st.callsMore.err = '';
      // «Показать ещё» появляется, только если страница пришла полной
      st.callsMore.full = !!st.calls && st.calls.calls.length >= CALLS_PAGE;
      syncCallsMore();
      loadKpi();
      renderCalls(st.calls);
      renderHead();
      renderSetServers();
    }).catch(function (e) {
      if (id !== st.sel || seq !== st.callsSeq || st.expired) { return; }
      st.calls = null;
      st.callsErr = e.message || String(e);
      st.callsMore = { paged: false, busy: false, full: false, err: '' };
      syncCallsMore();
      renderCalls(null);
      fail(e.message, e);
    });
  }

  // Пока листают историю, первая страница не грузится, но счётчик инструментов
  // в шапке обязан обновляться: берём из ответа только schema, список не трогаем.
  function refreshSchema() {
    if (st.expired) { return Promise.resolve(); }
    if (!st.sel) { return; }
    var id = st.sel, seq = st.callsSeq;
    return get('/api/calls?set=' + encodeURIComponent(id) + '&limit=1').then(function (data) {
      if (id !== st.sel || seq !== st.callsSeq || !st.calls) { return; }
      st.calls.schema = data ? data.schema : null;
      renderHead();
    }).catch(function (e) { fail(e.message, e); });
  }

  // Следующая страница: before — время последней строки ровно в том виде, в каком
  // оно пришло, без пересчёта через Date (иначе смещение часового пояса меняет миг);
  // before_seq — её номер: при равных метках граница иначе теряет соседнюю строку.
  function loadMoreCalls() {
    if (st.expired) { return Promise.resolve(); }
    var id = st.sel, data = st.calls;
    if (!id || !data || !data.calls || !data.calls.length || st.callsMore.busy) { return; }
    var last = data.calls[data.calls.length - 1];
    var before = last.time;
    var cursor = last.seq ? '&before_seq=' + last.seq : '';
    // seq не растёт: это не новая первая страница. Если тикер успеет её взять,
    // ответ уйдёт в уже заменённый список — поэтому сверяем номер после ответа
    var seq = st.callsSeq;
    var btn = $('calls-more');
    st.callsMore.busy = true;
    st.callsMore.err = '';
    btn.disabled = true;
    return get('/api/calls?set=' + encodeURIComponent(id) + '&limit=' + CALLS_PAGE +
      '&before=' + encodeURIComponent(before) + cursor).then(function (page) {
      if (id !== st.sel || seq !== st.callsSeq || st.expired) { return; }
      st.callsMore.paged = true;
      if (!page) {
        // Пустой/недостоверный ответ — не конец истории: строки остаются,
        // кнопка «ещё» доступна, предупреждение видно.
        st.callsMore.full = true;
        st.callsMore.err = t('calls.unavailable');
        renderCalls(data);
        syncCallsMore();
        return;
      }
      var filtered = callsOf(page, id);
      var rows = filtered.calls || [];
      data.calls = data.calls.concat(rows);
      // Ошибки и недоступные наборы каждой страницы сохраняем и показываем
      // вместе с уже загруженными вызовами; неполная страница не конец истории.
      data.unreachable = uniqStrings((data.unreachable || []).concat(filtered.unreachable || []));
      data.errors = uniqStrings((data.errors || []).concat(filtered.errors || []));
      var pageBad = (filtered.unreachable || []).length > 0 || (filtered.errors || []).length > 0;
      st.callsMore.full = rows.length >= CALLS_PAGE || pageBad;
      renderCalls(data);
      syncCallsMore();
    }).catch(function (e) {
      if (id !== st.sel || seq !== st.callsSeq || st.expired) { return; }
      // загруженное остаётся: плашка говорит о неудаче, а не отменяет список
      st.callsMore.paged = true;
      st.callsMore.full = true;
      st.callsMore.err = e.message || String(e);
      renderCalls(data);
      syncCallsMore();
      fail(e.message, e);
    }).then(function () {
      st.callsMore.busy = false;
      btn.disabled = false;
    });
  }

  // «Возобновить» — тот же первый запрос: догруженное уходит, тикер оживает
  function resumeCalls() {
    if (st.expired) { return Promise.resolve(); }
    if (st.callsMore.busy) { return; }
    loadCalls();
  }

  /* ---------- импорт и экспорт ----------
     Обе стороны — один и тот же JSON. Экспорт берёт готовое у демона (секретов в
     нём нет), импорт принимает объект mcpServers — форму Claude Desktop и
     Cursor — или файл реестра. Наборы не импортируются: их делает панель. */

  var ioData = null, ioRegBusy = false, ioRegErr = '', ioRegSeq = 0;

  function ioMsg(msg) {
    var box = $('io-err');
    box.textContent = msg || '';
    show(box, !!msg);
    if (msg) { box.focus({ preventScroll: true }); box.scrollIntoView({ block: 'nearest' }); }
  }

  // имена списком: длинный импорт не должен растягивать строку на весь диалог
  function ioList(names) {
    var head = names.slice(0, 6).join(', ');
    return names.length > 6 ? head + ' … +' + (names.length - 6) : head;
  }

  // Значение сервера из чужого файла: command строкой и args — законная форма
  // Claude Desktop и Cursor, а демон ждёт argv массивом (строку он отклоняет).
  function ioServer(v) {
    if (!v || typeof v !== 'object' || Array.isArray(v)) { return v; }
    var out = {};
    Object.keys(v).forEach(function (k) { out[k] = v[k]; });
    delete out.name;
    if (Array.isArray(out.args)) {
      out.command = (typeof out.command === 'string' ? [out.command] : (out.command || [])).concat(out.args);
      delete out.args;
    }
    return out;
  }

  // что поняли из текста: пары «имя → сервер» и сколько в файле наборов
  function ioParse(text) {
    if (!text) { return { entries: null }; }
    var data;
    try { data = JSON.parse(text); } catch (e) { return { err: t('io.badJson', { err: e.message }) }; }
    var list = [];
    if (data && data.mcpServers && typeof data.mcpServers === 'object') {
      Object.keys(data.mcpServers).forEach(function (n) { list.push([n, ioServer(data.mcpServers[n])]); });
      return { entries: list, sets: 0 };
    }
    if (data && Array.isArray(data.servers)) {
      data.servers.forEach(function (s) {
        if (s && s.name) { list.push([s.name, ioServer(s)]); }
      });
      return { entries: list, sets: Array.isArray(data.sets) ? data.sets.length : 0 };
    }
    return { err: t('io.badShape') };
  }

  // Предпросмотр до отправки: сколько серверов нашлось и какие — импорт меняет
  // реестр хоста, и «сколько» человек должен увидеть заранее.
  function ioPreview() {
    var p = ioParse(($('io-text').value || '').trim());
    var peek = $('io-peek');
    peek.className = 'field-help';
    ioMsg(p.err || '');
    $('io-add').disabled = !!p.err || !p.entries || !p.entries.length;
    if (p.err || !p.entries) { peek.textContent = ''; return p; }
    var names = p.entries.map(function (e) { return e[0]; });
    var line = names.length
      ? t('io.peek', { n: fmtN(names.length), serversW: word(names.length, 'server'), list: ioList(names) })
      : t('io.peekNone');
    if (p.sets) { line += ' · ' + t('io.peekSets', { n: fmtN(p.sets), setsW: word(p.sets, 'set') }); }
    peek.textContent = line;
    return p;
  }

  function ioFillSets() {
    var sel = $('io-set');
    var keep = sel.value;
    sel.replaceChildren();
    st.sets.forEach(function (s) {
      var o = el('option', '', (s.name || s.id) + ' · :' + s.port);
      o.value = s.id;
      sel.appendChild(o);
    });
    sel.disabled = !st.sets.length;
    $('io-set-dl').disabled = !st.sets.length;
    var ids = st.sets.map(function (s) { return s.id; });
    sel.value = ids.indexOf(keep) >= 0 ? keep : ids.indexOf(st.sel) >= 0 ? st.sel : (ids[0] || '');
  }

  // Выгрузка реестра читается заново и после импорта: иначе кнопки экспорта
  // остаются включёнными со старым снимком (или без него) и молча ничего не делают.
  function loadIoRegistry() {
    var seq = ++ioRegSeq;
    ioData = null;
    ioRegErr = '';
    ioRegBusy = true;
    $('io-reg-dl').disabled = true;
    $('io-reg-copy').disabled = true;
    ioNote();
    return get('/api/export/registry').then(function (d) {
      if (seq !== ioRegSeq || st.expired) { return; }
      ioRegBusy = false;
      if (!d) { throw new Error(t('io.noData')); }
      ioData = d;
      ioNote();
      $('io-reg-dl').disabled = false;
      $('io-reg-copy').disabled = false;
    }).catch(function (err) {
      if (seq !== ioRegSeq || st.expired) { return; }
      ioRegBusy = false;
      ioRegErr = err.message || String(err);
      ioNote();
      ioMsg(ioRegErr);
    });
  }

  // Импорт меняет реестр: старый запрос экспорта больше не должен вернуть
  // доимпортный снимок и включить кнопки со старыми данными.
  function invalidateIoRegistry() {
    ioRegSeq++;
    ioData = null;
    ioRegBusy = false;
    ioRegErr = '';
    $('io-reg-dl').disabled = true;
    $('io-reg-copy').disabled = true;
    ioNote();
  }

  function openIo() {
    if (st.expired) { return; }
    var dlg = $('io-dlg');
    ioFillSets();
    ioMsg('');
    $('io-peek').textContent = '';
    $('io-file').value = '';
    $('io-text').value = '';
    $('io-add').disabled = true;
    if (!dlg.open) { dlg.showModal(); }
    loadIoRegistry();
  }

  // состав реестра словами: пересчитывается и при смене языка, пока диалог открыт
  function ioNote() {
    var note = $('io-reg-note');
    if (ioRegBusy) { note.textContent = t('io.regLoading'); return; }
    if (ioRegErr) { note.textContent = t('io.regFail', { msg: ioRegErr }); return; }
    if (!ioData) { note.textContent = ''; return; }
    var n = (ioData.servers || []).length, m = (ioData.sets || []).length;
    note.textContent = t('io.regNote', {
      serversW: fmtN(n) + ' ' + word(n, 'server'),
      setsW: fmtN(m) + ' ' + word(m, 'set')
    });
  }

  function closeIo() {
    var dlg = $('io-dlg');
    if (dlg.open) { dlg.close(); }
  }

  // mime нужен промту: это .md, а не JSON
  function download(name, data, mime) {
    var body = typeof data === 'string' ? data : JSON.stringify(data, null, 2);
    var url = URL.createObjectURL(new Blob([body], { type: mime || 'application/json' }));
    var a = el('a');
    a.href = url;
    a.download = name;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
  }

  /* ---------- промт для агента ----------
     Текст собирает демон (internal/manager/prompt.go): каталог со схемами и
     маска секретов живут у него, а браузер показал бы половину. */

  var promptText = '', promptNotes = [];

  function promptErr(msg) {
    var box = $('prompt-err');
    box.textContent = msg || '';
    show(box, !!msg);
  }

  function promptWarn() {
    var set = current();
    var off = !set || !(set.runtime && set.runtime.running);
    $('prompt-warn').textContent = off ? t('prompt.stopped') : '';
    show($('prompt-warn'), off);
  }

  function promptNote() {
    $('prompt-notes').textContent = promptNotes.length
      ? t('prompt.notesLabel') + ': ' + promptNotes.join(' · ') : '';
    show($('prompt-notes'), promptNotes.length > 0);
  }

  function openPrompt() {
    var set = current();
    if (!set) { return; }
    promptText = '';
    promptNotes = [];
    $('prompt-set').textContent = set.name || set.id;
    $('prompt-task').value = '';
    $('prompt-intro').value = '';
    promptErr('');
    promptWarn();
    promptNote();
    show($('prompt-result'), false);
    var box = $('prompt-servers');
    var names = set.servers || [];
    box.replaceChildren();
    names.forEach(function (name) {
      var lab = el('label', 'check');
      var cb = lab.appendChild(el('input'));
      cb.type = 'checkbox';
      cb.value = name;
      lab.appendChild(document.createTextNode(name));
      box.appendChild(lab);
    });
    show($('prompt-srv-field'), names.length > 0);
    show($('prompt-nosrv'), names.length === 0);
    var dlg = $('prompt-dlg');
    if (!dlg.open) { dlg.showModal(); }
    $('prompt-task').focus();
  }

  function buildPrompt() {
    var set = current();
    if (!set || st.busy) { return busyNote(); }
    var task = $('prompt-task').value.trim();
    // задача обязательна: демон ответил бы 400, но кнопка не должна обещать
    // сборку, которой не будет
    if (!task) { promptErr(t('prompt.taskRequired')); $('prompt-task').focus(); return; }
    var chosen = [].map.call($('prompt-servers').querySelectorAll('input:checked'),
      function (i) { return i.value; });
    var body = { task: task, intro: $('prompt-intro').value.trim() };
    if (chosen.length) { body.servers = chosen; }
    var btn = $('prompt-build');
    st.busy = true;
    btn.disabled = true;
    promptErr('');
    send('POST', '/api/sets/' + encodeURIComponent(set.id) + '/prompt', body, true)
      .then(function (r) {
        promptText = (r && r.prompt) || '';
        promptNotes = ((r && r.notes) || []).map(function (n) { return apiErrText(n); });
        $('prompt-out').textContent = promptText;
        promptNote();
        show($('prompt-result'), !!promptText);
      })
      .catch(function (e) { promptErr(t('prompt.fail', { msg: e.message })); })
      .then(function () { st.busy = false; btn.disabled = false; });
  }

  function closePrompt() {
    var dlg = $('prompt-dlg');
    if (dlg.open) { dlg.close(); }
  }


  function ioImport() {
    var p = ioPreview();
    if (!p.entries || !p.entries.length) { return; }
    var body = { mcpServers: {} };
    p.entries.forEach(function (e) { body.mcpServers[e[0]] = e[1]; });
    var btn = $('io-add');
    btn.disabled = true;
    send('POST', '/api/import', body)
      .then(function (r) {
        var added = (r && r.added) || [];
        var skipped = (r && r.skipped) || [];
        var parts = [added.length ? t('io.added', { list: ioList(added) }) : t('io.noNew')];
        if (skipped.length) {
          // причину даёт демон, по-русски — её не переводим
          parts.push(t('io.skipped', {
            list: skipped.map(function (s) { return s.name ? s.name + ' (' + s.reason + ')' : s.reason; }).join('; ')
          }));
        }
        $('io-peek').textContent = parts.join(' · ');
        $('io-peek').className = 'form-alert form-alert-ok';
        // реестр хоста изменился — старый снимок экспорта инвалидируется сразу,
        // а свежий перечитывается после обновления состояния
        invalidateIoRegistry();
        return loadState().then(function () { return loadIoRegistry(); });
      })
      .catch(function (err) { ioMsg(t('io.fail', { msg: err.message })); })
      .then(function () { btn.disabled = false; });
  }

  /* ---------- вкладка «Вызовы» ---------- */

  // Плашка недоступной или неполной истории вызовов: index.html её не несёт,
  // узел создаётся один раз рядом с пустым состоянием.
  function callsAlert() {
    var node = document.getElementById('calls-alert');
    if (!node) {
      node = el('p', 'form-alert form-alert-warn');
      node.id = 'calls-alert';
      node.setAttribute('role', 'status');
      var note = $('calls-note');
      note.parentNode.insertBefore(node, note);
    }
    return node;
  }

  function renderCalls(data) {
    if (st.expired) { return; }
    var box = $('calls-body');
    var note = $('calls-note');
    var alert = callsAlert();

    // Раскрытые причины и фокус переживают пересборку таблицы (такт 5 с):
    // строка опознаётся по dataset.key, а не по позиции в DOM.
    var openKeys = {};
    var focusKey = '', focusSel = '';
    [].forEach.call(box.children, function (tr) {
      var k = tr.dataset && tr.dataset.key;
      if (!k) { return; }
      if (tr.querySelector('.call-err.is-open')) { openKeys[k] = true; }
    });
    var active = document.activeElement;
    if (active && box.contains(active)) {
      var atr = active.closest('tr');
      if (atr && atr.dataset.key) {
        focusKey = atr.dataset.key;
        focusSel = active.classList.contains('call-err') ? '.call-err' : '';
      }
    }

    if (!data) {
      box.replaceChildren();
      $('calls-count').textContent = cnt(0, 'call');
      show(alert, false);
      show(note, true);
      note.querySelector('.empty-title').textContent = t('calls.unreachTitle');
      note.querySelector('.empty-text').textContent = st.callsErr
        ? t('calls.unreachText', { why: st.callsErr }) : t('calls.unavailable');
      return;
    }

    // Ответ 200 с unreachable/errors — не пустой журнал: часть истории может
    // быть доступна, её оставляем и показываем предупреждение рядом.
    var unreach = data.unreachable || [];
    var errs = data.errors || [];
    var bad = unreach.length > 0 || errs.length > 0;
    // Ошибки и недоступные наборы не прячут друг друга: в предупреждении видны оба.
    var why = errs.concat(unreach).filter(function (v) { return !!v; }).join('; ');
    // Отказ догрузки/пустая недостоверная страница — отдельное состояние от
    // ошибок первого ответа; строки остаются, предупреждение видно.
    var pageErr = st.callsMore && st.callsMore.err ? st.callsMore.err : '';
    if (pageErr) {
      bad = true;
      why = why ? why + '; ' + pageErr : pageErr;
    }

    var term = ($('q').value || '').trim().toLowerCase();
    var onlyErr = $('only-err').checked;
    var all = data.calls || [];
    // seq уникален внутри набора; у мока его нет — тогда весь набор полей плюс
    // номер повтора, иначе два одинаковых вызова схлопнулись бы в один ключ
    var seen = {};
    var keyed = all.map(function (c) {
      var base = c.seq != null ? 's' + c.seq
        : [c.time, c.client, c.server, c.tool, c.ms, c.failed ? 1 : 0, c.error || ''].join('|');
      seen[base] = (seen[base] || 0) + 1;
      return { c: c, key: base + '#' + seen[base] };
    });
    var rows = keyed.filter(function (x) {
      var c = x.c;
      if (onlyErr && !c.failed) { return false; }
      if (!term) { return true; }
      return (c.server + ' ' + c.tool + ' ' + c.client).toLowerCase().indexOf(term) !== -1;
    });

    var frag = document.createDocumentFragment();
    rows.forEach(function (x) {
      var c = x.c;
      var tr = el('tr');
      tr.dataset.key = x.key;
      var time = tr.appendChild(el('td', 'cell-time', clockAt(c.time)));
      time.dataset.label = t('tail.thTime');
      time.title = day(c.time) + ' ' + clock(c.time);
      var srv = tr.appendChild(el('td', '', c.server || '—'));
      srv.dataset.label = t('tail.thServer');
      var tool = tr.appendChild(el('td', 'cell-name', c.tool || '—'));
      tool.dataset.label = t('tail.thTool');
      var cl = tr.appendChild(el('td', '', c.client || '—'));
      cl.dataset.label = t('calls.thClient');
      var dur = tr.appendChild(el('td', 'num' + (c.ms > 1000 ? ' slow' : ''), fmtN(c.ms)));
      dur.dataset.label = t('tail.thMs');
      var stc = tr.appendChild(el('td'));
      stc.dataset.label = t('tail.thStatus');
      var badge = stc.appendChild(el('span', 'badge ' + (c.failed ? 'badge-err' : 'badge-ok')));
      badge.appendChild(el('span', 'dot'));
      badge.appendChild(document.createTextNode(c.failed ? t('calls.bad') : t('calls.ok')));
      badge.title = c.error || '';
      // Причина провала обрезана в строке: нажатие раскрывает её целиком,
      // title остаётся для мыши. На тач-экране подсказки не существует.
      if (c.failed && c.error) {
        // текст целиком: обрезку в строке делает CSS, а нажатие раскрывает то же
        // место — иначе на тач-экране полной причины не увидеть ничем
        var open = !!openKeys[x.key];
        var why = el('span', 'call-err' + (open ? ' is-open' : ''), ' · ' + c.error);
        why.title = c.error;
        why.tabIndex = 0;
        why.setAttribute('role', 'button');
        why.setAttribute('aria-expanded', open ? 'true' : 'false');
        stc.appendChild(why);
      }
      frag.appendChild(tr);
    });
    box.replaceChildren(frag);
    if (focusKey) {
      var back = null;
      [].forEach.call(box.children, function (tr) {
        if (tr.dataset.key !== focusKey) { return; }
        back = (focusSel && tr.querySelector(focusSel)) ||
          tr.querySelector('.call-err, [tabindex], a, button');
      });
      if (back) { back.focus(); }
    }

    $('calls-count').textContent = rows.length === all.length
      ? cnt(all.length, 'call') : t('calls.of', { n: fmtN(rows.length), m: fmtN(all.length) });
    // Недоступный журнал без строк — отдельное состояние, не «вызовов пока нет».
    if (bad && rows.length === 0) {
      show(alert, false);
      show(note, true);
      note.querySelector('.empty-title').textContent = t('calls.unreachTitle');
      note.querySelector('.empty-text').textContent = t('calls.unreachText', { why: why });
      return;
    }
    show(alert, bad);
    if (bad) { alert.textContent = t('calls.partial', { why: why }); }
    show(note, rows.length === 0);
    // фильтр врёт о причине: пустой набор и «всё отсеяно» — разные вещи
    var filtered = !!(term || onlyErr);
    note.querySelector('.empty-title').textContent = filtered ? t('calls.noMatch') : t('tail.empty');
    note.querySelector('.empty-text').textContent = filtered ? t('calls.noMatchText') : t('calls.emptyText');
  }

  function loadEnv() {
    if (st.expired) { return Promise.resolve(); }
    return get('/api/env').then(function (data) {
      if (!data || st.expired) { return; }
      st.env = data.vars || [];
      st.envRemoteError = data.remoteError || '';
      renderEnv();
    }).catch(function (e) { fail(e.message, e); });
  }

  // отдельно от запроса: смена языка перерисовывает подписи без похода в демон
  function renderEnv() {
    if (st.expired) { return; }
    if (!st.env) { return; }
    $('env-count').textContent = fmtN(st.env.length);
    show($('env-empty'), st.env.length === 0);
    sync($('env'), st.env, function (v) { return v.name; },
      function () {
        var li = el('li');
        li.appendChild(el('code'));
        li.appendChild(el('span', 'v-state'));
        var del = li.appendChild(el('button', 'ghost-icon icon-xs'));
        del.type = 'button';
        del.dataset.envdel = '';
        del.innerHTML = '<svg class="od-icon ico-16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg>';
        return li;
      },
      function (li, v) {
        var code = li.querySelector('code');
        code.textContent = v.name;
        code.title = v.name;
        li.querySelector('.v-state').textContent = (v.set ? t('env.set') : t('env.unset')) +
          (v.source ? ' · ' + v.source : '') +
          (v.used === false ? ' · ' + t('vars.unused') : '') +
          (!v.set && st.envRemoteError ? ' · ' + st.envRemoteError : '');
        var del = li.querySelector('[data-envdel]');
        del.dataset.envdel = v.name;
        del.title = t('vars.del');
        del.setAttribute('aria-label', t('vars.del') + ' · ' + v.name);
      });
  }

  // Плашка под формой: строка исхода одна, ошибка и «сохранено» не стоят рядом.
  // skipped — наборы, оставленные на старом окружении: это предупреждение, не ошибка.
  // reload — карта reloadErrors из ответа: значение записано, но набор не поднялся
  function envNote(ok, text, skipped, reload) {
    show($('env-err'), !ok);
    show($('env-msg'), ok);
    $(ok ? 'env-msg' : 'env-err').textContent = text;
    var warn = (ok && skipped && skipped.length ? skipped : []).map(function (s) {
      // причина приходит и машинно (missing), и текстом (reason): фразу
      // собираем на языке читателя, а reason нужен тем, кто зовёт API напрямую
      var what = s.missing && s.missing.length
        ? t('vars.skippedMissing', { names: s.missing.join(', ') })
        : (s.reason || '');
      return t('vars.skippedOne', { set: s.set, what: what });
    });
    var why = reloadReason(ok && reload);
    if (why) { warn.push(t('vars.reloadWarn', { err: why })); }
    show($('env-warn'), warn.length > 0);
    $('env-warn').textContent = warn.join(' · ');
  }

  function saveEnv(e) {
    e.preventDefault();
    var name = $('env-name').value.trim();
    var value = $('env-value').value;
    var store = $('env-store').value;
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) { envNote(false, t('vars.needName')); $('env-name').focus(); return; }
    if (!value) { envNote(false, t('vars.needValue')); $('env-value').focus(); return; }
    var btn = $('env-save');
    if (st.busy) { return busyNote(); }
    st.busy = true;
    btn.disabled = true;
    send('PUT', '/api/env/' + encodeURIComponent(name), { value: value, store: store })
      .then(function (r) {
        r = r || {};
        envNote(true, t('vars.saved', { name: r.name || name, source: r.source || store || 'auto' }) +
          (r.restarted && r.restarted.length ? ' · ' + t('vars.restarted', { list: r.restarted.join(', ') }) : ''), r.skipped, r.reloadErrors);
        $('env-value').value = '';
        return loadEnv().then(function () {
          // значение записано, но имени нет в списке: его пока не упоминает ни один сервер
          var seen = (st.env || []).some(function (v) { return v.name === (r.name || name); });
          if (!seen) { envNote(true, t('vars.saved', { name: r.name || name, source: r.source || 'auto' }) + ' · ' + t('vars.savedUnref', { name: name }), r.skipped, r.reloadErrors); }
        });
      })
      .catch(function (err) { envNote(false, err.message); })
      .then(function () { st.busy = false; btn.disabled = false; });
  }

  function delEnv(name, btn) {
    if (st.busy || !name) { return; }
    if (!window.confirm(t('vars.delConfirm', { name: name }))) { return; }
    st.busy = true;
    btn.disabled = true;
    // без store: значение забывается во всех хранилищах, а не только в одном
    send('DELETE', '/api/env/' + encodeURIComponent(name), null, true)
      .then(function (r) {
        r = r || {};
        envNote(true, t('vars.forgot', { name: r.name || name })
          + (r.restarted && r.restarted.length ? ' · ' + t('vars.restarted', { list: r.restarted.join(', ') }) : ''), r.skipped, r.reloadErrors);
        return loadEnv();
      })
      .catch(function (err) { envNote(false, err.message); })
      .then(function () { st.busy = false; btn.disabled = false; });
  }

  function loadLog() {
    if (st.expired) { return Promise.resolve(); }
    if (!st.sel) { return; }
    var id = st.sel;
    return get('/api/sets/' + encodeURIComponent(id) + '/logs?lines=200').then(function (data) {
      if (id !== st.sel || st.expired) { return; }
      var err = (data && data.error) || '';
      st.logErr = err;
      var box = $('log-err');
      box.textContent = err ? t('log.fail') + ' · ' + err : '';
      show(box, !!err);
      renderLog((data && data.logs) || []);
    }).catch(function (e) { fail(e.message, e); });
  }

  // тон строки общий у обоих логов: слово-маркер важнее того, кто пишет лог
  function logClass(line) {
    return /\b(error|err|fatal|panic)\b/i.test(line) ? 'is-error' : /\bwarn(ing)?\b/i.test(line) ? 'is-warn' : '';
  }

  function renderLog(lines) {
    if (st.expired) { return; }
    st.logLines = lines;
    var key = lines.join('\n');
    if (key === st.logKey) { return; }
    st.logKey = key;
    $('log-count').textContent = cnt(lines.length, 'line');
    show($('log'), lines.length > 0);
    show($('log-empty'), lines.length === 0);
    sync($('log'), lines, function (l, i) { return String(i); },
      function () { return el('div', 'logline'); },
      function (row, line) {
        var cls = logClass(line);
        row.className = 'logline' + (cls ? ' ' + cls : '');
        row.textContent = line;
      });
  }

  /* ---------- лог одного сервера ----------
     Отдельного файла у сервера нет: демон отдаёт строки лога набора, где имя
     сервера встречается отдельным словом, поэтому дровер читает тот же маршрут. */

  var srvLog = { name: '', set: '', seq: 0, lines: null, err: null };

  // Ошибка дровера хранится данными: смена языка перерисовывает и её текст.
  function paintSrvLogErr() {
    var box = $('srvlog-err');
    if (!srvLog.err) { box.hidden = true; box.textContent = ''; return; }
    box.textContent = t('srvlog.fail') + ' · ' +
      (srvLog.err.gone ? t('srvlog.gone') : srvLog.err.msg);
    box.hidden = false;
  }

  function openSrvLog(name, setId) {
    // набор — тот, где сервер стоит: со страницы реестра он приходит в dataset
    var id = setId || (current() && current().id);
    if (!id) { return; }
    srvLog.name = name;
    srvLog.set = id;
    srvLog.lines = null;
    srvLog.err = null;
    srvLog.returnFocus = document.activeElement;
    $('srvlog-h').textContent = t('srvlog.title', { server: name, set: id });
    paintSrvLogErr();
    var dlg = $('srvlog-dlg');
    if (typeof dlg.showModal === 'function' && !dlg.open) { dlg.showModal(); }
    $('srvlog-refresh').focus();
    loadSrvLog();
  }

  function closeSrvLog() {
    var dlg = $('srvlog-dlg');
    if (!dlg.open) { return; }
    dlg.close();
    srvLog.name = '';
    srvLog.lines = null;
    srvLog.err = null;
    srvLog.seq++;
    var back = srvLog.returnFocus;
    srvLog.returnFocus = null;
    if (back && document.contains(back) && back.offsetParent !== null) { back.focus(); }
  }

  function loadSrvLog() {
    if (st.expired) { return Promise.resolve(); }
    if (!srvLog.name) { return; }
    var name = srvLog.name, id = srvLog.set, seq = ++srvLog.seq;
    var btn = $('srvlog-refresh');
    btn.disabled = true;
    srvLog.err = null;
    paintSrvLogErr();
    return get('/api/sets/' + encodeURIComponent(id) + '/servers/' + encodeURIComponent(name) + '/logs?lines=200')
      .then(function (data) {
        if (seq !== srvLog.seq || st.expired) { return; }
        srvLog.lines = (data && data.logs) || [];
        renderSrvLog(srvLog.lines);
        if (data === null) {
          // 404: набора или сервера уже нет — пустой хвост молчал бы об этом
          srvLog.err = { gone: true };
          paintSrvLogErr();
        } else if (data.error) {
          // пустой хвост без причины значит «сервер молчал»; причина — отказ чтения
          srvLog.err = { msg: data.error };
          paintSrvLogErr();
        }
      })
      .catch(function (e) {
        if (seq !== srvLog.seq || st.expired) { return; }
        // уже показанные строки остаются: старый хвост полезнее пустого места
        srvLog.err = { msg: e.message };
        paintSrvLogErr();
      })
      .then(function () { if (seq === srvLog.seq) { btn.disabled = false; } });
  }

  function renderSrvLog(lines) {
    if (st.expired) { return; }
    srvLog.lines = lines;
    var box = $('srvlog');
    $('srvlog-count').textContent = cnt(lines.length, 'line');
    show(box, lines.length > 0);
    show($('srvlog-empty'), lines.length === 0);
    // текст лога — только textContent: строки приходят от процессов, не от панели
    box.replaceChildren();
    lines.forEach(function (line) {
      var row = el('div', 'logline', line);
      var cls = logClass(line);
      if (cls) { row.className += ' ' + cls; }
      box.appendChild(row);
    });
    box.scrollTop = box.scrollHeight;
  }

  /* ---------- карантин дескрипторов ----------
     Панель показывает то, что помнит прокси: новый инструмент одобрен сам,
     изменившийся ждёт человека, иначе вызов нижестоящего сервера отбит.
     Демон отдаёт дескрипторы всего набора, поэтому фильтр по серверу —
     это выбор в списке, а не отдельный запрос. */

  var toolsSeq = 0;

  function fillToolsServers(rows) {
    if (st.expired) { return; }
    var sel8 = $('tools-server');
    var names = [], seen = {};
    ((current() && current().servers) || []).forEach(function (n) { seen[n] = 1; names.push(n); });
    (rows || []).forEach(function (r) { if (!seen[r.server]) { seen[r.server] = 1; names.push(r.server); } });
    if (st.toolsFilter && !seen[st.toolsFilter]) { names.push(st.toolsFilter); }
    var want = st.toolsFilter;
    sel8.textContent = '';
    var all = sel8.appendChild(el('option'));
    all.value = '';
    all.textContent = t('tools.all');
    names.sort().forEach(function (n) {
      var o = sel8.appendChild(el('option'));
      o.value = n;
      o.textContent = n;
    });
    sel8.value = names.indexOf(want) >= 0 ? want : '';
    st.toolsFilter = sel8.value;
  }

  function loadTools() {
    if (st.expired) { return Promise.resolve(); }
    if (!st.sel) { return; }
    var id = st.sel, seq = ++toolsSeq;
    var btn = $('tools-refresh');
    btn.disabled = true;
    $('tools-err').hidden = true;
    return get('/api/sets/' + encodeURIComponent(id) + '/tools')
      .then(function (data) {
        if (seq !== toolsSeq || id !== st.sel || st.expired) { return; }
        st.tools = (data && data.tools) || [];
        fillToolsServers(st.tools);
        renderTools();
      })
      .catch(function (e) {
        if (seq !== toolsSeq || st.expired) { return; }
        var box = $('tools-err');
        box.textContent = t('tools.fail') + ' · ' + e.message;
        box.hidden = false;
      })
      .then(function () { if (seq === toolsSeq) { btn.disabled = false; } });
  }

  // строки, ожидающие подтверждения: пара «сервер + инструмент» считается один
  // раз, иначе таблица одного сервера раздувает счётчик обзора
  function pendingTools(rows) {
    var seen = {}, n = 0;
    (rows || []).forEach(function (r) {
      if (r.state !== 'changed') { return; }
      var k = r.server + '/' + r.tool;
      if (!seen[k]) { seen[k] = 1; n++; }
    });
    return n;
  }

  function renderTools() {
    if (st.expired) { return; }
    renderSetTiles();
    var q = (st.toolsQuery || '').trim().toLowerCase();
    var filtered = !!(q || st.toolsFilter);
    var rows = (st.tools || []).filter(function (r) {
      if (st.toolsFilter && r.server !== st.toolsFilter) { return false; }
      if (!q) { return true; }
      return String(r.tool || '').toLowerCase().indexOf(q) >= 0 ||
        String(r.server || '').toLowerCase().indexOf(q) >= 0;
    });
    $('tools-count').textContent = cnt(rows.length, 'tool');
    show($('tools-empty'), rows.length === 0);
    if (rows.length === 0) {
      // «каталог пуст» и «фильтры ничего не нашли» — разные состояния
      $('tools-empty-h').textContent = t(filtered ? 'tools.noMatchTitle' : 'tools.emptyTitle');
      $('tools-empty-text').textContent = t(filtered ? 'tools.noMatchText' : 'tools.empty');
    }
    sync($('lock-body'), rows, function (r) { return r.server + '/' + r.tool; },
      function () {
        var tr = el('tr');
        var nm = tr.appendChild(el('td', 'cell-name'));
        nm.dataset.label = t('tools.thTool');
        var stateCell = tr.appendChild(el('td'));
        stateCell.dataset.label = t('tools.thState');
        stateCell.appendChild(el('span', 'badge'));
        var act = tr.appendChild(el('td', 'cell-actions'));
        var btn = act.appendChild(el('button', 'btn btn-xs'));
        btn.type = 'button';
        btn.dataset.approve = '';
        return tr;
      },
      function (tr, row) {
        tr.dataset.tool = row.tool;
        tr.dataset.server = row.server;
        var nm = tr.querySelector('.cell-name');
        // без фильтра в имени нужен и сервер: одно имя инструмента живёт у разных
        nm.textContent = st.toolsFilter ? row.tool : row.server + ' · ' + row.tool;
        nm.title = row.server + ' / ' + row.tool;
        var changed = row.state === 'changed';
        var badge = tr.querySelector('.badge');
        badge.className = 'badge ' + (changed ? 'badge-warn' : 'badge-ok');
        badge.textContent = changed ? t('tools.changed') : t('tools.ok');
        var btn = tr.querySelector('[data-approve]');
        btn.textContent = t('tools.approve');
        btn.dataset.approve = row.tool;
        // одобрять нечего у одобренного: кнопка остаётся, но не жмётся вслепую
        btn.hidden = !changed;
        btn.title = changed ? t('tools.approve') : '';
      });
  }

  // строка сервера в наборе: «инструменты» этого сервера — вкладка с фильтром
  function openTools(server) {
    if (st.expired) { return; }
    if (!st.sel) { return; }
    st.toolsFilter = server || '';
    st.toolsQuery = '';
    if ($('tools-q')) { $('tools-q').value = ''; }
    querySet('tool', st.toolsFilter);
    querySet('tq', '');
    setTab('tools', true);
  }

  function approveTool(server, tool, btn) {
    if (!st.sel) { return; }
    if (btn) { btn.disabled = true; }
    return send('POST', '/api/sets/' + encodeURIComponent(st.sel) + '/tools/approve',
      { server: server, tool: tool })
      .then(function () { return loadTools(); })
      .catch(function (e) {
        fail(t('tools.approveFail') + ' · ' + e.message, e);
      })
      .then(function () { if (btn) { btn.disabled = false; } });
  }

  /* ---------- статистика ----------
     Считает бэкенд (/api/stats), панель только просит срез и рисует его.
     Период живёт в адресе (#/stats/7d), поэтому срез можно переслать ссылкой. */

  var PERIOD_KEYS = { today: 'stats.today', '7d': 'stats.7d', '30d': 'stats.30d', archive: 'stats.archive' };
  function periodName(p) { return t(PERIOD_KEYS[p] || 'stats.today'); }

  // корзина среза: час на день, день на неделю/месяц, месяц на архив —
  // иначе архив рисуется сотнями дневных столбиков
  function bucketOf(period) {
    return period === 'today' ? 'hour' : period === 'archive' ? 'month' : 'day';
  }

  // Канонический API-селектор: "*" — все наборы, "id:all" — явный старый
  // набор all (set=all в API означает агрегат), иначе id набора.
  function statsSetParam(id) {
    if (!id || id === '*') { return '*'; }
    if (id === 'all') { return 'id:all'; }
    return id;
  }

  function statsPath(filters) {
    var p = '/api/stats?set=' + encodeURIComponent(statsSetParam(st.st.set)) +
      '&period=' + st.st.period + '&bucket=' + bucketOf(st.st.period);
    if (filters) {
      if (st.st.server) { p += '&server=' + encodeURIComponent(st.st.server); }
      if (st.st.tool) { p += '&tool=' + encodeURIComponent(st.st.tool); }
      if (st.st.client) { p += '&client=' + encodeURIComponent(st.st.client); }
    }
    return p;
  }

  function uniq(rows, field) {
    var seen = {}, out = [];
    (rows || []).forEach(function (r) {
      var v = r[field];
      if (v && !seen[v]) { seen[v] = 1; out.push(v); }
    });
    return out.sort();
  }

  // Списки фильтров берём из запроса без самих фильтров: иначе выбранное значение
  // исчезает из своего же списка и фильтр залипает на одном варианте.
  // Списки зависят только от периода и набора, поэтому запрос за ними — не на каждый чин.
  function loadStats() {
    if (st.expired) { return Promise.resolve(); }
    // до первой загрузки /api/state набор неизвестен: запрос «все наборы» на старте
    // дал бы чужие числа и лишний запрос — срез приедет после select()
    if (!st.sets.length) { return Promise.resolve(); }
    var seq = ++st.st.seq;
    var key = st.st.period + '|' + statsSetParam(st.st.set);
    var base;
    if (key === st.st.facetKey && st.st.facets) {
      base = Promise.resolve(null);
    } else {
      st.st.facetKey = key;
      base = get(statsPath(false)).then(function (d) {
        if (seq !== st.st.seq || st.expired) { return null; }
        st.st.facets = d ? {
          servers: uniq(d.servers, 'server'),
          tools: uniq(d.tools, 'tool'),
          clients: uniq(d.clients, 'client')
        } : { servers: [], tools: [], clients: [] };
        // выбор, которого нет в новом наборе, снимаем: иначе список показывает
        // «все», а запрос продолжает фильтровать старым значением
        if (st.st.server && st.st.facets.servers.indexOf(st.st.server) < 0) { st.st.server = ''; }
        if (st.st.tool && st.st.facets.tools.indexOf(st.st.tool) < 0) { st.st.tool = ''; }
        if (st.st.client && st.st.facets.clients.indexOf(st.st.client) < 0) { st.st.client = ''; }
        statsToUrl();
        fillFilters();
        return get(statsPath(true));
      });
    }
    return base.then(function (data) {
      if (seq !== st.st.seq || st.expired) { return null; }
      return data || get(statsPath(true));
    }).then(function (data) {
      if (seq !== st.st.seq || st.expired) { return; }
      st.st.err = '';
      st.st.data = data || null;
      renderStats(st.st.data);
    }).catch(function (e) {
      if (seq === st.st.seq && !st.expired) { statsFail(e); }
    });
  }

  function statsFail(e) {
    st.st.data = null;
    st.st.err = e.message || String(e);
    renderStats(null);
  }

  function setPeriod(p, fromUrl) {
    if (PERIODS.indexOf(p) < 0) { p = 'today'; }
    var same = p === st.st.period;
    st.st.period = p;
    [].forEach.call(document.querySelectorAll('#s-period .segbtn'), function (b) {
      var on = b.dataset.period === p;
      b.setAttribute('aria-pressed', on ? 'true' : 'false');
      b.tabIndex = on ? 0 : -1;
    });
    var canon = '#/stats/' + p;
    if (!fromUrl) {
      history.replaceState(null, '', canon);
    } else if (/^#\/stats\//.test(location.hash) && location.hash !== canon) {
      // #/stats/<мусор> и #/stats/ приводим к каноническому адресу
      history.replaceState(null, '', canon);
    }
    if (!same || !st.st.data || fromUrl) { loadStats(); }
  }

  // Пересобираем <option> только когда набор значений реально изменился: иначе
  // список пересыпается на каждом обновлении и сбрасывает выбор.
  function fillSelect(node, values, current, allLabel, label) {
    // язык в ключе: подпись «все» тоже пересобирается при переключении
    var key = lang + '\u0001' + (values || []).join('\u0001');
    if (node.dataset.key !== key) {
      node.dataset.key = key;
      var frag = document.createDocumentFragment();
      var all = el('option', '', allLabel);
      all.value = '';
      frag.appendChild(all);
      (values || []).forEach(function (v) {
        var o = el('option', '', label ? label(v) : v);
        o.value = v;
        frag.appendChild(o);
      });
      node.replaceChildren(frag);
    }
    node.value = current || '';
  }

  function fillFilters() {
    if (st.expired) { return; }
    // вызывается и до первой загрузки срезов — тогда facets ещё нет
    var f = st.st.facets || { servers: [], tools: [], clients: [] };
    fillSelect($('s-set'), st.sets.map(function (s) { return s.id; }), st.st.set, t('stats.allSets'), setName);
    fillSelect($('s-server'), f.servers, st.st.server, t('stats.all'));
    fillSelect($('s-tool'), f.tools, st.st.tool, t('stats.all'));
    fillSelect($('s-client'), f.clients, st.st.client, t('stats.all'));
  }

  function setName(id) {
    for (var i = 0; i < st.sets.length; i++) {
      if (st.sets[i].id === id) { return st.sets[i].name || id; }
    }
    return id;
  }

  function cnt(n, w) { return fmtN(n) + ' ' + word(n, w); }

  // Имена наборов с нечитанной историей: unreachable приходит id, errors общего
  // среза — строками «id: причина»; одиночный срез несёт свой id в контексте.
  function problemSets(unreach, errs, own) {
    var names = [];
    var add = function (id) {
      if (!id) { return; }
      var name = setName(id);
      if (names.indexOf(name) < 0) { names.push(name); }
    };
    (unreach || []).forEach(add);
    (errs || []).forEach(function (line) {
      var i = line.indexOf(': ');
      var prefix = i > 0 ? line.slice(0, i) : '';
      var known = st.sets.some(function (s) { return s.id === prefix || s.name === prefix; });
      if (known) { add(prefix); } else if (own) { add(own); }
    });
    return names;
  }

  function renderStats(d) {
    if (st.expired) { return; }
    var emptyTitle = $('stats-empty-h');
    var emptyWhy = $('stats-empty-why');
    var err = st.st.err || '';
    if (!d) {
      show($('stats-empty'), true);
      show($('s-chart-block'), false);
      show($('s-grid'), false);
      show($('stats-unreach'), false);
      emptyTitle.textContent = t(err ? 'stats.unavailable' : 'stats.loading');
      emptyWhy.textContent = err ? t('stats.fail', { msg: err }) : '';
      $('s-meta').textContent = '';
      $('s-range').textContent = '';
      return;
    }
    var tot = d.totals || { calls: 0 };
    var empty = !tot.calls;
    show($('stats-empty'), empty);
    show($('s-chart-block'), !empty);
    show($('s-grid'), !empty);

    var unreach = d.unreachable || [];
    var errs = (d && d.errors) || [];
    var bad = unreach.length > 0 || errs.length > 0;
    // остановленный набор — состояние, а не отказ: тон предупреждающий, а не красный
    var live = unreach.some(function (id) {
      var s = st.sets.filter(function (x) { return x.id === id; })[0];
      return !!(s && s.runtime && s.runtime.running);
    });
    var badSets = bad ? problemSets(unreach, errs, st.st.set) : [];
    var alerts = [];
    if (bad && !empty) {
      alerts.push(t('stats.partial', { list: badSets.join(', ') || '?' }));
    }
    if (unreach.length) {
      alerts.push(t(live ? 'stats.unreach' : 'stats.stopped', { list: unreach.join(', ') }));
    }
    // Ошибки чтения файлов истории приходят отдельно от unreachable, в том
    // числе при частичном ответе: доступные числа остаются, предупреждение видно.
    if (errs.length) {
      alerts.push(t('stats.historyErr', { list: errs.join('; ') }));
    }
    show($('stats-unreach'), alerts.length > 0);
    $('stats-unreach').className = 'form-alert' + (live ? '' : ' form-alert-warn');
    $('stats-unreach').textContent = alerts.join(' · ');

    if (empty) {
      var narrowed = !!(st.st.server || st.st.tool || st.st.client);
      if (bad) {
        emptyTitle.textContent = t('stats.unavailable');
        emptyWhy.textContent = t('stats.unavailableWhy');
      } else {
        emptyTitle.textContent = t('stats.emptyStrong');
        emptyWhy.textContent = narrowed
          ? t('stats.emptyFilters') : t('stats.emptyPeriod', { p: periodName(st.st.period) });
      }
      $('s-meta').textContent = '';
      $('s-range').textContent = '';
      return;
    }
    emptyTitle.textContent = t('stats.emptyStrong');

    var meta = t('stats.meta', {
      calls: fmtN(tot.calls), callsW: word(tot.calls, 'call'),
      errors: fmtN(tot.failures), p50: ms(tot.p50ms), p95: ms(tot.p95ms)
    });
    $('s-meta').textContent = d.approximate ? meta + ' ≈' : meta;
    if (d.approximate) { $('s-meta').title = t('stats.approxTip'); } else { $('s-meta').removeAttribute('title'); }

    renderSeries(d.series || []);
    $('s-tools-count').textContent = cnt((d.tools || []).length, 'tool');
    $('s-servers-count').textContent = cnt((d.servers || []).length, 'server');
    $('s-clients-count').textContent = cnt((d.clients || []).length, 'client');
    $('s-byset-count').textContent = Array.isArray(d.bySet) ? cnt(d.bySet.length, 'set') : '';

    renderBreakdown($('tools-body'), d.tools, 'tool', t('stats.thTool'), 'server', $('stats-tools-empty'), 11);
    renderBreakdown($('byserver-body'), d.servers, 'server', t('stats.thServer'), '', $('byserver-empty'), 11);
    renderClients(d.clients || []);
    renderSets(d.bySet);
  }

  // group — сортировка готовых строк бэкенда по вызовам, без собственной агрегации.
  function renderBreakdown(tbody, rows, field, label, subField, emptyNode, limit) {
    var list = (rows || []).slice().sort(function (a, b) { return (b.calls || 0) - (a.calls || 0); });
    show(emptyNode, list.length === 0);
    var frag = document.createDocumentFragment();
    list.slice(0, limit || list.length).forEach(function (g) {
      var tr = el('tr');
      var name = tr.appendChild(el('td', 'cell-name'));
      name.dataset.label = label;
      name.appendChild(el('span', 'bd-name', g[field] || '—'));
      // источник стоит в той же строке приглушённым хвостом: отдельной
      // колонкой он сжимал имя, второй строкой — делал строки вдвое выше,
      // чем у соседней таблицы. Полная пара — в подсказке.
      if (subField && g[subField]) {
        name.appendChild(el('span', 'bd-sub', ' · ' + g[subField]));
        name.title = (g[field] || '') + ' — ' + g[subField];
      }
      addNum(tr, g.calls, t('stats.thCalls'));
      var f = addNum(tr, pct(g.failures, g.calls), t('stats.thErr'));
      if (g.failures) { f.classList.add('bad'); }
      addNum(tr, ms(g.p50ms), t('stats.thP50'));
      addNum(tr, ms(g.p95ms), t('stats.thP95'));
      frag.appendChild(tr);
    });
    if (limit && list.length > limit) {
      var rest = frag.appendChild(el('tr'));
      var td = rest.appendChild(el('td', 'block-meta', t('stats.more', { n: fmtN(list.length - limit) })));
      td.colSpan = tbody.closest('table').tHead.rows[0].cells.length;
    }
    tbody.replaceChildren(frag);
  }

  function addNum(tr, text, label) {
    var td = tr.appendChild(el('td', 'num', text));
    td.dataset.label = label;
    return td;
  }

  // By set: доля набора — полосой, как в макете.
  function renderSets(bySet) {
    if (st.expired) { return; }
    var empty = $('byset-empty');
    if (!Array.isArray(bySet)) {
      show(empty, true);
      empty.querySelector('.empty-title').textContent = t('stats.noSets');
      $('byset-body').replaceChildren();
      return;
    }
    var total = bySet.reduce(function (s, r) { return s + (r.calls || 0); }, 0) || 1;
    var list = bySet.slice().sort(function (a, b) { return (b.calls || 0) - (a.calls || 0); });
    show(empty, list.length === 0);
    var frag = document.createDocumentFragment();
    list.forEach(function (g) {
      var tr = el('tr');
      var name = tr.appendChild(el('td', 'cell-name', setName(g.set)));
      name.dataset.label = t('stats.thSet');
      addNum(tr, fmtN(g.calls), t('stats.thCalls'));
      var shareTd = tr.appendChild(el('td'));
      shareTd.dataset.label = t('stats.thShare');
      var share = Math.round((g.calls || 0) / total * 100);
      var bar = shareTd.appendChild(el('div', 'share'));
      var track = bar.appendChild(el('div', 'share-bar'));
      var fill = track.appendChild(el('i'));
      fill.style.width = Math.max(2, share) + '%';
      bar.appendChild(el('span', 'share-n', share + ' %'));
      var f = addNum(tr, pct(g.failures, g.calls), t('stats.thErr'));
      if (g.failures) { f.classList.add('bad'); }
      frag.appendChild(tr);
    });
    $('byset-body').replaceChildren(frag);
  }

  // Top clients: бэкенд отдаёт client первым полем, но строки бывают пустыми
  function renderClients(rows) {
    if (st.expired) { return; }
    var list = (rows || []).filter(function (r) { return r.client; })
      .sort(function (a, b) { return (b.calls || 0) - (a.calls || 0); });
    show($('byclient-empty'), list.length === 0);
    var frag = document.createDocumentFragment();
    list.slice(0, 11).forEach(function (g) {
      var tr = el('tr');
      var name = tr.appendChild(el('td', 'cell-name', g.client));
      name.dataset.label = t('stats.thClient');
      addNum(tr, g.calls, t('stats.thCalls'));
      var f = addNum(tr, pct(g.failures, g.calls), t('stats.thErr'));
      if (g.failures) { f.classList.add('bad'); }
      addNum(tr, ms(g.p50ms), t('stats.thP50'));
      addNum(tr, ms(g.p95ms), t('stats.thP95'));
      frag.appendChild(tr);
    });
    $('byclient-body').replaceChildren(frag);
  }

  /* График рисуем сами: SVG с шириной контейнера, столбики ok+err, 5 линий сетки.
     Перерисовка на resize и на открытие вкладки — иначе во скрытой вкладке
     контейнер нулевой ширины. */
  var SVGNS = 'http://www.w3.org/2000/svg';

  function svgEl(tag, attrs) {
    var n = document.createElementNS(SVGNS, tag);
    Object.keys(attrs || {}).forEach(function (k) { n.setAttribute(k, attrs[k]); });
    return n;
  }

  function niceMax(v) {
    if (!(v > 0)) { return 1; }
    var pow = Math.pow(10, Math.floor(Math.log(v) / Math.LN10));
    var f = v / pow;
    var m = f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10;
    return m * pow;
  }

  // Скрытое описание данных графика: role=img не читает <title> столбиков.
  function chartDescNode() {
    var d = $('chart-desc');
    if (!d) {
      d = el('p', 'sr');
      d.id = 'chart-desc';
      var wrap = $('chart-wrap');
      if (wrap && wrap.parentNode) { wrap.parentNode.insertBefore(d, wrap.nextSibling); }
    }
    return d;
  }

  function renderSeries(rows) {
    if (st.expired) { return; }
    var box = $('chart-wrap');
    var svg = $('chart');
    var hour = st.st.period === 'today';
    var monthly = st.st.period === 'archive';
    var label = hour ? function (iso) { return hm(new Date(iso).getTime()); }
      : monthly ? mon : day;
    var has = (rows || []).some(function (r) { return r.calls > 0; });
    show($('activity-empty'), !has);
    show(box, has);
    $('activity-empty-text').textContent = (st.st.server || st.st.tool || st.st.client)
      ? t('stats.emptyFilters') : t('stats.emptyPeriod2');
    if (!has) {
      svg.replaceChildren();
      svg.removeAttribute('aria-describedby');
      var stale = $('chart-desc');
      if (stale) { stale.textContent = ''; }
      $('s-range').textContent = '';
      return;
    }

    var W = Math.max(280, box.clientWidth || 640);
    var H = W < 560 ? 190 : 236;
    var ml = 46, mr = 6, mt = 12, mb = 26;
    var iw = W - ml - mr, ih = H - mt - mb;
    var max = niceMax(Math.max.apply(null, rows.map(function (r) { return r.calls || 0; })));
    var band = iw / rows.length;
    var barW = Math.min(38, band * 0.62);
    var base = mt + ih;
    var step = max / 4;
    var frag = document.createDocumentFragment();

    svg.setAttribute('viewBox', '0 0 ' + W + ' ' + H);

    for (var i = 0; i <= 4; i++) {
      var y = mt + ih * i / 4;
      frag.appendChild(svgEl('line', {
        x1: ml, y1: y.toFixed(1), x2: W - mr, y2: y.toFixed(1),
        stroke: 'var(--chart-grid)', 'stroke-width': 1
      }));
      var lab = svgEl('text', {
        x: ml - 8, y: (y + 3.5).toFixed(1), 'text-anchor': 'end',
        fill: 'var(--text-mute)', 'font-size': 10, 'font-family': 'var(--font-mono)'
      });
      var v = max - max * i / 4;
      // шаг 0.25 → два знака: иначе подписи «0.25» и «0.3» врут
      var d = step < 0.5 ? 2 : step < 1 ? 1 : 0;
      lab.textContent = fmtN(d ? Number(v.toFixed(d)) : Math.round(v));
      frag.appendChild(lab);
    }

    rows.forEach(function (r, k) {
      var n = r.calls || 0;
      var err = Math.min(r.failures || 0, n);
      var hErr = err / max * ih, hOk = (n - err) / max * ih;
      var x = ml + band * k + (band - barW) / 2;
      var g = svgEl('g', {});
      if (hOk > 0) {
        g.appendChild(svgEl('rect', {
          x: x.toFixed(1), y: (base - hOk).toFixed(1), width: barW.toFixed(1),
          height: Math.max(1, hOk).toFixed(1), rx: 1.5, fill: 'var(--chart-ok)'
        }));
      }
      if (hErr > 0) {
        g.appendChild(svgEl('rect', {
          x: x.toFixed(1), y: (base - hOk - hErr).toFixed(1), width: barW.toFixed(1),
          height: Math.max(1, hErr).toFixed(1), rx: 1.5, fill: 'var(--chart-err)'
        }));
      }
      var tip = svgEl('title', {});
      tip.textContent = err
        ? t('stats.colTipErr', { label: label(r.t), n: fmtN(n), err: fmtN(err) })
        : t('stats.colTip', { label: label(r.t), n: fmtN(n) });
      g.appendChild(tip);
      frag.appendChild(g);
    });

    var stride = Math.max(1, Math.ceil(rows.length / Math.max(2, Math.floor(iw / 70))));
    rows.forEach(function (r, k) {
      if (k % stride) { return; }
      var lab = svgEl('text', {
        x: (ml + band * k + band / 2).toFixed(1), y: H - 8, 'text-anchor': 'middle',
        fill: 'var(--text-mute)', 'font-size': 10, 'font-family': 'var(--font-mono)'
      });
      lab.textContent = label(r.t);
      frag.appendChild(lab);
    });

    svg.replaceChildren(frag);
    var range = label(rows[0].t) + ' — ' + label(rows[rows.length - 1].t);
    $('s-range').textContent = range;
    var total = 0, errs = 0, peak = rows[0], peakN = 0;
    rows.forEach(function (r) {
      var n = r.calls || 0, e = Math.min(r.failures || 0, n);
      total += n;
      errs += e;
      if (n > peakN) { peakN = n; peak = r; }
    });
    var desc = chartDescNode();
    desc.textContent = t('stats.chartDesc', {
      range: range, calls: fmtN(total), ok: fmtN(total - errs), err: fmtN(errs),
      peak: fmtN(peakN), peakAt: label(peak.t)
    });
    svg.setAttribute('aria-describedby', 'chart-desc');
  }

  // Узкая полоса вкладок прокручивается: активная вкладка прямой ссылки или
  // смены маршрута должна оказаться в видимой части полосы.
  function revealActiveTab() {
    var btn = $('tabbtn-' + st.tab);
    if (btn && btn.scrollIntoView) {
      btn.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
  }

  function applyTab(name, reveal) {
    if (st.expired) { return; }
    TABS.forEach(function (tab) {
      var btn = $('tabbtn-' + tab);
      if (!btn) { return; }
      var on = tab === name;
      btn.setAttribute('aria-selected', on ? 'true' : 'false');
      btn.tabIndex = on ? 0 : -1;
      show($('tab-' + tab), on);
    });
    if (reveal && name) { revealActiveTab(); }
  }

  /* ---------- вкладки набора ----------
     У каждой вкладки свой адрес (#/set/<id>/keys): ссылку можно переслать,
     положить в закладки и вернуть кнопкой «назад» — история помнит переход. */

  function setTab(name, push) {
    if (st.expired) { return; }
    if (TABS.indexOf(name) < 0) { name = 'overview'; }
    st.tab = name;
    applyTab(name, true);
    setTitle();
    afterTab(name);
    // адрес пишется только на странице набора — на соседних вкладок не видно.
    // «Наборы» из адреса остаются наборной страницей: там живёт страница, а не набор
    if (st.page === 'sets' && st.sel && location.hash !== '#/sets') {
      var hash = setHash(st.sel, name);
      if (location.hash !== hash) {
        if (push) { history.pushState(null, '', hash); } else { history.replaceState(null, '', hash); }
      }
    }
  }

  // afterTab — что догрузить для показанной вкладки. Одно место на все вызовы:
  // первый показ набора и переключение вкладки идут этим же путём
  function afterTab(name) {
    if (st.expired) { return; }
    if (!st.sel) { return; }
    if (name === 'overview') { renderSetTiles(); }
    if (name === 'servers') { renderSetServers(); }
    if (name === 'keys') { openKeys(); }
    if (name === 'tools') { renderTools(); loadTools(); }
    if (name === 'search') { renderSearch(); }
    if (name === 'skills') { renderSkills(); loadSkills(); }
    if (name === 'calls') { renderCalls(st.calls); }
    if (name === 'logs') { loadLog(); }
  }

  /* ---------- поиск: необязательные слои ---------- */

  // Контролы читают вид набора из /api/state: rerank_key приходит под маской
  // "***", настоящий токен панель не видит и не перезаписывает — маску она
  // возвращает как есть, и реестр оставляет сохранённый секрет.
  var SEARCH_FIELDS = ['search-emb-endpoint', 'search-emb-model', 'search-vector-cache',
    'search-rerank-endpoint', 'search-rerank-model', 'search-rerank-key', 'search-idle'];
  function clearSearchInvalid() {
    SEARCH_FIELDS.forEach(function (id) {
      var n = $(id);
      if (n) { n.removeAttribute('aria-invalid'); }
    });
  }
  // ошибка формы показывает и поле: фокус возвращается туда, где чинят
  function searchErr(field, msg) {
    var box = $('search-err');
    box.textContent = msg;
    show(box, true);
    if (field) {
      field.setAttribute('aria-invalid', 'true');
      field.focus();
    } else {
      box.focus();
    }
  }

  // Черновик Search переживает смену языка: relang снимает поля до
  // перерисовки, renderSearch возвращает их обратно для того же набора.
  function captureSearchDraft() {
    var set = current();
    if (!set) { return null; }
    return {
      set: set.id,
      dense: $('search-dense').checked,
      rerank: $('search-rerank').checked,
      prewarm: $('search-prewarm').checked,
      autostart: $('search-autostart').checked,
      resume: $('search-resume').checked,
      values: SEARCH_FIELDS.map(function (id) { return $(id).value; })
    };
  }

  function applySearchDraft(d) {
    $('search-dense').checked = !!d.dense;
    $('search-rerank').checked = !!d.rerank;
    $('search-prewarm').checked = !!d.prewarm;
    $('search-autostart').checked = !!d.autostart;
    $('search-resume').checked = !!d.resume;
    SEARCH_FIELDS.forEach(function (id, i) { $(id).value = d.values[i] || ''; });
  }

  function renderSearch() {
    if (st.expired) { return; }
    var set = current();
    if (!set) { return; }
    var sc = set.search || {};
    $('search-dense').checked = !!sc.embeddings_model;
    $('search-emb-endpoint').value = sc.embeddings_endpoint || '';
    $('search-emb-model').value = sc.embeddings_model || '';
    $('search-vector-cache').value = sc.vector_cache || '';
    $('search-rerank').checked = !!sc.rerank_model;
    $('search-rerank-endpoint').value = sc.rerank_endpoint || '';
    $('search-rerank-model').value = sc.rerank_model || '';
    var key = $('search-rerank-key');
    key.value = '';
    key.placeholder = sc.rerank_key ? t('search.rerankKeyPh') : 'sk-…';
    $('search-prewarm').checked = set.prewarm !== false;
    $('search-autostart').checked = !!set.autostart;
    $('search-resume').checked = !!set.resume;
    $('search-idle').value = set.idle_timeout || '';
    if (st.searchDraft && st.searchDraft.set === set.id) {
      applySearchDraft(st.searchDraft);
    } else if (st.searchDraft) {
      st.searchDraft = null;
    }
    searchWhen();
    clearSearchInvalid();
    show($('search-err'), false);
    show($('search-msg'), false);
  }

  // Поля выключенного слоя гаснут: иначе кажется, что endpoint без галочки
  // что-то значит.
  function searchWhen() {
    var dense = $('search-dense').checked;
    var rerank = $('search-rerank').checked;
    ['search-emb-endpoint', 'search-emb-model', 'search-vector-cache'].forEach(function (id) {
      $(id).disabled = !dense;
    });
    ['search-rerank-endpoint', 'search-rerank-model', 'search-rerank-key'].forEach(function (id) {
      $(id).disabled = !rerank;
    });
  }

  // Та же форма, что принимает time.ParseDuration: 0 или цепочка единиц.
  function goDuration(s) {
    return s === '0' || /^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$/.test(s);
  }

  function saveSearch(e) {
    e.preventDefault();
    var set = current();
    if (!set || st.busy) { return busyNote(); }
    var errBox = $('search-err');
    var msgBox = $('search-msg');
    show(errBox, false);
    show(msgBox, false);
    clearSearchInvalid();
    var dense = $('search-dense').checked;
    var rerank = $('search-rerank').checked;
    var sc = {};
    if (dense) {
      var model = $('search-emb-model').value.trim();
      if (!model) { searchErr($('search-emb-model'), t('search.denseNeedsModel')); return; }
      sc.embeddings_model = model;
      var ep = $('search-emb-endpoint').value.trim();
      var vc = $('search-vector-cache').value.trim();
      if (ep) { sc.embeddings_endpoint = ep; }
      if (vc) { sc.vector_cache = vc; }
    }
    if (rerank) {
      var rm = $('search-rerank-model').value.trim();
      if (!rm) { searchErr($('search-rerank-model'), t('search.rerankNeedsModel')); return; }
      sc.rerank_model = rm;
      var rep = $('search-rerank-endpoint').value.trim();
      if (rep) { sc.rerank_endpoint = rep; }
      var rk = $('search-rerank-key').value.trim();
      if (rk) { sc.rerank_key = rk; }
      else if (set.search && set.search.rerank_key) { sc.rerank_key = set.search.rerank_key; }
    }
    var idle = $('search-idle').value.trim();
    if (idle && !goDuration(idle)) { searchErr($('search-idle'), t('search.badIdle')); return; }
    var body = {
      search: dense || rerank ? sc : null,
      prewarm: $('search-prewarm').checked,
      autostart: $('search-autostart').checked,
      resume: $('search-resume').checked,
      idle_timeout: idle
    };
    if (MOCK) {
      // демо: реестр живёт в памяти, ответ как у настоящего PUT
      set.search = body.search || undefined;
      set.prewarm = body.prewarm;
      set.autostart = body.autostart;
      set.resume = body.resume;
      set.idle_timeout = idle || undefined;
      st.searchDraft = null;
      renderSearch();
      msgBox.textContent = t('search.saved');
      show(msgBox, true);
      return;
    }
    var btn = $('search-save');
    btn.disabled = true;
    send('PUT', '/api/sets/' + encodeURIComponent(set.id), body).then(function (view) {
      // reloadError — отказ применения; failed — тот же отказ в форме, где
      // набор уже сохранён. Ни то, ни другое не значит «сохранение потеряно».
      var failed = view && (apiErrText(view.reloadError) || (view.failed && apiErrText(view.failed[set.id])));
      var stopped = !(view && view.runtime && view.runtime.running);
      return loadState().then(function () {
        st.searchDraft = null;
        renderSearch();
        if (failed) { errBox.textContent = failed; show(errBox, true); }
        else {
          msgBox.textContent = t(stopped ? 'search.savedStopped' : 'search.saved');
          show(msgBox, true);
        }
      });
    }).catch(function (err) {
      errBox.textContent = err.message;
      show(errBox, true);
    }).then(function () { btn.disabled = false; });
  }

  /* ---------- скиллы: каталог набора и карантин нижестоящих ----------
     Список и переключатель авторитетны в GET /api/sets/<id>/skills. Такт панели
     его не трогает: состав меняется только правкой каталога, а её панель не
     делает. Единственная правка каталога — переключатель, он идёт PUT в запись
     набора. Карантин нижестоящих скиллов приходит полем lock и одобряется
     POST /skills/approve. */

  var skillsSeq = 0;

  function loadSkills() {
    if (st.expired) { return Promise.resolve(); }
    if (!st.sel) { return Promise.resolve(); }
    var id = st.sel, seq = ++skillsSeq;
    return get('/api/sets/' + encodeURIComponent(id) + '/skills')
      .then(function (data) {
        if (seq !== skillsSeq || id !== st.sel || st.expired) { return; }
        st.skills = data || null;
        renderSkills();
      })
      .catch(function (e) {
        if (seq !== skillsSeq || id !== st.sel || st.expired) { return; }
        var box = $('skills-err');
        box.textContent = t('skills.fail') + ' · ' + e.message;
        show(box, true);
      });
  }

  function renderSkills() {
    if (st.expired) { return; }
    var data = st.skills;
    var rows = (data && data.skills) || [];
    var lock = (data && data.lock) || [];
    // Три честных счётчика: вшитые, каталог набора и карантин нижестоящих.
    // Без ответа API (демо) считаем по строкам, чтобы подписи не врали.
    var counts = (data && data.counts) || {
      embedded: rows.filter(function (r) { return r.origin === 'embedded'; }).length,
      dir: rows.filter(function (r) { return r.origin === 'set' && !r.error; }).length,
      downstream: lock.length,
      server: rows.filter(function (r) { return r.origin === 'dir' && !r.error; }).length,
      pending: lock.filter(function (r) { return r.pending; }).length,
      approved: lock.filter(function (r) { return !r.pending; }).length
    };
    var meta = $('skills-count');
    meta.textContent = data ? '' : '—';
    if (data) {
      [['skills.countEmbedded', counts.embedded],
        ['skills.countDir', counts.dir],
        ['skills.countServer', counts.server],
        ['skills.countDownstream', counts.downstream],
        ['skills.countPending', counts.pending],
        ['skills.countApproved', counts.approved]].forEach(function (c, i) {
        if (i) { meta.appendChild(document.createTextNode(' ')); }
        var badge = meta.appendChild(el('span', 'badge badge-unknown'));
        badge.textContent = t(c[0]) + ': ' + fmtN(c[1]);
      });
    }
    var box = $('skills-enabled');
    box.checked = !!(data && data.enabled);
    box.disabled = !data;
    show($('skills-err'), false);
    show($('skills-msg'), false);
    // ошибки каталога — текст демона, панель его не переводит
    var errs = (data && data.errors) || [];
    var warn = $('skills-warn');
    warn.textContent = errs.join(' · ');
    show(warn, errs.length > 0);
    show($('skills-empty'), !!data && counts.dir === 0 && counts.server === 0);
    sync($('skills-body'), rows, function (r) { return (r.origin || '') + '/' + (r.server || '') + '/' + r.name; },
      function () {
        var tr = el('tr');
        var nameCell = tr.appendChild(el('td', 'cell-name'));
        nameCell.appendChild(el('span', 'cell-name-text'));
        nameCell.appendChild(document.createTextNode(' '));
        nameCell.appendChild(el('span', 'badge'));
        nameCell.appendChild(document.createTextNode(' '));
        var ignored = nameCell.appendChild(el('span', 'badge badge-warn'));
        ignored.hidden = true;
        tr.appendChild(el('td'));
        tr.appendChild(el('td', 'num'));
        tr.appendChild(el('td', 'num'));
        var state = tr.appendChild(el('td'));
        state.appendChild(el('span', 'badge'));
        tr.appendChild(el('td', 'cell-actions'));
        return tr;
      },
      function (tr, row) {
        var tds = tr.children;
        tds[0].dataset.label = t('skills.thName');
        tds[0].querySelector('.cell-name-text').textContent = row.name;
        tds[0].title = row.uri || row.name;
        // Происхождение видно в строке: вшитый отдаёт прокси и править его
        // нельзя, каталог набора — операторский, каталог сервера — чужой.
        var embedded = row.origin === 'embedded';
        var dir = row.origin === 'dir';
        var origin = tds[0].querySelector('.badge');
        origin.className = 'badge ' + (embedded ? 'badge-unknown' : '');
        origin.textContent = dir ? t('skills.originDir', { server: row.server })
          : t(embedded ? 'skills.originEmbedded' : 'skills.originSet');
        origin.title = row.editable === false ? t('skills.readOnly') : '';
        // Проигравший приоритету каталог сервера виден, но помечен: прокси
        // его не читает, пока приоритет не переключат.
        var ignored = tds[0].querySelectorAll('.badge')[1];
        ignored.hidden = !(dir && row.active !== true);
        ignored.className = 'badge badge-warn';
        ignored.textContent = t('skills.sourceIgnored');
        ignored.title = t('skills.sourceIgnored');
        tds[1].dataset.label = t('skills.thDesc');
        tds[1].textContent = embedded && row.name === 'mcprig-usage'
          ? t('skills.mcprigUsageDesc') : (row.description || '—');
        // у невалидного скилла веса нет: ноль значил бы «пустой файл»
        tds[2].dataset.label = t('skills.thResources');
        tds[2].textContent = fmtN(row.error ? null : row.resources);
        tds[3].dataset.label = t('skills.thSize');
        tds[3].textContent = row.error ? '—' : fmtBytes(row.size);
        var state = tds[4];
        state.dataset.label = t('skills.thState');
        state.textContent = '';
        var badge = state.appendChild(el('span', 'badge'));
        if (row.error) {
          badge.className = 'badge badge-err';
          badge.textContent = t('skills.invalid');
          // причина — под бейджем, нажатие раскрывает её целиком, как у вызова
          var note = state.appendChild(el('span', 'cell-reason'));
          note.textContent = row.error;
          note.title = row.error;
          note.tabIndex = 0;
          note.setAttribute('role', 'button');
          note.setAttribute('aria-expanded', 'false');
        } else {
          badge.className = 'badge badge-ok';
          badge.textContent = t('skills.ok');
        }
        // Правка и удаление — только у операторского каталога: вшитый скилл
        // отдаёт прокси, а невалидный сначала надо починить в файлах.
        var act = tds[5];
        act.dataset.label = t('tools.thAct');
        act.textContent = '';
        if (row.origin === 'set' && row.editable) {
          if (!row.error) {
            var edit = act.appendChild(el('button', 'btn btn-xs'));
            edit.type = 'button';
            edit.dataset.skillEdit = row.name;
            edit.textContent = t('skills.edit');
          }
          var del = act.appendChild(el('button', 'btn btn-xs btn-danger'));
          del.type = 'button';
          del.dataset.skillDel = row.name;
          del.textContent = t('skills.delete');
        }
      });

    // Карантин нижестоящих: строка на пару сервер + скилл, кнопка только у
    // изменившегося — одобрять одобренное нечего. «Одобрить все» появляется,
    // когда есть хоть одна такая строка.
    $('skills-lock-count').textContent = data ? cnt(lock.length, 'skill') : '—';
    show($('skills-approve-all'), !!data && counts.pending > 0);
    show($('skills-lock-empty'), !!data && lock.length === 0);
    sync($('skills-lock-body'), lock, function (r) { return r.server + '/' + r.skill; },
      function () {
        var tr = el('tr');
        tr.appendChild(el('td', 'cell-name'));
        tr.appendChild(el('td'));
        tr.appendChild(el('td', 'mono'));
        var stateCell = tr.appendChild(el('td'));
        stateCell.appendChild(el('span', 'badge')); // copy | live
        stateCell.appendChild(document.createTextNode(' '));
        stateCell.appendChild(el('span', 'badge')); // changed | ok
        stateCell.appendChild(document.createTextNode(' '));
        stateCell.appendChild(el('span', 'badge badge-warn')); // pending
        var act = tr.appendChild(el('td', 'cell-actions'));
        var btn = act.appendChild(el('button', 'btn btn-xs'));
        btn.type = 'button';
        btn.dataset.skillApprove = '';
        return tr;
      },
      function (tr, row) {
        tr.dataset.server = row.server;
        tr.dataset.skill = row.skill;
        var tds = tr.children;
        tds[0].dataset.label = t('skills.thServer');
        tds[0].textContent = '';
        if (row.source === 'dir' || row.source === 'extension') {
          var src = tds[0].appendChild(el('span', 'badge badge-unknown'));
          src.textContent = t(row.source === 'dir' ? 'skills.originDir' : 'skills.originExtension',
            { server: row.server });
        } else {
          tds[0].textContent = row.server;
        }
        tds[1].dataset.label = t('skills.thSkill');
        tds[1].textContent = row.skill;
        // Digest — короткий хеш манифеста: у changed полный хеш в title
        // показывает и одобренный, и увиденный, чтобы разница была видна.
        tds[2].dataset.label = t('skills.thDigest');
        var hash = row.hash || '';
        tds[2].textContent = hash.replace(/^sha256:/, '').slice(0, 12) || '—';
        tds[2].title = row.pending
          ? t('skills.digestTitle', { approved: row.approvedHash, seen: row.hash })
          : hash + (row.approvedHash && row.approvedHash !== hash ? ' · ' + row.approvedHash : '');
        tds[3].dataset.label = t('tools.thState');
        var badges = tds[3].querySelectorAll('.badge');
        // Происхождение недоверенной записи: одобренная копия на диске или
        // живой ответ нижестоящего сервера. Доверие это не повышает.
        var copy = row.origin === 'copy';
        badges[0].className = 'badge';
        badges[0].textContent = t(copy ? 'skills.originCopy' : 'skills.originLive');
        var changed = row.state === 'changed';
        badges[1].className = 'badge ' + (changed ? 'badge-warn' : 'badge-ok');
        badges[1].textContent = changed ? t('skills.changed') : t('skills.ok');
        badges[2].hidden = !row.pending;
        badges[2].textContent = t('skills.pending');
        var btn = tr.querySelector('[data-skill-approve]');
        btn.textContent = t('skills.approve');
        btn.title = changed ? t('skills.approve') : '';
        btn.hidden = !changed;
      });
  }

  function approveSkill(server, skill, btn) {
    if (!st.sel) { return; }
    if (btn) { btn.disabled = true; }
    return send('POST', '/api/sets/' + encodeURIComponent(st.sel) + '/skills/approve',
      { server: server, skill: skill })
      .then(function (r) {
        return loadSkills().then(function () {
          if (r && r.reloadError) {
            var errBox = $('skills-err');
            errBox.textContent = apiErrText(r.reloadError);
            show(errBox, true);
          }
        });
      })
      .catch(function (e) {
        fail(t('skills.approveFail') + ' · ' + e.message, e);
      })
      .then(function () { if (btn) { btn.disabled = false; } });
  }

  // Одобрение всех изменившихся разом: тот же маршрут с {all: true}.
  function approveAllSkills(btn) {
    if (!st.sel) { return; }
    if (btn) { btn.disabled = true; }
    return send('POST', '/api/sets/' + encodeURIComponent(st.sel) + '/skills/approve', { all: true })
      .then(function (r) {
        return loadSkills().then(function () {
          if (r && r.reloadError) {
            var errBox = $('skills-err');
            errBox.textContent = apiErrText(r.reloadError);
            show(errBox, true);
          }
        });
      })
      .catch(function (e) {
        fail(t('skills.approveFail') + ' · ' + e.message, e);
      })
      .then(function () { if (btn) { btn.disabled = false; } });
  }

  // Переключатель — единственная правка: PUT в запись набора, как у вкладки
  // «Поиск». Работающий набор перечитывает каталог по SIGHUP, остановленный
  // возьмёт значение при следующем старте.
  function saveSkills() {
    var set = current();
    var box = $('skills-enabled');
    if (!set) { return; }
    var want = box.checked;
    if (st.busy) { box.checked = !want; return busyNote(); }
    var errBox = $('skills-err');
    var msgBox = $('skills-msg');
    show(errBox, false);
    show(msgBox, false);
    box.disabled = true;
    // PUT заменяет блок skills целиком: dir из последнего GET сохраняем,
    // иначе свой каталог стирается из реестра одним переключателем.
    var block = { enabled: want };
    var dir = st.skills && st.skills.dir;
    if (dir) { block.dir = dir; }
    send('PUT', '/api/sets/' + encodeURIComponent(set.id), { skills: block }, true)
      .then(function (view) {
        // reloadError — отказ применения; failed — тот же отказ, когда набор уже
        // сохранён. Ни то, ни другое не значит «сохранение потеряно».
        var failed = view && (apiErrText(view.reloadError) || (view.failed && apiErrText(view.failed[set.id])));
        var stopped = !(view && view.runtime && view.runtime.running);
        return loadSkills().then(function () {
          if (failed) { errBox.textContent = failed; show(errBox, true); }
          else {
            msgBox.textContent = t(stopped ? 'skills.savedStopped' : 'skills.saved');
            show(msgBox, true);
          }
        });
      })
      .catch(function (err) {
        // отказ PUT: галочка возвращается к последнему известному значению
        box.checked = !!(st.skills && st.skills.enabled);
        errBox.textContent = err.message;
        show(errBox, true);
      })
      .then(function () { box.disabled = !st.skills; });
  }

  /* ---------- редактор операторских скиллов ----------
     Форма пишет только <dataDir>/sets/<id>/<skills.dir>/<name>/. Вшитые и
     нижестоящие скиллы живут в других namespace, и кнопок правки у них нет. */

  function skillErr(msg) {
    var box = $('skill-err');
    box.textContent = msg || '';
    show(box, !!msg);
    if (msg) { box.focus({ preventScroll: true }); }
  }

  // Ресурсы в форме — строка на файл: путь, табуляция, base64.
  function skillLines(doc) {
    return (doc.resources || []).map(function (r) {
      return r.path + '\t' + r.contentBase64;
    }).join('\n');
  }

  function parseSkillLines(text) {
    var out = [];
    (text || '').split('\n').forEach(function (line, i) {
      if (!line.trim()) { return; }
      var tab = line.indexOf('\t');
      if (tab < 1) { throw new Error(t('skills.resFormat', { line: i + 1 })); }
      out.push({ path: line.slice(0, tab).trim(), contentBase64: line.slice(tab + 1).trim() });
    });
    return out;
  }

  function openSkill(name) {
    if (!st.sel) { return; }
    st.skillEditing = name || '';
    st.skillReturn = document.activeElement;
    var form = $('skillform');
    form.reset();
    skillErr('');
    $('sk-name').value = name || '';
    $('sk-name').disabled = !!name;
    $('skill-h').textContent = name ? t('skills.formEdit', { name: name }) : t('skills.formNew');
    $('skill-save').textContent = name ? t('common.save') : t('form.create');
    // Правка сохраняется только после загрузки тела и ресурсов: иначе пустая
    // форма стёрла бы их, а отказ GET остался бы незамеченным.
    st.skillLoaded = !name;
    $('skill-save').disabled = !!name;
    var dlg = $('skill-dlg');
    if (typeof dlg.showModal === 'function' && !dlg.open) { dlg.showModal(); }
    if (!name) { $('sk-name').focus(); return; }
    // Тело и ресурсы берём из API: в списке их нет, а сохранение заменяет набор.
    get('/api/sets/' + encodeURIComponent(st.sel) + '/skills/' + encodeURIComponent(name))
      .then(function (doc) {
        if (st.skillEditing !== name) { return; }
        $('sk-desc').value = doc.description || '';
        $('sk-body').value = doc.body || '';
        $('sk-res').value = skillLines(doc);
        st.skillLoaded = true;
        $('skill-save').disabled = false;
        $('sk-desc').focus();
      })
      .catch(function (e) { skillErr(e.message); });
  }

  function closeSkill() {
    st.skillEditing = '';
    var dlg = $('skill-dlg');
    if (dlg.open) { dlg.close(); }
    if (st.skillReturn && st.skillReturn.focus) { st.skillReturn.focus(); }
  }

  function saveSkill(e) {
    e.preventDefault();
    if (st.busy || !st.sel || !st.skillLoaded) { return; }
    var editing = st.skillEditing;
    var name = editing || $('sk-name').value.trim();
    var resources;
    try {
      resources = parseSkillLines($('sk-res').value);
    } catch (err) {
      skillErr(err.message);
      return;
    }
    var body = {
      description: $('sk-desc').value,
      body: $('sk-body').value,
      resources: resources
    };
    if (!editing) { body.name = name; }
    var btn = $('skill-save');
    st.busy = true;
    btn.disabled = true;
    skillErr('');
    var url = '/api/sets/' + encodeURIComponent(st.sel) + '/skills' +
      (editing ? '/' + encodeURIComponent(editing) : '');
    // ошибку показывает форма: диалог остаётся открытым, введённое не теряется
    send(editing ? 'PUT' : 'POST', url, body, true)
      .then(function (r) {
        closeSkill();
        return loadSkills().then(function () {
          var errBox = $('skills-err');
          if (r && r.reloadError) {
            errBox.textContent = apiErrText(r.reloadError);
            show(errBox, true);
            return;
          }
          var msg = $('skills-msg');
          msg.textContent = t('skills.savedEdit', { name: name });
          show(msg, true);
        });
      })
      .catch(function (err) { skillErr(err.message); })
      .then(function () {
        st.busy = false;
        btn.disabled = false;
      });
  }

  function deleteSkill(name, btn) {
    if (!st.sel || !window.confirm(t('skills.delConfirm', { name: name }))) { return; }
    var body = $('skills-body');
    var row = btn && btn.closest('tr');
    var idx = row && row.parentNode === body ? [].slice.call(body.children).indexOf(row) : -1;
    if (btn) { btn.disabled = true; }
    var ok = false;
    send('DELETE', '/api/sets/' + encodeURIComponent(st.sel) + '/skills/' + encodeURIComponent(name), null, true)
      .then(function (r) {
        return loadSkills().then(function () {
          ok = true;
          var errBox = $('skills-err');
          if (r && r.reloadError) {
            errBox.textContent = apiErrText(r.reloadError);
            show(errBox, true);
            return;
          }
          var msg = $('skills-msg');
          msg.textContent = t('skills.deleted', { name: name });
          show(msg, true);
        });
      })
      .catch(function (err) { fail(err.message, err); })
      .then(function () {
        if (btn) { btn.disabled = false; }
        if (ok) {
          focusRowAfter(body, idx < 0 ? body.children.length : idx,
            '[data-skill-edit], [data-skill-del]', $('skill-new'));
        }
      });
  }

  /* Стрелки/Home/End внутри группы кнопок: roving tabindex сам по себе оставлял
     недостижимыми всё, кроме выбранного (Tab ходит только по tabIndex=0). */
  function arrowNav(e, group, pick) {
    if (['ArrowRight', 'ArrowLeft', 'Home', 'End'].indexOf(e.key) < 0) { return; }
    var btns = [].slice.call(group.querySelectorAll('.segbtn'));
    var i = btns.indexOf(document.activeElement);
    if (i < 0) { return; }
    var j = e.key === 'Home' ? 0 : e.key === 'End' ? btns.length - 1
      : (i + (e.key === 'ArrowRight' ? 1 : -1) + btns.length) % btns.length;
    e.preventDefault();
    pick(btns[j]);
    btns[j].focus();
  }

  /* ---------- рейл ---------- */

  var RAIL_MQ = '(max-width: 859px)';
  function railOffCanvas() {
    return window.matchMedia ? window.matchMedia(RAIL_MQ).matches : window.innerWidth <= 859;
  }
  // Закрытый off-canvas рейл не должен ловить Tab и читаться диктором;
  // на десктопе (>859) рейл — постоянная колонка, его не прячем.
  function syncRailInert() {
    var rail = $('rail');
    if (!rail) { return; }
    var hidden = railOffCanvas() && !document.body.classList.contains('rail-open');
    if (hidden) {
      rail.setAttribute('inert', '');
      rail.setAttribute('aria-hidden', 'true');
    } else {
      rail.removeAttribute('inert');
      rail.removeAttribute('aria-hidden');
    }
  }

  function openRail() {
    document.body.classList.add('rail-open');
    $('rail-open').setAttribute('aria-expanded', 'true');
    show($('scrim'), true);
    syncRailInert();
    var first = $('rail').querySelector('.set-item, .rail-add, button:not([hidden])') || $('add-toggle');
    if (first) { first.focus(); }
  }

  function closeRail() {
    var was = document.body.classList.contains('rail-open');
    document.body.classList.remove('rail-open');
    $('rail-open').setAttribute('aria-expanded', 'false');
    show($('scrim'), false);
    syncRailInert();
    if (was) { $('rail-open').focus(); }
  }

  function applyRail() {
    var w = window.innerWidth;
    // ниже 1180 рейл отдаём иконкам; на узком экране он живёт в off-canvas
    var auto = w >= 960 && w < 1180;
    var compact = st.railPref ? st.railPref === 'compact' : auto;
    document.documentElement.classList.toggle('rail-compact', compact && w >= 860);
    var btn = $('rail-toggle');
    var on = w >= 860;
    // на off-canvas (<=859) сворачивать нечего: кнопка скрыта, состояние не врёт
    btn.hidden = !on;
    if (on) {
      btn.setAttribute('aria-pressed', String(compact));
      btn.setAttribute('aria-label', compact ? t('rail.expand') : t('rail.collapse'));
    } else {
      btn.setAttribute('aria-pressed', 'false');
    }
    if (w >= 860) { closeRail(); } else { syncRailInert(); }
  }

  /* ---------- действия ---------- */

  function act(btn, path, done) {
    if (st.busy) { return whenFree(function () { act(btn, path, done); }); }
    st.busy = true;
    var label = btn.textContent;
    btn.disabled = true;
    btn.textContent = '…';
    send('POST', path).then(function () {
      return done ? done() : null;
    }).catch(function () {
      /* плашка уже показана */
    }).then(function () {
      st.busy = false;
      btn.disabled = false;
      // состояние уже перерисовано: подпись не должна откатываться к старой
      if (btn.textContent === '…') { btn.textContent = label; }
    });
  }

  // вход во вкладку ключей: список, профили и пустая плашка нового ключа —
  // выданный ключ показывается один раз и при возврате во вкладку уже скрыт
  function openKeys() {
    var set = current();
    if (!set) { return; }
    renderKeys(set);
    fillKeyProfiles(set, true);
    show($('new-key-box'), false);
    // одноразовый токен не остаётся в скрытом DOM при возврате во вкладку
    $('new-key').textContent = '';
    st.issuedKey = '';
    show($('keys-warn'), false);
    $('key-label').value = '';
  }

  // Профиль — сужение прав, записанное в наборе: панель знает только имена,
  // правила читает демон. Нет профилей — нет и селектора.
  function fillKeyProfiles(set, reset) {
    if (st.expired) { return; }
    var names = (set && set.profiles) || [];
    var sel = $('key-profile');
    var wasGone = !!st.keyProfileMissing;
    if (reset) { st.keyProfile = ''; }
    if (reset) { st.keyProfileMissing = false; }
    var want = st.keyProfile || '';
    sel.textContent = '';
    if (!names.length && !(want && names.indexOf(want) < 0)) {
      st.keyProfile = '';
      st.keyProfileMissing = false;
      if (wasGone) { show($('keys-warn'), false); }
      show($('key-profile-field'), false);
      return;
    }
    var none = sel.appendChild(el('option', '', t('keys.profileNone')));
    none.value = '';
    names.forEach(function (name) {
      var opt = sel.appendChild(el('option', '', name));
      opt.value = name;
    });
    if (want && names.indexOf(want) < 0) {
      // Выбранного профиля больше нет (в том числе удалён последний): показываем
      // причину и не даём выдать ключ, пока человек явно не выберет «без профиля»
      // или другой профиль. Состояние переживает тик и смену языка.
      var gone = sel.appendChild(el('option', '', t('keys.profileGone', { name: want })));
      gone.value = want;
      gone.disabled = true;
      sel.value = want;
      st.keyProfileMissing = true;
      show($('key-profile-field'), true);
      var warnBox = $('keys-warn');
      if (warnBox) {
        warnBox.className = 'form-alert form-alert-warn';
        warnBox.textContent = t('keys.profileGone', { name: want });
        show(warnBox, true);
      }
      return;
    }
    sel.value = names.indexOf(want) >= 0 ? want : '';
    st.keyProfile = sel.value;
    st.keyProfileMissing = false;
    if (wasGone) { show($('keys-warn'), false); }
    show($('key-profile-field'), true);
  }

  function renderKeys(set) {
    if (st.expired) { return; }
    set = set || {};
    var keys = set.keys || [];
    show($('keys-empty'), keys.length === 0);
    sync($('key-list'), keys, function (k) { return k.id; },
      function () {
        var li = el('li', 'keyitem');
        var head = li.appendChild(el('div'));
        head.appendChild(el('span', 'key-name'));
        head.appendChild(el('span', 'badge badge-unknown key-badge'));
        head.appendChild(el('span', 'key-sub'));
        var note = li.appendChild(el('div', 'key-note'));
        var input = note.appendChild(el('input', 'input'));
        input.type = 'text';
        input.maxLength = 64;
        input.autocomplete = 'off';
        var save = note.appendChild(el('button', 'btn btn-sm'));
        save.type = 'button';
        save.dataset.noteSave = '';
        var acts = li.appendChild(el('div', 'key-acts'));
        var rev = acts.appendChild(el('button', 'btn btn-xs btn-danger'));
        rev.type = 'button';
        return li;
      },
      function (li, k) {
        var revoked = !!k.revokedAt;
        li.dataset.revoked = String(revoked);
        // имя строки — id ключа: префикс у всех ключей набора один и тот же
        li.querySelector('.key-name').textContent = k.id;
        var badge = li.querySelector('.key-badge');
        badge.textContent = k.profile || '';
        badge.hidden = !k.profile;
        badge.title = k.profile ? t('keys.profileIs', { name: k.profile }) : '';
        li.querySelector('.key-sub').textContent = revoked
          ? day(k.createdAt) + ' · ' + t('keys.revoked', { date: day(k.revokedAt) })
          : day(k.createdAt) + ' · ' + t('keys.active');
        var input = li.querySelector('.key-note .input');
        // поле в фокусе — человек печатает: его значение не перетираем тактом
        if (document.activeElement !== input) { input.value = k.label || ''; }
        input.placeholder = t('keys.notePh');
        input.disabled = revoked;
        input.dataset.note = k.id;
        input.setAttribute('aria-label', t('keys.noteFor', { id: k.id }));
        var save = li.querySelector('[data-note-save]');
        save.textContent = t('common.save');
        save.dataset.note = k.id;
        save.hidden = revoked || input.value.trim() === (k.label || '');
        var rev = li.querySelector('.key-acts .btn');
        rev.textContent = t('keys.revoke');
        rev.dataset.revoke = k.id;
        rev.hidden = revoked;
      });
  }

  // Подпись ключа — это метка клиента в статистике, поэтому демон перезапускает
  // работающий набор. Неудачу рестарта он отдаёт полем restartError: подпись
  // уже сохранена, и молчать об этом нельзя.
  function saveNote(keyID, input, btn) {
    var set = current();
    // Двойной клик отсекает кнопка; общий st.busy трогать нельзя: такт обзора
    // держит его во время автовыбора, и сохранение подписи молча пропадало.
    if (!set || btn.disabled) { return; }
    btn.disabled = true;
    show($('keys-warn'), false);
    send('PATCH', '/api/sets/' + encodeURIComponent(set.id) + '/keys/' + encodeURIComponent(keyID),
      { label: input.value.trim() }).then(function (r) {
        if (r && r.restartError) {
          $('keys-warn').textContent = t('keys.restartWarn', { err: apiErrText(r.restartError) });
          show($('keys-warn'), true);
        }
        return loadState().then(function () { renderKeys(current() || set); });
      }).catch(function (e) { fail(e.message, e); })
      .then(function () { btn.disabled = false; });
  }

  /* ---------- язык ----------
     Переключение перерисовывает всё, что панель собрала сама: статику обходит
     applyStatic, данные — заново теми же render-функциями. */
  var relang = function () {
    applyStatic();
    if (st.expired) {
      renderExpired();
      applyThemeMenu();
      return;
    }
    setTitle();
    renderChrome();
    renderRail();
    renderHead();
    renderKpis(st.kpi);
    renderSetTiles();
    renderSetServers();
    renderSkills();
    renderServers(st.health);
    renderCalls(st.calls);
    renderHost();
    renderEnv();
    // таблица Tools и форма Search собираются кодом — без этого язык в них отставал
    fillToolsServers(st.tools || []);
    renderTools();
    if (st.tab === 'search') { st.searchDraft = captureSearchDraft(); }
    renderSearch();
    // список ключей перерисовывается, а выданный токен в #new-key-box остаётся:
    // смена языка не должна съедать секрет, показанный один раз
    renderKeys(current() || {});
    fillKeyProfiles(current());
    fillFilters();
    renderStats(st.st.data);
    if (st.tab === 'logs' && st.logLines) {
      st.logKey = '';
      renderLog(st.logLines);
      if (st.logErr) { $('log-err').textContent = t('log.fail') + ' · ' + st.logErr; }
    }
    if ($('srvlog-dlg').open) {
      $('srvlog-h').textContent = t('srvlog.title', { server: srvLog.name, set: srvLog.set });
      if (srvLog.lines) { renderSrvLog(srvLog.lines); }
      paintSrvLogErr();
    }
    applyRail();
    applyThemeMenu();
    // у диалога импорта текст собирается кодом, а title его не перерисует
    if ($('io-dlg').open) { ioNote(); ioPreview(); }
    if ($('prompt-dlg').open) { promptWarn(); promptNote(); }
  };

  /* ---------- привязки ---------- */

  // Отбор Calls/Tools живёт в query URL: ссылка помнит фильтр, а hash-роутинг
  // не ломается — replaceState меняет только query и сохраняет hash.
  function querySet(key, val) {
    try {
      var u = new URL(location.href);
      if (val) { u.searchParams.set(key, val); } else { u.searchParams.delete(key); }
      var next = u.pathname + u.search + u.hash;
      if (next !== (location.pathname + location.search + location.hash)) {
        history.replaceState(null, '', next);
      }
    } catch (e) { /* старый браузер: адрес просто не обновляется */ }
  }
  function queryGet(key) {
    try { return new URLSearchParams(location.search).get(key) || ''; } catch (e) { return ''; }
  }

  // Фильтры статистики живут в query URL, как отбор Calls/Tools: ссылка помнит
  // срез, а hash-роутинг не ломается — replaceState меняет только query.
  // s-set=all — явные «все наборы» (пустой параметр неотличим от «не задан»).
  function statsSetFromUrl() {
    var v = queryGet('s-set');
    // id:all — явный выбор старого набора с id all: голое all в адресе
    // исторически означает «все наборы».
    if (v.indexOf('id:') === 0) { return v.slice(3); }
    return v === 'all' ? '' : v;
  }

  function statsUrlActive() {
    return st.page === 'stats' || queryGet('s-set') !== '' || queryGet('s-server') !== '' ||
      queryGet('s-tool') !== '' || queryGet('s-client') !== '';
  }

  function statsToUrl() {
    try {
      var u = new URL(location.href);
      var set = st.st.set || (st.st.setFixed ? 'all' : '');
      if (st.st.set === 'all') { set = 'id:all'; }
      if (set) { u.searchParams.set('s-set', set); } else { u.searchParams.delete('s-set'); }
      if (st.st.server) { u.searchParams.set('s-server', st.st.server); } else { u.searchParams.delete('s-server'); }
      if (st.st.tool) { u.searchParams.set('s-tool', st.st.tool); } else { u.searchParams.delete('s-tool'); }
      if (st.st.client) { u.searchParams.set('s-client', st.st.client); } else { u.searchParams.delete('s-client'); }
      var next = u.pathname + u.search + u.hash;
      if (next !== (location.pathname + location.search + location.hash)) {
        history.replaceState(null, '', next);
      }
    } catch (e) { /* старый браузер: адрес просто не обновляется */ }
  }

  function syncStatsFromUrl(reload) {
    if (routeOf(location.hash).page !== 'stats') { return; }
    var setParam = queryGet('s-set');
    var next = {
      set: setParam === '' ? (st.sel || '') : statsSetFromUrl(),
      setFixed: setParam !== '',
      server: queryGet('s-server'), tool: queryGet('s-tool'), client: queryGet('s-client')
    };
    if (next.set === st.st.set && next.setFixed === st.st.setFixed &&
        next.server === st.st.server && next.tool === st.st.tool && next.client === st.st.client) { return; }
    st.st.set = next.set;
    st.st.setFixed = next.setFixed;
    st.st.server = next.server;
    st.st.tool = next.tool;
    st.st.client = next.client;
    fillFilters();
    if (reload !== false && st.page === 'stats') { loadStats(); }
  }

  // skip-link ведёт фокус к main без смены SPA-маршрута: hash — источник
  // правды о странице, и #content открывал бы список наборов
  var skipLink = document.querySelector('.skip');
  if (skipLink) {
    skipLink.addEventListener('click', function (e) {
      e.preventDefault();
      $('content').focus();
    });
  }

  $('rail-sets').addEventListener('click', function (e) {
    var row = e.target.closest('.set-item');
    if (!row) { return; }
    // выбор в рейле — шаг истории: «назад» возвращает на прежний набор
    select(row.dataset.id, true);
    closeRail();
  });

  $('rail-open').addEventListener('click', function () {
    if (document.body.classList.contains('rail-open')) { closeRail(); } else { openRail(); }
  });

  $('rail-toggle').addEventListener('click', function () {
    if (railOffCanvas()) { return; }
    st.railPref = document.documentElement.classList.contains('rail-compact') ? 'full' : 'compact';
    try { localStorage.setItem('mcprig.rail', st.railPref); } catch (err) { /* приватный режим */ }
    applyRail();
  });

  $('scrim').addEventListener('click', closeRail);

  // клик по вкладке — шаг истории: «назад» возвращает на прежнюю вкладку
  $('tabs').addEventListener('click', function (e) {
    var btn = e.target.closest('.tab');
    if (btn) { setTab(btn.dataset.tab, true); }
  });
  // плитки обзора набора — кнопки: ведут на свою вкладку той же страницы
  $('set-tiles').addEventListener('click', function (e) {
    var tile = e.target.closest('[data-goto]');
    if (tile) { setTab(tile.dataset.goto, true); }
  });
  $('tabs').addEventListener('keydown', function (e) {
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') { return; }
    var i = TABS.indexOf(st.tab) + (e.key === 'ArrowRight' ? 1 : -1);
    if (i < 0) { i = TABS.length - 1; }
    if (i >= TABS.length) { i = 0; }
    setTab(TABS[i], true);
    $('tabbtn-' + TABS[i]).focus();
  });

  $('s-period').addEventListener('keydown', function (e) {
    arrowNav(e, this, function (b) { setPeriod(b.dataset.period); });
  });

  // Tab не уходит ни в контент под дровером, ни за открытую форму сервера
  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') {
      if ($('theme-menu').hidden === false) { closeThemeMenu(true); return; }
      if ($('srv-dlg').open) { closeSrv(); return; }
      if ($('srvlog-dlg').open) { closeSrvLog(); return; }
      if (document.body.classList.contains('rail-open')) { closeRail(); }
      return;
    }
    if (e.key !== 'Tab') { return; }
    var root = $('srv-dlg').open ? $('srv-dlg') : $('srvlog-dlg').open ? $('srvlog-dlg')
      : document.body.classList.contains('rail-open') ? $('rail') : null;
    if (!root) { return; }
    var f = [].slice.call(root.querySelectorAll('a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])'))
      .filter(function (n) { return n.offsetParent !== null; });
    if (!f.length) { return; }
    var first = f[0], last = f[f.length - 1], at = document.activeElement;
    if (e.shiftKey && (at === first || !root.contains(at))) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && (at === last || !root.contains(at))) { e.preventDefault(); first.focus(); }
  });

  /* ---------- форма сервера ---------- */

  $('srv-add').addEventListener('click', function () { openSrv(''); });
  $('srvform-close').addEventListener('click', function () { closeSrv(); });
  $('srv-cancel').addEventListener('click', function () { closeSrv(); });
  $('srvform').elements.transport.addEventListener('change', srvWhen);
  $('srvform').elements.skillsDir.addEventListener('input', srvPriorityWhen);
  $('srvform').addEventListener('submit', saveSrv);
  $('srv-del').addEventListener('click', delSrv);

  $('search-form').addEventListener('submit', saveSearch);
  $('search-dense').addEventListener('change', searchWhen);
  $('search-rerank').addEventListener('change', searchWhen);

  $('skills-enabled').addEventListener('change', saveSkills);


  $('q').addEventListener('input', function () {
    renderCalls(st.calls);
    querySet('q', this.value);
  });
  $('only-err').addEventListener('change', function () {
    renderCalls(st.calls);
    querySet('err', this.checked ? '1' : '');
  });

  // причина провала раскрывается нажатием и с клавиатуры: одна делегированная
  // пара обработчиков на весь документ, а не по обработчику в каждой строке
  function toggleWhy(node) {
    var open = node.classList.toggle('is-open');
    node.setAttribute('aria-expanded', open ? 'true' : 'false');
  }
  document.addEventListener('click', function (e) {
    var why = e.target.closest && e.target.closest('.call-err, .cell-reason');
    if (why) { toggleWhy(why); }
  });
  document.addEventListener('keydown', function (e) {
    if (e.key !== 'Enter' && e.key !== ' ') { return; }
    var why = e.target.closest && e.target.closest('.call-err, .cell-reason');
    if (why) { e.preventDefault(); toggleWhy(why); }
  });

  ['s-set', 's-server', 's-tool', 's-client'].forEach(function (id) {
    $(id).addEventListener('change', function () {
      st.st.set = $('s-set').value;
      st.st.setFixed = true;
      st.st.server = $('s-server').value;
      st.st.tool = $('s-tool').value;
      st.st.client = $('s-client').value;
      statsToUrl();
      loadStats();
    });
  });
  function resetFilters() {
    st.st.set = st.sel || '';
    st.st.setFixed = true;
    st.st.server = '';
    st.st.tool = '';
    st.st.client = '';
    statsToUrl();
    fillFilters();
    loadStats();
  }
  $('s-reset').addEventListener('click', resetFilters);
  $('activity-reset').addEventListener('click', resetFilters);
  [].forEach.call(document.querySelectorAll('#s-period .segbtn'), function (btn) {
    btn.addEventListener('click', function () { setPeriod(btn.dataset.period, false); });
  });

  // «/» — к поиску вызовов, как в почтовых клиентах
  document.addEventListener('keydown', function (e) {
    var tag = document.activeElement && document.activeElement.tagName;
    if (e.key !== '/' || tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') { return; }
    e.preventDefault();
    if (st.page !== 'sets') { applyPage('sets'); }
    if (st.tab !== 'calls') { setTab('calls', true); }
    $('q').focus();
  });

  /* Адрес — единственный источник правды о том, что открыто: ссылка, «назад»
     и «вперёд» идут одним путём. route() читает hash и приводит панель к нему. */
  function route() {
    if (st.expired) { return; }
    var r = routeOf(location.hash);
    // адрес без набора — это список наборов: прежний выбор не остаётся на экране
    st.list = r.page === 'sets' && !r.set;
    if (st.list) { st.sel = null; }
    // период нормализуем до показа страницы: applyPage уже не грузит срез;
    // фильтры статистики из query применяем до загрузки среза
    if (r.page === 'stats') { syncStatsFromUrl(false); setPeriod(r.period, true); }
    applyPage(r.page);
    if (r.page === 'sets' && r.set) {
      if (r.set !== st.sel) { select(r.set, true); }
      // вкладка из адреса: неизвестная уже сведена к обзору в routeOf
      if (r.tab !== st.tab) { setTab(r.tab); }
    }
  }

  window.addEventListener('hashchange', route);
  // фильтры статистики меняются в query без hashchange: «назад»/«вперёд»
  // по записям истории возвращают их из адреса
  window.addEventListener('popstate', function () { syncStatsFromUrl(true); });

  var resizeTimer = 0;
  window.addEventListener('resize', function () {
    applyRail();
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(function () {
      if (st.page === 'stats' && st.st.data) { renderSeries(st.st.data.series || []); }
    }, 120);
  });

  /* ---------- язык ---------- */

  var langSel = $('lang');
  langSel.value = lang;
  langSel.addEventListener('change', function () {
    lang = langSel.value === 'ru' ? 'ru' : 'en';
    try { localStorage.setItem(LANG_KEY, lang); } catch (e) { /* приватный режим */ }
    relang();
  });

  /* ---------- оформление: тема и схема ----------
     Две независимые оси, как в theme.js: data-theme (вид) и data-palette (цвета).
     У каждой темы свои схемы, поэтому в меню показана группа своей семьи, а
     выбор запоминается отдельно — вернулся к теме, вернулись её цвета. */

  // Таблицы тем публикует theme.js (window.MCPRIG_THEMES): своей копии здесь нет.
  var THEMES = window.MCPRIG_THEMES || {};
  function themeSchemes() { return THEMES.schemes || {}; }
  function themeFirst(theme) {
    return (THEMES.first && THEMES.first[theme]) || (theme === 'win98' ? 'w98' : 'dark');
  }
  function paletteKey(theme) {
    if (typeof THEMES.schemeKey === 'function') { return THEMES.schemeKey(theme); }
    return theme === 'win98' ? 'mcprig.palette.win98' : 'mcprig.palette';
  }

  function storeLocal(key, val) {
    try { localStorage.setItem(key, val); } catch (e) { /* приватный режим */ }
  }

  function readLocal(key) {
    try { return localStorage.getItem(key) || ''; } catch (e) { return ''; }
  }

  // Пункты меню строятся из того же window.MCPRIG_THEMES, что и таблицы
  // theme.js: своей копии списка тем/палитр в разметке или здесь нет.
  var MENU_CHECK = '<svg class="od-icon ico-14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 6L9 17l-5-5"/></svg>';

  function themeMenuItem(attr, id, labelKey) {
    var b = el('button', 'menu-item');
    b.type = 'button';
    b.setAttribute('role', 'menuitemradio');
    b.setAttribute(attr, id);
    b.setAttribute('aria-checked', 'false');
    var sw = el('span', 'sw');
    sw.setAttribute('aria-hidden', 'true');
    sw.appendChild(el('i'));
    sw.appendChild(el('i'));
    b.appendChild(sw);
    var txt = el('span', 'menu-txt', t(labelKey));
    txt.dataset.i18n = labelKey;
    b.appendChild(txt);
    var check = el('span', 'menu-check');
    check.setAttribute('aria-hidden', 'true');
    check.innerHTML = MENU_CHECK;
    b.appendChild(check);
    return b;
  }

  function buildThemeMenu() {
    var menu = $('theme-menu');
    if (!menu) { return; }
    var schemes = themeSchemes();
    var themes = Object.keys(schemes || {});
    if (!themes.length) { return; }
    var labels = THEMES.labels || {};
    var themeLabels = labels.themes || {};
    var groupLabels = labels.groups || {};
    var paletteLabels = labels.palettes || {};
    var frag = document.createDocumentFragment();

    function groupEl(roleLabel, family) {
      var g = el('div', 'menu-group');
      g.setAttribute('role', 'group');
      if (family) { g.dataset.family = family; }
      g.dataset.i18nAria = roleLabel;
      g.setAttribute('aria-label', t(roleLabel));
      var label = el('span', 'menu-label', t(roleLabel));
      label.dataset.i18n = roleLabel;
      g.appendChild(label);
      return g;
    }

    var themeGroup = groupEl('theme.group', '');
    themes.forEach(function (name) {
      themeGroup.appendChild(themeMenuItem('data-theme-opt', name, themeLabels[name] || ('theme.' + name)));
    });
    frag.appendChild(themeGroup);

    themes.forEach(function (name) {
      var groupKey = groupLabels[name] || ('theme.scheme' + (name === 'win98' ? '98' : ''));
      var g = groupEl(groupKey, name);
      Object.keys(schemes[name] || {}).forEach(function (pal) {
        g.appendChild(themeMenuItem('data-palette-opt', pal, paletteLabels[pal] || ('pal.' + pal.replace(/-/g, ''))));
      });
      frag.appendChild(g);
    });
    menu.replaceChildren(frag);
  }

  // сам атрибуты ставит theme.js до первой отрисовки; меню только меняет их
  function applyThemeMenu() {
    var root = document.documentElement;
    var theme = root.getAttribute('data-theme') || 'default';
    var palette = root.getAttribute('data-palette') || 'dark';
    [].forEach.call(document.querySelectorAll('[data-theme-opt]'), function (b) {
      b.setAttribute('aria-checked', String(b.dataset.themeOpt === theme));
    });
    [].forEach.call(document.querySelectorAll('[data-palette-opt]'), function (b) {
      b.setAttribute('aria-checked', String(b.dataset.paletteOpt === palette));
    });
    [].forEach.call(document.querySelectorAll('[data-family]'), function (g) {
      g.hidden = g.dataset.family !== theme;
    });
  }

  function closeThemeMenu(back) {
    $('theme-menu').hidden = true;
    $('theme-btn').setAttribute('aria-expanded', 'false');
    if (back) { $('theme-btn').focus(); }
  }

  $('theme-btn').addEventListener('click', function (e) {
    e.stopPropagation();
    var open = $('theme-menu').hidden;
    $('theme-menu').hidden = !open;
    this.setAttribute('aria-expanded', String(open));
    if (open) {
      var cur = document.querySelector('[data-theme-opt][aria-checked="true"]');
      if (cur) { cur.focus(); }
    }
  });

  $('theme-menu').addEventListener('click', function (e) {
    var btn = e.target.closest('[data-theme-opt], [data-palette-opt]');
    if (!btn) { return; }
    var root = document.documentElement;
    if (btn.dataset.themeOpt) {
      var theme = btn.dataset.themeOpt;
      root.setAttribute('data-theme', theme);
      storeLocal(THEMES.key || 'mcprig.theme', theme);
      // у новой темы своя семья схем: берём её прошлый выбор или первую из семьи
      var kept = readLocal(paletteKey(theme));
      var schemes = themeSchemes();
      var palette = schemes[theme] && schemes[theme][kept] ? kept : themeFirst(theme);
      root.setAttribute('data-palette', palette);
      storeLocal(paletteKey(theme), palette);
    } else {
      root.setAttribute('data-palette', btn.dataset.paletteOpt);
      storeLocal(paletteKey(root.getAttribute('data-theme') || 'default'), btn.dataset.paletteOpt);
    }
    applyThemeMenu();
    closeThemeMenu(true);
  });

  $('theme-menu').addEventListener('keydown', function (e) {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') { return; }
    var items = [].slice.call(this.querySelectorAll('.menu-item')).filter(function (b) {
      return b.getClientRects().length > 0;
    });
    if (!items.length) { return; }
    e.preventDefault();
    var at = items.indexOf(document.activeElement);
    var next = e.key === 'ArrowDown'
      ? (at < 0 ? 0 : (at + 1) % items.length)
      : (at < 0 ? items.length - 1 : (at - 1 + items.length) % items.length);
    items[next].focus();
  });

  document.addEventListener('click', function (e) {
    if ($('theme-menu').hidden) { return; }
    if (!$('tmenu').contains(e.target)) { closeThemeMenu(false); }
  });

  /* ---------- копирование ---------- */

  // legacyCopy — запасной путь, если Clipboard API недоступен или отклонил
  // запись: временное поле вне экрана, выделение и execCommand('copy').
  // Возвращает фактический результат команды, а не намерение.
  function legacyCopy(text) {
    var ta = document.createElement('textarea');
    ta.className = 'copy-sink';
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.setAttribute('aria-hidden', 'true');
    ta.tabIndex = -1;
    var active = document.activeElement;
    var sel = window.getSelection ? window.getSelection() : null;
    var ranges = [];
    if (sel) {
      for (var i = 0; i < sel.rangeCount; i++) { ranges.push(sel.getRangeAt(i).cloneRange()); }
    }
    document.body.appendChild(ta);
    var ok = false;
    try {
      ta.focus({ preventScroll: true });
      ta.select();
      ta.setSelectionRange(0, text.length);
      ok = document.execCommand('copy');
    } catch (e) {
      ok = false;
    }
    if (ta.parentNode) { ta.parentNode.removeChild(ta); }
    if (active && typeof active.focus === 'function') {
      try { active.focus({ preventScroll: true }); } catch (e2) { /* фокус вернуть не удалось */ }
    }
    if (sel) {
      sel.removeAllRanges();
      for (var j = 0; j < ranges.length; j++) { sel.addRange(ranges[j]); }
    }
    return !!ok;
  }

  // таймер и исходный вид кнопки живут на самой кнопке: быстрое нажатие двух
  // разных кнопок не оставляет первую навсегда в «copied»
  function copyText(text, btn, label) {
    if (!btn) { return; }
    if (!btn._copyBack) { btn._copyBack = label || btn.innerHTML; }
    var back = btn._copyBack;
    var done = function (ok) {
      // на узком экране подпись живёт в тесной кнопке: слова раздвигали её с
      // 67 до 132 px, поэтому там только знак
      var narrow = window.innerWidth <= 640;
      btn.textContent = ok ? (narrow ? '✓' : t('head.copied')) : (narrow ? '⚠' : t('head.copyFail'));
      clearTimeout(btn._copyTimer);
      // кнопки здесь иконочные: текст возвращается разметкой, а не строкой;
      // элемент с data-i18n (подпись адреса) берёт строку заново — язык мог смениться
      btn._copyTimer = setTimeout(function () {
        btn.innerHTML = btn.dataset && btn.dataset.i18n ? t(btn.dataset.i18n) : back;
        btn._copyTimer = 0;
        btn._copyBack = '';
      }, 1200);
    };
    var fallback = function () { done(legacyCopy(text)); };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      try {
        navigator.clipboard.writeText(text).then(function () { done(true); }, fallback);
      } catch (e) {
        fallback();
      }
    } else {
      fallback();
    }
  }

  // подпись внутри кнопки, а не она сама: в кнопке живёт адрес эндпоинта, и
  // замена содержимого уносила его из DOM на всю секунду показа «copied»
  $('copy').addEventListener('click', function () {
    var url = $('endpoint').textContent;
    if (!url || url === '—') { return; }
    copyText(url, $('copy-label'), t('head.endpoint'));
  });

  // токена в панели нет: копируется префикс, без многоточия — так его и вставляют
  $('key-copy').addEventListener('click', function () {
    var set = current(), text = (set && set.keyPrefix) || '';
    if (!text) { return; }
    copyText(text, this);
  });

  // один и тот же путь для обеих кнопок: what — start|stop|restart
  function runAct(btn, what) {
    var set = current();
    if (!set) { return; }
    act(btn, '/api/sets/' + set.id + '/' + what, function () {
      st.health = null;
      return loadState().then(loadHealth);
    });
  }

  $('run').addEventListener('click', function () {
    var set = current();
    runAct(this, set && set.runtime && set.runtime.running ? 'stop' : 'start');
  });

  $('restart').addEventListener('click', function () { runAct(this, 'restart'); });

  $('set-del').addEventListener('click', delSet);

  /* ---------- импорт и экспорт ---------- */

  $('io').addEventListener('click', openIo);
  $('empty-io').addEventListener('click', openIo);
  $('io-x').addEventListener('click', closeIo);
  $('io-close').addEventListener('click', closeIo);
  $('io-add').addEventListener('click', ioImport);
  $('io-text').addEventListener('input', ioPreview);

  /* ---------- промт для агента ---------- */

  $('prompt-open').addEventListener('click', openPrompt);
  $('prompt-x').addEventListener('click', closePrompt);
  $('prompt-close').addEventListener('click', closePrompt);
  $('prompt-build').addEventListener('click', buildPrompt);
  $('prompt-copy').addEventListener('click', function () {
    if (promptText) { copyText(promptText, this, t('prompt.copy')); }
  });
  $('prompt-dl').addEventListener('click', function () {
    var set = current();
    if (promptText && set) { download('mcprig-prompt-' + set.id + '.md', promptText, 'text/markdown'); }
  });

  // файл — только источник текста: предпросмотр и отправка идут тем же путём
  $('io-file').addEventListener('change', function () {
    var file = this.files && this.files[0];
    if (!file) { return; }
    var reader = new FileReader();
    reader.onload = function () {
      $('io-text').value = String(reader.result || '');
      ioPreview();
    };
    reader.onerror = function () { ioMsg(t('io.fail', { msg: file.name })); };
    reader.readAsText(file);
  });

  $('io-reg-dl').addEventListener('click', function () {
    if (!ioData) { loadIoRegistry(); return; }
    download('mcprig-registry.json', ioData);
  });

  $('io-reg-copy').addEventListener('click', function () {
    if (!ioData) { loadIoRegistry(); return; }
    copyText(JSON.stringify(ioData, null, 2), this);
  });

  $('io-set-dl').addEventListener('click', function () {
    var id = $('io-set').value;
    if (!id) { return; }
    get('/api/export?set=' + encodeURIComponent(id)).then(function (d) {
      if (!d) { throw new Error(t('io.noData')); }
      download('mcprig-' + id + '.json', d);
    }).catch(function (err) { ioMsg(err.message); });
  });

  $('log-refresh').addEventListener('click', function () { loadLog(); });
  $('errbar-close').addEventListener('click', function () { show($('errbar'), false); });

  /* ---------- список серверов набора и реестра ---------- */

  $('set-srv-body').addEventListener('click', function (e) {
    var check = e.target.closest('[data-check]');
    if (check) { probeServer(check.dataset.check, check); return; }
    var logBtn = e.target.closest('[data-log]');
    if (logBtn) { openSrvLog(logBtn.dataset.log); return; }
    var toolsBtn = e.target.closest('[data-tools]');
    if (toolsBtn) { openTools(toolsBtn.dataset.tools); return; }
    var edit = e.target.closest('[data-edit]');
    if (edit) { openSrv(edit.dataset.edit); return; }
    var del = e.target.closest('[data-del]');
    if (del) {
      var set = current();
      if (!set) { return; }
      saveSetServers(del, (set.servers || []).filter(function (n) { return n !== del.dataset.del; }));
    }
  });

  $('srv-attach-add').addEventListener('click', function () {
    var set = current();
    var name = $('srv-attach').value;
    if (!set || !name) { return; }
    saveSetServers(this, (set.servers || []).concat([name]));
  });

  $('srvlog-close').addEventListener('click', closeSrvLog);
  $('srvlog-refresh').addEventListener('click', loadSrvLog);
  $('tools-refresh').addEventListener('click', loadTools);
  $('tools-server').addEventListener('change', function () {
    st.toolsFilter = this.value;
    querySet('tool', this.value);
    renderTools();
  });
  $('tools-q').addEventListener('input', function () {
    st.toolsQuery = this.value;
    querySet('tq', this.value);
    renderTools();
  });
  $('lock-body').addEventListener('click', function (e) {
    var btn = e.target.closest('[data-approve]');
    if (!btn) { return; }
    var tr = btn.closest('tr');
    approveTool(tr.dataset.server, btn.dataset.approve, btn);
  });
  $('skills-lock-body').addEventListener('click', function (e) {
    var btn = e.target.closest('[data-skill-approve]');
    if (!btn) { return; }
    var tr = btn.closest('tr');
    approveSkill(tr.dataset.server, tr.dataset.skill, btn);
  });
  $('skills-approve-all').addEventListener('click', function () { approveAllSkills(this); });
  $('skill-new').addEventListener('click', function () { openSkill(''); });
  $('skills-body').addEventListener('click', function (e) {
    var edit = e.target.closest('[data-skill-edit]');
    if (edit) { openSkill(edit.dataset.skillEdit); return; }
    var del = e.target.closest('[data-skill-del]');
    if (del) { deleteSkill(del.dataset.skillDel, del); }
  });
  $('skillform').addEventListener('submit', saveSkill);
  $('skill-x').addEventListener('click', closeSkill);
  $('skill-cancel').addEventListener('click', closeSkill);
  $('calls-more').addEventListener('click', loadMoreCalls);
  $('calls-resume').addEventListener('click', resumeCalls);

  $('servers').addEventListener('click', function (e) {
    var check = e.target.closest('[data-check]');
    if (check) { probeServer(check.dataset.check, check); return; }
    var auth = e.target.closest('[data-authorize]');
    if (auth && auth.dataset.authorize) { startAuth(auth.dataset.authorize); return; }
    var logBtn = e.target.closest('[data-log]');
    if (logBtn) { openSrvLog(logBtn.dataset.log, logBtn.dataset.set); return; }
    var edit = e.target.closest('[data-edit]');
    if (edit) { openSrv(edit.dataset.edit); return; }
    var del = e.target.closest('[data-del]');
    if (del) { delServerRow(del.dataset.del, del); }
  });

  $('srv-new').addEventListener('click', function () { openSrv(''); });

  $('envform').addEventListener('submit', saveEnv);
  $('env').addEventListener('click', function (e) {
    var del = e.target.closest('[data-envdel]');
    if (del) { delEnv(del.dataset.envdel, del); }
  });

  $('auth-close').addEventListener('click', closeAuth);
  $('auth-done').addEventListener('click', closeAuth);
  $('auth-dlg').addEventListener('close', function () {
    authFlow = null;
    clearTimeout(authPoll);
  });
  $('auth-open').addEventListener('click', function () {
    var url = safeHttpUrl($('auth-link').value);
    if (url) { window.open(url, '_blank', 'noopener'); }
  });
  $('auth-copy').addEventListener('click', function () {
    var url = safeHttpUrl($('auth-link').value);
    if (url) { copyText(url, this); }
  });

  /* ---------- новый набор ---------- */

  var form = $('addform');
  function setAddOpen(open) {
    form.hidden = !open;
    $('add-toggle').setAttribute('aria-expanded', String(!!open));
    if (!open) { $('add-err').hidden = true; }
  }
  $('add-toggle').addEventListener('click', function () {
    var open = form.hidden;
    setAddOpen(open);
    $('add-err').hidden = true;
    if (open) { $('add-name').focus(); }
  });
  $('empty-add').addEventListener('click', function () {
    setAddOpen(true);
    $('add-name').focus();
  });
  $('add-cancel').addEventListener('click', function () {
    setAddOpen(false);
  });
  form.addEventListener('submit', function (e) {
    e.preventDefault();
    // двойной клик не должен слать два POST и показывать «already exists» после успеха
    if (st.busy) { return; }
    var name = $('add-name').value.trim();
    var portRaw = $('add-port').value.trim();
    var err = $('add-err');
    if (!name) { err.textContent = t('add.nameRequired'); err.hidden = false; return; }
    // id набора — только строчные латинские, цифры, дефис и подчёркивание;
    // приводим здесь, чтобы сервер не переименовывал набор молча
    name = name.toLowerCase().replace(/[^a-z0-9_]+/g, '-').replace(/^-+|-+$/g, '');
    if (!name) { err.textContent = t('add.nameInvalid'); err.hidden = false; return; }
    $('add-name').value = name;
    var body = { name: name };
    if (portRaw) { body.port = parseInt(portRaw, 10); }
    body.autostart = $('add-autostart').checked;
    body.resume = $('add-resume').checked;
    var addBtn = form.querySelector('button[type="submit"]');
    st.busy = true;
    if (addBtn) { addBtn.disabled = true; }
    send('POST', '/api/sets', body).then(function (set) {
      form.reset();
      setAddOpen(false);
      return loadState().then(function () { if (set && set.id) { select(set.id, true); } });
    }).catch(function (ex) {
      err.textContent = ex.message;
      err.hidden = false;
    }).then(function () {
      st.busy = false;
      if (addBtn) { addBtn.disabled = false; }
    });
  });

  /* ---------- ключи ---------- */

  $('new-key-copy').addEventListener('click', function () {
    copyText($('new-key').textContent, this);
  });

  // Подпись уходит в теле выдачи: ключ получает её тем же запросом, и набор
  // перезагружается один раз, а не дважды.
  $('key-profile').addEventListener('change', function () {
    st.keyProfile = this.value;
    var set = current();
    var names = (set && set.profiles) || [];
    if (!(st.keyProfile && names.indexOf(st.keyProfile) < 0) && st.keyProfileMissing) {
      st.keyProfileMissing = false;
      var warnBox = $('keys-warn');
      if (warnBox) { warnBox.textContent = ''; show(warnBox, false); }
    }
  });

  $('key-form').addEventListener('submit', function (e) {
    e.preventDefault();
    var set = current();
    if (!set || st.busy) { return busyNote(); }
    var label = $('key-label').value.trim();
    var profile = $('key-profile').value;
    var names = set.profiles || [];
    var warnBox = $('keys-warn');
    if (st.keyProfile && names.indexOf(st.keyProfile) < 0) {
      warnBox.className = 'form-alert form-alert-warn';
      warnBox.textContent = t('keys.profileGone', { name: st.keyProfile });
      show(warnBox, true);
      $('key-profile').focus();
      return;
    }
    var body = {};
    if (profile) { body.profile = profile; }
    if (label) { body.label = label; }
    var btn = this.querySelector('button[type="submit"]');
    st.busy = true;
    btn.disabled = true;
    show($('keys-warn'), false);
    warnBox.className = 'form-alert';
    warnBox.textContent = t('keys.issuing');
    show(warnBox, true);
    send('POST', '/api/sets/' + encodeURIComponent(set.id) + '/keys', body)
      .then(function (r) {
        $('key-label').value = '';
        $('new-key').textContent = (r && r.token) || '';
        show($('new-key-box'), !!(r && r.token));
        st.issuedKey = (r && r.key && r.key.id) || '';
        show(warnBox, false);
        if (r && r.restartError) { fail(t('keys.restartWarn', { err: apiErrText(r.restartError) })); }
        return loadState().then(function () { renderKeys(current() || set); });
      })
      .catch(function (err) {
        // Отказ демона (400 на неизвестный профиль) — ответ формы, а не сбой
        // связи: показываем его текст здесь, диалог не закрываем.
        warnBox.className = 'form-alert form-alert-warn';
        warnBox.textContent = err.message;
        show(warnBox, true);
      })
      .then(function () { st.busy = false; btn.disabled = false; });
  });

  $('key-list').addEventListener('click', function (e) {
    var set = current();
    if (!set) { return; }
    var save = e.target.closest('[data-note-save]');
    if (save) {
      var input = save.closest('.keyitem').querySelector('.input');
      saveNote(save.dataset.note, input, save);
      return;
    }
    var revoke = e.target.closest('[data-revoke]');
    if (!revoke) { return; }
    // отзыв активного ключа останавливает набор — спрашиваем до запроса
    if (!window.confirm(t('keys.revokeConfirm', { id: revoke.dataset.revoke }))) { return; }
    var list = $('key-list');
    var item = revoke.closest('.keyitem');
    var idx = item && item.parentNode === list ? [].slice.call(list.children).indexOf(item) : -1;
    revoke.disabled = true;
    // отзыв активного ключа останавливает набор: это несколько секунд, и молчать
    // в них нельзя — кнопка гаснет, но причина не видна
    var warnBox = $('keys-warn');
    warnBox.className = 'form-alert';
    warnBox.textContent = t('keys.revoking');
    show(warnBox, true);
    send('DELETE', '/api/sets/' + encodeURIComponent(set.id) + '/keys/' +
      encodeURIComponent(revoke.dataset.revoke)).then(function (r) {
      return loadState().then(function () {
        var now = current() || set;
        renderKeys(now);
        // Отзыв активного ключа останавливает набор: без токена он не слушает.
        // Молчать об этом нельзя — панель выглядела бы просто «остановленной».
        show(warnBox, false);
        // «Показывается один раз» — про конкретный ключ: чужой отзыв плашку
        // не гасит, а свой снимает вместе с текстом токена
        if (revoke.dataset.revoke === st.issuedKey) {
          st.issuedKey = '';
          $('new-key').textContent = '';
          show($('new-key-box'), false);
        }
        // кнопка отзыва у отозванного ключа скрыта — фокус ведём на соседа
        focusRowAfter(list, idx < 0 ? list.children.length : idx,
          '.key-note .input, .key-acts .btn', $('key-label'));
        if (r && r.wasActive && !(now.runtime && now.runtime.running)) {
          warnBox.className = 'form-alert form-alert-warn';
          warnBox.textContent = t('keys.revokedStopped');
          show(warnBox, true);
        }
      });
    }).catch(function (e) {
      // Отказ DELETE уже показан fail(); здесь — то, что пришло от loadState:
      // иначе ключ остаётся «активным», а человеку не сказано ни слова.
      show(warnBox, false);
      revoke.disabled = false;
      fail(e.message, e);
    });
  });

  $('key-list').addEventListener('keydown', function (e) {
    if (e.key !== 'Enter' || !e.target.classList.contains('input')) { return; }
    e.preventDefault();
    var item = e.target.closest('.keyitem');
    var save = item && item.querySelector('[data-note-save]');
    if (save) { saveNote(save.dataset.note, e.target, save); }
  });

  // кнопка сохранения появляется только когда подпись отличалась от сохранённой
  $('key-list').addEventListener('input', function (e) {
    if (!e.target.classList.contains('input')) { return; }
    var item = e.target.closest('.keyitem');
    var save = item && item.querySelector('[data-note-save]');
    if (!save) { return; }
    var stored = (current() || { keys: [] }).keys.filter(function (k) {
      return k.id === save.dataset.note;
    })[0];
    save.hidden = e.target.value.trim() === ((stored && stored.label) || '');
  });

  /* ---------- выход из парольной панели ---------- */

  // authMode приходит из /api/state: парольная сессия есть только в режимах
  // password и proxy+password; открытая и прокси-панель выхода не имеют.
  function applyAuthMode(mode) {
    var login = mode === undefined ? true
      : mode === 'password' || mode === 'proxy+password';
    show($('logout'), login);
  }

  function logout() {
    var btn = $('logout');
    if (btn) { btn.disabled = true; }
    send('POST', '/api/logout', null, true).then(function () {
      // сессионная cookie уже очищена; DOM/состояние/секреты убираем до
      // перехода и заменяем запись истории, чтобы BFCache не показал панель
      expireSession();
      location.replace('/login');
    }).catch(function (e) {
      if (btn) { btn.disabled = false; }
      fail(e.message, e);
    });
  }

  $('logout').addEventListener('click', logout);

  /* ---------- цикл обновления ---------- */

  function every(ms, fn) { setInterval(function () { if (!document.hidden && !st.expired) { fn(); } }, ms); }

  try { var rp = localStorage.getItem('mcprig.rail'); st.railPref = rp === 'compact' || rp === 'full' ? rp : ''; } catch (e) { /* приватный режим */ }
  // фильтры статистики переехали в адрес: старые ключи localStorage убираем
  ['mcprig.stats.set', 'mcprig.stats.server', 'mcprig.stats.tool', 'mcprig.stats.client'].forEach(function (k) {
    try { localStorage.removeItem(k); } catch (e) { /* приватный режим */ }
  });
  // фильтры из адреса — до первого рендера
  $('q').value = queryGet('q');
  $('only-err').checked = queryGet('err') === '1';
  st.toolsFilter = queryGet('tool');
  st.toolsQuery = queryGet('tq');
  if ($('tools-q')) { $('tools-q').value = st.toolsQuery; }
  buildThemeMenu();
  applyStatic();
  setTitle();
  applyRail();
  applyThemeMenu();
  // первый кадр показывает то, что назвал адрес: страницу и вкладку набора.
  // Иначе ссылка на #/set/x/logs мигала бы чужим обзором до первого ответа
  if (st.page === 'stats') { setPeriod(st.st.period, true); }
  applyPage(st.page);
  applyTab(st.sel ? st.tab : null, true);
  // первый запрос состояния без обработки отказа останавливал ВСЕ таймеры:
  // они живут в .then ниже, и панель замирала до перезагрузки
  loadState().catch(function (e) { fail(e.message, e); }).then(function () {
    every(5000, loadState);
    every(5000, function () {
      if (!st.sel) { return; }
      loadHealth();
      // пока листают историю, страница не перезаписывается первой
      if (!st.callsMore.paged) { loadCalls(); } else { refreshSchema(); }
    });
    // лог читается, только когда открыта вкладка лога: у скрытой незачем
    every(10000, function () {
      var set = current();
      if (set && set.runtime && set.runtime.running && st.tab === 'logs') { loadLog(); }
    });
    every(15000, function () {
      if (st.page === 'stats') { loadStats(); }
      if (st.page === 'host') { refreshHost(); }
    });
    every(30000, function () { if (st.page === 'vars') { loadEnv(); } });
  });
})();
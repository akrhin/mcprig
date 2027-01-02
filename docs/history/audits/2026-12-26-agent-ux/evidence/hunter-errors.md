# Silent Failure Hunt: mcprig — ошибки/таймауты/утечки в downstream, mcpserver, manager, toolout, stats

#### Scope
**Reviewing:** detached worktree `/tmp/opencode/mcprig-audit-13a0b27` на коммите `13a0b27b6b57ddc53e80c9063c7723b164e93f02` (живой бинарь `0.10.0-dev.13a0b27`). Сверено с `docs/decisions/0017-agent-defects-fixes.md` (F1–F5): существующие закрытия не переоткрывались; в `entry.go:774-787` скраб `serverProblem`/`ConfigError`/`ResolveServer` уже есть, `envelopeResult` и матрица здоровья соответствуют F4/F5.
**Files reviewed:** 44 (полностью или целевыми участками; перечень — в разделе «Что не проверено»)
**Error-handling and fallback locations reviewed:** 41
**Suspicious patterns identified:** 10
**Disposition counts:** 6 confirmed defects (1 HIGH, 2 MEDIUM, 3 LOW), 1 requiring justification, 3 justified exceptions

---

#### High Severity Issues

**Issue 1: Предел вызова (timeoutMs/requestTimeout) не применяется к чтению каталога/дескриптора перед invoke_command во вложенном наборе**

**Severity:** HIGH

**Disposition:** CONFIRMED DEFECT

**Location:** `internal/mcpserver/entry.go:793` (и `:878`), `internal/mcpserver/quarantine.go:252-263`, `internal/mcpserver/entry.go:1348-1358`, `internal/mcpserver/nested.go:629-639`

**Pattern:** Зависание на неограниченном контексте до создания callCtx; таймаут контракта игнорируется на подготовительном dial/catalog-пути.

**Current Code:**
```go
// internal/mcpserver/entry.go:793 (invokeCommand)
tool, err := m.toolForCall(ctx, e, srv, in.CommandName)   // ctx БЕЗ дедлайна
...
callCtx, cancel := m.callCtxFor(ctx, in.TimeoutMs)        // :822 — дедлайн создаётся уже ПОСЛЕ
defer cancel()
// :878 (invokeNested)
descriptor, err = m.nestedTool(ctx, e, rest, tool)        // ctx без дедлайна
...
callCtx, cancel := m.callCtxFor(ctx, in.TimeoutMs)        // :900
```
```go
// internal/mcpserver/quarantine.go:252-258
func (m *Manager) toolForCall(ctx context.Context, e *entry, srv *config.Server, name string) (*mcp.Tool, error) {
    cached := e.cachedTools()
    if cached == nil && m.LockPath != "" {
        if err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
            var err error
            cached, err = m.toolsOf(ctx, e, sess)   // toolsOf -> listAllTools(ctx, sess) -> sess.ListTools(ctx) без таймаута
            return err
        }); err != nil { ... }
```
```go
// internal/mcpserver/entry.go:1348-1358
func (m *Manager) toolsOf(ctx context.Context, e *entry, sess *mcp.ClientSession) ([]*mcp.Tool, error) {
    if cached := e.cachedTools(); cached != nil { return cached, nil }
    tools, err := listAllTools(ctx, sess)           // ctx из запроса, без callCtx
    ...
}
// internal/mcpserver/nested.go:637
res, err := m.nestedRead(ctx, e, "describe_commands", args, m.callTimeoutMs(0)) // не in.TimeoutMs; при requestTimeout=0 — 0 -> без дедлайна
```
`internal/mcpserver/invokemany.go:134-141` делает правильно: `callCtx, stop := m.callCtxFor(ctx, c.TimeoutMs)` создаётся до `runManyCall`/`toolForCall`, поэтому «many» этой дырой не поражён.

**Hidden Errors:** При `LockPath != ""` (панельный режим с карантином; `cmd/mcprig/main.go:437 mgr.LockPath = lockPath()`) и пустом кэше инструментов (первый `invoke_command` после старта/обрыва/reload, `dropSessionIf` чистит кэш) `invoke_command` синхронно вызывает `withSession` → `sess.ListTools(ctx)`. Входящий HTTP-хендлер `/mcp` не имеет Read/Write timeout (`cmd/mcprig/main.go:500`), stdio-контекст без дедлайна. Апстрим, который завершил initialize, но не отвечает на `tools/list` (завис, тормозит, ждёт stdin), держит мета-вызов бесконечно; `timeoutMs` (например `5000`) и `requestTimeout` набора (даже 120000) не применяются, потому что `callCtxFor` создаётся только на строке 822 (после возврата `toolForCall`). Аналогично во вложенном пути `nestedTool` (`entry.go:878`) до `callCtxFor` (`:900`), причём `nestedDescribe` передаёт `m.callTimeoutMs(0)`, то есть `requestTimeout` набора, а не `in.TimeoutMs` (при `requestTimeout=0` — вообще без дедлайна), и `resolveServer`/`serverTools` в `nested.go:181,366` тоже идут по сырому ctx.

**Impact:** `invoke_command` (и вложенный `invoke_command`) зависает на неопределённый срок в противоречии с заявленным `timeoutMs`/`requestTimeout` и контрактом `meta-tools`; агент (Hermes по HTTP/OpenCode в Code Mode) не получает ни ответа, ни ошибки таймаута; слот вызова не освобождается, карантин/вызовы стоят; при stdio возможен вечный блок сессии.

**Evidence:** Путь прочитан полностью: `entry.go:793/822/878/900`, `quarantine.go:252-263`, `entry.go:1124/1159` (`withSession`/`callTool` передают ctx в `dialSession`, а `fn`/`toolsOf` получают тот же ctx без `callCtx`), `entry.go:1348-1358`, `nested.go:209-220/629-639`, `main.go:500`, `main.go:437`. Входящий ctx дедлайна не получает (grep `WithTimeout|WithDeadline` по `internal/httplisten`, `internal/mcpserver` — только внутри обработчиков, не в middleware).

**Required Fix:** Обернуть подготовительные чтения каталога дедлайном вызова до `toolForCall`/`nestedTool`, например в `invokeCommand`/`invokeNested`:
```go
preCtx, preCancel := m.callCtxFor(ctx, in.TimeoutMs)
defer preCancel()
tool, err := m.toolForCall(preCtx, e, srv, in.CommandName)
```
и для `nestedTool` тем же `preCtx`; в `nestedDescribe` передавать `remainingTimeoutMs(preCtx)` (или min с `in.TimeoutMs`), а не `m.callTimeoutMs(0)`. Проверить `resolveServer`/`serverTools`: они должны получать уже ограниченный ctx из вызывающих обработчиков.

---

#### Medium Severity Issues

**Issue 2: Idle-сессии browse не выгружаются по TTL без нового browse.open (утечка процессов/сессий)**

**Severity:** MEDIUM

**Disposition:** CONFIRMED DEFECT

**Location:** `internal/manager/browse.go:28` (`browseTTL = 15 * time.Minute`), `internal/manager/browse.go:178-180` (`b.sweep()`), `internal/manager/browse.go:381-387`, `:404-418`, `:658-674`

**Pattern:** TTL-политика применяется только на обращении к конкретному id и на новом `open`; фоновой уборки нет.

**Current Code:**
```go
func (b *browser) open(ctx context.Context, srv registry.Server) (*browseView, error) {
    b.sweep()                                   // единственный вызов sweep во всём пакете
    ...
}
func (b *browser) lookup(id string) (*browseSession, error) {
    ...
    if s.refs == 0 && time.Since(s.used) > browseTTL { // проверяется только запрошенный id
        delete(b.items, id); s.closing = true; go closeBrowseSession(s); return nil, errBrowseGone
    }
```
`grep -rn "\.sweep()" internal/manager` — только `browse.go:179`. `get` (404-418) и `lookup` проверяют TTL только для запрошенного id; `closeAll` — только на остановке панели (`api.go:368`).

**Hidden Errors:** Панель открыла browse-сессию (кнопка «Просмотр»), оператор её не закрыл и больше не открывает новые сессии. Сессия с `mcp.ClientSession` и дочерним процессом сервера (stdio) остаётся в `b.items` дольше 15 минут — бесконечно до рестарта панели. Набор из 8 таких сессий занимает все слоты; при этом `busyLocked` считает их свободными, но TTL-выгрузка не происходит; фоновых предупреждений/логов нет.

**Evidence:** `browse.go:178-179` — единственная точка вызова `sweep`; `get`/`lookup` проверяют только свой id; `Manager` не имеет таймера для `browser` (`health.go:299-319` тикер чистит только auth-сессии и `probe`).

**Required Fix:** Вызывать `m.browse.sweep()` в фоновом тикере (например в `startHealthLoop` рядом с `auth.sessions.gc()`) или добавить `time.AfterFunc`/свипер при `open`.

---

**Issue 3: Browse показывает усечённый каталог как полный — пагинация `tools/list`/`resources/list`/`prompts/list` не обрабатывается**

**Severity:** MEDIUM

**Disposition:** CONFIRMED DEFECT

**Location:** `internal/manager/browse.go:316`, `:338`, `:347`, `:497`

**Pattern:** Одностраничное чтение списочного метода с игнорированием `NextCursor`; часть каталога молча теряется, а карантин затем отказывает в вызове существующего инструмента.

**Current Code:**
```go
// fillView
if tools, err := session.ListTools(ctx, nil); err != nil { ... } else { ... }
if resources, err := session.ListResources(ctx, nil); err != nil { ... }
if prompts, err := session.ListPrompts(ctx, nil); err != nil { ... }
// toolForCall (обновление каталога при промахе кэша)
tools, err := s.sess.ListTools(callCtx, nil)
```
Проверено по go-sdk `v1.9.1-0.20261127104346-48c1dd0dd3b1` (go.mod): `ClientSession.ListTools/ListResources/ListPrompts` (`mcp/client.go:1241,1354,1215`) выполняют один запрос и возвращают `NextCursor`; автопагинации нет. Для сравнения, прокси-сторона (`internal/mcpserver/entry.go:1384-1401 listAllTools`, `resources.go:449-497`) курсоры листает с потолком `maxPages` и честной ошибкой при превышении.

**Hidden Errors:** Сервер с многостраничным каталогом (большие серверы, скиллы/ресурсы на несколько страниц) в панели browse показывается неполным с `200 OK` и без пометки, что список усечён; в `fillView` `byName` содержит только первую страницу. При вызове инструмента со второй страницы `toolForCall` снова читает только первую страницу и возвращает `errBrowseNoDescriptor` → API `403` «инструмент отсутствует в каталоге сервера — вызов отклонён» для реально существующего инструмента. Для `ListResources`/`ListPrompts` аналогично теряются ресурсы/промпты.

**Evidence:** Сигнатуры SDK и отсутствие цикла по `NextCursor` в `browse.go`; в `probe.go:61` (`probeServer`) тот же одностраничный вызов — инструменты после первой страницы не попадают в отчёт probe.

**Required Fix:** Листать с `params.Cursor` до пустого `NextCursor` с потолком страниц (как `maxPages` в `mcpserver`), включая `probe.go:61`; при превышении — явная ошибка/пометка усечения.

---

#### Low Severity Issues

**Issue 4: `reloadSkillsForSet` игнорирует `ReloadOutcome.Error`/`RestartNeeded` (асинхронное одобрение скилла)**

**Severity:** LOW

**Disposition:** CONFIRMED DEFECT

**Location:** `internal/manager/skillreload.go:82-90`; `internal/manager/skills.go:400-404`, `:357-411`

**Pattern:** Логируется только ошибка уровня `Runtime.Reload` (`err != nil`); `out.Error` и `out.RestartNeeded` возвращаются с `err == nil`, теряются; HTTP-ответ одобрения содержит только `approved[]`.

**Current Code:**
```go
if _, err := m.rt.Reload(ctx, set, servers); err != nil {   // out отбрасывается
    switch { ... }
    m.log.Warn("skills: перезагрузка набора не удалась", ...)
}
```
`Runtime.Reload` возвращает `(ReloadOutcome, nil)` при неудачном применении/таймауте/`RestartNeeded` (`runtime.go:820-824, 854-857, 894-900, 905-915`). В отличие от `apiSetReload`/`reloadSetView`/`reloadSetsUsing`, где `out.Error` и `out.RestartNeeded` попадают в `reloadError`/`failed`, здесь они не попадают в ответ и не дают `Warn` в `skillreload.go` (только внутренний `rt.logReload` пишет строку в лог набора). `apiSetSkillsApprove` отвечает `{"approved":[...]}` и опирается на `final[key].Seen == ""` — при провале reload клиенты не получат `list_changed` до следующего reload/рестарта, а панель покажет успех.

**Hidden Errors:** Процесс набора не применил одобрение (набор упал/завис/Windows-ветка/перезапуск нужен); в логе набора строка есть, но инициатор в панели и клиенты не информированы; повторного reload нет.

**Evidence:** `skillreload.go:84` `if _, err := ...`; `skills.go:403` `m.skillReloader.trigger(id)` до `writeJSON`; сравнение с `apiSetReload` (`api.go:2080-2180`) и `skillWritten` (`skills.go:895-904`) где `reloadError` возвращается.

**Required Fix:** Принимать `out, err := m.rt.Reload(...)`; при `out.Error != "" || len(out.RestartNeeded) > 0` писать `Warn` в общем логе панели с `safelog.Value`; для HTTP-ответа одобрения сделать reload синхронным (как в `skillWritten`) или отдавать `reloadError`/`reloaded:false`.

---

**Issue 5: `startLocked` молча игнорирует ошибки удаления `reload.status`/`reload.request`, а stale nonce+generation даёт ложный таймаут reload**

**Severity:** LOW

**Disposition:** CONFIRMED DEFECT

**Location:** `internal/manager/runtime.go:306-307`, `:834-843`, `:865-875`

**Pattern:** `_ = os.Remove(...)` без проверки; `rt.nonces[id]` переживает рестарт процесса набора; `prev` берётся из старого файла с совпавшим nonce и сравнивается с generation нового процесса.

**Current Code:**
```go
_ = os.Remove(ReloadStatusPath(rt.dataDir, set.ID))
_ = os.Remove(ReloadRequestPath(rt.dataDir, set.ID))
```
```go
prevNonce := rt.nonces[set.ID]
rt.nonces[set.ID] = nonce
prev := 0
if st, err := readReloadStatusErr(statusPath); prevNonce != "" && st.Nonce == prevNonce {
    prev = st.Generation
}
...
if readErr == nil && out.Nonce == nonce && out.Generation > prev { ... return out, nil }
```
**Hidden Errors:** Если удаление файлов не прошло (например, права/занятость на Windows), после падения/рестарта процесса набора `reload.status` прошлой попытки (тот же `prevNonce`, generation N) остаётся; новый процесс начинает поколения с 1 и пишет `generation=1` с новым nonce — условие `1 > prev(N)` ложно. Reload отрабатывает 3 с и возвращает `ReloadOutcome{Error:"набор не подтвердил перезагрузку за 3 с"}`, `apiSetReload`/`reloadSetViews` отдаёт `reloaded:false` и ошибку, хотя конфигурация применена. При обычной работе файлы удаляются успешно, поэтому дефект условный.

**Evidence:** `runtime.go:306-307`, `:834-843`, `:867`; `with fields`; в `startLocked`/`startLocked`-рестарте `rt.nonces` не очищается (нет `delete(rt.nonces, set.ID)`).

**Required Fix:** Проверять ошибки `os.Remove` (кроме `ErrNotExist`) и логировать их; сбрасывать `rt.nonces[set.ID]` в `startLocked` (и/или не использовать `prev` из файла, если nonce относится к прошлому процессу).

---

**Issue 6: Тихое игнорирование ошибки чтения каталога `sets/` в чистке tool-out**

**Severity:** LOW

**Disposition:** CONFIRMED DEFECT

**Location:** `internal/toolout/toolout.go:187-203` (`dirs`), `:169-181` (`Sweep`)

**Pattern:** `os.ReadDir` с `err == nil`-веткой: любая ошибка чтения каталога наборов (EACCES/EIO) не возвращается из `dirs()` и не попадает в `Sweep`/лог.

**Current Code:**
```go
if realSubdir(base, "sets") {
    if entries, err := os.ReadDir(filepath.Join(base, "sets")); err == nil {
        for _, de := range entries { ... }
    }
}
```
**Hidden Errors:** При ошибке чтения `sets/` тикер `sweepAndLog` (`toolout.go:396-404`) видит `err == nil`, рапортует `Removed=0` без предупреждения; каталоги `sets/<id>/tool-out` перестают чиститься по TTL/потолку, диск растёт без единой строки в логе; то же в `Usage` (`toolout.go:410-417`). В отличие от `removeFile` (`toolout.go:277-282`), ошибки листинга здесь не относятся к гонке «файл исчез».

**Evidence:** `dirs()` возвращает `[]string` без ошибки; `Sweep` не получает информацию о сбое; `realSubdir(base, "sets")` уже проверил Lstat и владельца, поэтому EACCES/IO — аномалия, которую надо показать.

**Required Fix:** Возвращать ошибку из `dirs` (или собирать её в `Sweep`/`Usage`) и логировать `Warn("tool-out: каталог наборов не прочитан", ...)`.

---

#### Issues Requiring Justification

1. **`internal/manager/api.go:2766-2795` (`reloadSetsUsing` / `restartSetsUsing`)** — при `m.ctx.Err() != nil` функция возвращает `restarted, failed` с пустым `failed`: оставшиеся наборы не перезагружены/не перезапущены, и вызывающий обработчик (`apiServerUpdate`) отдаёт `200` с `reloaded:[...]` без отметки о пропущенных. Контекст отменяется только при остановке панели (`m.cancel()`), поэтому обычно запрос уже не доставляется; требуется подтверждение контрактом, что в этом окне молчаливый пропуск набора допустим (или фиксировать оставшиеся id в `reloadErrors` как `"остановка панели: не перезагружен"`).

#### Audited Justified Exceptions

1. **`internal/manager/calls.go:150-162` (`apiCalls`)** — ошибка `/stats` работающего набора не отдаётся клиенту панели текстом, только `id` в `unreachable`; текст пишется в лог (`:153`). Контракт задекларирован в комментарии `calls.go:68-71` и `:155-160` («текст ошибки running-набора клиенту не уходит»); панель показывает недоступность, журнал хранит причину. Аудитория: оператор получает сигнал через `unreachable` + лог; клиент не видит чужих секретов. Принято.

2. **`internal/mcpserver/entry.go:1180-1182` (`detachCall`) и `entry.go:1214-1225`** — отмена родительского контекста (обрыв клиента) не прерывает уже начатый вызов `sess.CallTool`, сохраняется только его дедлайн; исход пишется в журнал (`callTool` `startedError`, `recordsOutcome`). Явно закреплено контрактом в `docs/decisions/0017-agent-defects-fixes.md` (F4: «отмена клиента не обрывает начатый инструмент, исход пишется в журнал») и комментарием `entry.go:1158-1170`. Принято.

3. **`internal/mcpserver/entry.go:1225-1250` (`envelopeResult` при `res == nil`)** — результат `nil` (внутренний сбой `truncateResult` и т.п.) возвращается как MCP protocol error без конверта; это прямо описано в контракте мета-инструмента (`internal/mcpserver/manager.go:787-789`, F4 решения 0017) и не является тихой потерей: клиент получает ошибку протокола. Принято.

Также проверено и признано соответствующим заявленному контракту: `internal/downstream/serverlog.go:333-340` (`stderrSink` намеренно глотает ошибку записи лога, чтобы сбой диска не убил ребёнка через EPIPE; причина попадает в `ring`/статус набора через `logWriter.fail`/`setErr`); `internal/downstream/connect.go:115-121` (хвост stderr скрабится перед вставкой в ошибку); `internal/manager/health.go:198-294` (сетевые ошибки пробы дают `healthy:null` + `error`, матрица F4; `Unknown` для панельной строки не выставляется, но панель трактует `healthy:null` нейтрально, см. `health.go:43-45` и `health.go:390-403`).

#### Positive Findings

- `internal/mcpserver/toolout.go:539-587` (`createToolOut`): при сбое создания пары `.txt`+`.owner` файлы удаляются, `O_EXCL` на обоих, токен 16 байт; ошибки не теряются (`spillWriter.abort`, `finish`).
- `internal/manager/api.go:927-955` (`fail`): внутренние ошибки логируются с методом/путём и отдаются клиенту обезличенно (`status>=500`), пути/секреты не утекают; `context.Canceled` не маскируется под 500.
- `internal/manager/runtime.go:478-508` (`wait`): исчерпание бюджета рестартов выставляет `p.err` для статуса и шлёт `set.restart_failed`; ненулевой код возврата и смерть по сигналу различимы.
- `internal/mcpserver/entry.go:1283-1324` (`retryableCall`/`notDelivered`): повтор только для заведомо недоставленного запроса (dial/write), ошибки чтения/таймауты не повторяются; контекст-ошибки отсечены.
- `internal/mcpserver/toolout_truncate.go:41-110`, `internal/toolout/toolout.go:277-370`: ошибки удаления/записи sidecar-файлов не глотаются (`failed`/`firstErr`), битые/чужие файлы не удаляются.

#### Summary

| Severity | Count | Action |
|---|---|---|
| CRITICAL | 0 | — |
| HIGH | 1 | Must fix before merge |
| MEDIUM | 2 | Should fix before merge |
| LOW | 3 | Improve when practical |

**Unresolved justification cases:** 1
**Justified exceptions:** 3

#### Verdict: NEEDS FIXES

Найден один HIGH-дефект: таймаут `invoke_command` не ограничивает предварительное чтение каталога/дескриптора (карантин/вложенный набор) — зависание сверх заявленного `timeoutMs`/`requestTimeout` вплоть до бесконечного. Два MEDIUM-дефекта в browse (отсутствие периодической уборки TTL-сессий и игнорирование пагинации каталогов панели) дают тихую утечку процессов и неполный каталог с ложным отказом карантина. Остальные находки — LOW.

**Limitations:** Модули `internal/mcpserver/skills*.go` (кроме `skills_quarantine.go`), `search.go`/`warm.go` (кроме путей `withSession`/`reapIdle`), `internal/manager/skills.go` (частично), `auth.go` (частично), `internal/downstream/procgroup_windows.go`, `procgroup_other_unix.go`, `internal/stats/history_query.go` (частично) просмотрены целевыми участками, а не целиком; тесты/сборка/живой стенд не запускались (ограничение хоста). Находка Issue 1 проверена по коду и сигнатурам go-sdk из модульного кэша; для Issue 3 подтверждено отсутствие автопагинации в SDK.

# Дизайн skills-from-MCP (A «свои» + B «агрегатор»)

Архив. Дизайн oracle (read-only), 2026-12-01; владелец выбрал A+B.
Оригинал `/tmp/opencode/skills-design/design.md` (снят при уборке 2026-12-02).
Спайк и его отчёт жили рядом (`/tmp/opencode/spike-skills/`); выводы спайка
перепроверены в тексте (см. «Корректировки к спайку»).

---

# Дизайн: skills-from-MCP в mcprig (A «свои» + B «агрегатор»)

База master `39eed13`; спайк `5f42803` (`/tmp/opencode/spike-skills/repo`), отчёт `/tmp/opencode/spike-skills/report.md`. Дизайн — oracle (read-only), 2026-12-01. Владелец выбрал A+B.

## 0. Корректировки к спайку (важно)
- **Н0.1 — апгрейд SDK НЕ обязателен для фичи.** `AddReceivingCustomMethod` есть и в v1.8.0 (`go-sdk@v1.8.0/mcp/server.go:2286`, регистрация в `s.receiveMethods` `:2301`); `receivingMethodInfos()` `server.go:1914-1917` отдаёт merged-карту; `checkRequest` (`shared.go:235-238`) ищет в ней, статического whitelist нет. Клиент: `AddSendingCustomMethod` `client.go:1642`, `CallCustomMethod` `client.go:1667` — тоже в v1.8.0. Пруф спайка доказал лишь что **middleware** не перехватывает неизвестный метод (верно на обеих версиях, не относится к AddReceivingCustomMethod). End-to-end спайк гонялся на v1.9.0, на v1.8.0 регистрация не проверялась. **Апгрейд до v1.9.0 делаем по требованию владельца «держать актуальным» (Фаза 0, полные ворота), не потому что фича требует.** v1.9.0 релизнут 2026-11-30 (свежий — валидировать воротами).
- **Н0.2 — scrub несовместим с digest-контрактом.** Клиент сверяет sha256/size файла и frontmatter против манифеста. `read_resource` маскирует+режет (`resources.go:239` scrubSecrets+truncateResult) — для skills это ломает регистрацию. **Skill-байты идут байт-в-байт, без scrub/truncate.** Безопасность = admission control (expose + валидация + лимиты + digest-verify + secret-scan → ОТКАЗ, не маскировка), паттерн quarantine (`quarantine.go:78-94`).
- **Н0.3 — mcprig и так не шлёт instructions.** `Manager.Server()` nil options (`manager.go:735`), grep Instructions пусто. Routing-гайд в описаниях мета-тулов (`manager.go:737-746`) + `hints.go:14` — их клиент не теряет. Скилл `mcprig-usage` — добавка, не «замена instructions».

## 1. Модель
- **A1 embed:** `internal/mcpserver/skilldata/<name>/SKILL.md` (спайк `skills.go:26-27`), курируемый контент с бинарником, git-версионируется, нет runtime-редактирования = нет injection. Несколько скиллов = несколько каталогов, загрузчик обходит embed FS.
- **A2 (опц.) data-dir:** `<dataDir>/sets/<id>/skills/<name>/…`, чтение при старте + SIGHUP-reload (`manager.go:357`). Правка = файлы + reload, БЕЗ панельного редактора. Панель read-only список + тумблер.
- Реестр skills не хранит (свои skills — свойство набора/бинарника).
- **Конфиг B:** третья константа `ExposeSkills="skills"` (`config.go:456-459`), whitelist `validateSandbox` (`config.go:699-703`) +1 условие. Дальше бесплатно: `ParseExpose:464`, реестр `validate.go:219-229/280/283`, `setconfig.go:121-122`, гейт `exposes:19`/`exposedEntry:331`.
- **Конфиг A:** A1 тумблера нет (embed отдаётся всегда, свой доверенный контент). A2 — set-level `Skills *SkillsConfig{Enabled *bool, Dir string}` (`config.go:837-856`), `setFile` `setconfig.go:54-70` + `registry.Set`.
- **Namespace URI (ядро B):** свои `skill://mcprig/<name>/SKILL.md` (2 сегмента); downstream `skill://mcprig/<server>/<name>/SKILL.md` (3 сегмента); доп.файлы `skill://mcprig/<server>/<name>/<relpath>`. `frontmatter.name`=последний сегмент `<name>` НЕ переписывается (строгая проверка клиента проходит). Коллизии снимает сегмент `<server>`; имя сервера без `/`, name `[a-z0-9-]{1,64}`. `skills/get{uri}` роутится по глубине: 2→embed, 3→find(server). Routing-таблица namespaced→original строится из skills/list владельца по требованию (без persistent). URI переписываем в манифесте+resources[].uri согласованно, байты/frontmatter не трогаем. Ресурс вне каталога скилла → отбраковка.
- **directoryRead:false** (как спайк `skills.go:79`), `resources/directory/read` не реализуем в v1. Многофайловость через resources[] манифеста + resources/read.

## 2. A production (поверх спайка 131 строка)
1. Загрузчик embed-каталогов вместо `mcprigUsageSkill()` (`skills.go:83`): обход skilldata/, чтение, sha256/size (`skills.go:29-32`).
2. Единая `validateSkillEntry` (общая с B): name 1-64 [a-z0-9-]==каталог; description 1-1024; uri /SKILL.md в именованном каталоге; resources[]≤512, Σsize≤16MB, digest sha256:+64hex, size≥0; frontmatter файла==манифест (YAML, ловушка ": " кавычить). Невалидный → отказ с причиной в лог/панель.
3. Capabilities wiring: `Manager.Server()` `&mcp.ServerOptions{Capabilities: skillsCapabilities()}`; **вернуть Logging вручную** (свои Capabilities заменяют дефолт SDK, спайк `skills.go:76`). `m.addSkills(s)` перед return (`manager.go:885`, рядом addResourceTools:884).
4. skills/list/get/resources/read как спайк (`skills.go:96/106/119`): список из загрузчика; get по URI, неизвестный→ошибка; read байты embed без мутаций. resultType:complete, ttlMs/cacheScope как спайк (:22-23), пагинация не нужна.
5. Тесты skills_test.go: манифест/digest/name-regex/лимиты/неизвестный URI/байт-в-байт/несколько скиллов. protocol_test спайка → регрессия.
6. Доки docs/en+ru + CHANGELOG [Unreleased] + codemap каталога.
- **A2 отдельно:** set-config skills + data-dir загрузчик + reload + панельный тумблер + multi-file live-proof.
- **Acceptance A:** build/vet/test -race -p 1 exit 0; protocol_test PASS; живой opencode mcprig:mcprig-usage зарегистрирован + тело читается; contract-e2e без регрессии; docs-check exit 0.

## 3. B агрегатор
- **Клиент downstream:** sending-методы на *mcp.Client в `Connector.Connect` (`connect.go:76` NewClient): AddSendingCustomMethod skills/list+get (типы те же что серверные skills.go). Вызов CallCustomMethod в withSession (`manager.go:1851`) по образцу resourcesOf (`resources.go:377-406`, maxPages=20, ошибка одного не роняет). Обнаружение: InitializeResult Capabilities.Extensions[skills]; нет → пропуск с причиной в _meta/health. stdio запинен legacyProtocol 2025-11-25 (`connect.go:93/99-104`) — caps в initialize, работает. resources/read к downstream — sess.ReadResource (`resources.go:223`), оригинальный URI из routing.
- **Конвейер:** skills/list mcprig → серверы с exposes(srv,ExposeSkills) → collect (`resources.go:442`, 8 горутин, per-server error:466, _errors:480). Форма {skills:[]} без per-server error → отказы в **_meta** (ResultBase.Meta) + лог + панель. Каждый downstream-скилл: validateSkillEntry → namespace → общий список. Невалидный/лимитный → пропуск с причиной _meta. TTL свой 60000; downstream TTL в v1 не кэшируем.
- **Pass-through:** resources/read протокольный (НЕ мета-тул): namespaced→routing→владелец→sess.ReadResource(originalURI)→**verify sha256+size против манифеста**→байты как есть, contents[].uri=namespaced. Mismatch→fail-closed. scrub/truncate/tool-out НЕ применяются. Мета-тул read_resource не меняется.
- **SECURITY:** admission expose["skills"] per-server (оператор), exposedEntry find/usable/expose/throttle/gate бесплатно, permissions-адрес skill:<name>. Лимиты ≤512/≤16MB, digest-формат, запрет выхода за каталог (relpath без ../абсолютных). **Secret-scan→отказ** (srv.Secrets()/config.ScrubSecrets `secrets.go:36` как ДЕТЕКТОР, не маскировщик) → скилл не отдаётся, причина лог/панель, байты не мутируем. **B2 quarantine:** skills.lock.json в sets/<id>/, ключ server+"/"+skillName, hash канонического манифеста; первая явка auto-approve (`quarantine.go:46`), смена hash→Seen→отказ до approve (:55/78-94), нечитаемый→отказ. Примитивы internal/toollock (Update flock:96-107, Approve:143-149, atomic) + skill-специфичный Hash (расширение пакета). CLI mcprig approve + панель по образцу (cmd/mcprig/approve.go, manager/tools.go). Песочница bwrap уже fail-closed.
- **Expose+панель:** ExposeSkills+whitelist → реестр/setconfig авто. Панель третья галочка expose (`index.html:773-774` exposeSkills), i18n app.js:243-244/626-627, fill:2713-2714, collect:2766-2767. Тесты expose_test (config/registry/manager) кейсы skills. B2 панельный список+approve.
- **Acceptance B:** unit namespace-роутинг (2/3 сегмента, коллизия, downstream по имени mcprig), digest-mismatch→отказ, лимиты, secret-scan→отказ, изоляция отказа, пагинация, permissions-gate; e2e fake downstream со skills (cmd/testmcp:26 или cmd/testskills) + lifecycle-стиль, два downstream с одинаковым именем скилла→оба видны URI уникальны; живой opencode skills двух серверов + digest; test -race -p 1 + contract-e2e + sandbox-e2e + docs-check exit 0.

## 4. Фазы
| Фаза | Содержание | Зависит | Оценка |
|---|---|---|---|
| P0 | Апгрейд go-sdk v1.9.0 (по «держать актуальным») + полные ворота; заодно верификация AddReceivingCustomMethod | — | часы (child H) |
| P1=A1 | embed-загрузчик+валидация+capabilities+тесты+доки | P0 | ~1 день |
| P2=A2 | set-config skills+data-dir+reload+панельный тумблер+multi-file live | P1 | ~1-2 дня (опц.) |
| P3=B1 | expose skills+sending-методы+агрегация+namespace+pass-through+лимиты+scan-refuse+фикстур+панельная галочка+доки | P1 | ~1-1.5 нед |
| P4=B2 | skills.lock.json approval+панель/CLI approve+quarantine смены манифеста | P3 | ~0.5-1 нед |
P2 и P3 независимы (параллельно). Итого ~2-3 нед до полного B.

**Переиспользовать:** типы/валидация skills.go (обе стороны); resources.go exposes:19/exposedEntry:331/collect:442/targetAllowed:370/resourcesOf:377; manager.go withSession:1851/throttle:1690/callCtx:1797/gate(permissions.go:51); config.ParseExpose:464/validateSandbox:699/реестр validate.go:219/setconfig.go:121; toollock примитивы (B2); cmd/testmcp; панельный expose-паттерн; скрипты спайка protocol_test.py/live-test → в репозиторий как регрессия.
**Не делать (ponytail):** новых мета-тулов для skills; resources/directory/read в v1; панельного редактора skill-файлов; persistent routing; кэша манифестов B1; отдельного пакета skills-lock.

## 5. Ворота
Общие: go build/vet ./..., go test ./... -race -count=1 -p 1 (-p 1 обязателен, порты 9100-9199), docs-check.
- P0: test mcpserver + protocol_test против сборки; полные -race -p 1 + e2e TestLifecycle (валидация v1.9.0).
- P1: общие + TestSkills -v + protocol_test + живой opencode (mcprig:mcprig-usage) + contract-e2e.
- P2: общие + multi-file live (2 файла) + reload-тест.
- P3: общие + e2e TestLifecycle (skills-фикстур) + unit namespace/limits/scan/isolation + живой opencode 2 downstream (коллизия) + sandbox-e2e + contract-e2e.
- P4: общие + unit quarantine (смена hash→отказ→approve→проход; нечитаемый лок→отказ) + e2e approve панель/CLI.

## 6. Риски
- v1.9.0 свежий → полные ворота P0, пинить версию, protocol-test в регрессии.
- SDK не валидирует схему кастомных методов → validateSkillEntry + unit wire-JSON + protocol-test.
- Свой Capabilities глушит Logging → вернуть вручную (skills.go:76) + тест.
- Строгие проверки клиента → URI сохраняет name последним сегментом, байты/frontmatter не мутируем, digest fail-closed.
- scrub ломает digest → байт-в-байт, secret-scan→отказ, admission вместо мутации.
- Недоверенный downstream → expose-gate+лимиты+path-traversal ban+scan-refuse+bwrap; B2 manifest-quarantine.
- Коллизии URI/downstream по имени mcprig → глубина 2vs3, имена без /, name-regex, тест.
- 4MiB cap httplisten — только REQUEST body (httplisten.go:31/172/335), файлы в RESPONSE → проверить живым чтением >4MiB.
- Потеря skills/list при отказе → _meta+лог+панель.

## 7. Неизвестное (проверить живьём)
1. AddReceivingCustomMethod на v1.8.0 (код «да», прогона не было) — P0 заодно.
2. Читает ли opencode не-SKILL.md файлы (resources[]) — multi-file live.
3. Response >4MiB через httplisten/SDK — живое чтение большого файла.
4. Форма оригинальных downstream URI (не только skill://) — валидация принимает произвольный original, namespace по §1.3.
5. Уникальность name в пределах downstream-сервера — фикстур с дублями.

**Главный риск владельцу:** digest-контракт запрещает scrub skill-байтов — безопасность B на admission/quarantine, не на маскировке; если оператор включит expose["skills"] на недоверенный сервер без B2-лока, изменённый манифест пройдёт до первой явки (auto-approve как у tools).
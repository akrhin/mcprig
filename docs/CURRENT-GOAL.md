# Текущий этап

**Статус (2027-01-01):** P6 (PR #165) влит в `dev` merge-коммитом `7cd5495`
(R10 `87c38d7`, R11 `e1093e5`, R12 `2ded7df`, R12b `27a3a97`, R12c `7e5d534`);
ревью R11/R12 PASS, полный `gate.sh` (gate15) — GATE OK, CI 16/16. P7
(`fix/p6-residual-hardening` от `gh/dev 7cd5495`, PR #166 открыт в `dev`)
закрывает остаточные неблокирующие находки после P6: (1) snapshot/scrub вместо
`m.setSecrets`/Resolve/OpenBao и сырых логов в
`reloadSetsUsing`/`restartSetsUsing`/`restartSetsUsingEnv`, (2) malformed `%`
URI Low в `internal/redact/redact.go` (включая scheme-префикс), (3) флейк
`TestP6ReloadCancelBeforeWriteAndAfterCommit`. В PR #166 уже последние
P7-коммиты и CI-фиксы; R2-правки по трём ревью — OpenBao pre-check env, h5
elapsed/hook-ассерт, malformed `%` scheme, формулировки panel-api/panel.md,
CHANGELOG — внесены в PR #166 (ветка `fix/p6-residual-hardening`); CI и полный
`gate.sh` запускаются пушем/после пуша. `master` и теги не трогаются; подъём
версии и следующий релиз — только по явному слову владельца.

## Факты на 2027-01-01

- **Релиз:** последний тег и релиз — `v0.10.0` (`7fb7b0b`); линия
  разработки — `0.10.x` в `dev`.
- **PR #165 / P6:** ветка `fix/gpt-audit-code-findings-516ac733` от
  `516ac733`; `172b569` — P6 после CI/мобильного топбара. Открытый PR #165
  в `dev` получил CHANGES REQUIRED от трёх независимых ревью
  (`arbiter`/`proctor`/`paladin`) на `172b569`, плюс UX-аудит штатного режима
  MCP (B1–B4).
- **R5 в коммите `3e06974`:** контракт кэша таймаута инвентаря вложенных
  наборов (собственный 3 с кэшируется как сбой набора на 15 с, отмена
  вызывающим — нет) и браузерный сценарий P6R5-Stats/KPI в `panel.cjs`
  (45 сценариев: 33 без `ACC_DAP`, 12 DAP; `gui-phase4.cjs` 27/26); полный
  `gate.sh` — GATE OK (`p6-gate6.log`).
- **R6 в коммите `d7ce147`:** гонка отзыва ключа со
  START закрыта одним замком набора (отозванный ключ не остаётся
  действующим; регрессии POSIX и Windows-ветки); числовая маскировка
  покрывает `text`/`error`/bare/FastMCP/`invoke_many` инвентарём всего
  набора, JSON маскируется структурно до вывода «изменений нет», числовое
  сравнение нормализованное (мантисса/экспонента, границы длины и
  показателя, без `big.Rat`/степенного взрыва); один `reloadBudget` со
  входа в операцию покрывает ожидание замка, запись/`pruneLock` и ack (при
  нулевом остатке без `SIGHUP`, честный committed-исход); исход ожидаемого
  прогрева защищён от вытеснения (8+ отпечатков); смешанный усекаемый
  результат пишет полный сырой `CallToolResult` в спил и сохраняет мелкие
  нетекстовые блоки на проводе, нетекстовые блоки конверта чистятся
  `redact.ContentList` по всему набору; CREATE валидирует запрос и конфликты
  до очистки каталога (невалидный не трогает остатки); `doctor` TLS
  проверяет одно из двух имён (локальное `MCPRIG_HOST`/loopback или HTTPS-хост
  `MCPRIG_PUBLIC_URL`, предпочтение локальному) по листу `MCPRIG_TLS_CERT`.
  Тесты: `p6_r6_lanea_test.go` (3), `internal/mcpserver/p6_r6_test.go` (5),
  `internal/redact/p6_r6_test.go` (2), 8 подтестов `TestP6DoctorTLSPanel`;
  мутации red→green по каждому блокеру (lane A 4, lane S 5, lane D 1; пункт 8
  закрыт пинами `TestP6R6InvokeCommandDescriptionAccurate`/TDQS). Полный
  `gate.sh` R6 (gate7) — GATE OK (`GATE_RC=0`, `p6-gate7.log`); ревью R6 на
  `d7ce147`: `paladin` PASS, `arbiter`/`proctor` CHANGES REQUIRED (R7
  закрывает их пункты).
- **R7 в коммите `16f0463`:** post-commit
  сбой durability при отзыве ключа больше не теряет изменение — отзыв
  применяется (доставка нового списка ключей или остановка набора при
  последнем ключе), ответ `200` несёт обычные поля и очищенный
  `durabilityError`, пишется WARN, а ошибка реестра до коммита по-прежнему
  ничего не применяет; смешанный усекаемый результат делит один бюджет
  `maxBytes` между `content[0]` и закодированными нетекстовыми блоками
  (сумма ≤ `maxBytes`, не поместившийся блок отсутствует на проводе и цел
  только в полном сыром спиле, `original_bytes` — исходный компактный
  `structuredContent`; plain-структурный срез, FastMCP-обёртка и смешанный
  текстовый fallback); вложенное восстановление распознаёт смешанный
  текстовый fallback-дамп, сохраняет доставленные вложения на структурном и
  текстовом путях, а при недоступном дампе аннотация заменяет только
  текстовый маркер, убирая внутренний `ref`/`?t=`; числовая маскировка
  доходит до URI/имени/заголовка/описания/MIME `ResourceLink` и URI/MIME
  встроенных ресурсов с границами токенов URI (бинарные blob не меняются);
  очистка каталога набора при CREATE идёт под замком набора без удержания
  глобального замка реестра (проверенные id и порт зарезервированы,
  конфликты перепроверяются перед публикацией), а `reloadBudget` включает
  чтение реестра через `SetContext` (ожидание замка реестра дольше
  дедлайна — ограниченный очищенный `500`); защита ожидаемого прогрева
  снимается под замком `c.mu`; тест `reloadBudget` проверяет реально
  записанный `servers.json`. Тесты: `internal/registry/p6_r7_lanea_test.go`,
  `internal/manager/p6_r7_lanea_test.go`,
  `internal/mcpserver/p6_r7_s_test.go`, `internal/mcpserver/p6_r7_r_test.go`,
  `internal/redact/p6_r7_test.go`; мутации red→green: lane A 4, lane S 5,
  lane R 2. Полный `gate.sh` R7 (gate8) — GATE OK (`GATE_RC=0`,
  `p6-gate8.log`); ревью R7 на `16f0463`: `arbiter` (3 IMPORTANT + 2 MINOR),
  `proctor` (2 important + 2 moderate) и `paladin` (1 Medium + 1 Low) дали
  CHANGES REQUIRED (R8 закрывает их пункты).
- **R8 в коммитах `28e638c` + `39e74fc`:** один
  `reloadBudget` покрывает ограниченный снимок набора и его серверов одним
  взятием `Store.mu` на каждое чтение реестра (до замка набора, свежий снимок
  под ним и повторное чтение в runtime под тем же дедлайном), а ответ на
  таймаут/ошибку не перечитывает реестр и не ждёт `Store.mu` снова;
  остановленная ветка собирает `servers.json` из серверов снимка; фоновый
  OAuth-вход панели привязан к `Set.Instance` — под замком набора экземпляр
  проверяется перед записью `oauth.json`/`oauth-clients.json` (через
  `oauth.Store.SetWriteGuard`) и перед перезапуском, поэтому запоздалый вход
  после DELETE/CREATE не пишет токены, не перезапускает новый набор, скрывает
  свой поток от статуса нового экземпляра, и новый набор не наследует старую
  OAuth-учётку; полный сырой дамп несёт верхнеуровневый машинный маркер
  `_mcprig_raw_result: "call_tool_result_v1"`, по которому вложенное
  восстановление распознаёт дамп независимо от нетекстовых блоков на
  промежуточном проводе (вложение может быть только во внутреннем дампе),
  обычный JSON-текст без маркера не считается результатом MCP; если
  структурный скелет JSON-объекта влезает в полный `maxBytes`, но не в бюджет
  с резервом под вложение, срез повторяется структурно на полном `maxBytes`
  без вложений с сохранением `StructuredContent`, а текстовый fallback
  остаётся только для невлезающей структуры или не-объектного корня; numeric
  URI-маскировка дополнительно проверяет декодированные компоненты path/query/
  fragment (`+` и `%2B`), заменяя только совпавшие декодированные фрагменты;
  детерминированный тест `warmWant` через `warmWantReadHook` и тест резерва
  CREATE под конкурирующим писателем. Тесты:
  `internal/manager/p6_r8_lanea_test.go`,
  `internal/registry/p6_r8_lanea_test.go`,
  `internal/mcpserver/p6_r8_s_test.go`, `internal/mcpserver/p6_r8_r_test.go`,
  `internal/redact/p6_r8_test.go`; мутации red→green: lane A 6, lane S 5,
  lane R 1. Полный `gate.sh` R8 (gate9) — GATE OK (`GATE_RC=0`,
  `p6-gate9.log`); ревью R8 на `39e74fc`: `paladin` и `proctor` PASS,
  `arbiter` CHANGES REQUIRED (R9 закрывает его пункты).
- **R9 в коммите `0d21f76`:** оба пути полного сырого
  дампа — смешанный спил и сырой fallback (`truncateRawResult`) для
  маленького/неподдерживаемого `structuredContent` рядом с нетекстовым
  `Content` сверх лимита — пишут верхнеуровневый маркер `_mcprig_raw_result:
  "call_tool_result_v1"` (в R10 тип вынесен в sidecar `.raw`/заголовок); вложенное восстановление распознаёт текстовый
  провод по маркеру независимо от блоков, маркер не аутентифицирован
  (обычный JSON-текст с точным маркером и `content`/`structuredContent`
  намеренно даёт типизированный результат MCP); декодированная URI-маска
  покрывает и литеральные, и числовые секреты в path/query/fragment (`%2B`,
  `%40`, `%2F`, `%3D`, `1e%2B21`/`1e+21`) по правилам `ScrubSecrets` с
  объединением пересекающихся спанов и заменой только совпавших сырых
  спанов; секреты набора в reload разрешаются лениво только для очистки
  реального текста ошибки/durability из уже полученного снимка (успешный
  reload и чистые ветки дедлайна `Secrets.Resolve` не вызывают; ветка
  таймаута замка набора остаётся в `reloadBudget` без повторного чтения
  реестра и секретов); фоновый OAuth-вход проверяет `Set.Instance` под
  замком набора до `oauth.OpenStore` (устаревший вход не создаёт каталог и
  не запускает `MkdirAll`/`ProtectFile`), повторно после открытия и перед
  записью `oauth.json`/`oauth-clients.json` (`Save` и `SaveClient`) и
  перезапуском; состояние потока привязано к экземпляру (новый набор после
  DELETE/CREATE — `idle`, завершение старого потока не перезаписывает
  pending нового). Тесты: `internal/manager/p6_r9_lanea_test.go` (и
  расширенные R8-тесты), `internal/mcpserver/p6_r9_s_test.go`,
  `internal/redact/p6_r9_test.go`, `internal/mcpserver/p6_r8_r_test.go`;
  мутации red→green: lane A 9, lane S 2, lane R 2. Полный `gate.sh` R9
  (gate10) — GATE OK (`GATE_RC=0`, `p6-gate10.log`); ревью R9 на `0d21f76`:
  `arbiter`, `paladin` и `proctor` дали CHANGES REQUIRED (R10 закрывает их
  пункты).
- **R10 в коммите `87c38d7`:** тип полного сырого дампа
  вынесен из тела JSON в служебные метаданные: оба пути (`spillFullResult` и
  `truncateRawResult`) пишут sidecar `<name>.raw` со значением
  `call_tool_result_v1` рядом с `.txt`/`.owner`, текстовые спилы `.raw` не
  имеют; HTTP `/tool-out/<name>` отдаёт `X-Mcprig-Dump-Kind:
  call_tool_result_v1`; вложенное восстановление требует тип из метаданных и
  не доверяет пользовательскому JSON (старый маркер в теле — просто текст),
  сырой fallback не ставит `_meta["mcprig/tool-out"]`, текстовый спил ставит
  `local_path`; sweep/очистка удаляют `.raw` с дампом и подбирают осиротевшие
  `.raw`; сканирование URI-секретов линейно числу совпадений, покрывает
  userinfo и обе семантики `+` в query (form-пробел и литеральный `+`, включая
  частично percent-encoded секреты), path/query/fragment с объединением
  пересечений и заменой только сырых спанов; reload не вызывает
  `Secrets.Resolve`/OpenBao на успехе, остановленном наборе и чистых ветках
  дедлайна (включая runtime reread и ack timeout без диагностики), для
  очистки ошибок использует только кэшированный снимок (`env.json`/окружение/
  кэш) и при неполном инвентаре отдаёт контролируемую причину
  `reloadHiddenDetails`; ack timeout остаётся `200` `reloaded:false` с
  `применение перезагрузки не подтверждено: …`, сетевые вызовы не идут под
  замком набора; OAuth-вход публикует `pending` и перепроверяет
  `Set.Instance` атомарно под замком набора (запоздалый POST — `404`), а
  `oauth.OpenStore` идёт в критической секции под тем же замком (DELETE
  ждёт), повторная проверка после открытия и перед записью
  `oauth.json`/`oauth-clients.json`/перезапуском. Тесты:
  `internal/manager/p6_r10_lanea_test.go` (OpenBao stub на холодном кэше,
  OAuth publish/OpenStore барьеры), `internal/mcpserver/p6_r10_s_test.go`,
  `internal/redact/p6_r10_test.go`, обновлённые `p6_r8_s_test.go`/
  `p6_r9_s_test.go`/`p6_r8_r_test.go`; мутации red→green: lane A 12, lane S 6,
  lane R 5 (включая линейность и userinfo/`+`). Полный `gate.sh` R10 (gate11)
  — GATE OK (`GATE_RC=0`, `p6-gate11.log`), CI 16/16; ревью R10 на `87c38d7`:
  `paladin` PASS (2 Low), `arbiter` PASS (2 minor), `proctor` CHANGES REQUIRED
  (PUT/skills reload через OpenBao, сырой лог остановленного reload; R11
  закрывает).
- **R11 в коммите `e1093e5` (R12 `2ded7df`, R12b `27a3a97`, R12c `7e5d534` —
  исправления по ревью R10):** `reloadSetView` и
  `apiSetUpdate` (PUT `/api/sets/<id>`, одобрение скилла, выдача/отзыв ключа)
  больше не вызывают `m.setSecrets`/`Secrets.Resolve`/OpenBao и свежее чтение
  `Store.Server` на путях ошибки/durability/`reloadError`/`restartNeeded`/ack
  timeout — только кэшированный/локальный инвентарь по уже полученному
  снимку (`setSecretsFromServers`/`ResolveCached`, `reloadSnapshotError`), при
  неполном инвентаре фиксированная причина `reloadHiddenDetails`; успешные и
  остановленные пути без ошибки секреты не разрешают; durability-предупреждение
  отзыва ключа идёт по тому же правилу снимка; логи ошибок/durability
  остановленного и работающего reload никогда не сырые (очищенный
  `ScrubSecrets` при полном инвентаре, скрытая причина при неполном), ответы
  скрывают путь каталога данных. Тесты:
  `internal/manager/p6_r11_lanea_test.go` (PUT/skills/keys с OpenBao stub,
  `restartNeeded`/ack/durability/write error/key revoke, логи в буфер,
  complete/incomplete); мутации red→green: lane A 6. Ревью R11/R12 — PASS;
  полный `gate.sh` P6 (gate15) — GATE OK, CI 16/16.
- **R4 в коммите `2b7cf10`:** подтверждены и исправлены A1–A11 (числовые секреты в
  `redact`; пропавший профиль ключа в UI; единая валидация day/month и
  сохранение raw; потолок ожидания замков 10 с + дедлайн операции, отзыв
  ключа останавливает набор при неподтверждённой доставке; post-commit
  исходы reload `restartNeeded`/«применение перезагрузки не подтверждено»;
  исход прогрева по отпечатку (cap 8); `Set.Instance` и очистка каталога до
  публикации; `set=all` агрегат + `set=id:<id>`; `doctor` TLS ServerName по
  HTTPS-хосту, bwrap warning vs problem, безопасная категория OAuth;
  Calls/обзор хоста без потери ошибок и частичных страниц; BFCache/logout,
  гонка экспорта, relative codemap root и тест codemap, подсказка
  `patternProperties`), а также B1–B4 из UX-аудита (`const: null` в
  preflight, нетекстовые блоки в конверте + `non_text_blocks`, nil-элементы
  ресурсов/промптов без паники, удаление мёртвых обёрток без смены правил).
  Решение этапа — [0020](decisions/0020-p6-r4-rework.md).
- **Приёмка и браузерные тесты:** `panel.cjs` — 32 сценария без `ACC_DAP`
  (с P6R4-A2/A10/Search/Export); `gui-phase4.cjs` — 27 проверок с
  `ACC_LOGIN_PASSWORD` (26 без), включая P6R4-PW1/PW2; `gate.sh` и CI
  передают `ACC_LOGIN_PASSWORD="$PASS"`.
- **Документация и контракты:** синхронизированы `docs/en|ru/panel.md`,
  `cli.md`, `meta-tools.md`, `docs/en|ru/dev/development.md` (счётчики и
  `ACC_LOGIN_PASSWORD`), OpenSpec (`statistics-history`, `panel-api`,
  `panel-control-plane`, `cli-contract`, `mcp-proxy`,
  `manager-lifecycle`, `search-pipeline`), `CHANGELOG.md`/`CHANGELOG.ru.md`
  под `## [Unreleased]` (30 пунктов: 5 Added / 8 Changed / 16 Fixed / 1 Security,
  EN/RU паритет; R6–R11 вошли в те же пункты и R8 добавил Security для OAuth;
  EN 141 / RU 149 непустых строк), `docs/CURRENT-GOAL.md`, ADR
  [0020](decisions/0020-p6-r4-rework.md) и codemap-карты; R6 синхронизирован
  в `docs/en|ru/cli.md`, `meta-tools.md`, `openspec/specs/mcp-proxy`
  (B2 смешанный спил + маскировка) и `panel-api` (общий бюджет reload); R7
  синхронизирован в `docs/en|ru/panel.md` (durability-предупреждение отзыва
  ключа, очистка без глобального замка, чтение реестра в `reloadBudget`),
  `meta-tools.md` (общий бюджет `maxBytes`, вложенное восстановление,
  числовая маска URI), `openspec/specs/panel-api` и `mcp-proxy`; R8
  синхронизирован в `docs/en|ru/panel.md` и `architecture.md` (поздние чтения
  реестра в одном `reloadBudget`, привязка OAuth-входа к `Set.Instance`),
  `meta-tools.md` (маркер raw-дампа, структурный повтор без вложений,
  декодированные компоненты URI), `openspec/specs/panel-api`, `mcp-proxy`,
  `downstream-oauth`; R9 синхронизирован в `docs/en|ru/panel.md`,
  `architecture.md`, `meta-tools.md` (оба пути raw-дампа и неаутентифицированный
  маркер, литеральная+числовая URI-маска, ленивые секреты reload, OAuth до
  `OpenStore`), `openspec/specs/panel-api`, `mcp-proxy`, `downstream-oauth`;
  R10 синхронизирован в `docs/en|ru/panel.md`, `architecture.md`,
  `meta-tools.md` (raw-тип в `.raw`/заголовке вместо маркера, линейная
  URI-маска с userinfo/`+`, reload без OpenBao, атомарный OAuth publish и
  `OpenStore` под замком), `docs/en|ru/dev/maintenance.md` (layout `.raw`),
  `openspec/specs/mcp-proxy`, `panel-api`, `downstream-oauth`; R11
  синхронизирован в `docs/en|ru/panel.md` и `openspec/specs/panel-api`
  (PUT/skills/keys reload без OpenBao, логи reload никогда не сырые),
  `meta-tools.md`/`mcp-proxy` (остатки raw-marker заменены на sidecar/kind);
  `.slim/codemap.json` хранит относительный `root: "."`.
- **Одобренные решения владельца (2026-12-26):** из
  [0018](decisions/0018-agent-audit-2026-12-26.md) и
  [0019](decisions/0019-gpt-audit-516ac733.md); новые спорные места R4
  решены в [0020](decisions/0020-p6-r4-rework.md). Выпуск — по явному слову
  владельца.
- **Ревью и ворота:** P6 прошёл ревью R11/R12 (PASS), полный `gate.sh`
  (gate15) — GATE OK, CI 16/16; P7 (PR #166) — R2-правки внесены в PR #166,
  CI и полный `gate.sh` запускаются пушем/после пуша; R4 требует
  `gofmt`/`go vet`/Windows compile, targeted
  и полный `gate.sh`, мутации red→green по A1–A11/B1–B4, `docs-check.sh`
  (rc=0), `docs-check-test.sh` (PASS), `openspec validate --all` (20/0),
  `--strict` без новых предупреждений относительно baseline (57=57),
  `node scripts/tests/codemap-test.mjs` (rc=0),
  `node scripts/codemap.mjs changes --root .` (`No changes detected.`),
  lint 0, secrets no leaks, затем повторные ревью и CI до мержа PR #165.
- **Остатки владельцу:** финальная приёмка и установка по решениям
  `q-host-warm`, `q-host-crg`, `q-socraticode-mcprig`, `q-playwright-quar`,
  `q-final-install`; `master`/теги не трогаются.

## Цель этапа

Закрыть замечания ревью PR #165 и UX-аудита на `172b569` (A1–A11, B1–B4),
синхронизировать доки, OpenSpec, CHANGELOG и ADR
[0020](decisions/0020-p6-r4-rework.md), пройти ворота, повторные ревью и CI и
довести PR #165 до мержа в `dev`; после этого — финальная приёмка и
установка одобренной сборки на хост по решениям владельца.

## Ворота

```bash
bash scripts/gate.sh
bash scripts/gate.sh --full
bash scripts/docs-check.sh
bash scripts/tests/docs-check-test.sh
openspec validate --all
openspec validate --all --strict
node scripts/tests/codemap-test.mjs
node scripts/codemap.mjs changes --root .
git diff --check
```

На P1–P5 и P6 ворота пройдены на каждом PR до мержа в `dev`. На R4
прогоняются `gofmt`, `go vet`, `GOOS=windows go vet`/compile, targeted-тесты
пакетов (под общим `flock`), `node --check web/app.js`, полный `gate.sh` и
`--full`, `scripts/docs-check.sh` (rc=0),
`scripts/tests/docs-check-test.sh` (PASS), `openspec validate --all`
(20 passed, 0 failed), `--strict` 57=57 без diff warning-строк,
`node scripts/tests/codemap-test.mjs` (rc=0),
`node scripts/codemap.mjs changes --root .` (`No changes detected.`),
`git diff --check`, lint 0 и secrets no leaks; мутационная проверка
red→green по ключевым находкам.

## Приёмка

P1–P5 приняты мержем в `dev`; P6 идёт через открытый PR #165. R4
принимается независимыми ревью, полным `gate.sh`/CI и обновлением PR #165
(коммит/push — за оркестратором). Финальная приёмка и установка на хост — по
одобренным решениям владельца (`q-final-install` и др.). Решение этапа —
[0020](decisions/0020-p6-r4-rework.md).

Предыдущие приёмки и выпуски:
- P6 GPT-аудиты 2026-12-31 — [0019](decisions/0019-gpt-audit-516ac733.md);
- аудит агентских дефектов 2026-12-26 и волны A/B (P1–P5) —
  [0018](decisions/0018-agent-audit-2026-12-26.md);
- аудит агентских дефектов 2026-12-25 и исправления 2026-12-26 (F1–F5) —
  [0017](decisions/0017-agent-defects-fixes.md);
- приёмка 0.10.0 и выпуск `v0.10.0` — [0016](decisions/0016-acceptance-fixes-0.10.0.md),
  [C16](checkpoints/C16-acceptance-fixes-0.10.0.md);
- аудит 0.10.0 — [0015](decisions/0015-audit-0.10.0.md),
  [C15](checkpoints/C15-audit-0.10.0.md);
- фаза 7 и релиз 0.9.6 — [0009](decisions/0009-phase-7-acceptance.md)–
  [0014](decisions/0014-release-0.9.6.md) и
  [C9](checkpoints/C9-phase-7-acceptance.md)–
  [C14](checkpoints/C14-release-0.9.6.md);
- фазы 0–6 — [0001](decisions/0001-phase-0-gates.md)–
  [0008](decisions/0008-phase-6-docs-lean.md),
  [C1](checkpoints/C1-phase-0-gates.md)–
  [C8](checkpoints/C8-phase-6-docs-lean.md).

## Не-цели

- Менять `master`, теги и опубликованные релизы в этом этапе; подъём версии,
  тег, GitHub release и публикация образов — только по явному слову
  владельца.
- Коммитить, перемещать или удалять untracked-аудиты
  `docs/history/mcprig-agent-experience.md` и
  `docs/history/audits/2026-12-26-agent-ux/` — остаются в рабочем дереве
  владельца; отчёты внешних ревью/аудита вне репозитория не коммитятся.
- Переписывать опубликованные секции CHANGELOG (`0.10.0` и старше) и старые
  HDAE-записи; выдумывать номера CI-прогонов и даты — только зафиксированные
  факты.
- Расширять preflight до полного JSON Schema-валидатора или менять правила
  политики при чистке B4; отключать TLS-верификацию ради DNS-only SAN.

## Открытые

- P7 (`fix/p6-residual-hardening` от `gh/dev 7cd5495`, PR #166 открыт в
  `dev`): R2-правки по трём ревью (OpenBao pre-check env, h5
  elapsed/hook-ассерт, malformed `%` scheme, формулировки panel-api/panel.md,
  CHANGELOG) внесены в PR #166; CI и полный `gate.sh` запускаются
  пушем/после пуша, ревью и мерж — за оркестратором и lead.
- Финальная приёмка и установка на хост по решениям владельца:
  `q-host-warm` (выключить таймер `mcprig-warm@main.timer`),
  `q-host-crg` (`CRG_READ_ONLY=1` с проверкой и откатом),
  `q-socraticode-mcprig` (индексация и проверка поиска),
  `q-playwright-quar` (diff схем перед одобрением),
  `q-final-install` (сборка из `gh/dev`, бэкап, установка, живая приёмка,
  обновление внешних скиллов).
- Остатки владельца: SC-03 (Gitea-образы, git-теги, Docker Hub mirror),
  SC-04 (Gitea protection), `apk`-версии, bypass админа tag ruleset.
- Вне объёма R4: `scripts/acceptance/README.md` содержит старые счётчики
  шагов; актуальные отражены в `docs/en|ru/dev/development.md`. Ручной API
  может выдать ключ без профиля (защита молчаливой потери выбора — в UI).

## История фаз (сжато)

- Фазы 0–6: [0001](decisions/0001-phase-0-gates.md)–
  [0008](decisions/0008-phase-6-docs-lean.md),
  [C1](checkpoints/C1-phase-0-gates.md)–
  [C8](checkpoints/C8-phase-6-docs-lean.md).
- Фаза 7 и выпуск 0.9.6: [0009](decisions/0009-phase-7-acceptance.md)–
  [0014](decisions/0014-release-0.9.6.md),
  [C9](checkpoints/C9-phase-7-acceptance.md)–
  [C14](checkpoints/C14-release-0.9.6.md); релиз 0.9.6 выпущен 2026-12-18.
- Релиз 0.9.7 (`v0.9.7`, `34869cf`, published 2026-12-21T22:38:26Z); затем
  аудит 0.10.0: PR #139/#140 (исправления) и #141 (`dev` → `master`), фаза
  долгов `fix/audit-debts` — PR #143 влит в `dev` (`d332763`), PR #144 —
  в `master` (`7a58e89`); см. [0015](decisions/0015-audit-0.10.0.md),
  [C15](checkpoints/C15-audit-0.10.0.md).
- Приёмка Гермеса и исправления 2026-12-23 (кандидаты `7a58e89` и
  `87a503d`), PR `chore/accept-cleanup`, выпуск `v0.10.0` — см.
  [0016](decisions/0016-acceptance-fixes-0.10.0.md),
  [C16](checkpoints/C16-acceptance-fixes-0.10.0.md).
- Аудит агентских дефектов 2026-12-25 и исправления 2026-12-26 (фазы F1–F5) —
  см. [0017](decisions/0017-agent-defects-fixes.md).
- Аудит 2026-12-26, волны A/B (P1–P5) — см.
  [0018](decisions/0018-agent-audit-2026-12-26.md).
- GPT-аудиты кода на `516ac733`, фаза P6 и PR #165
  (`172b569`) — см. [0019](decisions/0019-gpt-audit-516ac733.md);
  R4 по ревью PR #165 и UX-аудиту — см.
  [0020](decisions/0020-p6-r4-rework.md).

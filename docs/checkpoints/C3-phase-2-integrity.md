# C3 — Фаза 2: целостность и молчаливые отказы

- **Дата:** 2026-12-15 (финальные ворота — 2026-12-16)
- **Этап:** фаза 2 плана исправления аудита 2026-12-15
- **Ветка:** `openchamber/phase-2-integrity`, база `dev` `00026ca`; коммиты в
  ветке `openchamber/phase-2-integrity`, PR в `dev` открывается; тег и релиз не
  выпускаются
- **Статус:** реализация и ревью; финальные ворота зелёные

## Что сделано

- **Полоса 2a (manager, atomicfile, CLI, downstream, registry):** partial-ответ
  `DELETE /api/sets/<id>` при неудачном `RemoveAll` (`500`, `ok:false`,
  `partial:true`, `error`, `cleanupError`, очистка путей/секретов, полный лог);
  `/api/env` PUT/DELETE — `400` только валидация, `500` с логом на сбои
  диска/OpenBao, partial delete, committed-ошибка durability (`partial:true`,
  `durabilityError`, память обновлена); `atomicfile.Committed` и
  `CommittedError`; сохранение `RemoteError` OpenBao при 404/успехе; `Warn` о
  нестроковых значениях `env.json`; `pruneLock` логирует ошибки; `serverLog`
  пишет причину и частичную запись; `ExportSet` возвращает ошибку на
  отсутствующий сервер; `ServerLogs` включает ошибку чтения лога набора;
  ошибка авто-рестарта в статусе и вебхуке; причина таймаута reload в
  ответе/логе; `mcprig status --json` поле `usageError` и `—`/`ошибка:` в
  таблице; `mcprig logs` — ненулевой код при ошибке записи stdout.
- **Полоса 2b (mcpserver, config, oauth, search, prompt, health):**
  `tools/list` при >20 страницах с остатком курсора — ошибка «каталог
  неполон», частичный каталог не кэшируется; ошибки разворота вложенных
  наборов в `_meta.chainError`; health-кэш не кэширует отмену клиента;
  панельные MCP-клиенты проверяют `IsError`, `fetchSchemas` отдаёт ошибку в
  `notes`; `oauth.Store.Load` не паникует на `null`; битый глобальный `oauth`
  и битый `oauth.json` набора — `Warn`; `Save`/`Load` устойчивы; кэш векторов
  пишет `Warn` один раз на смену ошибки; ошибки закрытия сессий логируются;
  callback: `409` на повторный редирект, доставка, обогнавшая отмену, и
  ошибка остановки HTTP-приёмника поднимают ожидание.
- **Полоса 2c (browse, skills, stats history):** `/api/browse` — `409` при 8
  занятых сессиях, отказ `crypto/rand` — ошибка, ошибки закрытия сессий
  логируются; skill-мутация перечитывает набор под замком (`404`, каталог не
  пересоздаётся), различает отсутствие каталога набора и `skills.dir`;
  `raw-YYYY-MM-DD.N.jsonl` сегменты по 32 МиБ и суточный бюджет 256 МиБ
  (`dropped`, один `Warn` в сутки, бюджет по диску через рестарт); ретенция
  всех сегментов `RawDays`; сохранение raw при ошибке свёртки; ошибки
  ротации/дренажа/`Close` возвращаются и логируются; `TailFromDir` отдаёт
  ошибку; `/api/stats` и `/api/calls` — поле `errors`, различение
  отсутствующего файла и ошибки, текст ошибки running-набора не уходит;
  `atomicfile`/копии скиллов — committed-исход как durability-warning;
  agentbench-рекордер читает сегменты в числовом порядке.
- **Раунд 3 (revised durability contract, major от arbiter):** единая
  committed-семантика после `atomicfile.CommittedError`: реестр обновляет память
  и возвращает явную durability-ошибку (committed `.bak` не блокирует основную
  запись); `servers.json`/`reload.request` при committed продолжают
  старт/reload, выполняют `pruneLock`, шлют `SIGHUP` и ждут ack, а API отдаёт
  `durabilityError` (очищенный) в виде набора и ответе reload без `500`;
  карантин пишет `Warn` и возвращает успех; копии скиллов считают committed
  файл записанным с предупреждением о durability, `rollbackSkillCopy`
  предупреждает и оставляет восстановленный файл. Тесты — в
  `internal/manager/durability_phase2_test.go` и существующих phase2-наборах.
- **Раунд 4 (LOW paladin + minor arbiter, очистка клиентских ошибок):**
  `scrubClientError` прогоняет `error`/`reason`/`reloadError`/`durabilityError`
  и другие клиентские поля (`apiSetReload`, `reloadSetView`, ошибки записи
  `servers.json`, DeleteSet `error`, `apiEnvGet remoteError`, карты `failed`
  update/restart/reload) через удаление абсолютного `dataDir` и `ScrubSecrets`;
  логи полные, относительные пути и имена файлов остаются.
  `Runtime.scrubReloadClient` чистит readErr/nonceReason/out.Error/killPid/
  timeout/`DurabilityError`; `cmd/mcprig` чистит `res.Err` через
  `reloadErrWithoutPath` перед записью `reload.status`; `stats`/`calls` чистят
  `errors` и `unreachable`. `registry.saveLocked` при committed возвращает
  явную durability-ошибку, `saveOpen` при `Open` логирует `Warn` и продолжает.
- **Раунд 5 (lint-правки):** `internal/mcpserver/entry.go` `closeSession` больше
  не возвращает error (логирует внутри); `internal/manager/skills.go`
  `root.Close()` логирует `Warn`; `internal/stats/queries.go`
  `queryWriter.write` возвращает ошибку `w.close()` при смене дня (как
  `rawWriter`); `durability_phase2_test.go` проверяет `werr`. Поведение не
  меняется, устранены замечания lint.
- **Документация:** EN/RU `panel.md`, `cli.md`, `meta-tools.md`, `skills.md`,
  `configuration.md`, `architecture.md`; `CHANGELOG.md`/`CHANGELOG.ru.md` под
  `## [Unreleased]`. Спецификации `openspec/specs`: `statistics-history`,
  `panel-control-plane`, `panel-api`, `secrets`, `mcp-proxy`,
  `cli-contract`, `downstream-oauth`, `manager-lifecycle`, `skills-extension`.
  Внутренние документы: [решение 0003](../decisions/0003-phase-2-integrity.md)
  и этот checkpoint.
- **Кодемапы:** обновлены затронутые пакеты; `.slim/codemap.json` обновлён
  `node scripts/codemap.mjs update --root ./`.

## Ревью и свидетельства

- **Ревью:** arbiter — round-3/4 merge-ready; paladin — round-2 security ok
  (последний LOW по путям закрыт в раунде 4); proctor — round-2 GOOD,
  достаточно (109 `TestPhase2`).
- **Свидетельства мутаций** лежат во внешнем каталоге свидетельств сессии, вне
  репозитория (путь содержит запрещённую для документации временную область,
  поэтому здесь только имена):
  - `evidence-2a.md` — 14 пунктов полосы 2a и ревью-итерация (Arbiter/Paladin/
    Proctor): каждый фикс откатывался точечной мутацией, тест падал, после
    восстановления проходил; пакетный прогон `./internal/manager`,
    `./cmd/mcprig`, `./internal/downstream`, `./internal/registry`,
    `./internal/atomicfile` — exit 0 (722 passed).
  - `evidence-2b.md` — `tools/list` >20 страниц, health cancel, `oauth` null,
    глобальный `oauth` Warn и др.
  - `evidence-2c.md` — `browse` 8 сессий, skill-мутация, сегменты raw,
    суточный бюджет, ошибки истории, `IsError`, `chainError` и др.
  - Раунд 3: committed-durability (реестр, reload/start, `WriteSetConfig`, API
    `durabilityError`, toollock, копии скиллов) — в тестах полосы 2a и
    `durability_phase2_test.go`.
  - Журналы полных прогонов полос: `full-test.log` (раунд 1),
    `full-test-round2.log` (раунд 2) — оба заканчиваются `EXIT:0`.

## Финальные ворота

Прогон 2026-12-16 на финальном дереве (после lint-правок раунда 5):

| проверка | команда | результат |
| --- | --- | --- |
| тесты с гонками | `go test ./... -race -count=1 -p 1` | exit 0: e2e 119.4s, manager 132.2s, mcpserver 72.4s, stats 5.6s; все пакеты `ok` |
| CI локально | `make ci` | exit 0: golangci-lint 0 issues; gitleaks 996 commits, no leaks found; gate.sh — `GATE OK`, docs-check `ok`, version-pins PASS; `CI LOCAL OK` |
| полные ворота | `bash scripts/gate.sh --full` | exit 0: sandbox-e2e 14/14, приёмка панели total 40 / skipped 0 / failed 0; deploy-matrix 23/0; `GATE OK (full)` |
| документация | `bash scripts/docs-check.sh` | exit 0: links resolve, no personal paths, no orphans, language parity, anchors (31), doc freshness; `openspec validate --all` — 20 passed, 0 failed |
| рабочее дерево | `git status --porcelain` | чисто после коммита (проверяет lead) |

PR в `dev`, мерж, тег и релиз — за lead; worktree после мержа убирает lead.

## Что не проверено / риски

- PR/мерж/релиз и уборка worktree — за lead; тег и релиз не выпускались.
- Внешние evidence-файлы раунда 3 и раунда 4 отдельно подтверждает lead
  (раунд 4 закрыт кодом и тестами; отдельного evidence-файла нет).
- Документация и спецификации проверены `docs-check.sh` и `openspec validate
  --all`; поведение кода подтверждено финальными воротами выше.

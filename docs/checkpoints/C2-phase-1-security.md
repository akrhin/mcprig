# C2 — Фаза 1: безопасность пройдена

- **Дата:** 2026-12-15
- **Этап:** фаза 1 плана исправления аудита 2026-12-15
- **Ветка:** `openchamber/phase-1-security`, база `dev` `45849c7`; коммиты
  `7638c09..aa2bc57` (код/тесты/доки — `031105b`, lint-фикс `cc8bdbf`,
  hermetic-фикс `doctor`-теста — `aa2bc57`, финальный HEAD)
- **PR:** #105 (base `dev`) — CI `verify` падал на `TestDoctorRedirectTLSEnv`
  в `cmd/mcprig`; исправлено `aa2bc57`, ворота на HEAD зелёные, ожидается
  перезапуск CI и приёмка lead
- **Статус:** PASS (полные ворота зелёные на HEAD `aa2bc57`; тег и релиз не
  выпускались)

## Ворота

| проверка | команда / прогон | результат |
| --- | --- | --- |
| точечные тесты httplisten | `go test ./internal/httplisten -run 'TestSetAuthConcurrentSnapshotConsistency\|TestBearerTokenTrimsSpace' -count=1` | ok (1.156s) |
| точечные тесты downstream | `go test ./internal/downstream -run 'TestSameHostRedirect\|TestWithHeadersNotReplayedOnRedirect' -count=1` | ok (0.010s) |
| точечные тесты stats | `go test ./internal/stats -run 'TestQueriesLog\|TestRotateRemovesOldQueryJournal' -count=1` | ok (0.007s) |
| точечные тесты doctor | `go test ./cmd/mcprig -run 'TestCheckRedirect\|TestDoctorRedirectTLSEnv\|TestCheckRedirectBadPublicURL' -count=1` | ok (0.066s) |
| точечные тесты manager | `go test ./internal/manager -run 'TestLogin\|TestMalformed\|TestMultipart\|TestAuthOff\|TestProxySecret\|TestTrustsProxy\|TestCallbackURL\|TestProbeRefreshScrubs\|TestProbeErrorScrubs\|TestProbeScrubsToolNames\|TestBrowseRefreshScrubs\|TestBrowseViewScrubs\|TestPanelServerSecrets' -count=1` | ok (2.258s) |
| точечные тесты mcpserver | `go test ./internal/mcpserver -run 'TestOAuth\|TestSkillsFromDirUsesSecretsSnapshotAfterReload\|TestSearchToolsQueryLengthLimit\|TestInvokeManyTimeoutBoundsSlotWait\|TestInvokeManyUnboundedCallSlotWaitHasDefaultBound\|TestInvokeCommandUnboundedSlotWaitHasDefaultBound\|TestInvokeManySlotWaitIsNotCallTimeout' -count=1` | ok (1.370s) |
| follow-up тесты mcpserver | `go test ./internal/mcpserver -run 'TestOAuthShortClientSecretMaskedEverywhere\|TestFetchNestedDumpDoesNotReplayHeadersOnRedirect\|TestOAuthClientSecretMaskedEverywhere' -count=1` | ok (3 passed, exit 0) |
| пакетные тесты с гонками (validator, `031105b`) | `go test ./internal/httplisten -race -count=1`; `./internal/downstream`; `./internal/stats`; `./internal/manager`; `./internal/mcpserver`; `./cmd/mcprig`; `./internal/oauth` | exit 0: httplisten 10.3s, downstream 9.1s, stats 2.1s, manager 102.1s, mcpserver 66.6s, cmd/mcprig 3.9s, oauth 2.0s |
| мутационная проверка | свидетельства fixer'ов по полосам; в docs-сессии не перепроверялась | PASS (по отчётам fixer'ов; см. RESOLVED-пункты ниже) |
| полный набор с гонками | `go test ./... -race -count=1 -p 1` на `031105b` | exit 0, 361s; все пакеты `ok` (включая `e2e`, `internal/manager`, `internal/mcpserver`) |
| `go test ./cmd/mcprig` на HEAD | `go test ./cmd/mcprig -race -count=1` на `aa2bc57` | exit 0; `TestDoctorRedirectTLSEnv` PASS 0.07s |
| `make ci` | `make ci` на `aa2bc57` | первый прогон на `031105b`: FAIL — staticcheck `S1021` в `redirect_test.go:104`, фикс `cc8bdbf`; после hermetic-фикса `aa2bc57` — exit 0, 407s: golangci-lint v2.15.0 — 0 issues; gitleaks v8.30.1 — 995 commits scanned, no leaks found; race-набор весь `ok`; docs-check все `ok`; version-pins PASS; `GATE OK` / `CI LOCAL OK` |
| полные ворота | `bash scripts/gate.sh --full` на `aa2bc57` | exit 0, 428s: gofmt/build/vet clean; race-набор весь `ok` (e2e 114.5s, manager 102.4s, mcpserver 66.3s); docs-check 6/6, anchors 31; version-pins PASS; sandbox-e2e 14/14; приёмка панели — 40 total / 0 failed; deploy-matrix — 23 passed / 0 failed; `GATE OK (full)` |
| документация | `bash scripts/docs-check.sh` | exit 0: links resolve, no personal paths, no orphans, language parity, anchors (31), doc freshness |
| рабочее дерево | `git status --porcelain` | пусто; лишних тестовых процессов и занятых портов нет |

## Что сделано (код и документация)

- 10 пунктов фазы 1 из [решения 0002](../decisions/0002-phase-1-security.md):
  атомарный снимок `authPolicy`, `conn.resetIf(sess)`, ограничение ожидания
  слота (`slotWaitTimeout = 30s` и `timeoutMs` до слота), TLS-схема OAuth
  callback и `CallbackURLFor`, проверка пары TLS в `doctor`, SEC-01 маскировка
  OAuth-секретов и история поколений (`maxTokenGenerations = 4`), SEC-03 лимиты
  `/api/login` (1 МиБ, 5 с, 413, учёт неудач), SEC-02 предел запроса 4096 байт
  и ротация `queries-*.jsonl` (30 дней), запрет downgrade и повторного
  отправления заголовков на редиректах, приоритет `MCPRIG_AUTH=off`, SEC-04
  лимит перебора `x-mcp-proxy-secret` (10/мин на сокет, `429` + `Retry-After`).
- Документация EN/RU: `docs/en|ru/configuration.md`, `meta-tools.md`,
  `panel.md`, `cli.md`, `troubleshooting.md`; `CHANGELOG.md` и
  `CHANGELOG.ru.md` под `## [Unreleased]`.
- Спецификации: `openspec/specs/panel-auth/spec.md`,
  `downstream-oauth/spec.md`, `search-pipeline/spec.md`,
  `statistics-history/spec.md`, `mcp-proxy/spec.md`, `secrets/spec.md`,
  `cli-contract/spec.md`, `panel-control-plane/spec.md`.
- Кодемапы: `internal/httplisten/codemap.md`, `internal/mcpserver/codemap.md`,
  `internal/manager/codemap.md`, `internal/oauth/codemap.md`,
  `internal/downstream/codemap.md`, `internal/stats/codemap.md`;
  `node scripts/codemap.mjs update --root ./` обновил `.slim/codemap.json`.

## Что не проверено / риски

- CI `verify` на PR #105 упал на чистом раннере в `cmd/mcprig`
  `TestDoctorRedirectTLSEnv`: `runDoctor` доходил до живой панели
  `127.0.0.1:9091` и наследовал `MCPRIG_*` из окружения (локально панель
  слушала). Фикс `aa2bc57`: шов `doctorHealthz` в `cmd/mcprig/doctor.go`,
  тест герметичный — чистит `MCPRIG_*`, подменяет `doctorHealthz`, использует
  TEST-NET `192.0.2.1:45991`, проверяет `http`/`https`/неполную пару TLS.
- Полные ворота (`go test ./... -race -count=1 -p 1`, `make ci`,
  `bash scripts/gate.sh --full`) — зелёные; `go test ./...` — на `031105b`,
  `make ci` (407s) и `gate.sh --full` (428s) — заново на финальном HEAD
  `aa2bc57`; `go test ./cmd/mcprig -race -count=1` на `aa2bc57` — exit 0.
- Мутационные свидетельства fixer'ов по полосам: утечка короткого
  `clientSecret` и повтор заголовков на редиректе — убиты (тесты ниже); в
  docs-сессии не перепроверялись, подтверждает lead.
- **Расхождение 1 (порог `clientSecret` в `mcpserver`) — RESOLVED.** В
  `internal/mcpserver/entry.go:264` порог `len(ClientSecret) >= 8` снят:
  `setSecrets` добавляет любой непустой OAuth `clientSecret` (пустой
  пропускается) в статический инвентарь записи, как и панельный
  `internal/manager/secret_inventory.go:32` (fail-closed без порога длины).
  Тест: `TestOAuthShortClientSecretMaskedEverywhere`
  (`internal/mcpserver/oauth_secrets_test.go`) — короткий `clientSecret`
  маскируется в ответе, счётчиках и выгрузке `tool-out`. Мутационное
  свидетельство: утечка короткого `clientSecret` — убита.
- **Расхождение 2 (повтор заголовков на редиректе вложенного `/tool-out`) —
  RESOLVED.** `internal/mcpserver/nested.go:863` применяет `srv.Headers` через
  `firstHopHeaders` (`nested.go:899-916`) только к исходному запросу; хопы
  редиректа остаются под `SameHostRedirect` (`nested.go:868`) и заголовков
  сервера не получают. Тест:
  `TestFetchNestedDumpDoesNotReplayHeadersOnRedirect`
  (`internal/mcpserver/nested_test.go`) — исходный хоп несёт заголовок,
  редирект — нет. Мутационное свидетельство: повтор заголовков на редиректе —
  убита.
- PR #105 (base `dev`) открыт, ждёт перезапуска CI после `aa2bc57` и приёмки
  lead; тег и релиз не выпускались.

# Текущий этап

**Статус:** фаза 1 плана исправления аудита 2026-12-15 пройдена — полные
ворота зелёные по [checkpoints/C2-phase-1-security.md](checkpoints/C2-phase-1-security.md);
ветка `openchamber/phase-1-security` (база `dev` `45849c7`, коммиты
`7638c09..cc8bdbf`), PR в `dev` ещё не открыт; тег и релиз не выпускаются
**Дата:** 2026-12-15

## Цель этапа

Закрыть десять пунктов безопасности фазы 1: атомарный снимок политики
`httplisten`, сброс сессии по идентичности (`conn.resetIf`), ограничение
ожидания слота (`slotWaitTimeout = 30s`), TLS-схему OAuth callback и проверку
TLS в `doctor`, маскировку OAuth-токенов и `clientSecret` (SEC-01), лимиты
тела и дедлайна `/api/login` (SEC-03), предел запроса и срок жизни
`queries-*.jsonl` (SEC-02), запрет downgrade и повторного отправления
заголовков на редиректах, приоритет `MCPRIG_AUTH=off` и лимит перебора
`x-mcp-proxy-secret` (SEC-04). Решения и границы этапа —
[decisions/0002-phase-1-security.md](decisions/0002-phase-1-security.md).

## Ворота

```bash
go test ./... -race -count=1 -p 1         # полный набор с гонками; -p 1 обязателен
go test ./internal/manager -run 'TestLogin|TestMalformed|TestMultipart|TestAuthOff|TestProxySecret|TestTrustsProxy|TestCallbackURL|TestProbeRefreshScrubs|TestProbeErrorScrubs|TestProbeScrubsToolNames|TestBrowseRefreshScrubs|TestBrowseViewScrubs|TestPanelServerSecrets' -count=1
go test ./internal/mcpserver -run 'TestOAuth|TestFetchNestedDumpDoesNotReplayHeadersOnRedirect|TestSkillsFromDirUsesSecretsSnapshotAfterReload|TestSearchToolsQueryLengthLimit|TestInvokeManyTimeoutBoundsSlotWait|TestInvokeManyUnboundedCallSlotWaitHasDefaultBound|TestInvokeCommandUnboundedSlotWaitHasDefaultBound|TestInvokeManySlotWaitIsNotCallTimeout' -count=1
go test ./internal/httplisten -run 'TestSetAuthConcurrentSnapshotConsistency' -count=1
go test ./internal/downstream -run 'TestSameHostRedirect|TestWithHeadersNotReplayedOnRedirect' -count=1
go test ./internal/stats -run 'TestQueriesLog|TestRotateRemovesOldQueryJournal' -count=1
go test ./cmd/mcprig -run 'TestCheckRedirect|TestDoctorRedirectTLSEnv' -count=1
make ci                                   # lint + secrets + gate
bash scripts/gate.sh --full               # + sandbox-e2e и приёмка панели
bash scripts/docs-check.sh                # ссылки, пути, сироты, паритет, anchors, TestDocs
git status --porcelain                    # в дереве только ожидаемые файлы фазы
```

Ворота зелёные на `031105b` (полный `go test ./... -race -count=1 -p 1` —
exit 0, 361s; `bash scripts/gate.sh --full` — exit 0, 431s; sandbox-e2e все
PASS, приёмка панели 40/0, deploy-matrix 23/0). `make ci` — exit 0, 396s
после lint-фикса `cc8bdbf` (первый прогон упал на staticcheck S1021 в
`redirect_test.go:104`; golangci-lint 0 issues, gitleaks 993 commits без
утечек). Точечные и пакетные тесты — exit 0; `git status --porcelain` пуст.
Результаты — в [checkpoints/C2-phase-1-security.md](checkpoints/C2-phase-1-security.md).

## Не-цели

Новые фичи и изменение контракта; платформенный слой Windows и macOS — фаза 3;
тег и публикация релиза в этой фазе не выпускаются.

## Приёмка

Каждая полоса — с тестом; ревью — не автором изменения. Итог фазы 1
фиксируется в checkpoint C2; документация EN/RU и спецификации `openspec/specs`
обновлены.

## Открытые

- PR фазы 1 (base `dev`) — ветка готова к push, PR ещё не открыт; после
  открытия ждёт приёмки lead.
- Полные ворота пройдены (см. C2); открытых замечаний по документации нет.
- Тег и релиз не выпускались.

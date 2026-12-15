# Текущий этап

**Статус:** фаза 1 плана исправления аудита 2026-12-15 — изменения в ветке
`openchamber/phase-1-security` (база `dev` `45849c7`), точечные тесты
безопасности зелёные; полные ворота и PR ожидают финальной приёмки, тег и
релиз не выпускаются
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

Точечные тесты прогнаны (все пакеты `ok`, exit 0); полный `go test ./... -race`
и `make ci`/`gate.sh --full` — на финальной проверке, результаты фиксируются в
[checkpoints/C2-phase-1-security.md](checkpoints/C2-phase-1-security.md).

## Не-цели

Новые фичи и изменение контракта; платформенный слой Windows и macOS — фаза 3;
тег и публикация релиза в этой фазе не выпускаются.

## Приёмка

Каждая полоса — с тестом; ревью — не автором изменения. Итог фазы 1
фиксируется в checkpoint C2; документация EN/RU и спецификации `openspec/specs`
обновлены.

## Открытые

- PR фазы 1 (base `dev`) — создать после фиксации документации и коммита;
  ждёт полных ворот и приёмки lead.
- Полные ворота (`go test ./... -race -count=1 -p 1`, `make ci`,
  `bash scripts/gate.sh --full`) — ожидают запуска; точечные тесты и
  `bash scripts/docs-check.sh` зелёные.
- Тег и релиз не выпускались.

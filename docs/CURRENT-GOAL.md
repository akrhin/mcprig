# Текущий этап

**Статус:** фаза 1 плана исправления аудита 2026-12-15 пройдена — полные
ворота зелёные на HEAD `aa2bc57` по
[checkpoints/C2-phase-1-security.md](checkpoints/C2-phase-1-security.md);
ветка `openchamber/phase-1-security` (база `dev` `45849c7`, коммиты
`7638c09..aa2bc57`), PR #105 открыт и ждёт перезапуска CI после `aa2bc57`;
тег и релиз не выпускаются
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

Ворота зелёные на HEAD `aa2bc57`: `go test ./cmd/mcprig -race -count=1` —
exit 0 (`TestDoctorRedirectTLSEnv` PASS 0.07s); `make ci` — exit 0, 407s
(golangci-lint 0 issues, gitleaks 995 commits без утечек, race все `ok`,
docs-check `ok`, version-pins PASS, `GATE OK` / `CI LOCAL OK`);
`bash scripts/gate.sh --full` — exit 0, 428s (race e2e 114.5s, manager
102.4s, mcpserver 66.3s, docs-check 6/6 anchors 31, sandbox 14/14, приёмка
панели 40/0, deploy-matrix 23/0, `GATE OK (full)`). Ранее на `031105b`:
`go test ./... -race -count=1 -p 1` — exit 0, 361s. CI `verify` на PR #105
падал в `TestDoctorRedirectTLSEnv` (живая панель `127.0.0.1:9091` и
унаследованные `MCPRIG_*`); фикс `aa2bc57` добавляет шов `doctorHealthz` в
`cmd/mcprig/doctor.go` и герметичный тест с TEST-NET `192.0.2.1:45991`.
Результаты — в [checkpoints/C2-phase-1-security.md](checkpoints/C2-phase-1-security.md).

## Не-цели

Новые фичи и изменение контракта; платформенный слой Windows и macOS — фаза 3;
тег и публикация релиза в этой фазе не выпускаются.

## Приёмка

Каждая полоса — с тестом; ревью — не автором изменения. Итог фазы 1
фиксируется в checkpoint C2; документация EN/RU и спецификации `openspec/specs`
обновлены.

## Открытые

- PR #105 (base `dev`) открыт: CI `verify` упал на `TestDoctorRedirectTLSEnv`,
  исправлено `aa2bc57`; ждёт перезапуска CI и приёмки lead.
- Полные ворота пройдены на `aa2bc57` (см. C2); открытых замечаний по
  документации нет.
- Тег и релиз не выпускались.

# C15 — Аудит 0.10.0: фаза долгов

- **Дата:** 2026-12-23
- **Этап:** долги аудита 0.10.0 (ветка `fix/audit-debts` → `dev`, база
  `dev` `396e167`); релиз 0.10.0 не выпущен.
- **Статус:** фаза в работе: закрыты PANEL-02, PANEL-05, MCP-06, SC-03,
  SC-04, UI M4, UI L10; документация EN/RU и CHANGELOG синхронизированы;
  PR [#143](https://github.com/akrhin/mcprig/pull/143) открыт (не смержен);
  независимое ревью arbiter — PASS (0 блокеров, 2 minor закрыты в
  `7fa1cfa`); `bash scripts/gate.sh --full` на `7fa1cfa` — rc=0,
  `GATE OK (full)`; CI — см. PR #143 (финальный прогон на итоговом head);
  0.10.0 не выпущен, ждёт приёмки Гермеса и слова владельца.
- **Провенанс:** аудит и решения — `human-set`; коммиты, merge, тесты и
  evidence — `fixed-by-test`; формулировки HDAE — `joint`/
  `agent-proposed`.
> **Поправка от 2026-12-23 (после приёмки Гермеса; снимок выше —> состояние до мержа, история не переписана):** PR #143 смержен
> 2026-12-22T22:22:37Z в `dev` (`d332763`, CI 16/16 pass); PR #144 смержен
> 22:54:58Z в `master` (`7a58e89`); #142 смержен; открыты только
> dependabot #127/#128. Запись «15/16, macos отменён» и «PR #143 открыт» —
> исторический снимок до мержа. Приёмка Гермеса — PASS (0 блокеров,
> 2 MAJOR / 16 MINOR / 6 NIT); исправления —
> [0016](../decisions/0016-acceptance-fixes-0.10.0.md),
> [C16](C16-acceptance-fixes-0.10.0.md). 0.10.0 не выпущен.

- **Ссылки:** решение — [0015](../decisions/0015-audit-0.10.0.md);
  предыдущее — [0014](../decisions/0014-release-0.9.6.md),
  [C14](C14-release-0.9.6.md).

## Что сделано

- **Аудит:** 19 находок code, 18 security, 30 UI; исправления влиты в
  `dev`: PR [#139](https://github.com/akrhin/mcprig/pull/139)
  (`fix/audit-ui`, merge `63565c8…`), PR
  [#140](https://github.com/akrhin/mcprig/pull/140)
  (`fix/audit-backend`, merge `396e167…`); PR
  [#141](https://github.com/akrhin/mcprig/pull/141) (`dev` → `master`,
  merge `1775863…`).
- **Фаза долгов** (`fix/audit-debts` от `396e167`):
  - `95f0a3e` PANEL-02 — один открытый `os.Root` для проверки и чтения
    скиллов набора (TOCTOU закрыт); тесты
    `TestSetSkillsDoesNotReopenCheckedPath`,
    `TestLoadSkillsRootThroughOpenRoot`.
  - `da54cba` PANEL-05 — XFF справа налево, пропуск доверенных прокси,
    fallback `RemoteAddr`, игнор от недоверенного пира, общий ключ лимитов,
    изоляция клиентов; `panel05_xff_chain_test.go`.
  - `6640114` MCP-06 — pprof-обработчики не в `http.DefaultServeMux`;
    `TestPprofNotOnDefaultServeMux`.
  - `1deddfb` SC-03/SC-04 — provenance ассетов и keyless-подпись GHCR,
    environment `release`, preflight; тесты `attestations-test.sh` и
    `release-preflight-test.sh` в `gate.sh`.
  - `86bb16d` UI M4/L10 — единый источник `window.MCPRIG_THEMES`, фильтры
    статистики в URL, очистка старых ключей localStorage; тесты
    `web/ui_audit_behavior_test.go`, `web/ui_audit_markup_test.go`.
  - `7fa1cfa` arbiter minor — preflight требует active tag ruleset с
    creation/update/deletion, негативный тест частичного ruleset в
    `scripts/tests/release-preflight-test.sh`.
- **Ревью:** независимое ревью arbiter — PASS, 0 блокеров, 2 minor (оба
  закрыты в `7fa1cfa`).
- **Доки и changelog:** EN/RU-страницы синхронизированы; `[Unreleased]` —
  20 пунктов / 120 строк (симуляция `release-scope-check.sh` — PASS MINOR,
  rc0); `docs-check.sh` — rc0.

## Доказательства

| Проверка | fail-before | pass-after | Evidence |
|---|---|---|---|
| PANEL-02 | `TestSetSkillsDoesNotReopenCheckedPath` FAIL (скилл вне набора прочитан) | PASS; `TestLoadSkillsRootThroughOpenRoot` PASS | evidence/PANEL-02/{fail-before.log,pass-after.log,mcpserver-pass.log} |
| PANEL-05 | `TestProxySecretLimitChainTrustedProxies`, `...AllTrustedFallsBackToPeer`, `TestLoginLimitChainTrustedProxies` FAIL | `panel05_xff_chain_test.go` PASS (18/18) | evidence/PANEL-05/{fail-before.log,pass-after.log} |
| MCP-06 | `TestPprofNotOnDefaultServeMux` FAIL (`/debug/pprof/` в DefaultServeMux) | PASS (pprof-тесты) | evidence/MCP-06/{fail-before.log,pass-after.log} |
| SC-03 | `attestations-test.sh` FAIL: `FAIL attest-build-provenance не прибит к SHA v4.2.2` | PASS, rc0 | evidence/SC-03/{before-repro.log,after.log} |
| SC-04 | `attestations-test.sh` FAIL: `FAIL job release: нет environment: release`; `release-preflight-test.sh` FAIL: `FAIL в выводе нет 'environment: reviewers=1 can_admins_bypass=false custom_branch_policies=true'` | PASS, rc0 | evidence/SC-04/{fail-before-attestations.log,fail-before-preflight.log,pass-after-attestations.log,pass-after-preflight.log} |
| UI M4/L10 | `TestAuditThemeSingleSourceJS`, `TestAuditStatsFilterURLSync`, `TestThemeSingleSource` FAIL | `go test ./web` PASS; runtime-check 34/34 | evidence/M4-L10/{fail-before.log,pass-after-targeted.log,runtime-check.log} |
| Документы/CHANGELOG | — | `docs-check.sh` rc0; симуляция `release-scope-check.sh` PASS (20/120, MINOR, rc0) | прогон 2026-12-23 (отчёт фазы) |
| `gate.sh --full` (`7fa1cfa`) | — | rc=0, `GATE OK (full)`: gofmt/build/vet, `go test -race -p 1`, soak, sandbox-e2e, panel (`panel.cjs`+`gui-phase4.cjs`), contract-e2e (`E2E_AUTH=1`), deploy-matrix, docker build + smoke slim/full (`IMAGE SMOKE OK`) | `logs/gate-full.log` (каталог фазы) (405 строк, прогон 2026-12-23) |
| CI PR #143 | — | финальный прогон на итоговом head; на `7fa1cfa`: 15/16 pass, `macos` отменён по GitHub capacity | PR [#143](https://github.com/akrhin/mcprig/pull/143) |

## Не проверено / открытое

- CI PR #143 — финальный прогон на итоговом head после docs-коммита;
  `macos` может быть отменён по GitHub capacity — исход в PR #143.
- 0.10.0 не выпущен; тега `v0.10.0` и GitHub release нет — ждёт приёмки
  Гермеса и слова владельца.
- Остатки владельца: Gitea-реестр и git-теги без подписи/аттестации
  (ключ/OIDC), Gitea branch/tag protection не проверен (API 403), обход
  `protect release tags` админом, Docker Hub mirror без подписи, `apk`-
  версии в `Dockerfile`.

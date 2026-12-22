# Текущий этап

**Статус (2026-12-23):** **идёт фаза долгов аудита 0.10.0** (ветка
`fix/audit-debts` → `dev`, база `dev` `396e167`; PR
[#143](https://github.com/akrhin/mcprig/pull/143) открыт, не смержен,
`master` `1775863` не тронут); **0.10.0 не выпущен** — версия не
поднималась, тега и релиза нет. Фаза ждёт приёмки Гермеса и слова
владельца.

## Текущая фаза — долги аудита 0.10.0 (2026-12-22/23)

- **Аудит:** полный аудит дал 19 находок code, 18 security и 30 UI;
  исправления влиты в `dev`:
  - PR [#139](https://github.com/akrhin/mcprig/pull/139)
    (`fix/audit-ui` → `dev`, MERGED 2026-12-22T19:18:39Z, merge
    `63565c870c684a65da42634e490b0cf10ed61a87`): UI-находки;
  - PR [#140](https://github.com/akrhin/mcprig/pull/140)
    (`fix/audit-backend` → `dev`, MERGED 2026-12-22T20:37:37Z, merge
    `396e167b00a2bd5dee021388add7cd2a223a410d`): backend/security-находки;
  - PR [#141](https://github.com/akrhin/mcprig/pull/141) (`dev` → `master`,
    MERGED 2026-12-22T20:54:03Z, merge
    `1775863f6501c2ad48f96dddaeb974e8b50b4594`): перенос исправлений аудита в
    `master`. Сейчас `dev` — `396e167`, `master` — `1775863`; предыдущий
    релиз — `v0.9.7` (`34869cf`, published 2026-12-21T22:38:26Z).
- **Фаза долгов (ветка `fix/audit-debts` от `dev` `396e167`, PR
  [#143](https://github.com/akrhin/mcprig/pull/143) → `dev` открыт, не
  смержен):** закрыты 7 долгов — PANEL-02, PANEL-05, MCP-06, SC-03
  (GitHub keyless), SC-04 (environment `release` + preflight; настройку
  environment выполнил владелец), UI M4, UI L10. Коммиты:
  - `95f0a3e` — PANEL-02: чтение скиллов набора (`GET /api/sets/<id>/skills`
    и загрузчик) через один открытый `os.Root` после проверки вложенности,
    без повторного открытия пути (TOCTOU закрыт); невалидный `skills.dir`
    по-прежнему отвергается. Тесты: `TestSetSkillsDoesNotReopenCheckedPath`,
    `TestLoadSkillsRootThroughOpenRoot`.
  - `da54cba` — PANEL-05: `X-Forwarded-For` справа налево за доверенным
    пиром (loopback/`MCPRIG_TRUSTED_PROXIES`), доверенные адреса прокси
    пропускаются, первый недоверенный — клиент, пустая/целиком доверенная
    цепочка → `RemoteAddr`, у недоверенного пира заголовок игнорируется;
    тот же ключ у лимитов proxy-secret и входа; 10 ошибок → `429` с
    `Retry-After` только виновному, один клиент за общим прокси не
    блокирует других; прокси обязан перезаписывать/дописывать XFF и снимать
    клиентский `x-mcp-proxy-secret`. Тесты `panel05_xff_chain_test.go`.
  - `6640114` — MCP-06: обработчики `net/http/pprof` не регистрируются в
    `http.DefaultServeMux`; они доступны только на loopback-листенере
    `MCPRIG_PPROF`. Тест `TestPprofNotOnDefaultServeMux`.
  - `1deddfb` — SC-03/SC-04: provenance ассетов релиза
    (`actions/attest-build-provenance@v4.2.2` по SHA, `attestations: write`)
    и keyless cosign v3.1.7 для digest GHCR `slim`/`full`
    (`cosign-installer@v4.1.4` по SHA), fail-fast до публикации
    релиза/MCP; job `release` привязан к environment `release` (required
    reviewer, `can_admins_bypass=false`, политики `master` + `v*`);
    preflight `scripts/release.sh` read-only через `gh api` проверяет
    environment/ревьюера/bypass/политики и активный tag ruleset `v*`
    (`protect release tags`) — в `--dry-run` WARN/rc0, боевой FAIL до
    ветки/тега/пушей. Тесты `scripts/tests/attestations-test.sh`,
    `scripts/tests/release-preflight-test.sh` в `scripts/gate.sh`.
  - `86bb16d` — UI M4/L10: меню тем/палитр строится из единого источника
    `window.MCPRIG_THEMES` (в `index.html` только пустой контейнер);
    фильтры статистики в query URL (`s-set`, `s-server`, `s-tool`,
    `s-client`; `s-set=all`), период в hash `#/stats/<period>`,
    reload/back/forward/reset восстанавливают, старые ключи
    `mcprig.stats.*` в localStorage удаляются. Тесты
    `web/ui_audit_behavior_test.go`, `web/ui_audit_markup_test.go`.
  - `7fa1cfa` — arbiter minor: preflight `scripts/release.sh` требует,
    чтобы активный tag ruleset покрывал creation, update и deletion, а не
    только наличие правил; негативный тест частичного ruleset в
    `scripts/tests/release-preflight-test.sh`; актуализация CURRENT-GOAL.
- **Ревью:** независимое ревью arbiter — PASS, 0 блокеров, 2 minor
  (оба закрыты в `7fa1cfa`).
- **Документация/CHANGELOG:** EN+RU синхронизированы (`docs/en|ru/panel.md`,
  `cli.md`, `dev/release.md`, `versioning.md`); `CHANGELOG.md`/
  `CHANGELOG.ru.md` `[Unreleased]` — 20 пунктов / 120 строк (симуляция
  `release-scope-check.sh --prev-tag v0.9.7 0.10.0` — PASS MINOR, rc0);
  решение — [0015](decisions/0015-audit-0.10.0.md), чекпоинт —
  [C15](checkpoints/C15-audit-0.10.0.md).
- **Остатки, требующие владельца (не имитируются):** SC-03 — Gitea-реестр
  (`.gitea/workflows/images.yml`) без keyless-подписи/аттестации (нужен
  ключ или решение по OIDC) и git-теги аннотированные, но без GPG/SSH-подписи
  (нужен ключ и политика); SC-04 — Gitea branch/tag protection не проверен
  (API 403) и не настроен, ужесточение `protect release tags` против обхода
  админом — опционально; Docker Hub mirror без подписи (опционально);
  `apk`-пакеты в `Dockerfile` не запинены по версии (граница — digest
  базового образа). GitHub keyless-подпись/аттестация и GitHub environment
  сделаны в этой фазе.
- **Состояние релиза:** 0.10.0 не выпущен: версия в файлах не поднималась,
  тега `v0.10.0` и GitHub release нет. Выпуск — после приёмки Гермеса и
  явного слова владельца (`scripts/release.sh 0.10.0`).

## Цель этапа

Довести аудит 0.10.0 до готового к выпуску состояния: закрыть 7 долгов фазы
(PANEL-02, PANEL-05, MCP-06, SC-03, SC-04, UI M4, UI L10), синхронизировать
EN/RU документацию и CHANGELOG `[Unreleased]` (20/120, MINOR), оформить
HDAE-записи [0015](decisions/0015-audit-0.10.0.md) и
[C15](checkpoints/C15-audit-0.10.0.md); релиз 0.10.0 — только после приёмки
Гермеса и решения владельца.

## Ворота

```bash
bash scripts/docs-check.sh
bash scripts/tests/docs-check-test.sh
bash scripts/tests/release-scope-check-test.sh
# симуляция объёма 0.10.0: замена [Unreleased] на [0.10.0] в копии
bash scripts/release-scope-check.sh --prev-tag v0.9.7 --root <копия> 0.10.0
bash scripts/gate.sh
bash scripts/gate.sh --full
```

Фактический прогон фазы: `docs-check.sh` — rc=0 (ссылки, запрещённые пути,
сироты, паритет языков, заголовки, объёмы, anchors 35, TestDocs); симуляция
`release-scope-check.sh --prev-tag v0.9.7 0.10.0` — PASS, rc=0
(`CHANGELOG.md`/`CHANGELOG.ru.md`: 20 items / 120 lines, MINOR).
На head `7fa1cfa` — `bash scripts/gate.sh --full` rc=0, `GATE OK (full)`
(лог `logs/gate-full.log` (каталог фазы), 405 строк; gofmt/build/
vet, `go test -race -p 1`, soak, sandbox-e2e, приёмка панели
`panel.cjs`+`gui-phase4.cjs`, contract-e2e `E2E_AUTH=1`, deploy-matrix,
docker build + smoke slim/full `IMAGE SMOKE OK`). CI PR #143 — финальный
прогон на итоговом head (на `7fa1cfa`: 15/16 pass, `macos` отменён по
GitHub capacity; см. PR #143).

## Факты на текущий момент

- **Ветки/PR:** `dev` — `396e167` (merge PR #140), `master` — `1775863`
  (merge PR #141, не тронут); ветка фазы — `fix/audit-debts` от `396e167`
  с коммитами `95f0a3e`, `da54cba`, `6640114`, `1deddfb`, `86bb16d`,
  `5c0d1ea` (docs/HDAE), `1c85949` (codemap), `7fa1cfa` (arbiter minor;
  плюс docs-коммит HDAE). PR
  [#143](https://github.com/akrhin/mcprig/pull/143) открыт, не смержен.
- **Ревью/ворота:** независимое ревью arbiter — PASS, 0 блокеров, 2 minor
  (закрыты в `7fa1cfa`); `bash scripts/gate.sh --full` на `7fa1cfa` —
  rc=0, `GATE OK (full)`.
- **Релиз:** 0.10.0 не выпущен (тег/релиз отсутствуют, версия не поднята);
  ждёт приёмки Гермеса и слова владельца. Предыдущий релиз — `0.9.7`
  (`v0.9.7`, `34869cf`).
- **Открытые:** dependabot PR
  [#127](https://github.com/akrhin/mcprig/pull/127) и
  [#128](https://github.com/akrhin/mcprig/pull/128), а также
  [#142](https://github.com/akrhin/mcprig/pull/142) (`docs/diagrams-refresh`,
  открыт вне фазы), а также PR фазы
  [#143](https://github.com/akrhin/mcprig/pull/143)
  (`fix/audit-debts` → `dev`, открыт, не смержен).
- **Остатки владельцу:** Gitea registry images без keyless-подписи/
  аттестации (ключ/OIDC), git-теги без GPG/SSH-подписи (ключ/политика),
  Gitea branch/tag protection не проверен/не настроен (API 403), обход
  `protect release tags` админом можно ужесточить, Docker Hub mirror без
  подписи (опционально), `apk`-пакеты в `Dockerfile` не запинены по версии
  (граница — digest базового образа).

## Приёмка

Текущая фаза ждёт приёмки Гермеса; 0.10.0 не выпущен. Свидетельства
fail-before/pass-after и новые тесты — в [C15](checkpoints/C15-audit-0.10.0.md);
решение фазы — [0015](decisions/0015-audit-0.10.0.md). PR
[#143](https://github.com/akrhin/mcprig/pull/143) открыт; независимое ревью
arbiter — PASS (0 блокеров, 2 minor закрыты в `7fa1cfa`);
`bash scripts/gate.sh --full` на `7fa1cfa` — rc=0, `GATE OK (full)` (лог
`logs/gate-full.log` (каталог фазы), 405 строк). CI PR #143 —
финальный прогон на итоговом head (см. PR #143).

Предыдущие приёмки и выпуски:
- фаза 7 и релиз 0.9.6 — [0009](decisions/0009-phase-7-acceptance.md)–
  [0014](decisions/0014-release-0.9.6.md) и
  [C9](checkpoints/C9-phase-7-acceptance.md)–
  [C14](checkpoints/C14-release-0.9.6.md), включая промт
  [C9-hermes-acceptance-prompt.md](checkpoints/C9-hermes-acceptance-prompt.md);
- фазы 0–6 — [0001](decisions/0001-phase-0-gates.md)–
  [0008](decisions/0008-phase-6-docs-lean.md),
  [C1](checkpoints/C1-phase-0-gates.md)–
  [C8](checkpoints/C8-phase-6-docs-lean.md).

## Не-цели

- Выпуск 0.10.0 без приёмки Гермеса и явного слова владельца; подъём версии,
  тег, GitHub release и публикация образов в этой фазе не выполняются.
- Подпись/аттестация Gitea-реестра, GPG/SSH-подпись git-тегов, подпись
  Docker Hub mirror и пиннинг `apk`-пакетов в `Dockerfile` — решения
  владельца, не имитируются; Gitea branch/tag protection не проверялся
  (API 403) и не настраивался.
- Переписывание замороженных секций changelog (0.9.7 и старше) и старых
  HDAE-записей; выдумывание номеров CI-прогонов и дат — только
  зафиксированные факты.

## Открытые

- PR [#143](https://github.com/akrhin/mcprig/pull/143) (`fix/audit-debts` →
  `dev`, открыт, не смержен) — CI-прогон на итоговом head и приёмка
  Гермеса впереди.
- Остатки владельца по SC-03/SC-04: Gitea keyless/аттестация, git-теги
  GPG/SSH, Gitea branch/tag protection, опциональное ужесточение bypass
  `protect release tags`, Docker Hub mirror подпись, `apk`-версии.
- 0.10.0 не выпущен: выпуск по слову владельца после приёмки.
- Открытые PR: #143 (фаза), dependabot #127, #128; #142
  (`docs/diagrams-refresh`, вне фазы); открытых issue нет.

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
  долгов `fix/audit-debts` — см. [0015](decisions/0015-audit-0.10.0.md),
  [C15](checkpoints/C15-audit-0.10.0.md).

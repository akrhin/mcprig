# Текущий этап

**Статус (2026-12-31):** идёт P6 Round 6 (R6) — исправления по ревью R5
(`arbiter`/`paladin`) на `3e06974`; ветка
`fix/gpt-audit-code-findings-516ac733` (PR #165 в `dev`, база `516ac733`),
правки R6 готовятся в рабочем дереве поверх проверенного `3e06974`,
коммит/push/обновление PR и полный `gate.sh` (gate7) — за оркестратором.
R5 (`3e06974`) принят proctor PASS, `arbiter`/`paladin` дали CHANGES
REQUIRED; R6 закрывает их пункты (см. ниже). `master` и теги не трогаются;
подъём версии и следующий релиз — только по явному слову владельца.

## Факты на 2026-12-31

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
- **R6 в работе (поверх `3e06974`, не закоммичено):** гонка отзыва ключа со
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
  `gate.sh` R6 (gate7) ещё не прогнан.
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
  под `## [Unreleased]` (29 пунктов, 5/8/16, EN/RU паритет; R6 вошёл в те же
  пункты), `docs/CURRENT-GOAL.md`, ADR
  [0020](decisions/0020-p6-r4-rework.md) и codemap-карты; R6 синхронизирован
  в `docs/en|ru/cli.md`, `meta-tools.md`, `openspec/specs/mcp-proxy`
  (B2 смешанный спил + маскировка) и `panel-api` (общий бюджет reload),
  `.slim/codemap.json` хранит относительный `root: "."`.
- **Одобренные решения владельца (2026-12-26):** из
  [0018](decisions/0018-agent-audit-2026-12-26.md) и
  [0019](decisions/0019-gpt-audit-516ac733.md); новые спорные места R4
  решены в [0020](decisions/0020-p6-r4-rework.md). Выпуск — по явному слову
  владельца.
- **Ревью и ворота:** R6 требует полный `gate.sh` (gate7), ревью R6 и CI;
  R4 требует `gofmt`/`go vet`/Windows compile, targeted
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

- Коммит/push R6 в `gh`, обновление PR #165, полный `gate.sh` (gate7),
  ревью R6 и CI — за оркестратором и lead.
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

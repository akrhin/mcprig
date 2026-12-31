# Текущий этап

**Статус (2026-12-31):** идёт фаза P6 — исправление подтверждённых находок
GPT-аудитов кода и UI на ревизии `516ac733` в ветке
`fix/gpt-audit-code-findings-516ac733` от `gh/dev` `516ac73` (P1–P5 уже
влиты в `dev`, последний PR — #164). `master` и теги не трогаются; подъём
версии и следующий релиз — только по явному слову владельца.

## Факты на 2026-12-31

- **Релиз:** последний тег и релиз — `v0.10.0` (PR #153, влит в `master`
  `7fb7b0b`); `server.json` и пины документации соответствуют `0.10.0`.
  Линия разработки — `0.10.x` в `dev`.
- **`dev`:** база P6 — `516ac733` (merge PR #164, после P1–P5: бюджет
  `timeoutMs`, preflight и FastMCP-усечение, поисковый кэш `searchCat` и
  RU-синонимы, пагинация `browse`/`probe`, синхронный reload скиллов,
  описания мета-тулов по TDQS, встроенный скилл, ADR [0018](decisions/0018-agent-audit-2026-12-26.md)).
- **Фаза P6 в работе:** ветка `fix/gpt-audit-code-findings-516ac733` от
  `516ac73`; три GPT-аудита кода на ревизии `516ac733` плюс CLI/doctor и
  UI-аудит. Исправлены и покрыты регрессионными тестами и мутациями
  H1–H6 (гонка удаления/повторного создания id набора, потеря raw при
  битом day-файле, устаревший `docs` dense-поиска после кэша с диска,
  целые >2^53, неограниченный межпроцессный замок, потерянный таймаут
  чтения тела HTTP-ответа), M1–M12, TDQS-фраза `search_tools`, размер
  промежуточных массивов FastMCP, конфликт файл↔каталог ресурсов скилла
  и id набора `all`, спорные 4.1–4.4 (4.1 — документированный контракт
  TTL, 4.2 — коммит `servers.json` как точка линеаризации reload, 4.3 —
  чистка просроченных снимков `searchCat`, 4.4 — точное ограничение
  `patternProperties` в preflight), десять находок UI-аудита и семь
  подтверждённых находок CLI/doctor плюс `_meta.timeoutMs` на таймауте.
  Решение этапа — [0019](decisions/0019-gpt-audit-516ac733.md).
- **Документация и контракты:** синхронизированы `docs/en|ru/panel.md`,
  `docs/en|ru/cli.md`, `docs/en|ru/skills.md`,
  `docs/en|ru/meta-tools.md`, OpenSpec-спеки (`statistics-history`,
  `panel-api`, `panel-control-plane`, `panel-auth`, `cli-contract`,
  `skills-extension`, `mcp-proxy`, `manager-lifecycle`,
  `search-pipeline`), `CHANGELOG.md`/`CHANGELOG.ru.md` под
  `## [Unreleased]` (29 пунктов, EN/RU паритет), `docs/CURRENT-GOAL.md`,
  ADR [0019](decisions/0019-gpt-audit-516ac733.md) и codemap-карты.
- **Одобренные решения владельца (2026-12-26, из 0018):** `q-f04` A,
  `q-quar-text` A, `q-docs-stage` A, `F-05` A, `q-host-warm`,
  `q-host-crg`, `q-socraticode-mcprig`, `q-playwright-quar`,
  `q-final-install`; новые спорные места P6 решены в
  [0019](decisions/0019-gpt-audit-516ac733.md).
- **Ревью и ворота:** P1–P5 прошли ворота и ревью перед мержем в `dev`;
  P6 — `gate.sh`, `docs-check.sh` (rc=0), `docs-check-test.sh` (PASS),
  `openspec validate --all` (20/0), `--strict` без новых предупреждений
  относительно baseline `516ac733`, `node scripts/codemap.mjs changes`
  (`No changes detected.`), независимые ревью `arbiter`/`proctor`/`paladin`
  и CI до мержа PR в `dev`.
- **Остатки владельцу:** финальная приёмка и установка по решениям
  `q-host-warm`, `q-host-crg`, `q-socraticode-mcprig`, `q-playwright-quar`,
  `q-final-install`; `master`/теги не трогаются.

## Цель этапа

Закрыть находки GPT-аудитов кода и UI на ревизии `516ac733`: исправить
подтверждённые дефекты с регрессионными тестами и мутациями, синхронизировать
доки, OpenSpec, CHANGELOG и ADR [0019](decisions/0019-gpt-audit-516ac733.md),
пройти ворота, ревью и CI и влиться в `dev`; после этого — финальная приёмка
и установка одобренной сборки на хост по решениям владельца.

## Ворота

```bash
bash scripts/gate.sh
bash scripts/docs-check.sh
bash scripts/tests/docs-check-test.sh
openspec validate --all
openspec validate --all --strict
node scripts/codemap.mjs changes --root .
git diff --check
```

На P1–P5 полный `gate.sh` пройден на каждом PR до мержа в `dev`. На P6
прогоняются `gate.sh` (и `--full`, если нужно), `scripts/docs-check.sh`
(rc=0), `scripts/tests/docs-check-test.sh` (PASS), `openspec validate --all`
(20 passed, 0 failed), `--strict` без новых предупреждений относительно
baseline `516ac733`, `node scripts/codemap.mjs changes --root .`
(`No changes detected.`), `git diff --check`; мутационная проверка red→green
по H1–H6, ключевым M и дополнениям.

## Приёмка

P1–P5 приняты мержем в `dev` после ворот и ревью; P6 принимается
независимыми ревью и CI, затем мержем в `dev` (PR в `dev` — за
оркестратором). Финальная приёмка и установка на хост — по одобренным
решениям владельца (`q-final-install` и др.). Решение этапа —
[0019](decisions/0019-gpt-audit-516ac733.md).

Предыдущие приёмки и выпуски:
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
  владельца; отчёты GPT-аудитов вне репозитория не коммитятся.
- Переписывать опубликованные секции CHANGELOG (`0.10.0` и старше) и старые
  HDAE-записи; выдумывать номера CI-прогонов и даты — только зафиксированные
  факты.
- Тащить в P6 не входящие в аудит рефакторинги или новые зависимости; H5 не
  мигрирует `internal/mcpserver/skills_quarantine.go` дальше
  `defaultLockWait` 10 с.

## Открытые

- PR P6 (`fix/gpt-audit-code-findings-516ac733` → `dev`): коммит, push в
  `gh`, PR, ворота, независимые ревью, CI и мерж — за оркестратором и
  lead.
- Финальная приёмка и установка на хост по решениям владельца:
  `q-host-warm` (выключить таймер `mcprig-warm@main.timer`),
  `q-host-crg` (`CRG_READ_ONLY=1` с проверкой и откатом),
  `q-socraticode-mcprig` (индексация и проверка поиска),
  `q-playwright-quar` (diff схем перед одобрением),
  `q-final-install` (сборка из `gh/dev`, бэкап, установка, живая приёмка,
  обновление внешних скиллов).
- Остатки владельца: SC-03 (Gitea-образы, git-теги, Docker Hub mirror),
  SC-04 (Gitea protection), `apk`-версии, bypass админа tag ruleset.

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
- GPT-аудиты кода на `516ac733` и фаза P6 — см.
  [0019](decisions/0019-gpt-audit-516ac733.md).

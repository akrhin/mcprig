# Текущий этап

**Статус (2026-12-30):** идёт этап доработки по аудитам 2026-12-26 на
линии `0.10.x` / `dev`: релиз `0.10.0` уже выпущен ранее (`v0.10.0`), волна A
P1–P4 влита в `dev` (база `593d221`), волна B P5 (описания мета-тулов,
встроенный скилл, карантинный текст, чистка, доки, спеки, CHANGELOG) готовится
в ветке `fix/meta-docs-skill-and-cleanup` с PR в `dev`. `master` и теги не
трогаются; подъём версии и следующий релиз — только по явному слову владельца.

## Факты на 2026-12-30

- **Релиз:** последний тег и релиз — `v0.10.0` (PR #153, влит в `master`
  `7fb7b0b`); `server.json` и пины документации соответствуют `0.10.0`.
  Линия разработки — `0.10.x` в `dev`.
- **`dev`:** база волны B — `593d221` (merge PR #162, `F-01` + `F-03`);
  перед ним влиты PR #160 (`F-04` + `F-02` + `F-10`), PR #161 (панель:
  пагинация browse/probe, TTL-уборка, синхронный reload скиллов) и PR #163
  (поиск: кэш каталога и BM25, бюджет сбора, RU-синонимы, `changed`).
- **Волна A (P1–P4) в `dev`:** единый бюджет `timeoutMs` на
  подготовку+слот+вызов и учёт локальных отказов в `raw`/`Stats` (PR #162);
  preflight `additionalProperties: false`/опечатки и структурное усечение
  FastMCP-обёрток, `_meta["mcprig/tool-out"]` (PR #160); поисковый кэш
  `searchCat` на 15 мин, холодный бюджет 4 с, `pending_servers`/
  `index_complete`, RU-синонимы, `changed: true` (PR #163); панель —
  пагинация `nextCursor` до 20 страниц, `shortCursor`, TTL-уборка browse,
  синхронный reload скиллов с `reloadError` и exit `1` в CLI, устойчивость
  `tool-out` (PR #161).
- **Волна B (P5) в работе:** ветка `fix/meta-docs-skill-and-cleanup` от
  `593d221`: описания и `inputSchema` 10 мета-тулов по TDQS v1.3 (точные
  формы возврата в Code Mode `execute` против сырого MCP, JS-парсер
  `parseMcpCatch`/`unwrapMcpOk`, честный `maxBytes`), `changed: true` в
  `describe_commands`, карантинный текст MCP без команды `mcprig approve`
  (`q-quar-text` A; панель/CLI не меняются), встроенный скилл
  `mcprig-usage`, ошибка `read_resource` `skill://` с лишним `server`,
  очистка внутренних `local_path`/`ref` при неудачном restore вложенного
  среза, `trimPartialSecretSuffix` для секретов 4–7 байт, бюджет синхронного
  reload скиллов 10 с с добором готового результата, скраб курсора до
  `shortCursor`, удаление мёртвого `skillReloader`/debouncer'а; плюс
  синхронизация `docs/en|ru/*`, `CHANGELOG*`, OpenSpec-спек и ADR
  [0018](decisions/0018-agent-audit-2026-12-26.md).
- **Одобренные решения владельца (2026-12-26):** `q-f04` A (preflight
  неизвестных ключей и опечаток), `q-quar-text` A (карантинный текст без
  команды), `q-docs-stage` A (обновление этого файла, аудиты не трогать),
  `F-05` A (сниппеты разбора без смены форм ответа), `q-host-warm`,
  `q-host-crg`, `q-socraticode-mcprig`, `q-playwright-quar`,
  `q-final-install` — см.
  [0018](decisions/0018-agent-audit-2026-12-26.md).
- **Ревью и ворота:** P1–P4 прошли ворота и ревью перед мержем в `dev`;
  P5 — полный `gate.sh`, `docs-check.sh`, `openspec validate --all`
  (20/0), независимые ревью `arbiter`/`proctor`/`paladin` и CI до мержа PR
  в `dev`.
- **Остатки владельцу:** финальная приёмка и установка по одобренным
  решениям (`q-host-warm`, `q-host-crg`, `q-socraticode-mcprig`,
  `q-playwright-quar`, `q-final-install`); `master`/теги не трогаются.

## Цель этапа

Закрыть аудит агентских дефектов 2026-12-26: волна A (P1–P4) влита в `dev`,
волна B (P5) доводит описания/скилл/чистку/доки, синхронизирует OpenSpec,
CHANGELOG и ADR [0018](decisions/0018-agent-audit-2026-12-26.md), проходит
ревью и CI и вливается в `dev`; после этого — финальная приёмка и установка
одобренной сборки на хост по решениям владельца.

## Ворота

```bash
bash scripts/gate.sh
bash scripts/docs-check.sh
openspec validate --all
node scripts/codemap.mjs changes --root .
git diff --check
```

На P1–P4 полный `gate.sh` пройден на каждом PR до мержа в `dev`. На P5
прогоняются `gate.sh`, `scripts/docs-check.sh` (rc=0),
`scripts/tests/docs-check-test.sh` (PASS), `openspec validate --all`
(20 passed, 0 failed), `--strict` без новых предупреждений относительно
baseline, `git diff --check` и `node scripts/codemap.mjs changes`.

## Приёмка

Волна A (P1–P4) принята мержем в `dev` после ворот и ревью; волна B (P5)
принимается независимыми ревью и CI, затем мержем в `dev`. Финальная
приёмка и установка на хост — по одобренным решениям владельца
(`q-final-install` и др.). Решение этапа —
[0018](decisions/0018-agent-audit-2026-12-26.md).

Предыдущие приёмки и выпуски:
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
  владельца.
- Переписывать опубликованные секции CHANGELOG (`0.10.0` и старше) и старые
  HDAE-записи; выдумывать номера CI-прогонов и даты — только зафиксированные
  факты.

## Открытые

- PR P5 (`fix/meta-docs-skill-and-cleanup` → `dev`): ворота, независимые
  ревью, CI и мерж.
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
- Аудит 2026-12-26 и волны A/B (P1–P5) — см.
  [0018](decisions/0018-agent-audit-2026-12-26.md).

# Текущий этап

**Статус:** фаза 2 плана исправления аудита 2026-12-15 завершена; финальные
ворота зелёные (2026-12-16) — см.
[checkpoints/C3-phase-2-integrity.md](checkpoints/C3-phase-2-integrity.md),
решения — в [decisions/0003-phase-2-integrity.md](decisions/0003-phase-2-integrity.md).
Ветка `openchamber/phase-2-integrity` (база `dev` `00026ca`) закоммичена, PR в
`dev` открывается; тег и релиз не выпускаются. PR/мерж/релиз и уборка worktree
после мержа — за lead.

**Дата:** 2026-12-15 (финальные ворота — 2026-12-16)

## Цель этапа

Закрыть находки фазы 2 — целостность и молчаливые отказы: частичное удаление
набора с bearer-ключом, молчаливое усечение каталога на 20 страницах
`tools/list`, девятая сессия осмотра при 8 занятых, skill-мутация после
удаления набора, `null` в `oauth.json`, кэширование отмены клиента health-пробой,
ошибки истории статистики (`/api/stats`, `/api/calls`), классификацию ошибок
`/api/env` (400 против 500, partial, durability), сегменты и суточный бюджет
сырого журнала, ошибки закрытия/ретенции/логов, `IsError` панельных
клиентов, `_meta.chainError` вложенных наборов, `mcprig status`/`logs`,
причину ack reload, очистку клиентских ошибок от путей и секретов и
committed-durability. Решения и границы этапа —
[decisions/0003-phase-2-integrity.md](decisions/0003-phase-2-integrity.md).

## Ворота

```bash
go test ./... -race -count=1 -p 1          # полный набор с гонками; -p 1 обязателен
go test ./... -run '^TestPhase2' -race -count=1 -p 1
make ci                                    # lint + secrets + gate
bash scripts/gate.sh --full                # + sandbox-e2e и приёмка панели
bash scripts/docs-check.sh                 # ссылки, пути, сироты, паритет, anchors, TestDocs
openspec validate --all                    # спецификации
git status --porcelain                     # чисто после коммита (проверяет lead)
```

Финальные ворота зелёные на финальном дереве (2026-12-16):
`go test ./... -race -count=1 -p 1` — exit 0 (e2e 119.4s, manager 132.2s,
mcpserver 72.4s, stats 5.6s, все пакеты ok); `make ci` — exit 0
(golangci-lint 0 issues, gitleaks 996 commits / no leaks, `GATE OK`,
version-pins PASS, `CI LOCAL OK`); `bash scripts/gate.sh --full` — exit 0
(sandbox-e2e 14/14, приёмка панели 40/0/0, deploy-matrix 23/0,
`GATE OK (full)`); `bash scripts/docs-check.sh` — exit 0; `openspec validate
--all` — 20 passed, 0 failed. Подробности — в
[checkpoints/C3-phase-2-integrity.md](checkpoints/C3-phase-2-integrity.md).

## Не-цели

Новые фичи и изменение контракта; платформенный слой Windows и macOS — фаза 3;
рефакторинг вне найденных дефектов; тег и публикация релиза в этой фазе не
выпускаются.

## Приёмка

Каждая полоса (2a — manager/atomicfile/CLI/downstream/registry, 2b —
mcpserver/config/oauth, 2c — browse/skills/stats history, ревью-итерации
раундов 3–5) — с регрессионным тестом и mutation evidence; ревью — не автором
изменения: arbiter round-3/4 merge-ready, paladin round-2 security ok (LOW по
путям закрыт в раунде 4), proctor round-2 GOOD (109 `TestPhase2`). Итог фазы 2
— [checkpoints/C3-phase-2-integrity.md](checkpoints/C3-phase-2-integrity.md);
документация EN/RU, `CHANGELOG.md`/`CHANGELOG.ru.md` и спецификации
`openspec/specs` обновлены.

## Открытые

- PR в `dev`, мерж, тег и релиз — за lead; тег и релиз не выпускались.
- Worktree `openchamber/phase-2-integrity` после мержа убирает lead.
- Свидетельства мутаций — `evidence-2a.md`, `evidence-2b.md`, `evidence-2c.md`
  во внешнем каталоге свидетельств фазы (вне репозитория); раунд 4 закрыт
  кодом и тестами, отдельный evidence-файл — на стороне lead.

# Текущий этап

**Статус:** v0.9.0 выпущен (`git describe` → `v0.9.0-11-gbe45e1e`), идёт 0.9.x
**Дата:** 2026-12-03

## Цель этапа

Закоммитить ворота (`scripts/gate.sh`) и аудит 0.9.0; закрыть process-should
из аудита §7.

## Ворота

```bash
bash scripts/gate.sh          # gofmt, build, vet, race -p 1, docs-check
bash scripts/gate.sh --full   # + sandbox-e2e и приёмка панели (9130–9189)
```

## Не-цели

Новые фичи; изменение контракта; релиз без слова владельца.

## Приёмка

`gate.sh` зелёный на чистом клоне; `docs-check` зелёный.

## Открытые

- `dependency-review` в required — решение владельца.

# C14 — Выпуск релиза 0.9.6

- **Дата:** 2026-12-18
- **Этап:** выпуск релиза 0.9.6: подготовка `master`, релизная ветка и
  тег, публикация, образы GHCR/Gitea, закрытие CodeQL #173, установка
  релиза на хост.
- **Статус:** релиз 0.9.6 выпущен: `master`
  `f6fb846128807f0d5aa2759615fdeac4bdff6819`, аннотированный тег `v0.9.6`
  (объект `d84db1e118080765ddf2202ed25c1b00ed1abc91`), GitHub release
  https://github.com/akrhin/mcprig/releases/tag/v0.9.6 (published
  2026-12-18T19:45:03Z, не draft/prerelease), образы GHCR и Gitea,
  установлен на хост (`mcprig --version` → `0.9.6`, `mcprig doctor` —
  `итог: 0 проблем`).
- **Провенанс:** решение о выпуске — `human-set` (владелец, 2026-12-18);
  факты выпуска, дайджесты и установка — вывод команд и API
  (`fixed-by-test`).
- **Ссылки:** решение — [0014](../decisions/0014-release-0.9.6.md);
  предыдущее — [0013](../decisions/0013-phase-7-kimi-fixes-2.md),
  [C13](C13-phase-7-kimi-fixes-2.md).

## Подготовка

- `dev` после фазы 7: PR #120 (`db91971`, docs-синхронизация PR #119) и
  PR #122 (`4113b51`, merge `6b177ac`, CodeQL fix «не переполнять cap при
  наборе секретов») влиты; PR #121 (`dev` → `master`) — merge `9713f63`
  (родители `1c12531` и `6b177ac`).

## Релизная ветка и тег

- `bash scripts/release.sh 0.9.6 --no-push` — rc0 (390 с): ветка
  `release/0.9.6`, коммит
  `4c6831aadb2fa5e5ae9ebf2bc4b52a32693afea3` (`release: 0.9.6`), annotated
  tag `v0.9.6` (объект `d84db1e118080765ddf2202ed25c1b00ed1abc91`);
  `GATE OK`; `bash scripts/release-docs-check.sh v0.9.6` passed.

## Публикация и образы

- Ветка и тег запушены в `gh`; GitHub release run `50372952961` success.
- PR [#123](https://github.com/akrhin/mcprig/pull/123) (`release/0.9.6` →
  `master`) — 16/16 checks PASS, merged в `master` merge-коммитом
  `f6fb846128807f0d5aa2759615fdeac4bdff6819`; `master` и тег запушены в
  Gitea origin (`refs/heads/master` `f6fb846…`, `refs/tags/v0.9.6`
  `d84db1e1…`).
- GitHub release: https://github.com/akrhin/mcprig/releases/tag/v0.9.6 —
  published 2026-12-18T19:45:03Z, не draft/prerelease; ассеты:
  `checksums.txt`, `digests.txt`,
  `ghcr.io_akrhin_mcprig_0.9.6-full.cyclonedx.json`,
  `ghcr.io_akrhin_mcprig_0.9.6-slim.cyclonedx.json`,
  `mcprig_0.9.6_darwin_amd64.tar.gz`,
  `mcprig_0.9.6_darwin_arm64.tar.gz`,
  `mcprig_0.9.6_linux_amd64.tar.gz`,
  `mcprig_0.9.6_linux_arm64.tar.gz`.
- GHCR:
  `ghcr.io/akrhin/mcprig:0.9.6-slim@sha256:f926f0a23b0bd6e21fbf2c07b0f471ba7f18d1d95f4a2306a7b83f9f7e503f27`,
  `ghcr.io/akrhin/mcprig:0.9.6-full@sha256:dee8657a11e485721ffd63c2dec94707c41e87cf13e127fcc03619756b570f9b`,
  `ghcr.io/akrhin/mcprig:0.9.6@sha256:f926f0…`,
  `ghcr.io/akrhin/mcprig:latest@sha256:f926f0…`,
  `ghcr.io/akrhin/mcprig:latest-full@sha256:dee8657…`; GHCR versions:
  `0.9.6`/`0.9.6-slim`/`latest` (id `1798671897`) и
  `0.9.6-full`/`latest-full` (id `1798672420`).
- Gitea images workflow run `1937` (`release: 0.9.6`,
  `images.yml@refs/tags/v0.9.6`) — completed, conclusion success, 4m, job
  `4466` images completed.

## CodeQL

- Alert #173 закрыт: после обновления default-ветки `master` API open
  code-scanning alerts пуст.

## Установка на хост

- `mcprig_0.9.6_linux_amd64.tar.gz` скачан с GitHub release; checksum
  проверен по `checksums.txt` (`sha256sum -c -`) — ЦЕЛ.
- Бинарник sha256
  `850009c712728181c4d698e62b933219449bf4e5981de95a089c55b07be62295`,
  `mcprig --version` → `0.9.6`.
- Установлен атомарно (`mcprig.new` + `mv`) поверх кандидата
  `0.9.6-pre.7633118`; бэкап прежнего бинарника
  `~/.local/bin/mcprig.bak-pre-0.9.6-20261218` (sha256
  `46626ad81637fda16d510beedbc15577ba17b14d42c3d745c7b1b2b15c7c048a`).
- `systemctl --user restart mcprig.service` → active; `mcprig doctor`
  (версия 0.9.6) → `итог: 0 проблем` (main/ha слушают, ключи ок, bwrap ок,
  панель `127.0.0.1:9088` `/healthz` 200); `/healthz` панели →
  `{"sets":2,"status":"ok"}`.

## Доказательства

| Проверка | rc/статус | Evidence |
|---|---|---|
| `scripts/release.sh 0.9.6 --no-push` | rc0 (390 с) | ветка `release/0.9.6`, коммит `4c6831a…`, tag `v0.9.6` (`d84db1e1…`), `GATE OK`, `release-docs-check v0.9.6` passed |
| GitHub release run | success | run `50372952961` |
| PR #123 (`release/0.9.6` → `master`) | 16/16 PASS, MERGED | merge `f6fb846128807f0d5aa2759615fdeac4bdff6819` |
| push в Gitea origin | выполнено | `refs/heads/master` `f6fb846…`, `refs/tags/v0.9.6` `d84db1e1…` |
| GitHub release `v0.9.6` | published | `2026-12-18T19:45:03Z`, не draft/prerelease, 8 ассетов |
| GHCR образы | опубликованы | `slim`/`0.9.6`/`latest` `sha256:f926f0a2…`, `full`/`latest-full` `sha256:dee8657a…`; ids `1798671897`, `1798672420` |
| Gitea images workflow | completed, success | run `1937`, `images.yml@refs/tags/v0.9.6`, 4m, job `4466` |
| CodeQL alert #173 | закрыт | open code-scanning alerts пуст после обновления `master` |
| установка релиза | rc0 | checksum OK, sha256 `850009c7…`, `mcprig --version` → `0.9.6`, `mcprig doctor` → `итог: 0 проблем`, `/healthz` → `{"sets":2,"status":"ok"}` |
| push CI `9713f63` | fail (инфра) | run `50371569732`, `docker`: `proxy.golang.org` `stream error: stream ID 129; INTERNAL_ERROR` на `go mod download`, не код |

## Не проверено / открытое

- Push-прогон CI на `f6fb846` на момент фиксации шёл — исход не
  зафиксирован.
- Реальный обмен OAuth/Keycloak, полный ручной GUI-обход, рыночный soak
  60 с — не проверялись.
- Повторная приёмка Kimi этап 2 не проводилась по решению владельца
  2026-12-18 19:36.

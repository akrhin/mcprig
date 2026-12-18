# 0014 — Релиз 0.9.6

- **Дата:** 2026-12-18
- **Статус:** релиз 0.9.6 выпущен: `master`
  `f6fb846128807f0d5aa2759615fdeac4bdff6819`, аннотированный тег `v0.9.6`
  (объект `d84db1e118080765ddf2202ed25c1b00ed1abc91`), GitHub release
  https://github.com/akrhin/mcprig/releases/tag/v0.9.6 (published
  2026-12-18T19:45:03Z), образы GHCR и Gitea, релиз установлен на хост
  (sha256 `850009c712728181c4d698e62b933219449bf4e5981de95a089c55b07be62295`,
  `mcprig doctor` — `итог: 0 проблем`).
- **Провенанс:** решение готовить и выпускать релиз — `human-set`
  (владелец, 2026-12-18); версия, коммиты, дайджесты и установка —
  `fixed-by-test` / вывод `scripts/release.sh`, GitHub/GHCR/Gitea API и
  команд хоста.
- **Подготовка:** фаза 7 влита в `dev` (PR #112–#119), затем PR #120
  (`db91971`, docs-синхронизация PR #119) и PR #122 (`fix/codeql-alloc-overflow`
  → `dev`, head `4113b51`, merge `6b177ac`, CodeQL fix «не переполнять
  cap при наборе секретов») влиты в `dev`; PR #121 (`dev` → `master`) —
  merge `9713f63` (родители `1c12531` и `6b177ac`).
- **Релизная ветка и тег:** `bash scripts/release.sh 0.9.6 --no-push` —
  rc0 (390 с): ветка `release/0.9.6`, коммит
  `4c6831aadb2fa5e5ae9ebf2bc4b52a32693afea3` (`release: 0.9.6`) от
  `9713f63`, annotated tag `v0.9.6` (объект
  `d84db1e118080765ddf2202ed25c1b00ed1abc91`); `GATE OK`,
  `bash scripts/release-docs-check.sh v0.9.6` passed.
- **Публикация:** ветка и тег запушены в `gh`; GitHub release run
  `50372952961` — success; PR
  [#123](https://github.com/akrhin/mcprig/pull/123)
  (`release/0.9.6` → `master`) — 16/16 checks PASS, влит merge-коммитом
  `f6fb846128807f0d5aa2759615fdeac4bdff6819`; `master` и тег запушены в
  Gitea origin (`refs/heads/master` `f6fb846…`, `refs/tags/v0.9.6`
  `d84db1e1…`).
- **GitHub release:** https://github.com/akrhin/mcprig/releases/tag/v0.9.6
  — published 2026-12-18T19:45:03Z, не draft и не prerelease; 8 ассетов:
  `checksums.txt`, `digests.txt`,
  `ghcr.io_akrhin_mcprig_0.9.6-full.cyclonedx.json`,
  `ghcr.io_akrhin_mcprig_0.9.6-slim.cyclonedx.json`,
  `mcprig_0.9.6_darwin_amd64.tar.gz`,
  `mcprig_0.9.6_darwin_arm64.tar.gz`,
  `mcprig_0.9.6_linux_amd64.tar.gz`,
  `mcprig_0.9.6_linux_arm64.tar.gz`.
- **Образы GHCR:**
  `ghcr.io/akrhin/mcprig:0.9.6-slim@sha256:f926f0a23b0bd6e21fbf2c07b0f471ba7f18d1d95f4a2306a7b83f9f7e503f27`,
  `ghcr.io/akrhin/mcprig:0.9.6-full@sha256:dee8657a11e485721ffd63c2dec94707c41e87cf13e127fcc03619756b570f9b`,
  `ghcr.io/akrhin/mcprig:0.9.6@sha256:f926f0…`,
  `ghcr.io/akrhin/mcprig:latest@sha256:f926f0…`,
  `ghcr.io/akrhin/mcprig:latest-full@sha256:dee8657…`; GHCR versions:
  теги `0.9.6`, `0.9.6-slim`, `latest` (id `1798671897`) и `0.9.6-full`,
  `latest-full` (id `1798672420`).
- **Gitea images:** workflow run `1937` (`release: 0.9.6`,
  `images.yml@refs/tags/v0.9.6`) — completed, conclusion success, 4m, job
  `4466` images completed.
- **CodeQL:** alert #173 закрыт — после обновления default-ветки `master`
  API open code-scanning alerts пуст.
- **Установка на хост:** `mcprig_0.9.6_linux_amd64.tar.gz` скачан с
  GitHub release; checksum проверен по `checksums.txt`
  (`sha256sum -c -`) — ЦЕЛ; бинарник sha256
  `850009c712728181c4d698e62b933219449bf4e5981de95a089c55b07be62295`,
  `mcprig --version` → `0.9.6`; атомарная установка (`mcprig.new` + `mv`)
  поверх кандидата `0.9.6-pre.7633118`; бэкап прежнего бинарника
  `~/.local/bin/mcprig.bak-pre-0.9.6-20261218` (sha256
  `46626ad81637fda16d510beedbc15577ba17b14d42c3d745c7b1b2b15c7c048a`);
  `systemctl --user restart mcprig.service` → active; `mcprig doctor`
  (версия 0.9.6) → `итог: 0 проблем` (main/ha слушают, ключи ок, bwrap ок,
  панель `127.0.0.1:9088` `/healthz` 200); `/healthz` панели →
  `{"sets":2,"status":"ok"}`.
- **CI-примечание:** push-прогон CI на `master` `9713f63` (run
  `50371569732`) упал на `docker`-шаге из-за транзиентной ошибки
  `proxy.golang.org` (`stream error: stream ID 129; INTERNAL_ERROR` при
  `go mod download`) — не код; в PR #123 все checks, включая `docker`,
  success. Push-прогон на `f6fb846` на момент фиксации шёл; исход не
  зафиксирован.
- **Границы:** реальный обмен OAuth/Keycloak, полный ручной GUI-обход и
  рыночный soak 60 с не проверялись; повторная приёмка Kimi этап 2 не
  проводилась по решению владельца 2026-12-18 19:36.

## Ссылки

- Решение фазы 7: [0013](0013-phase-7-kimi-fixes-2.md),
  [C13](../checkpoints/C13-phase-7-kimi-fixes-2.md).
- Чекпоинт выпуска: [C14](../checkpoints/C14-release-0.9.6.md).

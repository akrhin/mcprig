# Текущий этап

**Статус:** этап «Фаза 7 — приёмка кандидата, закрытие долгов 0.9.5,
Docker-проверка, fuzz/soak и SEC-04»; ветка
`openchamber/phase-7-acceptance` от `dev` `b4a85c2`. `dev` содержит merge PR
[#111](https://github.com/akrhin/mcprig/pull/111) (фаза 6 влита; пункт «мерж
PR #111» закрыт). Код-коммиты фазы 7 — `8ff17db`
(`fix(phase-7): закрыть все долги, Docker-сборку и приёмку`) и `879e4e2`
(docs EN+RU/HDAE, фикс durability-теста: ready-handshake, единственный
`Wait`, SIGHUP через `signal.Notify`; удаление неиспользуемых CLI-обёрток
`runLogs`/`runStdio`; codemap; комментарий CI); документы — `d4ceb07` и
финальный docs-only коммит поверх него. PR
[#112](https://github.com/akrhin/mcprig/pull/112) ветки
`openchamber/phase-7-acceptance` → `dev` открыт (OPEN,
`mergeable=MERGEABLE`), не смержен; GitHub CI на `d4ceb07` — все 16
PR-проверок зелёные (12 jobs `ci.yml`, CodeQL `analyze (go)` +
`analyze (javascript-typescript)` + aggregate и `review`
(`dependency-review`); `macos` прошёл после rerun из-за инфраструктуры
GitHub, не из-за кода).
Ветка несёт правки fixer'ов фазы 7, документацию EN+RU, HDAE-записи
([0009](decisions/0009-phase-7-acceptance.md),
[C9](checkpoints/C9-phase-7-acceptance.md)) и
[промт Гермесу](checkpoints/C9-hermes-acceptance-prompt.md). Локальные
ворота на `879e4e2` зелёные (`gate.sh --full` ×3 rc0, `make ci` rc0,
docs-ворота, fuzz/soak smoke, Docker smoke); установленная сборка
`0.9.6-pre.879e4e2` собрана из `879e4e2` (sha256
`cd30b5da3d6ec0a70926ee6558c0000722576ef43822132c3697575976cc049c`, docs-only
коммиты бинарь не меняют), поставлена на хост с бэкапом и прошла
пользовательский сценарий. Ревью: arbiter — PASS (0 блокеров), paladin —
PASS статически (LOW закрыты), proctor — PASS (наблюдения записаны),
documenter-live — F1–F8 и R1–R3 закрыты, validator — PASS. **Ожидает:**
приёмка Гермесом — владелец передаёт промт после готовности кандидата;
после передачи — стоп до вердикта, PASS обязателен до релиза. Релиз не
выпускался: тег, публикация и `master` не трогаются; 0.9.5 выпущен
2026-12-12 (тег `v0.9.5` на `db4f74e`, `master` `1c12531`).

**Дата:** 2026-12-17

## Цель этапа

Закрыть фазу 7 плана исправления аудита 2026-12-15 и все долги 0.9.5,
подготовить кандидата к независимой приёмке Гермесом до релиза:

- релизная гигиена: `Keep a Changelog 1.1.0, SemVer` в шапке
  `CHANGELOG.md`/`CHANGELOG.ru.md`; `scripts/release-docs-check.sh` проверяет
  шапку и пины `deploy/README.md`; `scripts/lib/version-pins.sh` и
  `scripts/release.sh` поднимают `deploy/README.md` (девять файлов) и печатают
  дайджесты пяти тегов GHCR, включая плоский `X.Y.Z`; `release.yml` пишет
  `dist/digests.txt` и раздел дайджестов в заметках; `@sha256` override через
  `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL` в `deploy/README.md` и
  `docs/en|ru/install.md`; `scripts/tests/release-docs-check-test.sh` в
  `scripts/gate.sh`; долги `versioning.md` «Open since 0.9.5» закрыты;
- Docker-проверка: `scripts/image-smoke.sh` (сборка `slim`/`full` без
  публикации, `serve --version`, панель `/healthz`, `HEALTHCHECK` образа,
  `npx -y cowsay hi` для `full`, `--scan` добавляет Trivy, без `docker` —
  FAIL); встроен в `scripts/gate.sh --full`, CI job `docker` всегда на
  PR/push в `master`, `scripts/ci-local.sh ci-image`; база `slim` —
  `alpine:3.25`;
- C5/C6: `AddServer` отбрасывает маску `***`; `/login` — переключатели
  EN/RU и темы (`?theme=dark|light`, скрытые поля `lang`/`theme`), при
  proxy-only/`MCPRIG_AUTH=off` `404` с локализованной HTML-страницей-
  объяснением; `startAuth` ловит ошибку `POST …/authorize` и повторяет;
  `item.Error` скилла очищается scrub'ом; `EACCES` скилла → `409` (`нет
  доступа`); browse — `409` до upstream-сессии при всех занятых; `/api/*` —
  `Cache-Control: no-store`; `safelog.Value` в `fail()` и env-логах;
  `startStatus` выставляет `PrewarmOnContact` после `StartStatus`; CLI
  разбирает флаги один раз (`parseCommand` + `run*Config`); root-skip
  chmod-тесты заменены структурными сбоями; `sandbox-e2e` требует
  `--- PASS` (15 проверок), `contract-e2e` требует `--- PASS: TestContract`,
  `TestSandboxCallTimeout` ждёт 5 с; `gui-phase4.cjs` — 18 проверок (O3);
  `openspec/specs/panel-auth/spec.md` и `docs/en|ru/panel.md` обновлены;
- SEC-04 — решение владельца 2026-12-16 (`human-set`): предупреждение при
  `MCPRIG_PROXY_SECRET` короче 32 символов + лимитер 10/мин из фазы 1, старт
  не запрещать, код не менялся; warn-тест
  `TestPhase7ShortProxySecretWarnsAndStarts`; документация панели описывает
  предупреждение и правило прокси перезаписывать/срезать клиентский
  `x-mcp-proxy-secret`; секрет закрыт в
  [0002](decisions/0002-phase-1-security.md),
  [0008](decisions/0008-phase-6-docs-lean.md) и
  [C8](checkpoints/C8-phase-6-docs-lean.md);
- лимиты и наблюдаемость: `search_tools` под `rateLimit` (`mcprig/search_tools`);
  суточный бюджет `queries-*.jsonl` 64 MiB (`queryMaxDailyBytes`, dropped +
  Warn раз в день, счёт с файла на диске после рестарта);
  `docs/en|ru/configuration.md` обновлены;
- fuzz/soak: `FuzzConfigLoad`, `FuzzSearchQuery`, `FuzzOAuthStoreLoad`,
  `FuzzCallbackQuery` + сиды; `scripts/soak.sh`/`make soak` (порты
  21900–21999, метрики RSS/fd/threads/goroutines/файлов, пороги
  `SOAK_MAX_*`, JSON в `SOAK_OUT`, ненулевой код при провале; в обычный CI не
  входит); секция «Fuzz and soak»/«Фаззинг и soak» в
  `docs/en|ru/dev/development.md`;
- lean модели скиллов: алиасы `skillFrontmatter`/`skillResource` удалены,
  `skillEntry` использует `downstream.SkillFrontmatter`/
  `downstream.SkillResourceRef` напрямую; сигнатуры
  `namespaceSkill`/`diskManifest` сохранены, байты провода/`toollock` не
  менялись;
- HDAE: созданы [0009](decisions/0009-phase-7-acceptance.md) и
  [C9](checkpoints/C9-phase-7-acceptance.md), создан
  [промт Гермесу](checkpoints/C9-hermes-acceptance-prompt.md), обновлены
  записи SEC-04 в 0002/0008/C8 и `CHANGELOG.md`/`CHANGELOG.ru.md` под
  `## [Unreleased]`.

Владелец требует **до релиза** независимую проверку всего кандидата Гермесом
по полному самодостаточному промту
[C9-hermes-acceptance-prompt.md](checkpoints/C9-hermes-acceptance-prompt.md)
(ветка/кандидат/PR, обязательные субагенты, установленная сборка на хосте с
бэкапом и `systemctl --user restart mcprig.service`, панель/GUI EN/RU, наборы,
ключи, MCP-тулы, OAuth/TLS callback/refresh на живом стенде или явная пометка
недоступного, Docker slim/full + smoke, CI все 16 checks включая
`macos`/`windows`/CodeQL, полные ворота 3× `gate.sh --full`, `contract-e2e`
`E2E_AUTH=1`, `sandbox-e2e` 15 PASS, deploy-matrix, `make ci`, docs-check/
release-docs-check/version-pins/openspec/codemap, паритет EN/RU,
security/threat, регрессии/mutation evidence, fuzz/soak smoke; формат находок
P1/P2/P3 с `file:line`, воспроизведением и evidence; запрет релиза/тега/
публикации и правки `master` до вердикта; вернуть PASS/FAIL + отчёт и убрать
за собой). Релиз не выпускался и до вердикта Гермеса не выпускается.

## Ворота

```bash
bash scripts/docs-check.sh                    # ссылки, пути, сироты, паритет, anchors, TestDocs
bash scripts/release-docs-check.sh v0.9.5     # пины, шапка CHANGELOG, архивы, server.json, SECURITY
bash scripts/tests/version-pins-test.sh       # регрессия bump_version_pins
bash scripts/tests/release-docs-check-test.sh # регрессия FAIL-случаев release-docs-check
bash scripts/gate.sh --full                   # gofmt/build/vet/тесты + sandbox/panel/gui/contract/deploy + docker build/smoke
make ci                                       # golangci-lint + gitleaks + gate
openspec validate --all
node scripts/codemap.mjs changes --root ./
git diff --check
git status --porcelain
```

Внешние ворота: PR `openchamber/phase-7-acceptance` → `dev` —
[#112](https://github.com/akrhin/mcprig/pull/112) (OPEN,
`mergeable=MERGEABLE`, не смержен); GitHub checks на `d4ceb07` — 16/16
зелёные (включая `macos`/`windows`/CodeQL и `docker`; подробности — в
[C9](checkpoints/C9-phase-7-acceptance.md)); установка кандидата на хост по
процедуре `docs/en/dev/release.md` выполнена; остаётся независимая приёмка
Гермесом. Релиз/тег/публикация не выпускались.

## Факты на текущий момент

Проверено в ветке `openchamber/phase-7-acceptance` (код `8ff17db` +
`879e4e2`, документы `d4ceb07` + финальный docs-only коммит, 2026-12-17):

- **Документация/паритет:** обновлены пары `docs/en|ru/configuration.md`,
  `panel.md`, `dev/development.md`, `dev/release.md`, `install.md`,
  `upgrading.md`, `versioning.md`; `CHANGELOG.md`/`CHANGELOG.ru.md` — записи
  фазы 7 под `## [Unreleased]`; `openspec/specs/panel-auth/spec.md`;
  `AGENTS.md` (15/15 PASS, `gate.sh --full` с образами);
  `scripts/acceptance/README.md` (18 проверок `gui-phase4.cjs`). Паритет
  EN/RU и документационные ворота — см. раздел «Приёмка».
- **HDAE:** созданы `docs/decisions/0009-phase-7-acceptance.md`,
  `docs/checkpoints/C9-phase-7-acceptance.md`,
  `docs/checkpoints/C9-hermes-acceptance-prompt.md`; SEC-04 закрыт решением
  владельца 2026-12-16 в `0002`, `0008`, `C8`, `CURRENT-GOAL`.
- **Финальные прогоны на `879e4e2`:** `gate.sh --full` ×3 rc0, `make ci`
  rc0, docs-check/release-docs-check/version-pins/release-docs-check-test
  rc0, `openspec validate --all` 20/0, codemap `No changes detected`,
  `git diff --check` rc0, standalone contract-e2e 15 PASS, fuzz 4 цели PASS
  (мутации FAIL), soak smoke `SOAK OK` (негативный порог rc1), Docker
  smoke `IMAGE SMOKE OK`; кандидат `0.9.6-pre.879e4e2` собран из `879e4e2`,
  установлен на хост с бэкапом, живой сервис и пользовательский сценарий
  проверены.
- **PR и CI:** PR
  [#112](https://github.com/akrhin/mcprig/pull/112) `openchamber/phase-7-acceptance`
  → `dev` — OPEN, `mergeable=MERGEABLE`, не смержен; на `d4ceb07` все 16
  PR-проверок зелёные (12 jobs `ci.yml`, CodeQL, `review`); первая попытка
  `macos` была cancelled через 15m1s из-за инфраструктуры GitHub (annotations
  `The job was not acquired by Runner of type hosted even after multiple
  attempts`), после `gh run rerun 49940796293 --failed` `macos` прошёл за
  8m46s; `dependabot-automerge` в PR-проверках отсутствует (workflow с
  `if: github.actor == 'dependabot[bot]'` для обычного PR не запускается).
  Финальный docs-only коммит поверх `d4ceb07` запускает тот же CI на HEAD PR
  после push (ожидается зелёный; проверяется оркестратором).
- **Ожидает:** приёмка Гермесом — промт `C9-hermes-acceptance-prompt.md`
  передаёт владелец; после передачи — стоп до вердикта, PASS обязателен до
  релиза; отчёт и находки P1/P2/P3 — после приёмки.

## Приёмка

Прогоны 2026-12-17 на `879e4e2342fee7919d1ed0c15c26c53e6ed3dad0`; полная
таблица с фрагментами логов — в [C9](checkpoints/C9-phase-7-acceptance.md),
логи — во внешнем каталоге фазы (вне репозитория).

- `bash scripts/docs-check.sh` — rc0 (`links resolve`, `no personal paths`,
  `no orphans`, `language parity`, `anchors (35)`, `doc freshness`);
  `bash scripts/release-docs-check.sh v0.9.5` — rc0 (`release docs check
  passed`); `bash scripts/tests/version-pins-test.sh` — rc0 (`PASS`);
  `bash scripts/tests/release-docs-check-test.sh` — rc0 (`PASS`);
  `openspec validate --all` — rc0 (`20 passed, 0 failed`);
  `node scripts/codemap.mjs changes --root ./` — `No changes detected.`;
  `git diff --check` — rc0; паритет EN/RU изменённых пар — заголовки 1:1,
  `wc -m` ±5%.
- `make ci` — rc0 (`golangci-lint` `0 issues.`, `gitleaks` (1026 commits)
  `no leaks found`, `GATE OK`, `CI LOCAL OK`).
- `bash scripts/gate.sh --full` ×3 — rc0/rc0/rc0 (`GATE OK (full)`):
  `go test` 18 пакетов ok, `panel.cjs` 40/40 (skipped 0, failed 0, Y4),
  `gui-phase4.cjs` 18/18, `sandbox-e2e` 15/15 PASS, `contract-e2e`
  `E2E_AUTH=1` 15 PASS, deploy-matrix 23/23, Docker `mcprig:ci-slim` +
  `mcprig:ci-full` + `IMAGE SMOKE OK` (образы удалены). Отдельный
  `contract-e2e-standalone-879.log` — 15 PASS rc0.
- Fuzz 4 цели PASS (`FuzzConfigLoad` 807 execs, `FuzzSearchQuery` 7298,
  `FuzzOAuthStoreLoad` 755, `FuzzCallbackQuery` 8899; мутации FAIL); soak
  smoke `SOAK OK: duration=12.53s workers=4 requests=10335 rps=824.8
  failures=0 error_rate=0.0`, `verdict: OK`; негативный порог — rc1.
- Установка: `0.9.6-pre.879e4e2` (sha256 `cd30b5da…cc049c`, 21 614 752,
  `vcs.modified=false`), бэкап `~/.local/bin/mcprig.bak-dev-pre-phase7-
  20261217` (sha256 `61e69a8a…`, `dev`), атомарная установка,
  `systemctl --user restart mcprig.service` rc0 (`active`, MainPID 3131080,
  порты 9088/9101/9102), `/healthz` 200 `{"sets":2,"status":"ok"}`,
  `mcprig doctor` rc0 `итог: 0 проблем`, журнал без ERROR/WARN, `env`/
  `seed.json`/`registry.json`/systemd-юниты не изменились. Сценарий на
  `:9130`: набор `scenario`, 2 ключа, start/stop/start, MCP 401 без ключа /
  `initialize` version `0.9.6-pre.879e4e2` protocol `2025-06-18`,
  `tools/list` 10 мета-тулов, `list_commands`/`invoke echo`, reload
  `reloaded:true restartNeeded:[] generation:1 applied:[]`, скиллы
  create/update/delete, TLS `:9133` и stub AS `:9132` (`redirect_uri`
  https, DCR, callback 400); живой обмен OAuth-кода/refresh через реального
  провайдера не проверялся (стенда нет; `TestOAuthFlowAgainstFakeAS` PASS).
  GUI на установленном бинаре: `panel.cjs` 40/0/0, `gui-phase4.cjs` 18/0,
  скриншоты EN 1280 / RU 390 / `/login` RU light 1280 без ошибок.
- Ревью: arbiter PASS (0 блокеров), paladin PASS статически (LOW закрыты),
  proctor PASS (наблюдения записаны), documenter-live F1–F8/R1–R3 закрыты,
  validator PASS.
- **PR/CI:** PR
  [#112](https://github.com/akrhin/mcprig/pull/112) `openchamber/phase-7-acceptance`
  → `dev` (OPEN, `mergeable=MERGEABLE`, не смержен); на `d4ceb07` 16/16
  PR-проверок зелёные (12 jobs `ci.yml`, CodeQL, `review`; run
  `49940796293` / `49940796332` / `49940796303`; `macos` — pass 8m46s после
  rerun из-за инфраструктуры GitHub, первая попытка cancelled через 15m1s;
  `dependabot-automerge` для обычного PR не запускается). Финальный
  docs-only коммит поверх `d4ceb07` запускает тот же CI после push
  (ожидается зелёный; проверяется оркестратором).
- **Ожидает:** приёмка Гермесом по
  [C9-hermes-acceptance-prompt.md](checkpoints/C9-hermes-acceptance-prompt.md):
  промт передаёт владелец; после передачи — стоп до вердикта, PASS
  обязателен до релиза; отчёт Гермеса и замечания P1/P2/P3 — после его
  приёмки.

## Не-цели

- Релиз: тег, публикация, GHCR/Docker Hub push, GitHub release, правка
  `master` — только по слову владельца и после вердикта Гермеса; в этой фазе
  релиз не выпускается.
- Копирование отчётов аудита 2026-12-15 (внешний каталог фазы) в репозиторий
  или выдумывание строк истории без существующего артефакта.
- Изменение контракта API/конфига сверх наблюдаемых правок фазы 7
  (перечислены в 0009); `master`, `v0.9.5` и релиз не затрагиваются.

## Открытые

- PR [#112](https://github.com/akrhin/mcprig/pull/112)
  `openchamber/phase-7-acceptance` → `dev` — открыт (OPEN, `MERGEABLE`), не
  смержен; GitHub CI на `d4ceb07` — 16/16 зелёные. После push финального
  docs-only коммита тот же CI запускается на новом HEAD PR (ожидается
  зелёный; оркестратор проверяет). Пункт «мерж PR #111» закрыт: PR #111
  влит в `dev` `b4a85c2`.
- Промт Гермесу — `docs/checkpoints/C9-hermes-acceptance-prompt.md`; приёмка
  Гермесом ожидает передачи промта владельцем (после передачи — стоп до
  вердикта), отчёт/замечания P1/P2/P3 — после приёмки; релиз/тег/публикация
  до вердикта PASS не выпускаются.
- Отчёты аудита 2026-12-15 остаются во внешнем каталоге фазы; в
  `docs/history/index.md` они не вносились.

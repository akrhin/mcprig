# Текущий этап

**Статус:** фаза 7 плана исправления аудита 2026-12-15 влита в `dev`
семью PR:

- PR [#112](https://github.com/akrhin/mcprig/pull/112)
  (`openchamber/phase-7-acceptance` → `dev`, **MERGED**
  2026-12-17T01:17:10Z): merge-коммит
  `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e`, head
  `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`; на `3be0349` — 16/16 проверок
  `pass`; на merge-коммите CI не запускался, потому что `ci.yml` тогда не
  триггерился на push в `dev` (исправлено F-1 в `5d0a482`).
- PR [#113](https://github.com/akrhin/mcprig/pull/113)
  (`openchamber/phase-7-hermes-fixes` → `dev`, **MERGED**
  2026-12-17T23:46:54Z): merge-коммит
  `a9935f311434366543dab016de2b80df503b6c50` (`a9935f3`), head
  `0a911170fdf4b1e9b7834bbc306b9096451c5a2f` (`0a91117`, docs-only),
  код-коммит `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997` (`5d0a482`).
  CI PR #113 на `0a91117` — 16/16 checks `pass` (`ci.yml` run `50183552455`,
  12/12 jobs включая `macos`; CodeQL `50183552440`; `dependency-review`
  `50183552526`); push-прогон `ci.yml` на `dev` `a9935f3` — `50186291774`
  success, 12/12 jobs. Ранее на `5d0a482` run `50166597591`: attempt 1 —
  11/12 jobs, `macos` отменён без раннера (steps 0), rerun attempt 2 —
  `conclusion=success`, все 12 jobs success.
- PR [#114](https://github.com/akrhin/mcprig/pull/114)
  (`openchamber/phase-7-final-docs` → `dev`, **MERGED**
  2026-12-18T00:42:23Z): merge-коммит
  `532319bbfc901b4f0158393304f5545665c061f3` (`532319b`), head
  `95bc22f1fa6bbe99fd937370c1dd83feeabb3978` (`95bc22f`) — docs-only
  синхронизация HDAE и промта Гермеса; CI PR #114 — 16/16 checks `pass`;
  push-прогон `ci.yml` на `dev` `532319b` — `50194751888`,
  `conclusion=success`.
- PR [#115](https://github.com/akrhin/mcprig/pull/115)
  (`openchamber/phase-7-stability` → `dev`, **MERGED**
  2026-12-18T02:08:37Z): merge-коммит
  `089e9e8c641bdb0dfbbd1e06fd715c5af2ac315a` (`089e9e8`), head
  `a4365277fec2d89c81ecb977b2a502f9ec1f7918` (`a436527`,
  `fix(gates): стабилизировать таймауты и e2e lifecycle под нагрузкой`).
  CI PR #115 — 16/16 checks `pass` (`ci.yml` run `50205439354`, CodeQL
  run `50205439378`, `dependency-review` run `50205439407`); push-прогон
  `ci.yml` на `dev` `089e9e8` — `50206962051`, `conclusion=success`,
  12/12 jobs. `make ci` на слитом `dev` `089e9e8` — PASS (exit 0,
  5:09–5:15; `golangci-lint` 0 issues, `gitleaks` 1032 commits no leaks,
  `go test -race -p 1` все пакеты ok, docs-check/version-pins/
  release-docs-check/release-digests/gate-timeout PASS, `GATE OK` /
  `CI LOCAL OK`). Ревью PR #115: arbiter APPROVE, proctor SUFFICIENT,
  validator PASS.
- PR [#116](https://github.com/akrhin/mcprig/pull/116)
  (`openchamber/phase-7-final-sync` → `dev`, **MERGED**
  2026-12-18T02:38:50Z): merge-коммит
  `90593a9a984b05a27e89519e33d36f033ad94659` (`90593a9`), head
  `8884fa2b9cf863c5d59712b7c8624808d80d43da` (`8884fa2`, «docs(phase-7):
  финальная синхронизация HDAE и ниты стабилизации»). CI PR #116 на
  `8884fa2` — 16/16 checks `pass` (`ci.yml` run `50209703965`, 12/12 jobs;
  CodeQL run `50209703922`; `dependency-review` run `50209704012`); push-прогон
  `ci.yml` на `dev` `90593a9` — `50211028254`, `conclusion=success`,
  12/12 jobs. PR #116 меняет документацию/HDAE, CHANGELOG, шаблоны PR,
  `install.md`/`versioning.md`, `gate-timeout-test.sh` и codemap; на
  committed `dev` `90593a9` продуктовый код не менялся с `5d0a482`.
- PR [#117](https://github.com/akrhin/mcprig/pull/117)
  (`openchamber/phase-7-kimi-fixes` → `dev`, **MERGED**
  2026-12-18T11:25:34Z): merge-коммит
  `fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7` (`fba3f4c`), head
  `c97cf95830422834054603181da5cddd6eecce54` (`c97cf95`, base `90593a9`,
  «fix(phase-7): закрыть находки Kimi — soak, login, OpenBao echo,
  skip-link, 40px, docs/codemap»). CI PR #117 на `c97cf95` — 16/16 checks
  `pass` (`ci.yml` run `50279495260`; `macos` прошёл после двух
  инфраструктурных отмен раннера по capacity; CodeQL и остальные jobs,
  включая `docker`, `acceptance`, `contract-e2e`, `sandbox-e2e`, success).
  Push-прогон `ci.yml` на `dev` `fba3f4c` — `50285418582`,
  `conclusion=success`, 12/12 jobs. `make ci` на слитом `dev` `fba3f4c` —
  PASS (все пакеты ok, docs-check/version-pins/release-docs/release-digests/
  gate-timeout/soak-test PASS, `GATE OK` / `CI LOCAL OK`; lead, 14:26–14:33).
- PR [#118](https://github.com/akrhin/mcprig/pull/118)
  (`openchamber/phase-7-kimi-docs-sync` → `dev`, **MERGED**
  2026-12-18T12:00:42Z): merge-коммит
  `f63002236f4631cd957a52115ee82e54a00b9608` (`f630022`), head
  `97bba1e507c871d5cd28144c0d02ebec492ce115` (`97bba1e`), base `fba3f4c`;
  docs-only синхронизация HDAE и промта Гермеса. CI PR #118 на `97bba1e` —
  16/16 checks `pass` (`ci.yml` run `50288971241`; CodeQL run
  `50288971237`; `dependency-review` run `50288971145`); push-прогон
  `ci.yml` на `dev` `f630022` — `50290882368`, `conclusion=success`,
  12/12 jobs.

**На committed `dev` (`f630022`, docs-only поверх `fba3f4c`; diff
`fba3f4c..f630022` затрагивает только документацию) продуктовый код =
`5d0a482` + исправления находок Kimi:**
`internal/manager/{api,secrets,ui}.go` (pre-delete scrub
OpenBao-only echo `DELETE /api/env`, proxy-only `/login` lang/theme) и
`web/{app.js,app.css,win98.css}` (skip-link не меняет SPA-маршрут и переводит
фокус на `main#content`, цели 40 px, включая мобильный Win98). Остальные
изменения с `90593a9` — тесты (`TestLoginOffPageLangAndTheme`,
`TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho` в
`internal/manager/secrets_delete_echo_test.go`, `FuzzCallbackQuery` проверяет
наблюдаемый ответ и непустые доставленные ошибки), `scripts/{gate,soak}.sh`,
`scripts/tests/soak-test.sh` (normal/no-search/no-growth),
`scripts/acceptance/{gui-phase4,panel}.cjs` (21 проверка GUI: M2 skip-link,
Z3b 40 px, Z4), документация EN/RU, OpenSpec, CHANGELOG, codemap,
`.github/workflows/ci.yml`. На хосте установлен кандидат
`0.9.6-pre.fba3f4c` (sha256
`391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`,
21 622 944 байта, revision
`fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7`, go1.27.5,
`vcs.modified=false`), сервис active, `mcprig doctor` — `0 проблем`.

**Docs-синхронизация после PR #117 (PR
[#118](https://github.com/akrhin/mcprig/pull/118), MERGED):** PR #118
(`openchamber/phase-7-kimi-docs-sync` → `dev`, **MERGED**
2026-12-18T12:00:42Z, merge-коммит
`f63002236f4631cd957a52115ee82e54a00b9608` (`f630022`), head
`97bba1e507c871d5cd28144c0d02ebec492ce115` (`97bba1e`), base `fba3f4c`)
docs-only синхронизировал `CURRENT-GOAL.md`, чекпоинты
[C9](checkpoints/C9-phase-7-acceptance.md)–[C12](checkpoints/C12-phase-7-kimi-fixes.md),
[промт Гермесу](checkpoints/C9-hermes-acceptance-prompt.md), обновил решения
[0009](decisions/0009-phase-7-acceptance.md)–[0011](decisions/0011-phase-7-stability.md)
и добавил решение [0012](decisions/0012-phase-7-kimi-fixes.md) и чекпоинт
[C12](checkpoints/C12-phase-7-kimi-fixes.md). Актуальный HEAD `dev` —
`f630022`; diff `fba3f4c..f630022` затрагивает только документацию
(продуктовый код = `fba3f4c` = `5d0a482` + Kimi-правки); HEAD `dev` всегда
проверяй через `git rev-parse HEAD` и
`gh api repos/akrhin/mcprig/git/ref/heads/dev`. PR #116 нёс
`CHANGELOG.md`/`CHANGELOG.ru.md`, решения
[0011](decisions/0011-phase-7-stability.md),
[0009](decisions/0009-phase-7-acceptance.md),
[0010](decisions/0010-phase-7-hermes-fixes.md), чекпоинты
[C11](checkpoints/C11-phase-7-stability.md),
[C9](checkpoints/C9-phase-7-acceptance.md),
[C10](checkpoints/C10-phase-7-hermes-fixes.md), обновлённый
[промт Гермесу](checkpoints/C9-hermes-acceptance-prompt.md), шаблоны PR,
`install.md`/`versioning.md` с `-timeout 20m`, `codemap.md` и регрессию
`scripts/tests/gate-timeout-test.sh` (игнорирование комментариев).

## Цель этапа

Закрыть фазу 7 плана исправления аудита 2026-12-15 и все долги 0.9.5,
исправить находки приёмки Гермеса F-1..F-5 и долги §7, стабилизировать
ворота/тесты под нагрузкой, закрыть находки Kimi и подготовить кандидата к
повторной независимой приёмке Kimi/Гермесом до релиза:

- релизная гигиена: `Keep a Changelog 1.1.0, SemVer` в шапке
  `CHANGELOG.md`/`CHANGELOG.ru.md`; `scripts/release-docs-check.sh` проверяет
  шапку и пины; `scripts/lib/version-pins.sh` и `scripts/release.sh`
  поднимают `deploy/README.md` (девять файлов) и печатают дайджесты пяти
  тегов GHCR, включая плоский `X.Y.Z`; `release.yml` пишет `dist/digests.txt`
  и раздел дайджестов в заметках; `@sha256` override через
  `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL` описан в `deploy/README.md` и
  `docs/en|ru/install.md`; `release-docs-check-test.sh`,
  `release-digests-test.sh` (офлайн stub `docker`) и `gate-timeout-test.sh`
  входят в `scripts/gate.sh`; `docs/en|ru/versioning.md` версионно-нейтральны
  (F-4);
- Docker-проверка: `scripts/image-smoke.sh` собирает `slim`/`full` без
  публикации, проверяет `serve --version`, панель `/healthz`, `HEALTHCHECK`
  образа и `npx -y cowsay hi` для `full`; `--scan` добавляет Trivy; без
  `docker` — FAIL; встроен в `gate.sh --full`, CI job `docker` всегда на
  PR/push в `master`/`dev`; база `slim` — `alpine:3.25`;
- C5/C6 и F-2/F-3/F-5: `AddServer` отбрасывает маску `***`; `/login` —
  переключатели EN/RU и темы, проверка метода до `loginEnabled()`, proxy-only
  `GET /login` — `404` с локализованной HTML-страницей и CSP, `POST`/`PUT` —
  `405`; `startAuth` ловит ошибку `POST …/authorize` и повторяет; `safelog`
  в `fail()`, env-логах, reload/conflict и новых env-секретах (LOW-1/LOW-2);
  CLI разбирает флаги один раз; `sandbox-e2e` требует `--- PASS` (15
  проверок), `contract-e2e` — `--- PASS: TestContract`; `TestSandboxCallTimeout`
  — фикстура 12 с/порог 8 с; `.table-scroll`/`overflow-x: auto`; GUI
  `gui-phase4.cjs` — 21 проверка, включая M2 skip-link (сохранение SPA-маршрута
  и фокус на `main#content`), Z3b цели 40 px (включая мобильный Win98) и Z4
  768 RU dark/light;
- SEC-04 — решение владельца 2026-12-16 (`human-set`): предупреждение при
  `MCPRIG_PROXY_SECRET` короче 32 символов, старт не запрещается; лимитер
  10/мин остаётся; warn-тест `TestPhase7ShortProxySecretWarnsAndStarts`;
  документация панели описывает предупреждение и правило прокси
  перезаписывать/срезать клиентский `x-mcp-proxy-secret`;
- лимиты и наблюдаемость: `search_tools` под `rateLimit`
  (`mcprig/search_tools`); суточный бюджет `queries-*.jsonl` 64 MiB
  (`queryMaxDailyBytes`, dropped + Warn раз в день, счёт с файла на диске
  после рестарта; смена дня покрыта `queries_day_test.go`);
- fuzz/soak: `FuzzConfigLoad`, `FuzzSearchQuery`, `FuzzOAuthStoreLoad`,
  `FuzzCallbackQuery` + сиды; `scripts/soak.sh`/`make soak` (порты
  21900–21999, метрики, пороги `SOAK_MAX_*`, JSON в `SOAK_OUT`, ненулевой
  код при провале; в обычный CI не входит; в нагрузке `search_tools` и
  проверка роста `queries-*.jsonl` с settle);
- стабилизация PR #115: `-timeout 20m` в `scripts/gate.sh` и
  `release.yml` синхронно с `ci.yml`; `scripts/tests/gate-timeout-test.sh`;
  e2e lifecycle с явной пробой, дедлайнами 15 с/per-request 5 с, закрытием
  fd и добором процесса; `close` ждёт сверх `DefaultShutdownBudget`;
- находки Kimi (PR #117): soak гарантирует `search_tools` и ненулевой код при
  отсутствии роста `queries-*.jsonl` (`scripts/tests/soak-test.sh` в воротах);
  `FuzzCallbackQuery` проверяет наблюдаемый ответ и непустые ошибки;
  proxy-only `/login` получает `lang`/`theme`; `DELETE /api/env` для
  OpenBao-only маскирует эхо значения (pre-delete scrub); skip-link не меняет
  SPA-маршрут и фокусирует `main#content`; цели 40 px включая мобильный
  Win98; GUI-обход 21 проверка; документация/OpenSpec/codemap уточнены;
- HDAE: [0009](decisions/0009-phase-7-acceptance.md),
  [C9](checkpoints/C9-phase-7-acceptance.md),
  [0010](decisions/0010-phase-7-hermes-fixes.md),
  [C10](checkpoints/C10-phase-7-hermes-fixes.md),
  [0011](decisions/0011-phase-7-stability.md),
  [C11](checkpoints/C11-phase-7-stability.md),
  [0012](decisions/0012-phase-7-kimi-fixes.md),
  [C12](checkpoints/C12-phase-7-kimi-fixes.md), обновлённый
  [промт Гермесу](checkpoints/C9-hermes-acceptance-prompt.md).

Владелец требует **до релиза** независимую проверку всего кандидата
Kimi/Гермесом по полному самодостаточному промту
[C9-hermes-acceptance-prompt.md](checkpoints/C9-hermes-acceptance-prompt.md)
(обязательные субагенты explorer/validator/paladin/arbiter/proctor/
documenter-live; fixer запрещён на кандидате — допускается только во
временной изолированной копии для воспроизведения находки и mutation
evidence; при недоступности провайдера 429 — явно сообщить, PASS без §3 не
выдавать; формат находок P1/P2/P3 с `file:line`, воспроизведением и
evidence; запрет релиза/тега/публикации и правки `master` до вердикта;
вернуть PASS/FAIL + отчёт и убрать за собой). Релиз не выпускался и до
вердикта не выпускается.

## Ворота

```bash
bash scripts/docs-check.sh                    # ссылки, пути, сироты, паритет, anchors, TestDocs
bash scripts/release-docs-check.sh v0.9.5     # пины, шапка CHANGELOG, архивы, server.json, SECURITY
bash scripts/tests/version-pins-test.sh       # регрессия bump_version_pins
bash scripts/tests/release-docs-check-test.sh # регрессия FAIL-случаев release-docs-check
bash scripts/tests/release-digests-test.sh    # офлайн-регрессия дайджестов GHCR (stub docker)
bash scripts/tests/gate-timeout-test.sh       # регрессия -timeout 20m и комментариев
bash scripts/tests/soak-test.sh               # normal/no-search/no-growth регрессия soak
go test ./internal/manager -run 'TestLoginOffPageLangAndTheme|TestPhase7EnvDeleteOpenBaoOnlyScrubsEcho' -race -count=1  # Kimi-исправления
bash scripts/gate.sh --full                   # gofmt/build/vet/тесты + sandbox/panel/gui/contract/deploy + docker build/smoke
make ci                                       # golangci-lint + gitleaks + gate
openspec validate --all
node scripts/codemap.mjs changes --root ./
git diff --check
```

Внешние ворота: CI PR #118 — 16/16 checks `pass` (head `97bba1e`,
`ci.yml` run `50288971241`, CodeQL `50288971237`, `dependency-review`
`50288971145`), push-прогон `ci.yml` на `dev` `f630022` — `50290882368`
success (12/12 jobs); до него CI PR #117 — 16/16 checks `pass` (head
`c97cf95`, `ci.yml` run `50279495260`, CodeQL/`dependency-review` success),
push-прогон `ci.yml` на `dev` `fba3f4c` — `50285418582` success
(12/12 jobs), `make ci` на `fba3f4c` — PASS; до него CI PR #116 — 16/16
(head `8884fa2`), push-прогон `50211028254` success
(12/12 jobs); CI PR #115 — 16/16 (head `a436527`), push-прогон `50206962051`
success, `make ci` на `089e9e8` — PASS (exit 0; см. факты выше). `master`,
теги и релиз не затрагивались; CodeQL alert #173 остаётся open на
`master@1c12531` до PR `dev` → `master`.

## Факты на текущий момент

- **Кандидат/установка:** установлен `0.9.6-pre.fba3f4c` из HEAD `fba3f4c`
  (sha256
  `391005f140a29fc8bf608489233b671151ccaa4f72bb661163969a192bbf3082`,
  21 622 944 байта, `go version -m`: go1.27.5,
  `vcs.revision=fba3f4cb2d11f1d1ce3b8b2439ab9108835423c7`,
  `vcs.modified=false`); `systemctl --user is-active mcprig.service` —
  active (MainPID 1692095); `GET 127.0.0.1:9088/healthz` →
  `{"sets":2,"status":"ok"}`; порты 9088/9101/9102 слушают; `mcprig doctor`
  rc0 — `0 проблем`; журнал без новых WARN/ERROR; `registry.json`,
  `env.json`, `seed.json`, systemd-юниты не менялись. Бэкап бинарника
  `~/.local/bin/mcprig.bak-dev-pre-fba3f4c-20261218` (sha256
  `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0` =
  `0.9.6-pre.5d0a482`), бэкап данных/юнита
  `~/.local/state/mcprig/backups/20261218-142755-accept-0.9.6-pre.fba3f4c/`;
  откат — скопировать бэкап бинарника в `mcprig.new`, `mv -f` на место и
  `systemctl --user restart mcprig.service`.
- **Сценарий на установленном кандидате:** проверен изолированно:
  `panel.cjs` 40/40, `gui-phase4.cjs` 21/21 (M2 skip-link, Z3b 40 px),
  MCP `initialize`/`tools/list`/`invoke_command echo` — ok.
- **Ворота Kimi на дереве `c97cf95`:** validator — `make ci` rc0 (501 с);
  `bash scripts/gate.sh --full` rc0 (614 с), `panel.cjs` 40/40,
  `gui-phase4.cjs` 21/21 (M2 skip-link, Z3b 40 px, Z4), `sandbox-e2e` 15/15,
  `contract-e2e` `E2E_AUTH=1`, deploy-matrix 23/0, Docker `slim`/`full`
  `IMAGE SMOKE OK`; focused `go test -race` rc0;
  `bash scripts/tests/soak-test.sh` rc0; мутация `FuzzCallbackQuery`
  no-op — FAIL; arbiter re-review — код/тесты закрыты, замечания по
  документации исправлены; все находки Kimi закрыты. `make ci` на слитом
  `dev` `fba3f4c` (lead) — PASS (все пакеты ok, docs-check/version-pins/
  release-docs/release-digests/gate-timeout/soak-test PASS, `GATE OK` /
  `CI LOCAL OK`).
- **Ворота на committed `5d0a482` (PASS; внешний каталог
  `validator-5d0a482-logs/`):** `make ci` rc0 (824 с; `golangci-lint
  v2.15.0` `0 issues.`; `gitleaks v8.30.1` по истории 1029 commits,
  ~41.61 MB, `no leaks found`; gate все пакеты ok; docs-check/version-pins/
  release-docs/release-digests PASS; `GATE OK`, `CI LOCAL OK`);
  `bash scripts/gate.sh --full` ×3 rc0 (780/599/528 с): `GATE OK (full)`,
  `panel.cjs` 40/0/0, `gui-phase4.cjs` 19/0 включая Z4 768 RU dark/light
  768/768 без overflow, `sandbox-e2e` 15 PASS, `contract-e2e` `E2E_AUTH=1`
  PASS (`logged in (E2E_AUTH=1)`, `--- PASS: TestContract`), deploy-matrix
  23/0 (`DEPLOY MATRIX OK`), Docker `slim`/`full` `IMAGE SMOKE OK`;
  отдельные docs-check (anchors 35), release-docs-check v0.9.5,
  version-pins-test, release-docs-check-test, release-digests-test,
  openspec `20 passed, 0 failed`, git diff --check, sandbox-e2e 20 с,
  contract-e2e, fuzz ×4, soak 15 с/4 workers (`SOAK OK: duration=15.71s
  workers=4 requests=31304 rps=1992.0 failures=0`, `search_tools` count=1480
  failures=0, queries growth 199893, errors/leaks `[]`).
- **Ниты PR #115, финальная синхронизация и находки Kimi:** `gate-timeout-test.sh`
  игнорирует комментарии и проверяет команду с хвостовым комментарием;
  `.github/` и `.gitea/` PR-шаблоны, `docs/en|ru/install.md`,
  `docs/en|ru/versioning.md` содержат `-timeout 20m`; `codemap.md`
  перечисляет `scripts/tests/gate-timeout-test.sh`; `CHANGELOG.md`/
  `CHANGELOG.ru.md`, `0009`/`C9`, `0010`/`C10`, `0011`/`C11`,
  `0012`/`C12` и промт Гермеса синхронизированы с PR #113–#118
  (PR #116 влит merge `90593a9`, PR #117 — merge `fba3f4c`,
  PR #118 — merge `f630022`).
- **Ревью:** PR #117 — ревью Kimi (arbiter/paladin/proctor и live
  validator): код/тесты закрыты, замечания по документации исправлены, все
  находки закрыты; PR #115 — arbiter APPROVE, proctor SUFFICIENT, validator
  PASS; PR #113 — arbiter PASS, paladin PASS (повторная проверка), proctor
  PASS, validator PASS, documenter-live PASS (первое ревью FAIL — история;
  прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания).
- **Находки:** F-1..F-5 и долги §7 закрыты в `5d0a482` (см.
  [0010](decisions/0010-phase-7-hermes-fixes.md),
  [C10](checkpoints/C10-phase-7-hermes-fixes.md)); флейки ворот/тестов
  закрыты PR #115 (см. [0011](decisions/0011-phase-7-stability.md),
  [C11](checkpoints/C11-phase-7-stability.md)); находки Kimi закрыты в
  `c97cf95`/`fba3f4c` (см. [0012](decisions/0012-phase-7-kimi-fixes.md),
  [C12](checkpoints/C12-phase-7-kimi-fixes.md)): soak `search_tools` +
  `scripts/tests/soak-test.sh`, `FuzzCallbackQuery` проверяет ответ и
  ошибки, proxy-only `/login` lang/theme, pre-delete scrub OpenBao-only
  `DELETE /api/env`, skip-link/M2, 40 px/Z3b, 21 GUI-проверка,
  документация/OpenSpec/codemap. Остаточные Low (не блокеры): inline
  fallback workflow для старых тегов не тестирован напрямую; несколько
  `safelog`-веток без прямых тестов.
- **Внешнее/непроверенное:** реальный обмен OAuth/Keycloak, реальный
  release/тег/публикация, полный ручной GUI-обход, реальный рыночный soak
  60 с. Релиз/тег/публикация не выполнялись; `master` не трогался; CodeQL
  alert #173 остаётся open на `master@1c12531` до PR `dev` → `master`.
- **Ожидает:** исправление находок повторной приёмки Kimi/Гермеса идёт в
  отдельной ветке (изменения ещё не закоммичены и не влиты; PR и CI-фактов
  по ним нет), затем повторная приёмка по промту
  [C9-hermes-acceptance-prompt.md](checkpoints/C9-hermes-acceptance-prompt.md);
  вердикт PASS ещё не получен; после передачи — стоп до вердикта, PASS
  обязателен до релиза; отчёт и замечания P1/P2/P3 — после приёмки.

## Приёмка

Прогоны на чистом committed `5d0a482` (PASS; внешний каталог
`validator-5d0a482-logs/`, `summary.txt`) и установка кандидата (внешний
каталог `validator-5d0a482-install/`); полная таблица с фрагментами логов —
в [C10](checkpoints/C10-phase-7-hermes-fixes.md). Стабилизация PR #115,
регрессия `gate-timeout-test` и финальная синхронизация PR #116 — в
[C11](checkpoints/C11-phase-7-stability.md). Находки Kimi, PR #117
(`fba3f4c`), установка `0.9.6-pre.fba3f4c`, бэкапы и откат — в
[C12](checkpoints/C12-phase-7-kimi-fixes.md). Старые прогоны до коммита
(`validator-final-logs/`, рабочее дерево на `1b129ef` + незакоммиченные
правки) — не committed HEAD и сохранены как история.

## Не-цели

- Релиз: тег, публикация, GHCR/Docker Hub push, GitHub release, правка
  `master` — только по слову владельца и после вердикта PASS Гермеса; в этой
  фазе релиз не выпускается.
- Копирование отчётов аудита/приёмки (внешний каталог) в репозиторий или
  выдумывание строк истории без существующего артефакта.
- Изменение контракта API/конфига сверх наблюдаемых правок фазы 7
  (перечислены в 0009, 0010, 0011, 0012); `master`, `v0.9.5` и релиз не
  затрагиваются.

## Открытые

- Открытых PR и issue нет: PR #112/#113/#114/#115/#116/#117/#118 влиты в
  `dev` (PR #116 — merge `90593a9`, PR #117 — merge `fba3f4c`,
  PR #118 — merge `f630022`; актуальный HEAD `dev` — `f630022`). CodeQL
  alert #173 остаётся open на `master@1c12531` до PR `dev` → `master`.
- Повторная приёмка Kimi/Гермеса выявила находки; идёт их исправление в
  отдельной ветке (не закоммичена/не влита; PR и CI-фактов нет). Промт —
  `C9-hermes-acceptance-prompt.md`; субагенты обязательны
  (explorer/validator/paladin/arbiter/proctor/documenter-live; fixer запрещён
  на кандидате — допускается только во временной изолированной копии для
  воспроизведения находки и mutation evidence); при недоступности провайдера
  (429) — явно сообщить, PASS без §3 не выдавать; после исправлений —
  повторная проверка и вердикт PASS; отчёт/замечания P1/P2/P3; релиз/тег/
  публикация до вердикта PASS не выпускаются; вердикт PASS ещё не получен.
- Отчёты аудита 2026-12-15 и приёмки остаются во внешнем каталоге; в
  `docs/history/index.md` они не вносились.

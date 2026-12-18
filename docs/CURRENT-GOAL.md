# Текущий этап

**Статус:** этап «Фаза 7 — приёмка кандидата, закрытие долгов 0.9.5,
Docker-проверка, fuzz/soak, SEC-04 и исправление находок приёмки Гермеса»
завершён мержем PR [#113](https://github.com/akrhin/mcprig/pull/113)
(`openchamber/phase-7-hermes-fixes` → `dev`, **MERGED**
2026-12-17T23:46:54Z: merge-коммит
`a9935f311434366543dab016de2b80df503b6c50` (`a9935f3`), head
`0a911170fdf4b1e9b7834bbc306b9096451c5a2f` (`0a91117`, docs-only), код-коммит
`5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997` (`5d0a482`,
`fix(phase-7): закрыть находки приёмки Гермеса F-1..F-5 и долги §7`)).
`dev` содержит merge PR [#112](https://github.com/akrhin/mcprig/pull/112)
(`openchamber/phase-7-acceptance` → `dev`, MERGED 2026-12-17T01:17:10Z:
merge-коммит `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e`, head
`3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
`b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`; на `3be0349` все 16 проверок
`pass`; на merge-коммите `1b129ef` CI не запускался, потому что `ci.yml`
тогда не триггерился на push в `dev`). История фазы 7 — коммиты `8ff17db`
и `879e4e2`, документы `d4ceb07` и `3be0349`; после приёмки Гермеса FAIL
2026-12-17 находки F-1..F-5 и долги §7 закрыты код-коммитом `5d0a482`;
промежуточный `3f43632` заменён после gitleaks-фикса (литералы в тестах
заменены на `strings.Repeat("s",24)`/`strings.Repeat("z",24)`). Ветка
переписана (amend + force-with-lease, feature-ветка PR #113, не `master`/`dev`).
`.github/workflows/ci.yml` теперь `on.push.branches: [master, dev]` (F-1),
поэтому merge-коммиты `dev` проверяются. CI PR #113 на `0a91117`: все 16
проверок `pass` (`ci.yml` run `50183552455` — 12/12 jobs, включая `macos`;
CodeQL `50183552440`; `dependency-review` `50183552526`). Ранее на кодовом
коммите `5d0a482` run `50166597591`: attempt 1 — 11 из 12 jobs `ci.yml`
success (`verify`, `lint`, `vuln`, `secrets`, `docs`, `web`, `acceptance`,
`sandbox-e2e`, `contract-e2e`, `docker`, `windows`), `macos` (job
`154703334903`) отменён 2026-12-17T22:08:17Z через 15 мин без назначенного
раннера (steps 0, не дефект кода), CodeQL (`50166597665`) и
`dependency-review` (`50166597539`) success; `gh run rerun 50166597591
--failed` → attempt 2 — `status=completed`, `conclusion=success`
(`updatedAt=2026-12-17T23:10:13Z`), `macos` (job `154741035549`) success
(`startedAt=2026-12-17T23:02:54Z`, `completedAt=2026-12-17T23:10:12Z`,
9 steps), все 12 jobs `ci.yml` success. После мержа PR #113 push-триггер на
`dev` на merge-коммите `a9935f3` — run `50186291774`,
`conclusion=success`, все 12/12 jobs (`macos`, `contract-e2e`,
`acceptance`, `web`, `docs`, `vuln`, `windows`, `verify`, `docker`,
`secrets`, `lint`, `sandbox-e2e`). Код/тесты — `5d0a482`; `0a91117` —
docs-only коммит поверх `5d0a482`, дерево кода не меняет. Текущая ветка
`openchamber/phase-7-final-docs` от `dev` `a9935f3` — docs-only
синхронизация HDAE после мержа PR #113; актуальный HEAD `dev` проверяй через
`git rev-parse HEAD`.

Ветка несёт исправления F-1..F-5, долги §7, документацию EN+RU и HDAE-записи:
[0009](decisions/0009-phase-7-acceptance.md),
[C9](checkpoints/C9-phase-7-acceptance.md),
[0010](decisions/0010-phase-7-hermes-fixes.md),
[C10](checkpoints/C10-phase-7-hermes-fixes.md) и обновлённый
[промт Гермесу](checkpoints/C9-hermes-acceptance-prompt.md). Старые логи внешнего каталога валидатора `validator-final-logs/` (вне
репозитория) сняты с рабочего дерева до коммита (HEAD `1b129ef` +
незакоммиченные правки; 1028 commits, поэтому gitleaks не видел новый
литерал): `make ci` rc0 (508 с), `gate.sh --full` ×3 rc0 (756/712/717 с;
`panel.cjs` 40/40, `gui-phase4.cjs` 19/0 включая Z4 768 RU dark/light,
sandbox 15/15, contract-e2e `E2E_AUTH=1` PASS, deploy-matrix 23/23, Docker
slim/full `IMAGE SMOKE OK`) и остальные ворота rc0 — это не прогоны
committed HEAD.

Ворота на чистом committed `5d0a482` (PASS; внешний каталог
`validator-5d0a482-logs/`, `summary.txt`): `make ci` rc0 (824 с;
`golangci-lint v2.15.0` `0 issues.`; `gitleaks v8.30.1` по истории
1029 commits, ~41610932 bytes (41.61 MB), `no leaks found`; gate все пакеты
ok; docs-check/version-pins/release-docs/release-digests PASS; `GATE OK`,
`CI LOCAL OK`); `bash scripts/gate.sh --full` ×3 rc0 (780/599/528 с;
каждый `GATE OK (full)`: `panel.cjs` 40/0/0, `gui-phase4.cjs` 19/0 включая
Z4 768 RU dark/light 768/768 без overflow, `sandbox-e2e` 15 PASS «ИТОГ:
все проверки прошли», `contract-e2e` `E2E_AUTH=1` PASS
(`logged in (E2E_AUTH=1)`, `--- PASS: TestContract`), deploy-matrix 23/0
(`23 проверок прошло, 0 провалено`, `DEPLOY MATRIX OK`), Docker
`slim`/`full` `IMAGE SMOKE OK`). Отдельные ворота rc0: docs-check
(anchors 35), release-docs-check v0.9.5, version-pins-test,
release-docs-check-test, release-digests-test, openspec validate --all
(`20 passed, 0 failed`), git diff --check, sandbox-e2e (20 с), standalone
contract-e2e `E2E_AUTH=1`, fuzz ×4 (`FuzzConfigLoad` 19448 execs 6.027 с,
`FuzzSearchQuery` 17001 6.067 с, `FuzzOAuthStoreLoad` 7770 6.040 с,
`FuzzCallbackQuery` 34409 6.049 с, дифф fuzz-артефактов пуст), soak 15 с/
4 workers rc0 (19 с): `SOAK OK: duration=15.71s workers=4 requests=31304
rps=1992.0 failures=0`, `verdict: OK`, errors/leaks `[]`, `search_tools`
count=1480 failures=0, queries growth 199893, файлов 1; final-checks rc0
(gofmt 21 go-файл пусто, git status clean, `bash -n` 5 скриптов, YAML
ci/release, процессов нет); docker cleanup rc0 (`mcprig:ci-slim`/
`ci-full` удалены, контейнеров нет); уборка валидатора: temp-каталоги/
процессы mcprig-gate/soak/testmcp отсутствуют, порты 9130–9189/
21900–21999 свободны (только предсуществующий xerj на 9200–9202).
Gitleaks локально: `gitleaks dir` rc0, `bash scripts/ci-local.sh secrets`
по истории rc0, 1029 commits, no leaks (`phase7-evidence/gitleaks-dir.log/
.json`, `gitleaks-history-5d0a482.log`). Codemap: на кодовом head `5d0a482`
`node scripts/codemap.mjs changes --root ./` показал 12 файлов — это не
дефект `5d0a482`: полный `codemap update` не был закоммичен в кодовом head;
в docs-only коммите `0a91117` карты обновлены, на `dev` `a9935f3`
`changes` чист (`No changes detected.`).

Установка `0.9.6-pre.5d0a482` на хост выполнена (PASS; внешний каталог
`validator-5d0a482-install/`): атомарная установка (`install -m 755 ...
&& mv -f`), рестарт 01:46:55–01:46:58; `systemctl --user is-active
mcprig.service` — active (MainPID 3514541); sha256
`3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`;
`mcprig --version` = `0.9.6-pre.5d0a482`; `mcprig doctor` rc0 `0 проблем`
(main 9101/ha 9102, healthz 200); `GET 127.0.0.1:9088/healthz` →
`{"sets":2,"status":"ok"}`; `mcprig status` rc0 — здоровье ok, 2 набора
(main/ha запущены); 9101/9102 → 200; ss: 9088/9101/9102 слушают mcprig
pid 3514541/3514555/3514556; journal с 01:46:55: WARN/ERROR/panic/fatal 0.
Новый бэкап текущего `3f43632`:
`~/.local/state/mcprig/backups/20261218-014647-accept-0.9.6-pre.5d0a482/`
(`mcprig` sha256
`af9a87c93dbce0e663ba359aa847f55756b775bbd18ccc392cdc1cfbb8ffd6dc`
= 0.9.6-pre.3f43632, `registry.json`, `env.json`, `config-env`,
`seed.json`, `mcprig.service.cat.txt`, `systemd-user/mcprig.service`,
`systemd-user/mcprig.service.d/override.conf`,
`systemd-user/mcprig.service.d/proxy.conf`); старый бэкап
`20261218-001500-accept-0.9.6-pre.3f43632/` (0.9.6-pre.879e4e2, sha256
`cd30b5da…cc049c`) не тронут. Изолированный сценарий на установленном
бинаре (панель `:9390`, `MCPRIG_AUTH=off`, `testmcp` собран из HEAD):
`panel.cjs` rc0 40/0/0 (все 12 DAP-шагов; журнал запуск/остановка/
перезапуск alpha, reload generation 1–4); `gui-phase4.cjs` rc0 19/0, Z4
768 RU dark/light 768/768 без overflow; proxy-only `:9391`: `GET /login`
404, `POST /login` 405, `POST /api/login` 404, `GET /api/state` без
заголовка 401 `{"error":"нужна авторизация","login":true}`, с
`x-mcp-proxy-secret` + `X-Forwarded-User` 200; изолированные процессы
убиты, temp data dirs удалены, 9390/9391 свободны, живой сервис
active/healthz ok. Промежуточный `0.9.6-pre.3f43632` (sha256
`af9a87c9…d6dc`, commit `3f43632`) установлен ранее; его бэкап
сохраняется.

Ревью: arbiter — PASS (0 blocker/major, 6 minor исправлены), paladin — PASS
(2 LOW исправлены, повторная проверка PASS; остаточный LOW задокументирован),
proctor — PASS (0 блокеров, остаточные Low записаны), validator — PASS;
повторное ревью documenter-live — PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания);
первое ревью — FAIL (история).
**Ожидает:** повторная приёмка Гермесом по
обновлённому промту; до вердикта PASS — стоп, отчёт/находки P1/P2/P3 — после
приёмки. Релиз не выпускался: тег, публикация и `master` не трогаются;
0.9.5 выпущен 2026-12-12 (тег `v0.9.5` на `db4f74e`, `master` `1c12531`).

**Дата:** 2026-12-18

## Цель этапа

Закрыть фазу 7 плана исправления аудита 2026-12-15 и все долги 0.9.5,
исправить находки приёмки Гермеса F-1..F-5 и долги §7, подготовить кандидата
к повторной независимой приёмке Гермесом до релиза:

- релизная гигиена: `Keep a Changelog 1.1.0, SemVer` в шапке
  `CHANGELOG.md`/`CHANGELOG.ru.md`; `scripts/release-docs-check.sh` проверяет
  шапку и пины `deploy/README.md`; `scripts/lib/version-pins.sh` и
  `scripts/release.sh` поднимают `deploy/README.md` (девять файлов) и печатают
  дайджесты пяти тегов GHCR, включая плоский `X.Y.Z`; `release.yml` пишет
  `dist/digests.txt` и раздел дайджестов в заметках; `@sha256` override через
  `MCPRIG_IMAGE`/`MCPRIG_IMAGE_FULL` в `deploy/README.md` и
  `docs/en|ru/install.md`; `scripts/tests/release-docs-check-test.sh` и
  `scripts/tests/release-digests-test.sh` (офлайн stub `docker`) в
  `scripts/gate.sh`; `docs/en|ru/versioning.md` версионно-нейтральны (F-4);
- Docker-проверка: `scripts/image-smoke.sh` (сборка `slim`/`full` без
  публикации, `serve --version`, панель `/healthz`, `HEALTHCHECK` образа,
  `npx -y cowsay hi` для `full`, `--scan` добавляет Trivy, без `docker` —
  FAIL); встроен в `scripts/gate.sh --full`, CI job `docker` всегда на
  PR/push в `master`/`dev`, `scripts/ci-local.sh ci-image`; база `slim` —
  `alpine:3.25`;
- C5/C6: `AddServer` отбрасывает маску `***`; `/login` — переключатели
  EN/RU и темы (`?theme=dark|light`, скрытые поля `lang`/`theme`); метод
  проверяется до `loginEnabled()`, proxy-only `GET /login` — `404` с
  локализованной HTML-страницей и CSP, `POST`/`PUT` — `405` (F-2);
  `startAuth` ловит ошибку `POST …/authorize` и повторяет; `item.Error`
  скилла очищается scrub'ом; `EACCES` скилла → `409` (`нет доступа`);
  browse — `409` до upstream-сессии при всех занятых; `/api/*` —
  `Cache-Control: no-store`; `safelog.Value` в `fail()`, env-логах,
  reload/conflict и новых env-секретах (LOW-1/LOW-2); `startStatus`
  выставляет `PrewarmOnContact` после `StartStatus`; CLI разбирает флаги один
  раз (`parseCommand` + `run*Config`); root-skip chmod-тесты заменены
  структурными сбоями; `sandbox-e2e` требует `--- PASS` (15 проверок),
  `contract-e2e` требует `--- PASS: TestContract`,
  `TestSandboxCallTimeout` — фикстура 12 с/порог 8 с (F-3);
  `gui-phase4.cjs` — 19 проверок, включая Z4 768 RU dark/light (F-5);
  `web/index.html`/`web/app.css` — `.table-scroll`/`overflow-x: auto`;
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
  Warn раз в день, счёт с файла на диске после рестарта; смена дня покрыта
  `queries_day_test.go`); `docs/en|ru/configuration.md` обновлены;
- fuzz/soak: `FuzzConfigLoad`, `FuzzSearchQuery`, `FuzzOAuthStoreLoad`,
  `FuzzCallbackQuery` + сиды; `scripts/soak.sh`/`make soak` (порты
  21900–21999, метрики RSS/fd/threads/goroutines/файлов, пороги
  `SOAK_MAX_*`, JSON в `SOAK_OUT`, ненулевой код при провале; в обычный CI не
  входит; в нагрузке `search_tools` и проверка роста `queries-*.jsonl` с
  settle); секция «Fuzz and soak»/«Фаззинг и soak» в
  `docs/en|ru/dev/development.md`;
- lean модели скиллов: алиасы `skillFrontmatter`/`skillResource` удалены,
  `skillEntry` использует `downstream.SkillFrontmatter`/
  `downstream.SkillResourceRef` напрямую; сигнатуры
  `namespaceSkill`/`diskManifest` сохранены, байты провода/`toollock` не
  менялись;
- HDAE: созданы [0009](decisions/0009-phase-7-acceptance.md),
  [C9](checkpoints/C9-phase-7-acceptance.md),
  [0010](decisions/0010-phase-7-hermes-fixes.md),
  [C10](checkpoints/C10-phase-7-hermes-fixes.md), обновлён
  [промт Гермесу](checkpoints/C9-hermes-acceptance-prompt.md), записи SEC-04
  в 0002/0008/C8 и `CHANGELOG.md`/`CHANGELOG.ru.md` под `## [Unreleased]`.

Владелец требует **до релиза** независимую проверку всего кандидата Гермесом
по полному самодостаточному промту
[C9-hermes-acceptance-prompt.md](checkpoints/C9-hermes-acceptance-prompt.md)
(PR #113 влит в `dev` `a9935f3`, код `5d0a482`, актуальный HEAD `dev` —
фактический из `git rev-parse HEAD`, CI PR #113 — 16/16 на `0a91117`,
push-прогон `dev` `50186291774` success, установленный кандидат
`0.9.6-pre.5d0a482`, обязательные субагенты
explorer/validator/paladin/arbiter/proctor/documenter-live; fixer запрещён на кандидате — допускается только во временной изолированной копии для воспроизведения находки и mutation evidence;
при недоступности
провайдера 429 — явно сообщить, PASS без §3 не выдавать; установленная
сборка на хосте с бэкапом и `systemctl --user restart mcprig.service`,
панель/GUI EN/RU, наборы, ключи, MCP-тулы, OAuth/TLS callback/refresh на
живом стенде или явная пометка недоступного, Docker slim/full + smoke, CI
все проверки включая `macos`/`windows`/CodeQL на фактическом head, полные
ворота 3× `gate.sh --full`, `contract-e2e` `E2E_AUTH=1`, `sandbox-e2e`
15 PASS, deploy-matrix, `make ci`, docs-check/release-docs-check/version-pins/
release-digests-test/openspec/codemap, паритет EN/RU, security/threat,
регрессии/mutation evidence, fuzz/soak smoke; формат находок P1/P2/P3 с
`file:line`, воспроизведением и evidence; запрет релиза/тега/публикации и
правки `master` до вердикта; вернуть PASS/FAIL + отчёт и убрать за собой).
Релиз не выпускался и до вердикта Гермеса не выпускается.

## Ворота

```bash
bash scripts/docs-check.sh                    # ссылки, пути, сироты, паритет, anchors, TestDocs
bash scripts/release-docs-check.sh v0.9.5     # пины, шапка CHANGELOG, архивы, server.json, SECURITY
bash scripts/tests/version-pins-test.sh       # регрессия bump_version_pins
bash scripts/tests/release-docs-check-test.sh # регрессия FAIL-случаев release-docs-check
bash scripts/tests/release-digests-test.sh    # офлайн-регрессия дайджестов GHCR (stub docker)
bash scripts/gate.sh --full                   # gofmt/build/vet/тесты + sandbox/panel/gui/contract/deploy + docker build/smoke
make ci                                       # golangci-lint + gitleaks + gate
openspec validate --all
node scripts/codemap.mjs changes --root ./
git diff --check
git status --porcelain
```

Внешние ворота: PR `openchamber/phase-7-hermes-fixes` →
[#113](https://github.com/akrhin/mcprig/pull/113) **MERGED** в `dev`
2026-12-17T23:46:54Z (merge-коммит `a9935f3`, head `0a91117`, код-коммит
`5d0a482`). CI PR #113 на `0a91117` — 16/16 checks `pass` (`ci.yml` run
`50183552455`, 12/12 jobs включая `macos`; CodeQL `50183552440`;
`dependency-review` `50183552526`). Ранее на `5d0a482` run `50166597591`:
attempt 1 — 11/12 jobs `ci.yml` success, `macos` (job `154703334903`)
отменён 2026-12-17T22:08:17Z после 15 мин без назначенного раннера
(steps 0, не дефект кода), CodeQL (`50166597665`) и `dependency-review`
(`50166597539`) success; `gh run rerun 50166597591 --failed` → attempt 2 —
`status=completed`, `conclusion=success` (`updatedAt=2026-12-17T23:10:13Z`),
`macos` (job `154741035549`) success, все 12 jobs `ci.yml` success. После
мержа push-триггер `ci.yml` на `dev` на `a9935f3` — run `50186291774`,
`conclusion=success`, 12/12 jobs (`macos`, `contract-e2e`, `acceptance`,
`web`, `docs`, `vuln`, `windows`, `verify`, `docker`, `secrets`, `lint`,
`sandbox-e2e`). Код/тесты — `5d0a482`; `0a91117` — docs-only коммит поверх
`5d0a482`, дерево кода не меняет. Установка `0.9.6-pre.5d0a482` на хост и
полные ворота на `5d0a482` выполнены (PASS; логи
`validator-5d0a482-logs/`, `validator-5d0a482-install/`); остаётся
повторная независимая приёмка Гермесом (её вердикт после повтора ещё не
получен). Релиз/тег/публикация не выпускались.

## Факты на текущий момент

Проверено в ветке `openchamber/phase-7-final-docs` от `dev` `a9935f3`
(docs-only синхронизация HDAE после мержа PR #113; код `5d0a482`;
актуальный HEAD `dev` проверяй через `git rev-parse HEAD`, 2026-12-18):

- **Документация/паритет:** исправлены пары `docs/en|ru/versioning.md`
  (версионно-нейтральны, 18 236/18 253 символа, 10/10 заголовков),
  обновлены `CHANGELOG.md`/`CHANGELOG.ru.md` под `## [Unreleased]` (включая
  F-3), `docs/en|ru/dev/development.md`, `scripts/acceptance/README.md` (19
  проверок `gui-phase4.cjs`), `codemap.md`; `docs-check` rc0 (anchors 35),
  `release-docs-check.sh v0.9.5` rc0, паритет EN/RU — заголовки 1:1,
  `wc -m` ±5%.
- **HDAE:** созданы `0010-phase-7-hermes-fixes.md` и
  `C10-phase-7-hermes-fixes.md`; обновлены `0009`, `C9`,
  `C9-hermes-acceptance-prompt.md` и `CURRENT-GOAL.md`; факты PR #112
  исправлены на merged (`1b129ef`, head `3be0349`, 16/16 на `3be0349`,
  0 на merge-коммите, исправлено F-1); SEC-04 закрыт решением владельца
  2026-12-16 в `0002`, `0008`, `C8`.
- **Старые прогоны до коммита** (рабочее дерево на `1b129ef` +
  незакоммиченные правки, внешний каталог `validator-final-logs/`):
  `make ci` rc0 (508 с, 1028 commits — gitleaks не видел незакоммиченный
  литерал, позже пойманный CI на `3f43632`), `gate.sh --full` ×3 rc0
  (756/712/717 с), docs-check/release-docs-check/version-pins/
  release-docs-check-test/release-digests-test rc0, fuzz ×4 rc0, soak 15 с
  rc0. Это не прогоны committed HEAD.
- **Ворота на чистом committed `5d0a482` (PASS; внешний каталог
  `validator-5d0a482-logs/`, `summary.txt`):** `make ci` rc0 (824 с;
  `golangci-lint v2.15.0` `0 issues.`, `gitleaks v8.30.1` по истории
  1029 commits, ~41.61 MB, `no leaks found`, gate все пакеты ok,
  docs-check/version-pins/release-docs/release-digests PASS, `GATE OK`,
  `CI LOCAL OK`); `bash scripts/gate.sh --full` ×3 rc0 (780/599/528 с):
  каждый `GATE OK (full)`, `panel.cjs` 40/0/0, `gui-phase4.cjs` 19/0
  включая Z4 768 RU dark/light 768/768 без overflow, `sandbox-e2e` 15 PASS
  «ИТОГ: все проверки прошли», `contract-e2e` `E2E_AUTH=1` PASS
  (`logged in (E2E_AUTH=1)`, `--- PASS: TestContract`), deploy-matrix 23/0
  (`23 проверок прошло, 0 провалено`, `DEPLOY MATRIX OK`), Docker
  `slim`/`full` `IMAGE SMOKE OK`. Отдельные ворота rc0: docs-check
  (anchors 35), release-docs-check v0.9.5, version-pins-test,
  release-docs-check-test, release-digests-test, openspec validate --all
  (`20 passed, 0 failed`), git diff --check, sandbox-e2e (20 с),
  standalone contract-e2e `E2E_AUTH=1`, fuzz ×4 (`FuzzConfigLoad` 19448
  execs 6.027 с, `FuzzSearchQuery` 17001 6.067 с, `FuzzOAuthStoreLoad`
  7770 6.040 с, `FuzzCallbackQuery` 34409 6.049 с, дифф fuzz-артефактов
  пуст), soak 15 с/4 workers rc0 (19 с): `SOAK OK: duration=15.71s
  workers=4 requests=31304 rps=1992.0 failures=0`, `verdict: OK`,
  errors/leaks `[]`, `search_tools` count=1480 failures=0, queries growth
  199893, файлов 1; final-checks rc0 (gofmt 21 go-файл пусто, git status
  clean, `bash -n` 5 скриптов, YAML ci/release, процессов нет); docker
  cleanup rc0 (`mcprig:ci-slim`/`mcprig:ci-full` удалены, контейнеров
  нет); уборка валидатора — temp-каталоги/процессы mcprig-gate/soak/
  testmcp отсутствуют, порты 9130–9189/21900–21999 свободны (только
  предсуществующий xerj на 9200–9202). Gitleaks: `gitleaks dir` rc0,
  `bash scripts/ci-local.sh secrets` по истории rc0, 1029 commits, no leaks
  (`phase7-evidence/gitleaks-dir.log/.json`,
  `gitleaks-history-5d0a482.log`). Codemap: на кодовом head `5d0a482`
  `node scripts/codemap.mjs changes --root ./` показал 12 файлов — это
  ожидаемое обновление карт: полный `codemap update` не был закоммичен в
  кодовом head; в docs-only коммите `0a91117` карты обновлены, на `dev`
  `a9935f3` `changes` чист (`No changes detected.`).
- **Кандидат/установка (PASS; внешний каталог
  `validator-5d0a482-install/`):** `0.9.6-pre.5d0a482`, sha256
  `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`,
  revision `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997`, go1.27.5,
  `vcs.modified=false`, собран из чистого `5d0a482`. Установлен атомарно
  (`install -m 755 ... && mv -f`) 2026-12-18, рестарт 01:46:55–01:46:58;
  `systemctl --user is-active mcprig.service` — active (MainPID 3514541);
  `mcprig --version` = `0.9.6-pre.5d0a482`; `mcprig doctor` rc0 `0 проблем`
  (main 9101/ha 9102, healthz 200); `GET 127.0.0.1:9088/healthz` →
  `{"sets":2,"status":"ok"}`; `mcprig status` rc0 — здоровье ok, 2 набора
  (main/ha запущены); 9101/9102 → 200; ss: 9088/9101/9102 слушают mcprig
  pid 3514541/3514555/3514556; journal с 01:46:55: WARN/ERROR/panic/fatal
  0. Новый бэкап текущего `3f43632`:
  `~/.local/state/mcprig/backups/20261218-014647-accept-0.9.6-pre.5d0a482/`
  (`mcprig` sha256
  `af9a87c93dbce0e663ba359aa847f55756b775bbd18ccc392cdc1cfbb8ffd6dc`
  = 0.9.6-pre.3f43632, `registry.json`, `env.json`, `config-env`,
  `seed.json`, `mcprig.service.cat.txt`, `systemd-user/mcprig.service`,
  `systemd-user/mcprig.service.d/override.conf`,
  `systemd-user/mcprig.service.d/proxy.conf`); старый бэкап
  `20261218-001500-accept-0.9.6-pre.3f43632/` (0.9.6-pre.879e4e2, sha256
  `cd30b5da…cc049c`) не тронут. Изолированный сценарий (панель `:9390`,
  `MCPRIG_AUTH=off`, `testmcp` собран из HEAD):
  `panel.cjs` rc0 40/0/0 (все 12 DAP-шагов; журнал запуск/остановка/
  перезапуск alpha, reload generation 1–4); `gui-phase4.cjs` rc0 19/0,
  Z4 768 RU dark/light 768/768 без overflow; proxy-only `:9391`: `GET
  /login` 404, `POST /login` 405, `POST /api/login` 404, `GET /api/state`
  без заголовка 401 `{"error":"нужна авторизация","login":true}`, с
  `x-mcp-proxy-secret` + `X-Forwarded-User` 200; изолированные процессы
  убиты, temp data dirs удалены, 9390/9391 свободны, живой сервис
  active/healthz ok. Промежуточный `0.9.6-pre.3f43632` (sha256
  `af9a87c9…d6dc`, commit `3f43632`) установлен ранее; его бэкап
  сохраняется.
- **Находки:** F-1 (P1) — `ci.yml` push `dev`; F-2 (P2) — метод `/login` до
  `loginEnabled()`; F-3 (P2) — стабильный `sandbox_timeout_test.go` (12 с/8 с,
  mutation FAIL/PASS, логи `phase7-evidence/`); F-4 (P3) —
  `versioning.md` без `v0.9.5`; F-5 (P2) — `.table-scroll`/`overflow-x: auto`,
  GUI Z4 768 RU и счётчики 19; долги §7 — `release-digests.sh` + офлайн-тест,
  fallback `release.yml` для старых тегов, `queries_day_test.go`, soak
  `search_tools`/queries growth/settle, `parsecommand_exec_test.go` (замыкания
  и субпроцессы), safelog-права и LOW-1/LOW-2, стабилизация
  `shutdown_test.go` с mutation FAIL, GUI O3 mutation FAIL/PASS;
  gitleaks-фикс в `5d0a482` (`strings.Repeat("s",24)`/
  `strings.Repeat("z",24)`, `internal/mcpserver/skills_log_phase7_test.go:33`,
  `internal/manager/phase7_safelog_sites_test.go:145`).
- **PR и CI:** PR #112 `openchamber/phase-7-acceptance` → `dev` MERGED
  2026-12-17T01:17:10Z (merge `1b129efd5f0b0fb7fe2c4881cfec269717cdbe2e`,
  head `3be0349f13ff1f2925cbc486b5a6c5bb072999be`, base
  `b4a85c25ec27001cf2b2cf3a9dc8c11ee5bc7d9b`); на `3be0349` все 16 проверок
  `pass` (12 jobs `ci.yml`, 2 CodeQL + aggregate, dependency-review); на
  `1b129ef` прогонов CI не было — `ci.yml` тогда не триггерился на push в
  `dev`, исправлено `.github/workflows/ci.yml` (`on.push.branches:
  [master, dev]`, F-1). PR #113 `openchamber/phase-7-hermes-fixes` → `dev` MERGED
  2026-12-17T23:46:54Z (merge `a9935f311434366543dab016de2b80df503b6c50`,
  head `0a911170fdf4b1e9b7834bbc306b9096451c5a2f`, код-коммит `5d0a482`);
  CI PR #113 на `0a91117` — 16/16 checks `pass` (`ci.yml` run `50183552455`,
  12/12 jobs включая `macos`; CodeQL `50183552440`; `dependency-review`
  `50183552526`). Ранее на `5d0a482` run `50166597591`: attempt 1 — 11/12
  jobs `ci.yml` success, `macos` (job `154703334903`) отменён
  2026-12-17T22:08:17Z после 15 мин без раннера (steps 0, не дефект кода),
  CodeQL `50166597665` и `dependency-review` `50166597539` success;
  `gh run rerun 50166597591 --failed` → attempt 2 — `status=completed`,
  `conclusion=success` (`updatedAt=2026-12-17T23:10:13Z`), `macos` (job
  `154741035549`) success, все 12 jobs `ci.yml` success. После мержа push-триггер
  `ci.yml` на `dev` на `a9935f3` — run `50186291774`, `conclusion=success`,
  12/12 jobs. Код/тесты на `5d0a482`; `0a91117` — docs-only коммит поверх
  `5d0a482`, дерево кода не меняет.
- **Ревью:** arbiter PASS (0 blocker/major, 6 minor исправлены), paladin PASS
  (2 LOW исправлены, повторная проверка PASS; остаточный LOW —
  `DELETE /api/env` для OpenBao-only при патологическом эхе значения в
  ошибке OpenBao), proctor PASS (0 блокеров; остаточные Low: inline fallback
  workflow не тестирован напрямую, негативный рост `queries` в soak вручную,
  несколько safelog-веток без прямых тестов, DELETE OpenBao-only),
  validator PASS; повторное ревью documenter-live — PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания);
  первое ревью — FAIL (история).
- **Внешнее/непроверенное:** реальный обмен OAuth/Keycloak, реальный
  release/тег/публикация, полный ручной GUI-обход, реальный рыночный soak
  60 с. Релиз/тег/публикация не выполнялись.
- **Ожидает:** повторная приёмка Гермесом по
  [C9-hermes-acceptance-prompt.md](checkpoints/C9-hermes-acceptance-prompt.md);
  до вердикта PASS — стоп, релиз не выпускается; отчёт и находки P1/P2/P3 —
  после приёмки; вердикт Гермеса после повтора ещё не получен.

## Приёмка

Прогоны на чистом committed `5d0a482` (PASS; внешний каталог
`validator-5d0a482-logs/`, `summary.txt`) и установка кандидата (внешний
каталог `validator-5d0a482-install/`); полная таблица с фрагментами логов —
в [C10](checkpoints/C10-phase-7-hermes-fixes.md). Старые прогоны до коммита
(`validator-final-logs/`) — не committed HEAD.

- `bash scripts/docs-check.sh` — rc0 (`links resolve`, `no personal paths`,
  `no orphans`, `language parity`, `anchors (35)`, `doc freshness`);
  `bash scripts/release-docs-check.sh v0.9.5` — rc0; `version-pins-test` —
  rc0; `release-docs-check-test` — rc0; `release-digests-test` — rc0;
  `openspec validate --all` — rc0 (`20 passed, 0 failed`);
  `node scripts/codemap.mjs changes --root ./` — `No changes detected.` в
  рабочем дереве (карты обновлены в docs-only коммите `0a91117`);
  `git diff --check` — rc0; паритет EN/RU — заголовки 1:1, `wc -m` ±5%.
- `make ci` (на `5d0a482`) — rc0 (824 с; `golangci-lint v2.15.0`
  `0 issues.`; `gitleaks v8.30.1` по истории 1029 commits, ~41.61 MB,
  `no leaks found`; gate все пакеты ok; docs-check/version-pins/
  release-docs/release-digests PASS; `GATE OK`, `CI LOCAL OK`).
- `bash scripts/gate.sh --full` ×3 (на `5d0a482`) — rc0/rc0/rc0
  (780/599/528 с): `GATE OK (full)`; `panel.cjs` 40/0/0; `gui-phase4.cjs`
  19/0 включая Z4 768 RU dark/light 768/768 без overflow; `sandbox-e2e`
  15 PASS; `contract-e2e` `E2E_AUTH=1` PASS; deploy-matrix 23/0
  (`DEPLOY MATRIX OK`); Docker `slim`/`full` `IMAGE SMOKE OK`.
- Отдельные rc0: sandbox-e2e (20 с), standalone contract-e2e `E2E_AUTH=1`;
  fuzz ×4 (`FuzzConfigLoad` 19448 execs 6.027 с, `FuzzSearchQuery` 17001
  6.067 с, `FuzzOAuthStoreLoad` 7770 6.040 с, `FuzzCallbackQuery` 34409
  6.049 с, дифф fuzz-артефактов пуст); soak 15 с/4 workers rc0 (19 с):
  `SOAK OK: duration=15.71s workers=4 requests=31304 rps=1992.0 failures=0`,
  verdict OK, errors/leaks `[]`, `search_tools` count=1480 failures=0,
  queries growth 199893, файлов 1; final-checks rc0 (gofmt 21 go-файл пусто,
  git status clean, bash -n 5 скриптов, YAML ci/release, процессов нет);
  docker cleanup rc0 (`mcprig:ci-slim`/`ci-full` удалены, контейнеров нет).
- Установка на хост (PASS): `0.9.6-pre.5d0a482` (sha256
  `3a5b7e6554b6ff33944ab7ef709dfad806d3913c98c121fb73c14b0a40877ba0`,
  revision `5d0a48267b16c2bd5b9c78f9bf7d5a6d78b85997`, go1.27.5,
  `vcs.modified=false`), атомарная установка (`install -m 755 ... && mv -f`),
  рестарт 01:46:55–01:46:58; active (MainPID 3514541); `mcprig --version` =
  `0.9.6-pre.5d0a482`; doctor rc0 `0 проблем` (main 9101/ha 9102, healthz
  200); `/healthz` `{"sets":2,"status":"ok"}`; status rc0 ok, 2 набора;
  9101/9102 → 200; ss 9088/9101/9102 pid 3514541/3514555/3514556; journal
  с 01:46:55 без WARN/ERROR/panic/fatal. Бэкап
  `~/.local/state/mcprig/backups/20261218-014647-accept-0.9.6-pre.5d0a482/`
  (3f43632 sha256 `af9a87c9…d6dc`, registry/env/config-env/seed, cat,
  systemd-юнит и `systemd-user/mcprig.service.d/override.conf`/`proxy.conf`);
  старый бэкап `20261218-001500-accept-0.9.6-pre.3f43632/` (879e4e2 sha256
  `cd30b5da…cc049c`) не тронут. Сценарий: `panel.cjs` rc0 40/0/0 (12
  DAP-шагов, журнал запуск/остановка/перезапуск alpha, reload generation
  1–4); `gui-phase4.cjs` rc0 19/0, Z4 768 RU dark/light 768/768; proxy-only
  `:9391`: GET /login 404, POST /login 405, POST /api/login 404,
  GET /api/state без заголовка 401 `{"error":"нужна авторизация","login":true}`,
  с `x-mcp-proxy-secret` + `X-Forwarded-User` 200; изолированные процессы
  убиты, temp data dirs удалены, 9390/9391 свободны, живой сервис ok.
- Ревью: arbiter PASS, paladin PASS, proctor PASS, validator PASS;
  повторное ревью documenter-live — PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания);
  первое ревью — FAIL (история).
- **PR/CI:** PR #112 merged 2026-12-17T01:17:10Z (`1b129ef`, head `3be0349`,
  base `b4a85c2`; 16/16 на `3be0349`, 0 на merge-коммите — F-1 исправлен
  `on.push.branches: [master, dev]`); PR #113 (`openchamber/phase-7-hermes-fixes`
  → `dev`) MERGED 2026-12-17T23:46:54Z (merge `a9935f3`, head `0a91117`,
  код-коммит `5d0a482`); CI PR #113 на `0a91117` — 16/16 checks `pass`
  (`ci.yml` run `50183552455`, 12/12 jobs включая `macos`; CodeQL
  `50183552440`; `dependency-review` `50183552526`). Ранее на `5d0a482` run
  `50166597591` attempt 1 — 11/12 jobs `ci.yml` success, `macos` (job
  `154703334903`) отменён 2026-12-17T22:08:17Z после 15 мин без раннера
  (steps 0, не дефект кода), CodeQL `50166597665` и `dependency-review`
  `50166597539` success; `gh run rerun 50166597591 --failed` → attempt 2 —
  `status=completed`, `conclusion=success` (`updatedAt=2026-12-17T23:10:13Z`),
  `macos` (job `154741035549`) success, все 12 jobs `ci.yml` success. После
  мержа push-триггер `ci.yml` на `dev` на `a9935f3` — run `50186291774`,
  `conclusion=success`, 12/12 jobs. Код/тесты на `5d0a482`; `0a91117` —
  docs-only коммит поверх `5d0a482`, дерево кода не меняет.
- **Ожидает:** повторная приёмка Гермесом по
  [C9-hermes-acceptance-prompt.md](checkpoints/C9-hermes-acceptance-prompt.md);
  вердикт после повтора ещё не получен; после передачи — стоп до вердикта,
  PASS обязателен до релиза; отчёт Гермеса и замечания P1/P2/P3 — после его
  приёмки.

## Не-цели

- Релиз: тег, публикация, GHCR/Docker Hub push, GitHub release, правка
  `master` — только по слову владельца и после вердикта PASS Гермеса; в этой
  фазе релиз не выпускается.
- Копирование отчётов аудита/приёмки (внешний каталог) в репозиторий или
  выдумывание строк истории без существующего артефакта.
- Изменение контракта API/конфига сверх наблюдаемых правок фазы 7
  (перечислены в 0009 и 0010); `master`, `v0.9.5` и релиз не затрагиваются.

## Открытые

- PR [#113](https://github.com/akrhin/mcprig/pull/113)
  `openchamber/phase-7-hermes-fixes` → `dev` — **MERGED**
  2026-12-17T23:46:54Z (merge `a9935f311434366543dab016de2b80df503b6c50`,
  head `0a911170fdf4b1e9b7834bbc306b9096451c5a2f`, код-коммит `5d0a482`);
  CI PR #113 на `0a91117` — 16/16 checks `pass` (`ci.yml` run `50183552455`,
  12/12 jobs включая `macos`; CodeQL `50183552440`; `dependency-review`
  `50183552526`). Ранее на `5d0a482` run `50166597591`: attempt 1 — 11/12
  jobs `ci.yml` success, `macos` (job `154703334903`) отменён
  2026-12-17T22:08:17Z без раннера (steps 0), CodeQL/`dependency-review`
  success; rerun attempt 2 — `status=completed`, `conclusion=success`
  (`updatedAt=2026-12-17T23:10:13Z`), `macos` (job `154741035549`) success,
  все 12 jobs `ci.yml` success. После мержа push-триггер `ci.yml` на `dev` на
  `a9935f3` — run `50186291774`, `conclusion=success`, 12/12 jobs. Код/тесты
  на `5d0a482`; `0a91117` — docs-only коммит поверх `5d0a482`.
  PR #112 `openchamber/phase-7-acceptance` → `dev` — MERGED
  2026-12-17T01:17:10Z (merge `1b129ef`, head `3be0349`, base `b4a85c2`).
- Повторная приёмка Гермесом — промт `C9-hermes-acceptance-prompt.md`;
  Гермес обязан прогнать субагентов (explorer/validator/paladin/arbiter/
  proctor/documenter-live; fixer запрещён на кандидате — допускается только во временной изолированной копии для воспроизведения находки и mutation evidence);
  при недоступности провайдера
  (429) — явно сообщить, PASS без §3 не выдавать; после передачи — стоп до
  вердикта; отчёт/замечания P1/P2/P3 — после приёмки; релиз/тег/публикация до
  вердикта PASS не выпускаются; вердикт Гермеса после повтора ещё не получен.
- Повторное ревью documenter-live — PASS (0 блокеров, 0 major; прошлые 2 blocker, 1 major, 4 minor закрыты; 2 P3-примечания);
  первое ревью — FAIL (история).
- Установка `0.9.6-pre.5d0a482` и полные ворота на committed `5d0a482`
  выполнены (PASS; логи `validator-5d0a482-logs/`,
  `validator-5d0a482-install/`); CI PR #113 — 16/16 на `0a91117`, push-прогон
  `ci.yml` на `dev` `a9935f3` — `50186291774` success; остаётся повторная
  приёмка Гермеса.
- Отчёты аудита 2026-12-15 и приёмки остаются во внешнем каталоге; в
  `docs/history/index.md` они не вносились.

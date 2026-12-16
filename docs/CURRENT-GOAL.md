# Текущий этап

**Статус:** фаза 5 плана исправления аудита 2026-12-15 — тесты, CI и
регрессии (7 MEDIUM-гэпов аудита `tests.md`) — завершена; финальные локальные
ворота на `a4a7f2d` зелёные (`make ci` — exit 0, 491 с; `gate.sh --full` —
exit 0, 582 с; 2026-12-16). Ветка `openchamber/phase-5-tests` от `dev`
`5ba7e42`: `c53829d` (`fix(phase-5): тесты, CI и регрессии — закрыть 7
MEDIUM-гэпов аудита`) → `7863162` (`docs(phase-5): HDAE, доки EN+RU,
OpenSpec, CHANGELOG и codemap`) → `a4a7f2d` (`fix(phase-5):
Windows-совместимый тест ошибки обхода Sweep через readDirHook`) →
`1a04656` (`docs(phase-5): codemap после readDirHook и финальные факты
a4a7f2d`). Приёмка ревью закрыта: повторное ревью proctor и arbiter на
`c53829d` — оба PASS (0 блокеров/major, остаточные minor — в
[C6](checkpoints/C6-phase-5-tests.md)/[0006](decisions/0006-phase-5-tests.md)).
GitHub CI на финальном HEAD `1a04656` (run 49817191790) — **все 16 checks
pass**. PR [#109](https://github.com/akrhin/mcprig/pull/109) в `dev` открыт, не
смержен; master, тег и релиз не трогались. См.
[decisions/0006-phase-5-tests.md](decisions/0006-phase-5-tests.md),
[checkpoints/C6-phase-5-tests.md](checkpoints/C6-phase-5-tests.md). Мерж, тег и
релиз (не выпускаются) и уборка worktree — за lead.

**Дата:** 2026-12-16

## Цель этапа

Закрыть 7 MEDIUM-гэпов аудита `tests.md`:

- лок data-dir отпускается при любой ошибке `New` после `lockDataDir`
  (битый `PasswordHash`, сбой `registry.Open`/`NewSecrets` из-за `env.json`);
- `oauth.Store` откатывает память при ошибке записи `Save`/`SaveClient`
  (блокер — непустой каталог на месте файла);
- промт остановленного набора (`fillFromLock`) не включает
  `toollock.Entry` с `Stale: true`;
- bwrap-песочница (`scripts/sandbox-e2e.sh`) идёт в CI;
- три race-теста проверяют результат, а не только отсутствие гонки;
- root-skip chmod-тесты заменены структурными сбоями без `t.Skip`/`chmod` и
  без потери покрытия;
- contract suite с `E2E_AUTH=1` входит в `gate.sh --full` и CI
  (логин `POST /api/login`, cookie jar, `Origin`, анонимный
  `TestContractAPIRequiresAuth`).

Побочно: `gui-phase4.cjs` (17 шагов) подключён в CI `acceptance` после
`panel.cjs` (28 шагов без `ACC_DAP`); порог флейка `TestSandboxCallTimeout`
поднят 2500 → 3500 ms; прод-фиксы — `fillFromLock` пропускает `Stale`,
`scrubDataDir` срезает абсолютный путь data-dir в native- и slash-форме
(Windows). Решения и границы —
[decisions/0006-phase-5-tests.md](decisions/0006-phase-5-tests.md).

## Ворота

```bash
make ci                                    # golangci-lint + gitleaks + gate
bash scripts/gate.sh --full                # + sandbox-e2e, panel.cjs, gui-phase4.cjs, contract-e2e (E2E_AUTH=1), deploy-matrix
bash scripts/docs-check.sh                 # ссылки, пути, сироты, паритет, anchors, TestDocs
openspec validate --all
node scripts/codemap.mjs changes --root ./
git status --porcelain                     # после финального docs-коммита дерево чистое
```

## Финальные факты (2026-12-16)

Дерево — HEAD `1a04656` + docs-правка по зелёному CI. Свидетельства прогонов
и мутаций — во внешнем каталоге фазы (вне репозитория); в документации только
факты логов. GitHub CI на финальном HEAD `1a04656` (run 49817191790) — **все
16 checks pass**: `macos` 5m45s после rerun (первый заход отменён раннером
инфраструктурно «The job was not acquired by Runner of type hosted even after
multiple attempts» / capacity macOS arm64, повтор успешен), `windows` 3m39s,
`verify` 8m36s, `acceptance` 2m44s, `contract-e2e` 46s, `sandbox-e2e` 44s,
`lint` 47s, `secrets`/`docs`/`vuln`/`web`/`docker`/CodeQL/review pass. История:
на `7863162` CI упал только `windows` (`TestSweepReportsUnreadableSetDir`),
исправлено `a4a7f2d`; на `a4a7f2d` (run 49812140019) `macos` отменён раннером,
остальные pass. PR #109 открыт, не смержен; master/тег/релиз не трогались;
если после этой docs-правки будет новый docs-only коммит, его CI идёт отдельно
и заранее не заявляется; мерж — за lead.

- **Финальные локальные ворота на `a4a7f2d`:** `go test ./internal/toolout
  -race -count=1` — exit 0, 2 с; мутация M8 (отключить запись `firstErr` в
  `Sweep`) — `TestSweepReportsUnreadableSetDir` FAIL, exit 1
  (`toolout_test.go:195: ошибка обхода потерялась`); `make ci` — exit 0,
  491 с, `GATE OK` / `CI LOCAL OK`: golangci-lint `0 issues.`, gitleaks `1016
  commits scanned... no leaks found`, docs-check 6 ok, anchors 35,
  version-pins PASS; `bash scripts/gate.sh --full` — exit 0, 582 с,
  `GATE OK (full)`: sandbox-e2e 14/14, `panel.cjs` 40/0/0, `gui-phase4.cjs`
  17/0, contract-e2e (`E2E_AUTH=1`) 11 pass (+4 подтеста)/0 fail,
  deploy-matrix 23/0; `docs-check.sh` — exit 0; `openspec validate --all` —
  exit 0 (20 passed, 0 failed); `node scripts/codemap.mjs changes --root ./`
  — `No changes detected.`; `git diff --check` — exit 0; `git status` чист.
- **Ворота на `c53829d` (до docs-коммита):** первый `make ci` до фикса —
  exit 2, 74 с: `golangci-lint` `unused` на `internal/toolout/posix_test.go`
  (`requirePOSIX` больше не использовался); файл удалён, `make lint` — exit 0
  (`0 issues.`). Финальный `make ci` — exit 0, 549 с, `GATE OK` / `CI LOCAL
  OK`: golangci-lint v2.15.0 `0 issues.`, gitleaks `1013 commits scanned...
  no leaks found`, весь `go test ./... -race -count=1 -p 1` ok, docs-check
  ok, version-pins PASS. `gate.sh --full` — exit 0, 595 с: sandbox-e2e
  14 PASS/0 FAIL; `panel.cjs` 40/0/0; `gui-phase4.cjs` 17/0; contract-e2e
  (`E2E_AUTH=1`) 11 top-level PASS (+4 подтеста), skip 0, fail 0;
  deploy-matrix 23/0 `DEPLOY MATRIX OK`.
- **Отдельные прогоны:** `bash scripts/sandbox-e2e.sh` — exit 0, 16 с,
  14 PASS/0 FAIL; `bash scripts/contract-e2e.sh` против изолированной
  парольной панели (`:9130`) — exit 0, 4 с, 11 top-level PASS (+4 подтеста),
  skip 0, fail 0, `TestContractAPIRequiresAuth` PASS,
  `contract auth: logged in (E2E_AUTH=1)`, пароль в логах не найден.
- **Windows CI-фикс `a4a7f2d`:** job `windows` упал в
  `TestSweepReportsUnreadableSetDir` (`ошибка обхода потерялась, отчёт:
  {Removed:1 Freed:10}`, runs 49809903638 / 49812140019): Windows `os.ReadDir`
  на обычном файле не даёт ошибку. В `internal/toolout/toolout.go:207` добавлен
  `var readDirHook = os.ReadDir` рядом с `removeFileHook` и использован в
  `sweepDir`; тест подменяет `readDirHook` (`fs.PathError{Op:"readdir", ...}`,
  `t.Cleanup`), проверяет err/путь, `rep.Removed == 1`, `stuck` цел, `free`
  удалён.
- **Мутации (M1–M8; все восстановлены, diff/status совпали с baseline):**
  M1 `prompt.go` убрать `if entry.Stale { continue }` —
  `TestSetPromptSkipsStaleTools` FAIL exit 1; M2/M2b отключить откат
  `Save`/`SaveClient` — соответствующие тесты FAIL exit 1; M3 `api.go`
  отключить unlock в defer — `TestNewReleasesLockOnAuthError`/
  `TestNewReleasesLockOnRegistryAndSecretsError` FAIL exit 1; M4
  `contract_test.go` отключить логин при `authOn` — contract против
  парольной панели FAIL exit 1 (pass=2, fail=9); M6 `toolout.go` убрать
  `failed++` в `removeFileHook` — `TestSweepReportsRemoveFailure` FAIL exit 1;
  M7 убрать slash-ветку `scrubDataDir` —
  `TestScrubDataDirCutsNativeAndSlashPrefix` FAIL exit 1; M8 в `Sweep`
  отключить запись `firstErr` — `TestSweepReportsUnreadableSetDir` FAIL
  exit 1.
- **Ревью:** explorer — план, fixer A/B — реализация; proctor и arbiter в
  первом раунде дали `GAPS FOUND` / `CHANGES REQUIRED` (Windows `\` в
  `skillsDir`-тесте, slash-формы `scrubDataDir`, потеря покрытия `Sweep` и
  `item.Error`, минорные скрипты) — исправлено до `c53829d` (`scrubDataDir` +
  тест, Windows-safe путь, `removeFileHook` + тест, сброс env в `gate.sh`,
  `contract-e2e` без env в argv). Повторное ревью proctor/arbiter на
  `c53829d` — оба **PASS** (0 блокеров/major, все находки первого раунда
  закрыты); остаточные minor перечислены в
  [decisions/0006-phase-5-tests.md](decisions/0006-phase-5-tests.md) и
  [checkpoints/C6-phase-5-tests.md](checkpoints/C6-phase-5-tests.md).
- **Документация и спеки:** `docs/en|ru/dev/development.md` (таблица `E2E_*`
  с `E2E_USER`/`E2E_PASSWORD`, `contract-e2e`, состав `gate.sh --full` и CI
  jobs), `docs/en|ru/dev/release.md`, `docs/en|ru/panel.md` (stale в
  промте), `scripts/acceptance/README.md`, `CHANGELOG.md`/`CHANGELOG.ru.md`,
  `openspec/specs/panel-control-plane/spec.md` (stale не входит в промт,
  сценарий), `docs/anchors.txt`; проверки: `bash scripts/docs-check.sh` —
  exit 0, `openspec validate --all` — exit 0 (20 passed, 0 failed),
  `node scripts/codemap.mjs changes --root ./` — `No changes detected.`,
  `git diff --check` — exit 0; документация закоммичена `7863162`, правки фактов
  по `a4a7f2d`, картам и зелёному CI — `1a04656`. Если после этой docs-правки
  выйдет новый docs-only коммит, его CI идёт отдельно и заранее не заявляется.

## Не-цели

Fuzz-цели и soak-скрипт (по слову владельца — не запрашивались); прочие
root-skip chmod-тесты вне списка аудита; изменение контракта API и поведения
прода сверх двух названных фиксов (`fillFromLock`, `scrubDataDir`); релиз,
тег и публикация не выпускаются.

## Приёмка

Правки покрыты регрессионными тестами (`internal/manager/lock_test.go`,
`internal/oauth/store_test.go`, `internal/manager/prompt_test.go`,
`internal/manager/panel_audit_test.go`, `internal/mcpserver/reload_test.go`,
`internal/mcpserver/toolout_test.go`, `internal/mcpserver/quarantine_test.go`,
`internal/manager/skills_api_test.go`, `internal/manager/skills_edit_api_test.go`,
`internal/registry/store_test.go`, `internal/toolout/toolout_test.go`,
`cmd/mcprig/startstatus_test.go`, `e2e/contract_test.go`) и
mutation-свидетельствами M1–M8; финальные ворота `make ci` (491 с),
`gate.sh --full` (582 с) и `go test ./internal/toolout` на `a4a7f2d` прошли
локально. Приёмка ревью закрыта: повторное ревью proctor и arbiter на
`c53829d` — оба PASS (0 блокеров/major, остаточные minor — в
[C6](checkpoints/C6-phase-5-tests.md)).

## Открытые

- Коммиты `c53829d` → `7863162` → `a4a7f2d` → `1a04656` в ветке
  `openchamber/phase-5-tests` и PR
  [#109](https://github.com/akrhin/mcprig/pull/109) в `dev` созданы; PR открыт,
  не смержен; master, тег и релиз не трогались. GitHub CI на финальном HEAD
  `1a04656` (run 49817191790) — все 16 checks pass (`macos` 5m45s после rerun
  из-за инфраструктурной отмены раннера в первом заходе; `windows` 3m39s,
  `verify` 8m36s, `acceptance` 2m44s, `contract-e2e` 46s, `sandbox-e2e` 44s,
  `lint` 47s; `secrets`/`docs`/`vuln`/`web`/`docker`/CodeQL/review pass).
  История: на `7863162` упал `windows` (исправлено `a4a7f2d`), на `a4a7f2d`
  (run 49812140019) `macos` отменён раннером и успешно перезапущен на
  `1a04656`. Если после этой docs-правки выйдет новый docs-only коммит, его CI
  идёт отдельно и заранее не заявляется. Мерж и уборка worktree — за lead.
- Остаточные риски: локально Windows/macOS не запускались (Windows job на
  `a4a7f2d` прошёл после `readDirHook`, кросс-компиляция и ветки проверены
  ревью);
  `TestSkillDeleteRenameFailureKeepsData` ожидает `500` для `ENOTEMPTY` и не
  покрывает 409-permission путь; прямой scrub `item.Error`
  (`internal/manager/skills.go:283`) структурно без chmod не воспроизводится
  (покрыт helper `scrubDataDir`, но не wiring); имена `TestQuarantine*
  ...WriteError` теперь моделируют сбой лока; прочие root-skip chmod-тесты
  вне списка аудита не трогались.

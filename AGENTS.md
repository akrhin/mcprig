# mcprig (Go)

Один бинарник: MCP-прокси на «набор» (мета-инструменты вместо каталога всех инструментов), панель управления, дашборд.

## Сначала прочитай

Маршрут по задаче; одна правда живёт в страницах ниже, здесь — только жёсткие инварианты и входные точки:

1. [README.md](README.md) — что это и быстрый старт.
2. [docs/index.md](docs/index.md) — карта документации (EN — канон, RU — [docs/ru/index.md](docs/ru/index.md)).
3. [codemap.md](codemap.md) — карта кода: архитектура, точки входа, ответственность каталогов, поток данных; для глубокой работы — `codemap.md` нужного каталога.
4. [docs/en/dev/maintenance.md](docs/en/dev/maintenance.md) — playbook сопровождения: поддержка, обновления, диагностика (RU — [docs/ru/dev/maintenance.md](docs/ru/dev/maintenance.md)).
5. Смотря по задаче: [docs/en/dev/release.md](docs/en/dev/release.md) — релиз и CI, [docs/en/versioning.md](docs/en/versioning.md) — версии, объём и changelog, [docs/en/dev/development.md](docs/en/dev/development.md) — сборка, тесты, стенд.

Оглавление: [Правила репозитория](#правила-репозитория) · [Релиз и версии](#релиз-и-версии) · [Язык документации](#язык-документации) · [Оркестрация фаз](#оркестрация-фаз-эксперимент-2026-12-03) · [Команды](#команды) · [Диаграммы и картинки](#диаграммы-и-картинки) · [Ссылки](#ссылки) · [Repository Map](#repository-map) · [GitHub — часть работы](#github--часть-работы)

## Правила репозитория

- **Контракт важнее кода.** Поведение берётся из `docs/history/reference/ts-manager-contract.md`, а не из TS-исходников. Ни одна строка TS сюда не переносится: перенос строки тянет баг и убивает смысл переписывания.
- **Дефекты эталона — требования, а не наследство.** Список обязательных исправлений — в конце контракта (auth fail-closed, allowlist env, токены не уходят в клиент).
- Ворота этапа — одна команда, названная в `docs/CURRENT-GOAL.md`. Агент гоняет её сам.
- Один коммит — одно осмысленное изменение; `git commit` без `--no-verify` (хуки проверяют сборку и тесты).
- Документация — часть изменения: поведение, команды, конфиг или вывод изменились → `docs/en/` и `docs/ru/` вместе; заметное пользователю изменение → строка в `CHANGELOG.md` под `## [Unreleased]`, внутреннее (доки, тесты, CI, рефакторинг, тулинг) — без строки, PR говорит «no user-visible change»; обновлять нечего — сказать об этом в итоге.
- Ветки: `master` — релиз, `dev` — интеграция; задача — ветка от `dev`, PR в `dev`; в `master` — только PR `dev` → `master`, затем релизная ветка и тег.
- Оформление issue и PR — `CONTRIBUTING.md` / `CONTRIBUTING.ru.md`; шаблоны — `.github/ISSUE_TEMPLATE/` и `.github/PULL_REQUEST_TEMPLATE.md`.
- Перед тегом/релизом собрать артефакт локально из проверяемого коммита и поставить его вместо текущего установленного релиза; ворота и пользовательский сценарий гонять на установленной dev-сборке.

## Релиз и версии

- Релизное = заметное пользователю (контракт, конфиг, CLI, панель, мета-инструменты, поведение оператора, багфикс, наблюдаемый security/perf-фикс); доки, тесты, CI, рефакторинг и тулинг changelog не трогают и релиз не форсируют.
- Поднятие выводится из `## [Unreleased]`: только Fixed/Security → `PATCH` (0.9.Z+1); Added/Changed/Deprecated/Removed или `BREAKING CHANGE:` → `MINOR` до 1.0. Сейчас 0.9.x; 0.10.0 — осознанный этап MINOR, 1.0.0 — отдельное решение владельца.
- Ворота — `bash scripts/release-scope-check.sh --prev-tag vPREV vX.Y.Z` (шаг 4/8 `release.sh` до коммита и тега) и её тест в `scripts/gate.sh`; цель 3–20 пунктов и ≤120 непустых строк, потолок 30 пунктов / 200 строк, `MINOR` <3 пунктов — WARN; срез `release/X.Y.Z` замораживает объём (только блокирующие фиксы).
- Опубликованные секции не переписываются — политика действует вперёд; 0.9.7 и старше заморожены.
- Подробности (таблица пинов, категории changelog, каналы образов, порядок выпуска) — в [docs/en/versioning.md](docs/en/versioning.md) и [docs/en/dev/release.md](docs/en/dev/release.md), RU-зеркала рядом.

## Язык документации

EN — канонический текст, RU — зеркало той же страницы: заголовки совпадают 1:1, объём — в пределах ±5% по `wc -m`. Идентификаторы кода (флаги, переменные окружения, имена инструментов) не переводятся. Только по-русски живут `docs/CURRENT-GOAL.md`, `docs/decisions/` и `docs/checkpoints/` (внутренние записи решений и приёмки HDAE), всё под `docs/history/` и `docs/dev-real-servers.md`.

## Оркестрация фаз (эксперимент, 2026-12-03)

- Одна фаза плана = отдельная сессия-оркестратор (`session.create` с `ownWork`): один результат, gate одной командой, non-goals и непересекающийся write scope.
- Сессия-оркестратор обязана делегировать: сама не пишет код и не ведёт разведку, а запускает 1–3 субагента по типу работы (explorer/fixer/validator/arbiter/paladin) и принимает от них команду, код возврата и лог.
- Субагент не запускает субагентов: цепочка «фаза → субагенты» живёт только через сессии, не через `subagent`-вызов.
- Lead выдаёт фазы, держит 2–3 в полёте, следит за зависимостями и пересечением файлов, принимает evidence и решает merge/переход. Работу фазы lead не переделывает.
- Провал чинится в той же сессии-оркестраторе, а не новой полосой.
- Порог: фаза от двух файлов или с риском; однострочные правки идут напрямую.
- Делегация проверяема: у сессии-фазы должны быть дочерние сессии (`session_v2.parent_id`).
- Модель фазы — по роли orchestrator; сильные модели — только в субагентах-ролях (arbiter/paladin/oracle/designer), не назначать оркестратору вручную.

## Команды

```bash
go build ./...                    # сборка
go vet ./...                      # статика
go test ./... -race -count=1 -p 1 -timeout 20m  # тесты; -p 1 обязателен: пакеты manager и e2e
                                  # поднимают наборы в общем диапазоне 9200–9299
bash scripts/gate.sh              # gofmt, build, vet, тесты -race, docs-check, version-pins,
                                  # release-scope-check, release-docs-check, release-changelog-links,
                                  # release-digests, gate-timeout и soak тесты
bash scripts/gate.sh --full       # то же + sandbox-e2e, приёмка панели (panel.cjs + gui-phase4.cjs),
                                  # contract-e2e (E2E_AUTH=1), deploy-matrix, docker build + smoke slim/full
go test ./e2e -run TestLifecycle -v   # панель + набор + stdio-даунстрим, без подготовки
bash scripts/contract-e2e.sh      # контракт против BASE (по умолчанию 127.0.0.1:9091)
bash scripts/sandbox-e2e.sh       # bwrap-песочница на живом хосте: 15/15 PASS
bash scripts/docs-check.sh        # ворота документации: ссылки, личные пути, сироты, паритет языков, docs/anchors.txt
bash scripts/release-scope-check.sh --prev-tag vPREV vX.Y.Z  # объём релиза и подъём версии по CHANGELOG
bash scripts/dev-real-set.sh      # стенд на живых серверах: см. docs/dev-real-servers.md
```

Пакет, чьи тесты поднимают stdio-серверы, обязан иметь `TestMain` с
`downstream.RunChildGuardMode(os.Args)`: сторож — это `os.Executable()`, и без
перехвата тестовый бинарник вместо сервера запускает тесты (песочница при этом
молча «протекает»).

Go-тулчейн: модуль требует 1.27.5, и столько же стоит на хосте разработки; `GOTOOLCHAIN=auto` подтянет нужный тулчейн, если локальный отстал (проверено: `GOTOOLCHAIN=go1.27.5 go version`).

## Диаграммы и картинки

`docs/diagrams/` — по файлу `.json` (спецификация) → `.html` (archify) → `.png` (растр)
на каждом языке. Правится только `.json`, остальное перегенерируется:

```bash
archify finalize architecture docs/diagrams/mcprig.why.en.json docs/diagrams/mcprig.why.en.html \
  --quality showcase --out-dir .tmp/diagrams --json
```

`finalize` прогоняет validate → deliver → check → browser-check; второй прогон в тот же
каталог падает на `viewer/evidence-path-conflict` — каждому прогону свой `--out-dir`, а
`*.delivery.json` и `.review/` в репозиторий не коммитятся. PNG снимается headless-Chrome
с `--force-device-scale-factor=2`, из копии `.html` с добавленным в `<head>` стилем
`.toolbar,.diagram-nav{display:none!important}` (иначе в кадр попадают кнопки вьюера), в
тёмной теме: `"…?theme=dark"`. Карточки-подсказки в режиме `?embed=1` не рисуются —
для PNG этот параметр не ставить.

Скриншот панели для README (`design/ui/panel.png`) — живая панель под
`systemd-run --user` на отдельном порту, тёмная тема, EN, 1280 CSS px при DPR 2;
прежний кадр уезжает в `design/ui/archive/panel-<версия>.png`.

## Ссылки

- Версионирование, объём релиза, changelog-правила, каналы и теги образов: `docs/en/versioning.md` (RU — `docs/ru/versioning.md`).
- Сопровождение и поддержка: `docs/en/dev/maintenance.md` (RU — `docs/ru/dev/maintenance.md`).
- Стенд на настоящих серверах: `docs/dev-real-servers.md` (serena, socraticode, xerj).
- Эталон: замороженный `lazy-mcp@5a963c5` (upstream-совместимый пакет); поведение, которое переносим, — `docs/history/reference/ts-manager-contract.md`.
- MCP Go SDK: `github.com/modelcontextprotocol/go-sdk` v1.9.1-0.20261127104346-48c1dd0dd3b1, протокол по умолчанию `2026-07-28`.

## Repository Map

Полная карта кода — `codemap.md` в корне проекта.

Перед работой над задачей читай `codemap.md`: архитектура и точки входа,
ответственность каталогов, поток данных между модулями.

Для глубокой работы по конкретному каталогу читай `codemap.md` этого каталога.
Карта хранится в репозитории, а её состояние — `.slim/codemap.json`
(`node scripts/codemap.mjs changes --root ./` показывает, что устарело).

Следи за картой: меняешь код каталога — обновляешь его `codemap.md` (и корневой
атлас, если изменился состав каталогов), затем `codemap.mjs update`. Ссылки
`file:line` в картах ручные и сдвигаются при любой правке файла.

## GitHub — часть работы

- Открытые issue — требования, а не фон: перед этапом и перед «готово» проверять `gh issue list --state open` и `gh pr list`; каждый открытый issue либо чинится в текущем этапе, либо отклоняется с причиной в самом issue.
- Проверки PR — до мержа и на релизе: красный CI не «перезапустим потом», а дефект, который чинится до тега.
- Закрытие issue — только после проверки на установленной сборке, со ссылкой на версию или коммит.

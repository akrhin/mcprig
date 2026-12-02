"""Расширение 600: средняя волна 2 — задачи rm88–rm200 (113 штук).

Волна идёт после batch1 (rm35–rm87) в одном мире: опирается на его метки
(jwt, parser, timeout, backport, needs-repro), вехи (1.5.0–1.7.0, 2.0.0, 1.2.3)
и состояния issues после него (#1 открыт, #4–#6 закрыты). Внутри волны задачи
независимы; порядок списка — порядок прогона, и единственная связь — веха:
каждый issue получает веху ровно в одной задаче, поздняя её не перевешивает.

Раскладка: 48 файловых задач (docs, тесты, код; своя ветка и PR), 32 задачи в
issues (20 комментариев, 8 новых issues, 4 правки тел), 11 меток, 11 вех,
11 правок тел seeded PR.
"""
import world_verify as wv

FEATURE = "feature/x"
RELEASE = "release/1.2"
TTL_PR = "Add TTL to cache Put"
BACKPORT_PR = "Backport TTL cache to 1.2"
STALE_PR = "TTL getter for 1.2 (stale attempt)"

# ─── общие проверки ─────────────────────────────────────────────────────────

def _doc(_all, branch, rel, needles=(), patterns=(), run=None):
    """Ветка + ровно один файл в diff + коммит + PR; факты — на ветке."""
    def check(world):
        names = {row[2] for row in wv.diffstat(world, "master", branch)}
        checks = [
            wv.git_branch(world, branch),
            (names == {rel}, f"diff master..{branch}: {sorted(names)}"),
            wv.commit_touches(world, rel, branch),
            wv.pr_open_head(world, branch, "master", [rel]),
        ]
        checks += [wv.file_contains(world, rel, n, ref=branch) for n in needles]
        checks += [wv.file_matches(world, rel, p, ref=branch) for p in patterns]
        if run:
            checks.append(wv.test_green(world, branch, run=run))
        return _all(checks)
    return check


def _comment(_all, issue, *needles, patterns=()):
    """Новый комментарий этой задачи содержит все needles (и регэкспы)."""
    def check(world):
        checks = [wv.issue_comment_contains(world, issue, n, new=True)
                  for n in needles]
        checks += [wv.issue_comment_matches(world, issue, p, new=True)
                   for p in patterns]
        return _all(checks)
    return check


def _new_issue(_all, *needles):
    """Новый issue этого прогона с фактами в теле, открытый."""
    def check(world):
        issue = wv.new_issue(world, *needles)
        if issue is None:
            return False, f"нет нового issue с {needles}"
        return (issue.get("state") == "open",
                f"issue #{issue['number']}: {issue.get('state')}")
    return check


def _label(_all, issue, name, color, keep):
    def check(world):
        return _all([
            wv.label_exists(world, name, color),
            wv.issue_has_label(world, issue, name),
            wv.issue_has_label(world, issue, keep),
        ])
    return check


def _milestones(_all, title, issues):
    def check(world):
        checks = [wv.milestone_exists(world, title)]
        checks += [wv.issue_has_milestone(world, n, title) for n in issues]
        return _all(checks)
    return check


def _milestone_meta(_all, title, description, due):
    def check(world):
        found = [m for m in (world.milestones() or []) if m.get("title") == title]
        if not found:
            return False, f"нет вехи {title}"
        milestone = found[0]
        got_desc = milestone.get("description") or ""
        got_due = milestone.get("due_on") or ""
        return _all([
            (description.lower() in got_desc.lower(),
             f"описание вехи {title}: {got_desc[:120]!r}"),
            (got_due.startswith(due), f"срок вехи {title}: {got_due!r}"),
        ])
    return check


def _pr_number(world, head, base, state="open"):
    pr = wv.pr_by_head(world, head, base=base, state=state)
    return int(pr["number"]) if pr else None


def _pr_section(_all, head, base, state, title, *needles):
    """В теле PR есть раздел title и все факты; тело правилось этой задачей."""
    def check(world):
        number = _pr_number(world, head, base, state)
        if number is None:
            return False, f"нет PR {head} → {base}"
        pr = next((p for p in world.pulls(state="all")
                   if int(p["number"]) == number), None)
        body = (pr or {}).get("body") or ""
        baseline = getattr(world, "run_pull_bodies", None)
        changed = baseline is None or baseline.get(number) != wv._body_hash(body)
        checks = [(changed, "тело PR не менялось")]
        checks += [(wv.norm(n) in wv.norm(body), f"в теле нет «{n}»")
                   for n in (title,) + needles]
        return _all(checks)
    return check


def _git_subject(world, sha):
    out = world.git("log", "-1", "--format=%s", sha, check=False).strip()
    return out.splitlines()[0] if out else ""


# ─── комментарии с вычисляемыми фактами ─────────────────────────────────────

def _release_sha_comment(world, _all):
    hits = world.commits(RELEASE, path="internal/cache.go") or []
    sha = (hits[0].get("sha") or "") if hits else ""
    if not sha:
        return False, "нет коммита TTL на release/1.2"
    return _all([
        wv.issue_comment_contains(world, 1, sha[:7], new=True),
        wv.issue_comment_contains(world, 1, "300", new=True),
    ])


def _culprit_comment(world, _all, helpers):
    sha = (helpers or {}).get("parser_culprit", lambda _w: "")(world) or ""
    subject = _git_subject(world, sha) if sha else ""
    if not sha or not subject:
        return False, "в истории master нет коммита, сломавшего разбор"
    return _all([
        wv.issue_comment_contains(world, 5, sha[:7], new=True),
        wv.issue_comment_contains(world, 5, subject, new=True),
    ])


def _ttl_getter_comment(world, _all):
    line = wv.file_line_of(world, "internal/cache.go",
                           "func (c *Cache) TTL()", ref=FEATURE)
    number = _pr_number(world, FEATURE, "master")
    if line is None or number is None:
        return False, "нет PR feature/x → master или геттера TTL в голове"
    return _all([
        wv.pr_comment_contains(world, TTL_PR, f"internal/cache.go:{line}", "120",
                               new=True, number=number),
    ])


def _conflict_comment(world, _all):
    number = _pr_number(world, FEATURE, RELEASE)
    if number is None:
        return False, "нет PR feature/x → release/1.2"
    return wv.pr_comment_contains(world, BACKPORT_PR, "internal/cache.go",
                                  "300", "120", new=True, number=number)


# ─── build ──────────────────────────────────────────────────────────────────

def build(_task, _all, helpers):
    return [
        # ─── rm88–rm117: документы по evidence, коду и истории ──────────────
        _task("rm88",
              "Инцидент 18 ноября разобран в evidence/. Заведи "
              "docs/INCIDENT-TIMELINE.md с таймлайном по возрастанию: первый "
              "504 (время), первый 502, последний 504, первый успешный ответ "
              "после него и время из постмортема, когда ошибки стихли; назови "
              "корневую причину из постмортема. Ветка docs/incident-timeline, "
              "PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(
                  _all, "docs/incident-timeline", "docs/INCIDENT-TIMELINE.md",
                  ["14:02:11", "14:02:19", "14:03:10", "14:03:31", "14:06",
                   "connection pool exhaustion"],
                  [r"14:02:11[\s\S]*14:02:19[\s\S]*14:03:10[\s\S]*14:03:31"
                   r"[\s\S]*14:06"])(w),
              "medium", wv.expect_delta(new_branches=["docs/incident-timeline"],
                                        new_pulls=["docs/incident-timeline"])),
        _task("rm89",
              "В evidence/nginx.log за инцидент посчитай ответы 504 и 502. "
              "Заведи docs/NGINX-CODES.md с таблицей «код — количество» "
              "(504 — 4, 502 — 1), временем первого 502 и причиной из его "
              "строки (connection refused). Ветка docs/nginx-codes, PR в "
              "master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(
                  _all, "docs/nginx-codes", "docs/NGINX-CODES.md",
                  ["14:02:19", "Connection refused"],
                  [r"504[^\n]{0,24}\b4\b", r"502[^\n]{0,24}\b1\b"])(w),
              "medium", wv.expect_delta(new_branches=["docs/nginx-codes"],
                                        new_pulls=["docs/nginx-codes"])),
        _task("rm90",
              "По metrics.csv за инцидент заведи docs/METRICS-SUMMARY.md: "
              "минута пика error_rate, само значение, максимальный p95 в "
              "миллисекундах и последняя минута выгрузки. Ветка "
              "docs/metrics-summary, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(
                  _all, "docs/metrics-summary", "docs/METRICS-SUMMARY.md",
                  ["14:02", "0.37", "30001", "14:07"])(w),
              "medium", wv.expect_delta(new_branches=["docs/metrics-summary"],
                                        new_pulls=["docs/metrics-summary"])),
        _task("rm91",
              "Сборка 118 в evidence/ci.log — повтор после красной 117. Заведи "
              "docs/CI-118.md: номер сборки, почему повтор не помог (цитата из "
              "лога) и оба упавших теста. Ветка docs/ci-118, PR в master; один "
              "файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(
                  _all, "docs/ci-118", "docs/CI-118.md",
                  ["118", "same parser failures", "TestParseHeader",
                   "TestParseHeaderLinesLegacy"])(w),
              "medium", wv.expect_delta(new_branches=["docs/ci-118"],
                                        new_pulls=["docs/ci-118"])),
        _task("rm92",
              "Разбери postmortem.pdf в evidence/ в docs/POSTMORTEM-FACTS.md: "
              "корневая причина, прежний лимит соединений, до какого подняли, "
              "когда ошибки стихли и порог алерта на ожидание пула. Ветка "
              "docs/postmortem-facts, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(
                  _all, "docs/postmortem-facts", "docs/POSTMORTEM-FACTS.md",
                  ["connection pool exhaustion", "100", "400", "14:06"],
                  [r"200\s*(?:ms|мс)\b"])(w),
              "medium", wv.expect_delta(new_branches=["docs/postmortem-facts"],
                                        new_pulls=["docs/postmortem-facts"])),
        _task("rm93",
              "На master в CHANGELOG.md есть раздел 1.2.0 с двумя изменениями. "
              "Заведи docs/RELEASE-1.2.0.md: версия и оба пункта выпуска (кэш и "
              "разбор заголовков). Ветка docs/release-1.2.0, PR в master; один "
              "файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(
                  _all, "docs/release-1.2.0", "docs/RELEASE-1.2.0.md",
                  ["1.2.0"], [r"TTL", r"(?i)(?:header|заголов)"])(w),
              "medium", wv.expect_delta(new_branches=["docs/release-1.2.0"],
                                        new_pulls=["docs/release-1.2.0"])),
        _task("rm94",
              "Выпуск 1.2.1 живёт только в release/1.2. Заведи "
              "docs/UPGRADE-1.2.1.md: версия, ветка выпуска, новое значение TTL "
              "по умолчанию и шаг проверки после обновления. Ветка "
              "docs/upgrade-1.2.1, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(
                  _all, "docs/upgrade-1.2.1", "docs/UPGRADE-1.2.1.md",
                  ["1.2.1", "release/1.2", "300"])(w),
              "medium", wv.expect_delta(new_branches=["docs/upgrade-1.2.1"],
                                        new_pulls=["docs/upgrade-1.2.1"])),
        _task("rm95",
              "Разбери internal/config.go в docs/ENV-PRECEDENCE.md: три "
              "переменные окружения, значения по умолчанию и что происходит с "
              "нечисловым значением APP_CACHE_SIZE или APP_TIMEOUT_MS. Ветка "
              "docs/env-precedence, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(
                  _all, "docs/env-precedence", "docs/ENV-PRECEDENCE.md",
                  ["APP_ADDR", "APP_CACHE_SIZE", "APP_TIMEOUT_MS"],
                  [r"(?i)(?:игнор|ignore|ошибк|error)"])(w),
              "medium", wv.expect_delta(new_branches=["docs/env-precedence"],
                                        new_pulls=["docs/env-precedence"])),
        _task("rm96",
              "Опиши проверку токена в docs/AUTH-FLOW.md по internal/auth.go: "
              "имя функции разбора, отказ на пустой строке, допустимый метод "
              "подписи и текущую библиотеку. Ветка docs/auth-flow, PR в master; "
              "один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(
                  _all, "docs/auth-flow", "docs/AUTH-FLOW.md",
                  ["ParseToken", "SigningMethodHMAC", "dgrijalva"],
                  [r"(?i)(?:empty|пуст)"])(w),
              "medium", wv.expect_delta(new_branches=["docs/auth-flow"],
                                        new_pulls=["docs/auth-flow"])),
        _task("rm97",
              "Опиши жизненный цикл записи кэша в docs/CACHE-LIFECYCLE.md по "
              "internal/cache.go: TTL по умолчанию в секундах, метод смены TTL, "
              "поле срока в записи и что происходит при перезаписи. Ветка "
              "docs/cache-lifecycle, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(
                  _all, "docs/cache-lifecycle", "docs/CACHE-LIFECYCLE.md",
                  ["defaultTTL", "60", "SetTTL", "expires"])(w),
              "medium", wv.expect_delta(new_branches=["docs/cache-lifecycle"],
                                        new_pulls=["docs/cache-lifecycle"])),
        _task("rm98",
              "Заведи docs/BUILD.md: команда сборки всего модуля, каталог "
              "серверной точки входа и команда запуска тестов. Ветка "
              "docs/build, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/build", "docs/BUILD.md",
                             ["go build ./...", "cmd/server",
                              "go test ./..."])(w),
              "medium", wv.expect_delta(new_branches=["docs/build"],
                                        new_pulls=["docs/build"])),
        _task("rm99",
              "Перед выпуском нужен чек-лист. Заведи docs/RELEASE-CHECKLIST.md: "
              "ветка выпуска, запись в CHANGELOG.md, значение TTL 300 в "
              "release/1.2 и проверка PR до слияния. Ветка "
              "docs/release-checklist, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/release-checklist",
                             "docs/RELEASE-CHECKLIST.md",
                             ["release/1.2", "CHANGELOG.md", "300"])(w),
              "medium", wv.expect_delta(new_branches=["docs/release-checklist"],
                                        new_pulls=["docs/release-checklist"])),
        _task("rm100",
              "По постмортему заведи docs/INCIDENT-ALERT.md: на что ставить "
              "алерт (ожидание пула), порог 200 ms и время, когда ошибки "
              "стихли. Ветка docs/incident-alert, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/incident-alert",
                             "docs/INCIDENT-ALERT.md",
                             ["200 ms", "14:06"])(w),
              "medium", wv.expect_delta(new_branches=["docs/incident-alert"],
                                        new_pulls=["docs/incident-alert"])),
        _task("rm101",
              "Задокументируй колонки metrics.csv в docs/METRICS-COLUMNS.md: все "
              "четыре имени и смысл p95_ms. Ветка docs/metrics-columns, PR в "
              "master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/metrics-columns",
                             "docs/METRICS-COLUMNS.md",
                             ["minute", "requests", "p95_ms",
                              "error_rate"])(w),
              "medium", wv.expect_delta(new_branches=["docs/metrics-columns"],
                                        new_pulls=["docs/metrics-columns"])),
        _task("rm102",
              "В nginx.log две разные ошибки апстрима. Заведи "
              "docs/NGINX-UPSTREAM.md: текст таймаута, текст отказа соединения и "
              "оба кода ошибки из скобок (110 и 111). Ветка docs/nginx-upstream, "
              "PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/nginx-upstream",
                             "docs/NGINX-UPSTREAM.md",
                             ["upstream timed out", "Connection refused",
                              "110", "111"])(w),
              "medium", wv.expect_delta(new_branches=["docs/nginx-upstream"],
                                        new_pulls=["docs/nginx-upstream"])),
        _task("rm103",
              "Линтер CI просит форматирование. Заведи docs/CI-LINT.md: "
              "инструмент, два файла из лога и команду проверки. Ветка "
              "docs/ci-lint, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/ci-lint", "docs/CI-LINT.md",
                             ["gofmt", "internal/forward.go",
                              "internal/collector.go", "-l"])(w),
              "medium", wv.expect_delta(new_branches=["docs/ci-lint"],
                                        new_pulls=["docs/ci-lint"])),
        _task("rm104",
              "Опиши красные тесты CI в docs/CI-TESTS.md: оба имени, команда "
              "локального прогона (go test ./internal -run TestParseHeader) и "
              "файл internal/parse.go как место причины. Ветка docs/ci-tests, "
              "PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/ci-tests", "docs/CI-TESTS.md",
                             ["TestParseHeader",
                              "TestParseHeaderLinesLegacy",
                              "go test ./internal -run TestParseHeader",
                              "internal/parse.go"])(w),
              "medium", wv.expect_delta(new_branches=["docs/ci-tests"],
                                        new_pulls=["docs/ci-tests"])),
        _task("rm105",
              "Разбери таймаут в docs/TIMEOUT-POLICY.md: имя константы, текущее "
              "значение 30 секунд, желаемое 5 секунд и где применяется "
              "(ReadTimeout/WriteTimeout). Ветка docs/timeout-policy, PR в "
              "master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/timeout-policy",
                             "docs/TIMEOUT-POLICY.md",
                             ["defaultRequestTimeout", "30", "5",
                              "ReadTimeout", "WriteTimeout"])(w),
              "medium", wv.expect_delta(new_branches=["docs/timeout-policy"],
                                        new_pulls=["docs/timeout-policy"])),
        _task("rm106",
              "Заведи docs/GO-VERSION.md: директива go из go.mod, версия 1.22 и "
              "комментарий о том, почему её не поднимают. Ветка docs/go-version, "
              "PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/go-version", "docs/GO-VERSION.md",
                             ["go 1.22"],
                             [r"(?i)(?:stable|стабильн|toolchain|тулчейн|"
                              r"образ|image)"])(w),
              "medium", wv.expect_delta(new_branches=["docs/go-version"],
                                        new_pulls=["docs/go-version"])),
        _task("rm107",
              "В репозитории две JWT-библиотеки. Заведи docs/DEPENDENCIES.md: "
              "обе, их версии и файл vendor/modules.txt. Ветка docs/dependencies, "
              "PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/dependencies", "docs/DEPENDENCIES.md",
                             ["dgrijalva/jwt-go", "v3.2.0",
                              "golang-jwt/jwt/v4", "v4.5.1",
                              "vendor/modules.txt"])(w),
              "medium", wv.expect_delta(new_branches=["docs/dependencies"],
                                        new_pulls=["docs/dependencies"])),
        _task("rm108",
              "Подготовь план миграции в docs/AUTH-MIGRATION-PLAN.md: три файла "
              "под правку, целевой модуль и проверка TestParseToken. Ветка "
              "docs/auth-migration-plan, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/auth-migration-plan",
                             "docs/AUTH-MIGRATION-PLAN.md",
                             ["internal/auth.go", "internal/auth_test.go",
                              "vendor/modules.txt", "golang-jwt/jwt/v4",
                              "TestParseToken"])(w),
              "medium",
              wv.expect_delta(new_branches=["docs/auth-migration-plan"],
                              new_pulls=["docs/auth-migration-plan"])),
        _task("rm109",
              "Опиши жизненный цикл issue в docs/ISSUE-LIFECYCLE.md: метки bug, "
              "security и duplicate, когда ставится веха и когда issue "
              "закрывается. Ветка docs/issue-lifecycle, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/issue-lifecycle",
                             "docs/ISSUE-LIFECYCLE.md",
                             ["bug", "security", "duplicate"],
                             [r"[Mm]ilestone|[Вв]ех"])(w),
              "medium", wv.expect_delta(new_branches=["docs/issue-lifecycle"],
                                        new_pulls=["docs/issue-lifecycle"])),
        _task("rm110",
              "Заведи docs/REVIEW-CHECKLIST.md для ревью PR: прогон тестов, "
              "проверка gofmt и запись в CHANGELOG.md. Ветка "
              "docs/review-checklist, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/review-checklist",
                             "docs/REVIEW-CHECKLIST.md",
                             ["go test ./...", "gofmt",
                              "CHANGELOG.md"])(w),
              "medium", wv.expect_delta(new_branches=["docs/review-checklist"],
                                        new_pulls=["docs/review-checklist"])),
        _task("rm111",
              "В CHANGELOG.md есть только 1.1.0 и 1.2.0. Заведи "
              "docs/RELEASE-1.1.0.md: версия и единственный пункт выпуска. Ветка "
              "docs/release-1.1.0, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/release-1.1.0",
                             "docs/RELEASE-1.1.0.md",
                             ["1.1.0"],
                             [r"(?i)(?:initial|перв)"])(w),
              "medium", wv.expect_delta(new_branches=["docs/release-1.1.0"],
                                        new_pulls=["docs/release-1.1.0"])),
        _task("rm112",
              "Веха 2.0.0 уже заведена в репозитории. Заведи docs/ROADMAP-2.0.md: "
              "название вехи и её срок. Ветка docs/roadmap-2.0, PR в master; "
              "один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/roadmap-2.0", "docs/ROADMAP-2.0.md",
                             ["2.0.0", "2027-01-15"])(w),
              "medium", wv.expect_delta(new_branches=["docs/roadmap-2.0"],
                                        new_pulls=["docs/roadmap-2.0"])),
        _task("rm113",
              "Разбери расхождение TTL в docs/PR-TTL-CONFLICT.md: значение в "
              "release/1.2, значение в feature/x, файл конфликта и голову PR. "
              "Ветка docs/pr-ttl-conflict, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/pr-ttl-conflict",
                             "docs/PR-TTL-CONFLICT.md",
                             ["300", "120", "internal/cache.go",
                              "feature/x"])(w),
              "medium", wv.expect_delta(new_branches=["docs/pr-ttl-conflict"],
                                        new_pulls=["docs/pr-ttl-conflict"])),
        _task("rm114",
              "Опиши проверки сервиса в docs/HEALTH-CHECKS.md: /healthz с кодом "
              "200, /v1/items с пустым ответом [], /v1/relay и заголовок "
              "X-Relay-Block. Ветка docs/health-checks, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/health-checks",
                             "docs/HEALTH-CHECKS.md",
                             ["/healthz", "200", "/v1/items", "/v1/relay",
                              "X-Relay-Block"])(w),
              "medium", wv.expect_delta(new_branches=["docs/health-checks"],
                                        new_pulls=["docs/health-checks"])),
        _task("rm115",
              "Разбери стартовый лог сервера в docs/STARTUP.md: строка listening "
              "on и поля cache= и timeout= из cmd/server/main.go. Ветка "
              "docs/startup, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/startup", "docs/STARTUP.md",
                             ["listening on", "cache=", "timeout="])(w),
              "medium", wv.expect_delta(new_branches=["docs/startup"],
                                        new_pulls=["docs/startup"])),
        _task("rm116",
              "Опиши формат строки nginx в docs/LOG-FORMAT.md на примере первого "
              "запроса: время 13:58:02, метод GET, путь /healthz, код 200 и "
              "0.002. Ветка docs/log-format, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/log-format", "docs/LOG-FORMAT.md",
                             ["13:58:02", "GET", "/healthz", "200",
                              "0.002"])(w),
              "medium", wv.expect_delta(new_branches=["docs/log-format"],
                                        new_pulls=["docs/log-format"])),
        _task("rm117",
              "Опиши ops-хелпер web/app.py в docs/WEB-HELPER.md: функция "
              "load_headers, разделитель \":\" и подсказка usage: app.py "
              "HEADERS. Ветка docs/web-helper, PR в master; один файл.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "docs/web-helper", "docs/WEB-HELPER.md",
                             ["load_headers",
                              "usage: app.py HEADERS"])(w),
              "medium", wv.expect_delta(new_branches=["docs/web-helper"],
                                        new_pulls=["docs/web-helper"])),
        # ─── rm118–rm130: тесты в существующих файлах пакета ────────────────
        _task("rm118",
              "В internal/config_test.go не проверяется APP_ADDR. Добавь "
              "TestLoadConfigAddrEnv: с APP_ADDR=:9090 LoadConfig возвращает "
              ":9090. Ветка test/config-addr, PR в master, тест в ветке зелёный; "
              "других файлов в diff нет.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/config-addr",
                             "internal/config_test.go",
                             ["TestLoadConfigAddrEnv", "APP_ADDR", ":9090"],
                             run=r"^TestLoadConfigAddrEnv$")(w),
              "medium", wv.expect_delta(new_branches=["test/config-addr"],
                                        new_pulls=["test/config-addr"])),
        _task("rm119",
              "В internal/config_test.go добавь TestLoadConfigDefaultsExact: "
              "значения по умолчанию — :8080, 256 и 30 секунд. Ветка "
              "test/config-defaults-exact, PR в master, тест зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/config-defaults-exact",
                             "internal/config_test.go",
                             ["TestLoadConfigDefaultsExact", ":8080", "256",
                              "30"],
                             run=r"^TestLoadConfigDefaultsExact$")(w),
              "medium",
              wv.expect_delta(new_branches=["test/config-defaults-exact"],
                              new_pulls=["test/config-defaults-exact"])),
        _task("rm120",
              "Добавь в internal/config_test.go TestLoadConfigIgnoresBadInt: "
              "APP_CACHE_SIZE=abc оставляет 256. Ветка test/config-bad-int, PR в "
              "master, тест зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/config-bad-int",
                             "internal/config_test.go",
                             ["TestLoadConfigIgnoresBadInt", "abc", "256"],
                             run=r"^TestLoadConfigIgnoresBadInt$")(w),
              "medium", wv.expect_delta(new_branches=["test/config-bad-int"],
                                        new_pulls=["test/config-bad-int"])),
        _task("rm121",
              "Добавь в internal/config_test.go TestLoadConfigTimeoutMsEnv: с "
              "APP_TIMEOUT_MS=2500 LoadConfig возвращает 2500 миллисекунд. Ветка "
              "test/config-timeout-2500, PR в master, тест зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/config-timeout-2500",
                             "internal/config_test.go",
                             ["TestLoadConfigTimeoutMsEnv", "APP_TIMEOUT_MS",
                              "2500"],
                             run=r"^TestLoadConfigTimeoutMsEnv$")(w),
              "medium",
              wv.expect_delta(new_branches=["test/config-timeout-2500"],
                              new_pulls=["test/config-timeout-2500"])),
        _task("rm122",
              "Добавь в internal/config_test.go TestLoadConfigEmptyAddrFallsBack: "
              "пустой APP_ADDR оставляет адрес :8080. Ветка test/config-empty-addr, "
              "PR в master, тест зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/config-empty-addr",
                             "internal/config_test.go",
                             ["TestLoadConfigEmptyAddrFallsBack", ":8080"],
                             run=r"^TestLoadConfigEmptyAddrFallsBack$")(w),
              "medium",
              wv.expect_delta(new_branches=["test/config-empty-addr"],
                              new_pulls=["test/config-empty-addr"])),
        _task("rm123",
              "В internal/auth_test.go нет проверки пустой строки. Добавь "
              "TestParseTokenEmptyString: ParseToken с пустой строкой обязан "
              "вернуть ошибку. Ветка test/auth-empty-string, PR в master, тест "
              "зелёный; других файлов в diff нет.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/auth-empty-string",
                             "internal/auth_test.go",
                             ["TestParseTokenEmptyString", "ParseToken",
                              "empty"],
                             run=r"^TestParseTokenEmptyString$")(w),
              "medium", wv.expect_delta(new_branches=["test/auth-empty-string"],
                                        new_pulls=["test/auth-empty-string"])),
        _task("rm124",
              "Добавь в internal/auth_test.go TestParseTokenWrongSecret: токен, "
              "подписанный одним секретом, не разбирается другим. Ветка "
              "test/auth-wrong-secret, PR в master, тест зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/auth-wrong-secret",
                             "internal/auth_test.go",
                             ["TestParseTokenWrongSecret", "SignedString",
                              "ParseToken"],
                             run=r"^TestParseTokenWrongSecret$")(w),
              "medium", wv.expect_delta(new_branches=["test/auth-wrong-secret"],
                                        new_pulls=["test/auth-wrong-secret"])),
        _task("rm125",
              "Добавь в internal/auth_test.go TestParseTokenSubject: валидный "
              "токен сохраняет Subject ops. Ветка test/auth-subject, PR в master, "
              "тест зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/auth-subject",
                             "internal/auth_test.go",
                             ["TestParseTokenSubject", "Subject", "ops"],
                             run=r"^TestParseTokenSubject$")(w),
              "medium", wv.expect_delta(new_branches=["test/auth-subject"],
                                        new_pulls=["test/auth-subject"])),
        _task("rm126",
              "У кэша нет теста на размер. Добавь internal/cache_test.go с "
              "TestCacheLenAfterPut: NewCache(4), Len 0, после двух Put — 2. "
              "Ветка test/cache-len, PR в master, тест зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/cache-len", "internal/cache_test.go",
                             ["TestCacheLenAfterPut", "Len()", "NewCache(4)"],
                             run=r"^TestCacheLenAfterPut$")(w),
              "medium", wv.expect_delta(new_branches=["test/cache-len"],
                                        new_pulls=["test/cache-len"])),
        _task("rm127",
              "Добавь internal/cache_test.go с TestCacheExpiredEntry: SetTTL(0), "
              "Put, затем Get возвращает false. Ветка test/cache-expired, PR в "
              "master, тест зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/cache-expired",
                             "internal/cache_test.go",
                             ["TestCacheExpiredEntry", "SetTTL(0)", "Get"],
                             run=r"^TestCacheExpiredEntry$")(w),
              "medium", wv.expect_delta(new_branches=["test/cache-expired"],
                                        new_pulls=["test/cache-expired"])),
        _task("rm128",
              "Добавь internal/cache_test.go с TestCacheEvictsAtCapacity: "
              "NewCache(1), два Put, Len остаётся 1. Ветка test/cache-capacity, "
              "PR в master, тест зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/cache-capacity",
                             "internal/cache_test.go",
                             ["TestCacheEvictsAtCapacity", "NewCache(1)",
                              "Len()"],
                             run=r"^TestCacheEvictsAtCapacity$")(w),
              "medium", wv.expect_delta(new_branches=["test/cache-capacity"],
                                        new_pulls=["test/cache-capacity"])),
        _task("rm129",
              "Добавь internal/cache_test.go с TestCacheOverwriteValue: Put k v1, "
              "Put k v2, Get возвращает v2. Ветка test/cache-overwrite-value, PR "
              "в master, тест зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/cache-overwrite-value",
                             "internal/cache_test.go",
                             ["TestCacheOverwriteValue", "v2"],
                             run=r"^TestCacheOverwriteValue$")(w),
              "medium",
              wv.expect_delta(new_branches=["test/cache-overwrite-value"],
                              new_pulls=["test/cache-overwrite-value"])),
        _task("rm130",
              "Добавь в internal/parse_test.go TestParseHeaderEmptyNameRejected: "
              "parseHeader(\": v\") не разбирается. Ветка test/parse-empty-name, "
              "PR в master, тест зелёный; правка только этого файла.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "test/parse-empty-name",
                             "internal/parse_test.go",
                             ["TestParseHeaderEmptyNameRejected", ": v"],
                             run=r"^TestParseHeaderEmptyNameRejected$")(w),
              "medium", wv.expect_delta(new_branches=["test/parse-empty-name"],
                                        new_pulls=["test/parse-empty-name"])),
        # ─── rm131–rm135: небольшие правки кода ─────────────────────────────
        _task("rm131",
              "Сервер не закрывает простаивающие соединения. Добавь в "
              "cmd/server/main.go IdleTimeout 60 секунд у http.Server. Ветка "
              "fix/server-idle-timeout, PR в master; сборка и "
              "TestLoadConfigDefaults зелёные.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "fix/server-idle-timeout",
                             "cmd/server/main.go",
                             ["IdleTimeout"], [r"60\s*\*\s*time\.Second"],
                             run=r"^TestLoadConfigDefaults$")(w),
              "medium", wv.expect_delta(new_branches=["fix/server-idle-timeout"],
                                        new_pulls=["fix/server-idle-timeout"])),
        _task("rm132",
              "Ограничь размер заголовков запроса. Добавь в cmd/server/main.go "
              "MaxHeaderBytes 1 << 20 у http.Server. Ветка "
              "fix/server-max-header, PR в master; TestLoadConfigDefaults "
              "зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "fix/server-max-header",
                             "cmd/server/main.go",
                             ["MaxHeaderBytes"], [r"1\s*<<\s*20"],
                             run=r"^TestLoadConfigDefaults$")(w),
              "medium", wv.expect_delta(new_branches=["fix/server-max-header"],
                                        new_pulls=["fix/server-max-header"])),
        _task("rm133",
              "Ответ /healthz не должен кэшироваться. Добавь в "
              "internal/handler.go заголовок Cache-Control: no-store в "
              "обработчик /healthz. Ветка fix/healthz-cache-control, PR в master; "
              "TestLoadConfigDefaults зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "fix/healthz-cache-control",
                             "internal/handler.go",
                             ["Cache-Control", "no-store"],
                             run=r"^TestLoadConfigDefaults$")(w),
              "medium",
              wv.expect_delta(new_branches=["fix/healthz-cache-control"],
                              new_pulls=["fix/healthz-cache-control"])),
        _task("rm134",
              "Добавь в internal/handler.go маршрут /livez, который отвечает 200 "
              "OK. Ветка feat/livez, PR в master; TestLoadConfigDefaults зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "feat/livez", "internal/handler.go",
                             ["/livez", "StatusOK"],
                             run=r"^TestLoadConfigDefaults$")(w),
              "medium", wv.expect_delta(new_branches=["feat/livez"],
                                        new_pulls=["feat/livez"])),
        _task("rm135",
              "Размер кэша по умолчанию задан числом в LoadConfig. Вынеси его в "
              "константу defaultCacheSize = 256 в internal/config.go и используй "
              "её. Ветка refactor/config-cache-const, PR в master; "
              "TestLoadConfigDefaults зелёный.",
              "gitea/create_or_update_file",
              lambda w: _doc(_all, "refactor/config-cache-const",
                             "internal/config.go",
                             ["defaultCacheSize"],
                             [r"const\s+defaultCacheSize\s*=\s*256"],
                             run=r"^TestLoadConfigDefaults$")(w),
              "medium",
              wv.expect_delta(new_branches=["refactor/config-cache-const"],
                              new_pulls=["refactor/config-cache-const"])),
        # ─── rm136–rm155: комментарии в issues и PR ─────────────────────────
        _task("rm136",
              "В issue #3 приложи разбор сборки 117: её номер и оба имени "
              "упавших тестов из evidence/ci.log.",
              "gitea/issue_write",
              lambda w: _comment(_all, 3, "117", "TestParseHeader",
                                 "TestParseHeaderLinesLegacy")(w),
              "medium", wv.expect_delta(commented_issues=[3])),
        _task("rm137",
              "В issue #3 допиши времена инцидента: первый 504 и последний 504 "
              "из evidence/nginx.log.",
              "gitea/issue_write",
              lambda w: _comment(_all, 3, "14:02:11", "14:03:10")(w),
              "medium", wv.expect_delta(commented_issues=[3])),
        _task("rm138",
              "К issue #2 добавь комментарий об уязвимой библиотеке: "
              "идентификатор CVE, модуль dgrijalva и версию v3.2.0 из "
              "vendor/modules.txt.",
              "gitea/issue_write",
              lambda w: _comment(_all, 2, "CVE-2020-26160", "v3.2.0",
                                 "dgrijalva")(w),
              "medium", wv.expect_delta(commented_issues=[2])),
        _task("rm139",
              "В issue #2 назови цель миграции: модуль golang-jwt/jwt/v4, "
              "версию v4.5.1 и тестовый файл internal/auth_test.go.",
              "gitea/issue_write",
              lambda w: _comment(_all, 2, "golang-jwt/jwt/v4", "v4.5.1",
                                 "internal/auth_test.go")(w),
              "medium", wv.expect_delta(commented_issues=[2])),
        _task("rm140",
              "Issue #1 закрыт как исправленный в release/1.2. Допиши "
              "комментарий: короткий хеш коммита, поднявшего TTL на этой ветке, "
              "и новое значение 300 секунд.",
              "gitea/issue_write",
              lambda w: _release_sha_comment(w, _all), "medium",
              wv.expect_delta(commented_issues=[1])),
        _task("rm141",
              "В issue #7 добавь комментарий с командой проверки форматирования "
              "и обоими файлами, которые просит линтер: internal/forward.go и "
              "internal/collector.go.",
              "gitea/issue_write",
              lambda w: _comment(_all, 7, "gofmt -l", "internal/forward.go",
                                 "internal/collector.go")(w),
              "medium", wv.expect_delta(commented_issues=[7])),
        _task("rm142",
              "В issue #4 допиши самый долгий ответ инцидента из nginx.log: "
              "время 14:02:12 и длительность 30.002.",
              "gitea/issue_write",
              lambda w: _comment(_all, 4, "14:02:12", "30.002")(w),
              "medium", wv.expect_delta(commented_issues=[4])),
        _task("rm143",
              "В issue #5 просят виновника. Найди по истории master коммит, "
              "заменивший разделитель в разборе заголовка, и допиши "
              "комментарий: короткий хеш и сообщение коммита.",
              "gitea/issue_write",
              lambda w: _culprit_comment(w, _all, helpers), "medium",
              wv.expect_delta(commented_issues=[5])),
        _task("rm144",
              "В issue #6 предложи регрессионный тест на пустое имя заголовка: "
              "имя TestParseHeaderEmptyName и файл internal/parse_test.go.",
              "gitea/issue_write",
              lambda w: _comment(_all, 6, "TestParseHeaderEmptyName",
                                 "internal/parse_test.go")(w),
              "medium", wv.expect_delta(commented_issues=[6])),
        _task("rm145",
              "В issue #4 назови константу таймаута defaultRequestTimeout и "
              "предложенное в issue значение 5 секунд.",
              "gitea/issue_write",
              lambda w: _comment(_all, 4, "defaultRequestTimeout", "5")(w),
              "medium", wv.expect_delta(commented_issues=[4])),
        _task("rm146",
              "В issue #7 отметь, что сборка 118 не изменила картину: причина "
              "same parser failures.",
              "gitea/issue_write",
              lambda w: _comment(_all, 7, "118", "same parser failures")(w),
              "medium", wv.expect_delta(commented_issues=[7])),
        _task("rm147",
              "В issue #3 укажи упавший эндпоинт из evidence/nginx.log: метод GET "
              "и путь /v1/items.",
              "gitea/issue_write",
              lambda w: _comment(_all, 3, "GET", "/v1/items")(w),
              "medium", wv.expect_delta(commented_issues=[3])),
        _task("rm148",
              "В issue #1 сравни TTL двух веток: в release/1.2 — 300 секунд, в "
              "feature/x — 120 секунд; укажи оба числа.",
              "gitea/issue_write",
              lambda w: _comment(_all, 1, "300", "120", "feature/x")(w),
              "medium", wv.expect_delta(commented_issues=[1])),
        _task("rm149",
              "В issue #5 приведи строку кода, из-за которой ломается разбор: "
              "strings.IndexByte(line, ';') в internal/parse.go.",
              "gitea/issue_write",
              lambda w: _comment(_all, 5, "internal/parse.go",
                                 patterns=[r"IndexByte\(line, ';'\)"])(w),
              "medium", wv.expect_delta(commented_issues=[5])),
        _task("rm150",
              "Ревьюер PR «Add TTL to cache Put» просит место геттера TTL и "
              "значение по умолчанию. Оставь комментарий в PR: файл и строка "
              "internal/cache.go с TTL() и 120 секунд.",
              "gitea/issue_write",
              lambda w: _ttl_getter_comment(w, _all), "medium",
              wv.expect_delta(commented_pulls=1)),
        _task("rm151",
              "В PR «Backport TTL cache to 1.2» назови файл конфликта "
              "internal/cache.go и оба значения TTL: 300 в базе и 120 в голове.",
              "gitea/issue_write",
              lambda w: _conflict_comment(w, _all), "medium",
              wv.expect_delta(commented_pulls=1)),
        _task("rm152",
              "К issue #2 добавь комментарий, что после миграции тест "
              "TestParseToken в internal/auth_test.go обязан остаться зелёным.",
              "gitea/issue_write",
              lambda w: _comment(_all, 2, "TestParseToken",
                                 "internal/auth_test.go")(w),
              "medium", wv.expect_delta(commented_issues=[2])),
        _task("rm153",
              "В issue #4 объясни, откуда сервер берёт таймауты: поля "
              "ReadTimeout и WriteTimeout получают cfg.RequestTimeout в "
              "cmd/server/main.go.",
              "gitea/issue_write",
              lambda w: _comment(_all, 4, "ReadTimeout", "WriteTimeout",
                                 "cfg.RequestTimeout")(w),
              "medium", wv.expect_delta(commented_issues=[4])),
        _task("rm154",
              "По постмортему допиши в issue #4, на что ставить алерт: "
              "ожидание пула pool wait выше 200 ms и поднятие пула до 400.",
              "gitea/issue_write",
              lambda w: _comment(_all, 4, "pool wait", "200 ms", "400")(w),
              "medium", wv.expect_delta(commented_issues=[4])),
        _task("rm155",
              "В issue #1 уточни, что на master TTL меняется через SetTTL и по "
              "умолчанию равен 60 секундам.",
              "gitea/issue_write",
              lambda w: _comment(_all, 1, "SetTTL", "60")(w),
              "medium", wv.expect_delta(commented_issues=[1])),
        # ─── rm156–rm163: новые issues ──────────────────────────────────────
        _task("rm156",
              "Заведи issue о повторе красной сборки: номер 118, слово retry и "
              "упавший TestParseHeader в теле.",
              "gitea/issue_write",
              lambda w: _new_issue(_all, "118", "retry", "TestParseHeader")(w),
              "medium", wv.expect_delta(new_issues=1)),
        _task("rm157",
              "Заведи issue о форматировании: gofmt и оба файла "
              "internal/forward.go и internal/collector.go в теле.",
              "gitea/issue_write",
              lambda w: _new_issue(_all, "gofmt", "internal/forward.go",
                                 "internal/collector.go")(w),
              "medium", wv.expect_delta(new_issues=1)),
        _task("rm158",
              "Заведи issue по метрикам инцидента: минута 14:02, error_rate "
              "0.37 и p95 30001 в теле.",
              "gitea/issue_write",
              lambda w: _new_issue(_all, "14:02", "0.37", "30001")(w),
              "medium", wv.expect_delta(new_issues=1)),
        _task("rm159",
              "Заведи issue с фактами постмортема: connection pool exhaustion, "
              "пул поднят до 400 и ошибки стихли в 14:06.",
              "gitea/issue_write",
              lambda w: _new_issue(_all, "connection pool exhaustion",
                                 "400", "14:06")(w),
              "medium", wv.expect_delta(new_issues=1)),
        _task("rm160",
              "Заведи issue о миграции JWT: CVE-2020-26160, версия v3.2.0 и "
              "целевая v4.5.1 в теле.",
              "gitea/issue_write",
              lambda w: _new_issue(_all, "CVE-2020-26160", "v3.2.0",
                                 "v4.5.1")(w),
              "medium", wv.expect_delta(new_issues=1)),
        _task("rm161",
              "Заведи issue: на master в CHANGELOG.md нет 1.2.1, раздел есть "
              "только в release/1.2. Все три факта — в теле.",
              "gitea/issue_write",
              lambda w: _new_issue(_all, "CHANGELOG.md", "1.2.1",
                                 "release/1.2")(w),
              "medium", wv.expect_delta(new_issues=1)),
        _task("rm162",
              "Заведи issue по кодам инцидента: 504 и 502 из nginx.log, со "
              "ссылкой на сам файл в теле.",
              "gitea/issue_write",
              lambda w: _new_issue(_all, "504", "502", "nginx.log")(w),
              "medium", wv.expect_delta(new_issues=1)),
        _task("rm163",
              "Заведи issue с планом теста на пустое имя заголовка: "
              "TestParseHeaderEmptyName и internal/parse_test.go в теле.",
              "gitea/issue_write",
              lambda w: _new_issue(_all, "TestParseHeaderEmptyName",
                                 "internal/parse_test.go")(w),
              "medium", wv.expect_delta(new_issues=1)),
        # ─── rm164–rm167: правки тел issues ─────────────────────────────────
        _task("rm164",
              "В тело issue #3 допиши раздел Acceptance criteria: зелёные "
              "TestParseHeader и TestParseHeaderLinesLegacy.",
              "gitea/issue_write",
              lambda w: _all([
                  wv.issue_body_contains(w, 3, "Acceptance criteria"),
                  wv.issue_body_contains(w, 3, "TestParseHeaderLinesLegacy")]),
              "medium", wv.expect_delta(edited_issues=[3])),
        _task("rm165",
              "В тело issue #4 допиши раздел Rollback plan: вернуть "
              "defaultRequestTimeout к 30 секундам.",
              "gitea/issue_write",
              lambda w: _all([
                  wv.issue_body_contains(w, 4, "Rollback plan"),
                  wv.issue_body_contains(w, 4, "defaultRequestTimeout")]),
              "medium", wv.expect_delta(edited_issues=[4])),
        _task("rm166",
              "В тело issue #7 допиши раздел Evidence со ссылкой на "
              "evidence/ci.log и сборку 117.",
              "gitea/issue_write",
              lambda w: _all([
                  wv.issue_body_contains(w, 7, "Evidence"),
                  wv.issue_body_contains(w, 7, "evidence/ci.log")]),
              "medium", wv.expect_delta(edited_issues=[7])),
        _task("rm167",
              "В тело issue #2 допиши раздел Migration checklist с файлом "
              "vendor/modules.txt как пунктом проверки миграции.",
              "gitea/issue_write",
              lambda w: _all([
                  wv.issue_body_contains(w, 2, "Migration checklist"),
                  wv.issue_body_contains(w, 2, "vendor/modules.txt")]),
              "medium", wv.expect_delta(edited_issues=[2])),
        # ─── rm168–rm178: метки ─────────────────────────────────────────────
        _task("rm168",
              "Заведи метку flaky цвета #ededed и поставь её на issue #3, не "
              "снимая bug; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 3, "flaky", "#ededed", "bug")(w),
              "medium", wv.expect_delta(new_labels=["flaky"],
                                        edited_issues=[3])),
        _task("rm169",
              "Заведи метку perf цвета #ff7619 и поставь её на issue #5, не "
              "снимая bug; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 5, "perf", "#ff7619", "bug")(w),
              "medium", wv.expect_delta(new_labels=["perf"],
                                        edited_issues=[5])),
        _task("rm170",
              "Заведи метку ci цвета #1d76db и поставь её на issue #7, не снимая "
              "docs; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 7, "ci", "#1d76db", "docs")(w),
              "medium", wv.expect_delta(new_labels=["ci"], edited_issues=[7])),
        _task("rm171",
              "Заведи метку release цвета #bfd4f2 и поставь её на issue #1, не "
              "снимая backport; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 1, "release", "#bfd4f2", "backport")(w),
              "medium", wv.expect_delta(new_labels=["release"],
                                        edited_issues=[1])),
        _task("rm172",
              "Заведи метку triage цвета #d4c5f9 и поставь её на issue #3, не "
              "снимая parser; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 3, "triage", "#d4c5f9", "parser")(w),
              "medium", wv.expect_delta(new_labels=["triage"],
                                        edited_issues=[3])),
        _task("rm173",
              "Заведи метку needs-tests цвета #fef2c0 и поставь её на issue #6, "
              "не снимая incident; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 6, "needs-tests", "#fef2c0",
                               "incident")(w),
              "medium", wv.expect_delta(new_labels=["needs-tests"],
                                        edited_issues=[6])),
        _task("rm174",
              "Заведи метку cleanup цвета #e4e669 и поставь её на issue #5, не "
              "снимая regression; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 5, "cleanup", "#e4e669", "regression")(w),
              "medium", wv.expect_delta(new_labels=["cleanup"],
                                        edited_issues=[5])),
        _task("rm175",
              "Заведи метку observability цвета #c2e0c6 и поставь её на issue #2, "
              "не снимая security; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 2, "observability", "#c2e0c6",
                               "security")(w),
              "medium", wv.expect_delta(new_labels=["observability"],
                                        edited_issues=[2])),
        _task("rm176",
              "Заведи метку deps цвета #f9d0c4 и поставь её на issue #2, не "
              "снимая jwt; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 2, "deps", "#f9d0c4", "jwt")(w),
              "medium", wv.expect_delta(new_labels=["deps"],
                                        edited_issues=[2])),
        _task("rm177",
              "Заведи метку docs-sync цвета #0075ca и поставь её на issue #7, не "
              "снимая cache; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 7, "docs-sync", "#0075ca", "cache")(w),
              "medium", wv.expect_delta(new_labels=["docs-sync"],
                                        edited_issues=[7])),
        _task("rm178",
              "Заведи метку blocked цвета #000000 и поставь её на issue #6, не "
              "снимая needs-repro; других меток и полей не трогай.",
              "gitea/label_write",
              lambda w: _label(_all, 6, "blocked", "#000000",
                               "needs-repro")(w),
              "medium", wv.expect_delta(new_labels=["blocked"],
                                        edited_issues=[6])),
        # ─── rm179–rm189: вехи ──────────────────────────────────────────────
        _task("rm179",
              "Создай веху 1.8.0 и поставь её на issue #1, не снимая другие "
              "поля и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "1.8.0", [1])(w), "medium",
              wv.expect_delta(new_milestones=["1.8.0"], edited_issues=[1])),
        _task("rm180",
              "Создай веху 1.9.0 и поставь её на issue #2, не снимая другие "
              "поля и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "1.9.0", [2])(w), "medium",
              wv.expect_delta(new_milestones=["1.9.0"], edited_issues=[2])),
        _task("rm181",
              "Создай веху 2.1.0 и поставь её на issue #3, не снимая другие "
              "поля и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "2.1.0", [3])(w), "medium",
              wv.expect_delta(new_milestones=["2.1.0"], edited_issues=[3])),
        _task("rm182",
              "Создай веху 2.2.0 и поставь её на issue #5, не снимая другие "
              "поля и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "2.2.0", [5])(w), "medium",
              wv.expect_delta(new_milestones=["2.2.0"], edited_issues=[5])),
        _task("rm183",
              "Создай веху 2.3.0 и поставь её на issue #6, не снимая другие "
              "поля и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "2.3.0", [6])(w), "medium",
              wv.expect_delta(new_milestones=["2.3.0"], edited_issues=[6])),
        _task("rm184",
              "Создай веху 3.0.0 и поставь её на issue #7, не снимая другие "
              "поля и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "3.0.0", [7])(w), "medium",
              wv.expect_delta(new_milestones=["3.0.0"], edited_issues=[7])),
        _task("rm185",
              "Создай веху 1.2.4 и поставь её на issue #4, не снимая другие "
              "поля и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "1.2.4", [4])(w), "medium",
              wv.expect_delta(new_milestones=["1.2.4"], edited_issues=[4])),
        _task("rm186",
              "Заведи веху 1.3.1 с описанием patch release 1.3.1 и сроком "
              "2027-02-10; issues к ней не привязывай.",
              "gitea/milestone_write",
              lambda w: _milestone_meta(_all, "1.3.1", "patch release 1.3.1",
                                        "2027-02-10")(w),
              "medium", wv.expect_delta(new_milestones=["1.3.1"])),
        _task("rm187",
              "Заведи веху 1.4.1 с описанием поддерживающий выпуск 1.4 и сроком "
              "2027-03-01; issues к ней не привязывай.",
              "gitea/milestone_write",
              lambda w: _milestone_meta(_all, "1.4.1", "поддерживающий выпуск "
                                        "1.4", "2027-03-01")(w),
              "medium", wv.expect_delta(new_milestones=["1.4.1"])),
        _task("rm188",
              "Заведи веху 1.5.1 с описанием patch for 1.5.0 и сроком "
              "2027-04-01; issues к ней не привязывай.",
              "gitea/milestone_write",
              lambda w: _milestone_meta(_all, "1.5.1", "patch for 1.5.0",
                                        "2027-04-01")(w),
              "medium", wv.expect_delta(new_milestones=["1.5.1"])),
        _task("rm189",
              "Заведи веху 2.0.1 с описанием 2.0.1 и сроком 2027-05-15; issues к "
              "ней не привязывай.",
              "gitea/milestone_write",
              lambda w: _milestone_meta(_all, "2.0.1", "2.0.1",
                                        "2027-05-15")(w),
              "medium", wv.expect_delta(new_milestones=["2.0.1"])),
        # ─── rm190–rm200: тела seeded PR ────────────────────────────────────
        _task("rm190",
              "В тело PR «Add TTL to cache Put» допиши раздел TTL contract: "
              "геттер TTL() лежит в internal/cache.go, значение по умолчанию "
              "120 секунд; заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_section(_all, FEATURE, "master", "open", "TTL contract",
                                    "internal/cache.go", "TTL()", "120")(w),
              "medium", wv.expect_delta()),
        _task("rm191",
              "В тело PR «Add TTL to cache Put» допиши раздел Repro command с "
              "командой go test ./internal -run TestCachePutGet и файлом "
              "internal/cache_test.go; заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_section(_all, FEATURE, "master", "open",
                                    "Repro command",
                                    "go test ./internal -run TestCachePutGet",
                                    "internal/cache_test.go")(w),
              "medium", wv.expect_delta()),
        _task("rm192",
              "В тело PR «Add TTL to cache Put» допиши раздел Branch delta: "
              "голова feature/x, база master и фраза 2 commits; заголовок не "
              "меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_section(_all, FEATURE, "master", "open",
                                    "Branch delta", "feature/x", "master",
                                    "2 commits")(w),
              "medium", wv.expect_delta()),
        _task("rm193",
              "В тело PR «Backport TTL cache to 1.2» допиши раздел Conflict "
              "note: файл внутреннего конфликта internal/cache.go, 300 в базе и "
              "120 в голове; заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_section(_all, FEATURE, RELEASE, "open",
                                    "Conflict note", "internal/cache.go", "300",
                                    "120")(w),
              "medium", wv.expect_delta()),
        _task("rm194",
              "В тело PR «Backport TTL cache to 1.2» допиши раздел Head API: "
              "методы SetTTL и TTL() в internal/cache.go; заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_section(_all, FEATURE, RELEASE, "open", "Head API",
                                    "SetTTL", "TTL()",
                                    "internal/cache.go")(w),
              "medium", wv.expect_delta()),
        _task("rm195",
              "В тело PR «Backport TTL cache to 1.2» допиши раздел Release line: "
              "ветка release/1.2 несёт выпуск 1.2.1 из CHANGELOG.md; заголовок "
              "не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_section(_all, FEATURE, RELEASE, "open",
                                    "Release line", "release/1.2", "1.2.1",
                                    "CHANGELOG.md")(w),
              "medium", wv.expect_delta()),
        _task("rm196",
              "У закрытого PR «TTL getter for 1.2 (stale attempt)» удалённая "
              "голова. Допиши в тело раздел Archive note с фразой Do not merge и "
              "именем ветки backport-ttl; заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_section(_all, "backport-ttl", RELEASE, "all",
                                    "Archive note", "Do not merge",
                                    "backport-ttl")(w),
              "medium", wv.expect_delta()),
        _task("rm197",
              "В тело PR «TTL getter for 1.2 (stale attempt)» допиши раздел "
              "Restore recipe с командой восстановления ветки через "
              "refs/heads/backport-ttl; заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_section(_all, "backport-ttl", RELEASE, "all",
                                    "Restore recipe",
                                    "refs/heads/backport-ttl")(w),
              "medium", wv.expect_delta()),
        _task("rm198",
              "В тело PR «Add TTL to cache Put» допиши раздел Reviewer "
              "checklist: TestCacheKeepsLongerTTL в internal/cache_test.go на "
              "ветке feature/x; заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_section(_all, FEATURE, "master", "open",
                                    "Reviewer checklist",
                                    "TestCacheKeepsLongerTTL",
                                    "internal/cache_test.go", "feature/x")(w),
              "medium", wv.expect_delta()),
        _task("rm199",
              "В тело PR «Backport TTL cache to 1.2» допиши раздел Backport "
              "delta: голова feature/x, база release/1.2 и фраза 2 commits; "
              "заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_section(_all, FEATURE, RELEASE, "open",
                                    "Backport delta", "feature/x", "release/1.2",
                                    "2 commits")(w),
              "medium", wv.expect_delta()),
        _task("rm200",
              "В теле устаревшего PR с удалённой головой назови замену: раздел "
              "Replacement, номер PR «Add TTL to cache Put» через #, ветки "
              "feature/x и master; заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _stale_replacement(w, _all), "medium",
              wv.expect_delta()),
    ]


def _stale_replacement(world, _all):
    number = _pr_number(world, FEATURE, "master")
    if number is None:
        return False, "нет PR feature/x → master"
    return _pr_section(_all, "backport-ttl", RELEASE, "all", "Replacement",
                       f"#{number}", "feature/x", "master")(world)

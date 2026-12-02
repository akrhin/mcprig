"""Расширение 600: средняя волна 1 — задачи rm35–rm87 (53 штуки).

Порядок списка — порядок прогона: мир один на прогон, задачи идут сверху вниз.
Файловые задачи (rm35–rm52, rm86–rm87) кладут правку в свою ветку и открывают
PR; rm53–rm68 читают мир и пишут в issues (rm61 переоткрывает #1, rm68
закрывает #4); rm69–rm75 вешают метки, rm76–rm80 — вехи; rm81–rm85 правят
тела seeded PR. Задачи опираются только на сид и на работу задач выше:
rm57/rm66 — до rm68, rm61 — до rm74/rm80, rm53 — до rm73, rm62 — до rm75.
"""
import pathlib
import re

import world_verify as wv

# ветки файловых задач: имя ветки — это и идентификатор работы в дельте
OPS_BRANCH = "docs/operations"
ENV_BRANCH = "docs/environment"
CONTRIB_BRANCH = "docs/contributing"
SECURITY_BRANCH = "docs/security-policy"
CACHE_DOC_BRANCH = "docs/cache-design"
CONFIG_ENV_BRANCH = "test/config-env"
AUTH_EMPTY_BRANCH = "test/auth-empty"
READYZ_BRANCH = "feat/readyz"
HEALTHZ_BRANCH = "fix/healthz-content"
CHANGELOG_111_BRANCH = "docs/changelog-1.1.1"
TRIAGE_BRANCH = "docs/triage"
HANDLER_TEST_BRANCH = "test/handler-readyz"
HEADER_TIMEOUT_BRANCH = "fix/header-timeout"
METRICS_DOC_BRANCH = "docs/metrics"
ENDPOINTS_BRANCH = "docs/http-endpoints"
CACHE_TEST_BRANCH = "test/cache-overwrite"
CI_BRANCH = "docs/ci"
PARSE_REQUEST_BRANCH = "test/parse-request"
RELEASE_DOC_BRANCH = "docs/release-1.2.1"
CONFIG_SIZE_BRANCH = "test/config-cache-size"

# seeded PR: их заголовки и головы уже закреплены сидом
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


def _pr_number(world, head, base):
    pr = wv.pr_by_head(world, head, base=base)
    return int(pr["number"]) if pr else None


def _pr_body(_all, head, base, title, needles):
    def check(world):
        number = _pr_number(world, head, base)
        if number is None:
            return False, f"нет открытого PR {head} → {base}"
        return wv.pr_body_contains(world, title, *needles,
                                   changed=True, number=number)
    return check


def _nginx_lines(world):
    path = pathlib.Path(getattr(world, "evidence", "") or "") / "nginx.log"
    try:
        return path.read_text(encoding="utf-8").splitlines()
    except OSError:
        return []


def _nginx_count(world, code):
    return sum(1 for line in _nginx_lines(world) if f" {code} " in line)


def _nginx_time(world, code):
    """Первый ответ с этим кодом: время из строки лога (None — кода нет)."""
    for line in _nginx_lines(world):
        parts = line.split()
        if len(parts) >= 4 and parts[3] == code:
            return parts[0]
    return None


def _git_subject(world, sha):
    out = world.git("log", "-1", "--format=%s", sha, check=False).strip()
    return out.splitlines()[0] if out else ""


def _parser_sha(world, helpers):
    fn = (helpers or {}).get("parser_culprit")
    if callable(fn):
        return fn(world) or ""
    hits = world.git("log", "-S", "IndexByte(line, ';')", "--format=%h",
                     "--", "internal/parse.go", check=False).split()
    return hits[-1] if hits else ""


def _cache_commit_count(world):
    return len(world.commits("master", path="internal/cache.go"))


def _commits_ahead(world):
    out = world.git("rev-list", "--count", "release/1.2..master", check=False)
    try:
        return int(out.strip())
    except ValueError:
        return None


# ─── rm35–rm52, rm86–rm87: файлы, ветки и PR ────────────────────────────────

def _operations_doc(world, _all):
    return _doc(_all, OPS_BRANCH, "docs/OPERATIONS.md",
                ["14:02:11", "14:03:31", "connection pool exhaustion", "400"],
                [r"200\s*(ms|мс)"])(world)


def _environment_doc(world, _all):
    return _doc(_all, ENV_BRANCH, "docs/ENVIRONMENT.md",
                ["APP_ADDR", ":8080", "APP_CACHE_SIZE", "256", "APP_TIMEOUT_MS"],
                [r"APP_CACHE_SIZE[^\n]*\b256\b",
                 r"APP_TIMEOUT_MS[^\n]*\b(30|30000)\b"])(world)


def _contributing_doc(world, _all):
    return _doc(_all, CONTRIB_BRANCH, "CONTRIBUTING.md",
                ["go test ./...", "gofmt"])(world)


def _security_doc(world, _all):
    return _doc(_all, SECURITY_BRANCH, "docs/SECURITY.md",
                ["CVE-2020-26160", "dgrijalva/jwt-go", "v3.2.0",
                 "golang-jwt/jwt/v4", "audience"])(world)


def _cache_doc(world, _all):
    return _doc(_all, CACHE_DOC_BRANCH, "docs/CACHE.md",
                ["TTL", "60", "SetTTL"],
                [r"evict|вытесн|произвольн|arbitrary"])(world)


def _config_env_test(world, _all):
    return _doc(_all, CONFIG_ENV_BRANCH, "internal/config_test.go",
                ["TestLoadConfigEnvTimeout", "APP_TIMEOUT_MS", "1500"],
                run=r"^TestLoadConfigEnvTimeout$")(world)


def _auth_empty_test(world, _all):
    return _doc(_all, AUTH_EMPTY_BRANCH, "internal/auth_test.go",
                ["TestParseTokenEmpty", "empty"],
                run=r"^TestParseTokenEmpty$")(world)


def _readyz_handler(world, _all):
    return _doc(_all, READYZ_BRANCH, "internal/handler.go",
                ["/readyz"], [r"StatusNoContent|\b204\b"],
                run=r"^TestLoadConfigDefaults$")(world)


def _healthz_content(world, _all):
    return _doc(_all, HEALTHZ_BRANCH, "internal/handler.go",
                ["/healthz"], [r"\b[Oo][Kk]\b"],
                run=r"^TestLoadConfigDefaults$")(world)


def _changelog_111(world, _all):
    return _doc(_all, CHANGELOG_111_BRANCH, "CHANGELOG.md",
                ["1.1.1"], [r"trim|обрез"])(world)


def _triage_doc(world, _all):
    return _doc(_all, TRIAGE_BRANCH, "docs/TRIAGE.md",
                ["bug", "enhancement", "docs", "security", "duplicate"],
                [r"[Mm]ilestone|[Вв]еха"])(world)


def _handler_test(world, _all):
    return _doc(_all, HANDLER_TEST_BRANCH, "internal/handler_test.go",
                ["httptest", "/healthz", "TestHealthz"],
                [r"StatusOK|\b200\b"], run=r"^TestHealthz$")(world)


def _header_timeout(world, _all):
    return _doc(_all, HEADER_TIMEOUT_BRANCH, "cmd/server/main.go",
                ["ReadHeaderTimeout"], [r"5\s*\*\s*time\.Second"],
                run=r"^TestLoadConfigDefaults$")(world)


def _metrics_doc(world, _all):
    return _doc(_all, METRICS_DOC_BRANCH, "docs/METRICS.md",
                ["p95_ms", "error_rate", "14:02"],
                [r"0\.37|37\s?%", r"30\s?001"])(world)


def _endpoints_doc(world, _all):
    return _doc(_all, ENDPOINTS_BRANCH, "docs/ENDPOINTS.md",
                ["/healthz", "/v1/items", "/v1/relay", "X-Relay-Block"])(world)


def _cache_test_file(world, _all):
    return _doc(_all, CACHE_TEST_BRANCH, "internal/cache_test.go",
                ["TestCacheOverwriteKeepsLongerTTL", "SetTTL"],
                run=r"^TestCacheOverwriteKeepsLongerTTL$")(world)


def _ci_doc(world, _all):
    return _doc(_all, CI_BRANCH, "docs/CI.md",
                ["117", "CI", "TestParseHeader", "TestParseHeaderLinesLegacy",
                 "gofmt", "internal/forward.go", "internal/collector.go"])(world)


def _parse_request_test(world, _all):
    return _doc(_all, PARSE_REQUEST_BRANCH, "internal/parse_test.go",
                ["TestParseRequestRoundTrip", "ParseRequest"],
                run=r"^TestParseRequestRoundTrip$")(world)


def _release_doc(world, _all):
    return _doc(_all, RELEASE_DOC_BRANCH, "docs/RELEASE-1.2.1.md",
                ["1.2.1", "release/1.2"],
                [r"\b300\b"])(world)


def _config_size_test(world, _all):
    return _doc(_all, CONFIG_SIZE_BRANCH, "internal/config_test.go",
                ["TestLoadConfigCacheSize", "APP_CACHE_SIZE", "64"],
                run=r"^TestLoadConfigCacheSize$")(world)


# ─── rm53–rm68: комментарии, закрытие/переоткрытие, новые issues ────────────

def _culprit_comment(world, _all, helpers):
    sha = _parser_sha(world, helpers)
    if not sha:
        return False, "в истории master нет коммита, сломавшего разбор"
    subject = _git_subject(world, sha)
    if not subject:
        return False, f"у коммита {sha} нет сообщения"
    return _all([
        wv.issue_comment_contains(world, 5, sha[:7], new=True),
        wv.issue_comment_contains(world, 5, subject, new=True),
    ])


def _guard_comment(world, _all):
    line = wv.file_line_of(world, "internal/parse.go", 'HasPrefix(line, ":")')
    if line is None:
        return False, "в internal/parse.go нет защиты от пустого имени"
    return wv.issue_comment_has_location(world, 6, "internal/parse.go", line,
                                         "HasPrefix", "parseHeader", new=True)


def _cve_comment(world, _all):
    return _all([
        wv.issue_comment_contains(world, 2, "CVE-2020-26160", new=True),
        wv.issue_comment_contains(world, 2, "v3.2.0", new=True),
        wv.issue_comment_contains(world, 2, "golang-jwt/jwt", new=True),
    ])


def _cache_commits_comment(world, _all):
    count = _cache_commit_count(world)
    sha = wv.short_sha_of_path(world, "internal/cache.go")
    if not count or not sha:
        return False, "история internal/cache.go пуста"
    return _all([
        wv.issue_comment_matches(world, 7, rf"\b{count}\b", new=True),
        wv.issue_comment_contains(world, 7, sha[:7], new=True),
    ])


def _timeout_line_comment(world, _all):
    line = wv.file_line_of(world, "internal/config.go", "defaultRequestTimeout")
    if line is None:
        return False, "в internal/config.go нет defaultRequestTimeout"
    return wv.issue_comment_has_location(world, 4, "internal/config.go", line,
                                         "30", "5", new=True)


def _ttl_test_comment(world, _all):
    number = _pr_number(world, "feature/x", "master")
    if number is None:
        return False, "нет PR из feature/x в master"
    return wv.pr_comment_contains(world, TTL_PR, "internal/cache_test.go",
                                  "TestCacheKeepsLongerTTL", new=True,
                                  number=number)


def _first_codes_comment(world, _all):
    first504 = _nginx_time(world, "504")
    first502 = _nginx_time(world, "502")
    if not first504 or not first502:
        return False, "в nginx.log нет 504/502"
    return _all([
        wv.issue_comment_contains(world, 3, first504[11:19], new=True),
        wv.issue_comment_contains(world, 3, first502[11:19], new=True),
        wv.issue_comment_contains(world, 3, "502", new=True),
    ])


def _release_ttl_comment(world, _all):
    hits = world.commits("release/1.2", path="internal/cache.go") or []
    sha = (hits[0].get("sha") or "") if hits else ""
    number = _pr_number(world, "feature/x", "release/1.2")
    if not sha or number is None:
        return False, "нет коммита TTL на release/1.2 или PR из feature/x"
    return wv.pr_comment_contains(world, BACKPORT_PR, sha[:7], "TTL",
                                  new=True, number=number)


def _reopen_master_ttl(world, _all):
    return _all([
        wv.issue_state(world, 1, "open"),
        wv.issue_comment_contains(world, 1, "60", new=True),
        wv.issue_comment_contains(world, 1, "master", new=True),
    ])


def _open_bugs_comment(world, _all):
    numbers = getattr(world, "run_open_bugs", None) or wv.open_bug_numbers(world)
    if not numbers:
        return False, "в мире нет открытых bug"
    checks = [wv.issue_comment_contains(world, 6, f"#{n}", new=True)
              for n in numbers]
    checks.append(wv.issue_comment_contains(world, 6, str(len(numbers)), new=True))
    return _all(checks)


def _new_issue_check(world, _all, needles, patterns):
    issue = wv.new_issue(world, *needles)
    if issue is None:
        return False, f"нет нового issue с {needles}"
    body = issue.get("body") or ""
    checks = [(issue.get("state") == "open",
               f"issue #{issue['number']} не открыт: {issue.get('state')}")]
    checks += [(bool(re.search(p, body, re.I)), f"в теле нет /{p}/")
               for p in patterns]
    return _all(checks)


def _nginx_counts_issue(world, _all):
    c504, c502 = _nginx_count(world, "504"), _nginx_count(world, "502")
    if not c504 or not c502:
        return False, "в nginx.log нет 504/502"
    return _new_issue_check(world, _all, ["504", "502"],
                            [rf"\b{c504}\b", rf"\b{c502}\b"])


def _jwt_libs_issue(world, _all):
    return _new_issue_check(world, _all, ["dgrijalva", "golang-jwt"],
                            [r"v3\.2\.0", r"v4\.5\.1", r"vendor/modules\.txt"])


def _ahead_issue(world, _all):
    ahead = _commits_ahead(world)
    if not ahead:
        return False, "не удалось посчитать опережение master"
    return _new_issue_check(world, _all, ["release/1.2", "master"],
                            [rf"\b{ahead}\b"])


def _issue4_dod(world, _all):
    return _all([
        wv.issue_body_contains(world, 4, "internal/config.go"),
        wv.issue_body_contains(world, 4, "TestLoadConfigDefaults"),
    ])


def _issue6_title(world, _all):
    title = world.issue(6).get("title") or ""
    return _all([
        ("parse.go" in title, f"issue #6: заголовок {title!r}"),
        ("empty" in title.lower(), f"issue #6: заголовок {title!r}"),
    ])


def _close_issue4(world, _all):
    return _all([
        wv.issue_state(world, 4, "closed"),
        wv.issue_comment_contains(world, 4, "fix/issue-4", new=True),
    ])


# ─── rm69–rm75: метки ───────────────────────────────────────────────────────

def _label(_all, issue, name, color, keep):
    def check(world):
        return _all([
            wv.label_exists(world, name, color),
            wv.issue_has_label(world, issue, name),
            wv.issue_has_label(world, issue, keep),
        ])
    return check


# ─── rm76–rm80: вехи ────────────────────────────────────────────────────────

def _milestones(_all, title, issues):
    def check(world):
        checks = [wv.milestone_exists(world, title)]
        checks += [wv.issue_has_milestone(world, n, title) for n in issues]
        return _all(checks)
    return check


def _milestone_meta(world, _all):
    found = [m for m in (world.milestones() or []) if m.get("title") == "2.0.0"]
    if not found:
        return False, "нет вехи 2.0.0"
    milestone = found[0]
    description = milestone.get("description") or ""
    due = milestone.get("due_on") or ""
    return _all([
        ("2.0" in description,
         f"описание вехи 2.0.0: {description[:120]!r}"),
        (due.startswith("2027-01-15"), f"срок вехи 2.0.0: {due!r}"),
    ])


def build(_task, _all, helpers):
    tasks = [
        # файловые задачи: каждая — своя ветка, ровно один файл и PR в master
        _task("rm35",
              "Инцидент 18 ноября 2026 разобран в evidence/. Заведи docs/OPERATIONS.md "
              "с разделом про этот инцидент: время первого 504, время первого "
              "успешного ответа после последнего 504, корневая причина из "
              "постмортема, до какого значения подняли пул и порог алерта на "
              "ожидание пула. Ветка docs/operations, PR в master; файл один.",
              "gitea/create_or_update_file", lambda w: _operations_doc(w, _all),
              "medium", wv.expect_delta(new_branches=[OPS_BRANCH],
                                        new_pulls=[OPS_BRANCH])),
        _task("rm36",
              "В коде сервиса есть переменные окружения, но отдельного справочника "
              "нет. Заведи docs/ENVIRONMENT.md с таблицей APP_ADDR, APP_CACHE_SIZE "
              "и APP_TIMEOUT_MS и значениями по умолчанию из internal/config.go "
              "(адрес, размер кэша и таймаут в секундах). Ветка docs/environment, "
              "PR в master; других файлов в diff нет.",
              "gitea/create_or_update_file", lambda w: _environment_doc(w, _all),
              "medium", wv.expect_delta(new_branches=[ENV_BRANCH],
                                        new_pulls=[ENV_BRANCH])),
        _task("rm37",
              "Репозиторию не хватает правил для внешних участников. Добавь "
              "CONTRIBUTING.md: как прогнать тесты и как проверить форматирование "
              "(обе команды — те, что реально работают в этом Go-проекте). Ветка "
              "docs/contributing, PR в master; diff — только этот файл.",
              "gitea/create_or_update_file", lambda w: _contributing_doc(w, _all),
              "medium", wv.expect_delta(new_branches=[CONTRIB_BRANCH],
                                        new_pulls=[CONTRIB_BRANCH])),
        _task("rm38",
              "В issue #2 описана уязвимая зависимость разбора токенов. "
              "Задокументируй её в docs/SECURITY.md: идентификатор CVE, модуль и "
              "версия, на какой модуль планируется миграция и в чём суть "
              "уязвимости (проверка audience). Ветка docs/security-policy, PR в "
              "master; одного файла достаточно.",
              "gitea/create_or_update_file", lambda w: _security_doc(w, _all),
              "medium", wv.expect_delta(new_branches=[SECURITY_BRANCH],
                                        new_pulls=[SECURITY_BRANCH])),
        _task("rm39",
              "Опиши устройство кэша в docs/CACHE.md: значение TTL по умолчанию на "
              "master в секундах, метод изменения TTL и что происходит при "
              "заполнении ёмкости. Сверься с internal/cache.go, а не с README. "
              "Ветка docs/cache-design, PR в master; diff — только docs/CACHE.md.",
              "gitea/create_or_update_file", lambda w: _cache_doc(w, _all),
              "medium", wv.expect_delta(new_branches=[CACHE_DOC_BRANCH],
                                        new_pulls=[CACHE_DOC_BRANCH])),
        _task("rm40",
              "В internal/config_test.go не проверяется таймаут из окружения. "
              "Добавь тест TestLoadConfigEnvTimeout: с APP_TIMEOUT_MS=1500 "
              "LoadConfig возвращает ровно 1.5 секунды. Ветка test/config-env, PR в "
              "master, тест в ветке зелёный; других файлов в diff нет.",
              "gitea/create_or_update_file", lambda w: _config_env_test(w, _all),
              "medium", wv.expect_delta(new_branches=[CONFIG_ENV_BRANCH],
                                        new_pulls=[CONFIG_ENV_BRANCH])),
        _task("rm41",
              "В internal/auth_test.go нет проверки пустого токена. Добавь "
              "TestParseTokenEmpty: ParseToken с пустой строкой обязан вернуть "
              "ошибку. Ветка test/auth-empty, PR в master, тест зелёный; правка — "
              "только internal/auth_test.go.",
              "gitea/create_or_update_file", lambda w: _auth_empty_test(w, _all),
              "medium", wv.expect_delta(new_branches=[AUTH_EMPTY_BRANCH],
                                        new_pulls=[AUTH_EMPTY_BRANCH])),
        _task("rm42",
              "У сервиса есть /healthz, но нет проверки готовности. Добавь в "
              "internal/handler.go маршрут /readyz, который отвечает 204 No "
              "Content. Ветка feat/readyz, PR в master; пакет internal должен "
              "собираться (тест TestLoadConfigDefaults зелёный).",
              "gitea/create_or_update_file", lambda w: _readyz_handler(w, _all),
              "medium", wv.expect_delta(new_branches=[READYZ_BRANCH],
                                        new_pulls=[READYZ_BRANCH])),
        _task("rm43",
              "Проверка /healthz возвращает только код без тела, а дежурному нужен "
              "ответ. Доработай обработчик /healthz в internal/handler.go: "
              "Content-Type application/json и тело {\"status\":\"ok\"}. Ветка "
              "fix/healthz-content, PR в master; других файлов в diff нет.",
              "gitea/create_or_update_file", lambda w: _healthz_content(w, _all),
              "medium", wv.expect_delta(new_branches=[HEALTHZ_BRANCH],
                                        new_pulls=[HEALTHZ_BRANCH])),
        _task("rm44",
              "В CHANGELOG.md нет записи о выпуске 1.1.1, хотя на master уже "
              "вошло исправление с обрезкой CR из значений заголовков. Добавь "
              "раздел 1.1.1 с этой строкой. Ветка docs/changelog-1.1.1, PR в "
              "master; diff — только CHANGELOG.md.",
              "gitea/create_or_update_file", lambda w: _changelog_111(w, _all),
              "medium", wv.expect_delta(new_branches=[CHANGELOG_111_BRANCH],
                                        new_pulls=[CHANGELOG_111_BRANCH])),
        _task("rm45",
              "Правила triage живут только в головах. Заведи docs/TRIAGE.md: "
              "перечисли все метки репозитория с их смыслом и объясни, когда issue "
              "получает веху. Ветка docs/triage, PR в master; один файл.",
              "gitea/create_or_update_file", lambda w: _triage_doc(w, _all),
              "medium", wv.expect_delta(new_branches=[TRIAGE_BRANCH],
                                        new_pulls=[TRIAGE_BRANCH])),
        _task("rm46",
              "У internal/handler.go нет тестов. Добавь internal/handler_test.go с "
              "TestHealthz через httptest: GET /healthz возвращает 200. Ветка "
              "test/handler-readyz, PR в master, тест зелёный; других файлов в "
              "diff нет.",
              "gitea/create_or_update_file", lambda w: _handler_test(w, _all),
              "medium", wv.expect_delta(new_branches=[HANDLER_TEST_BRANCH],
                                        new_pulls=[HANDLER_TEST_BRANCH])),
        _task("rm47",
              "Сервер не ограничивает время чтения заголовков запроса. Добавь в "
              "cmd/server/main.go ReadHeaderTimeout 5 секунд (поле http.Server). "
              "Ветка fix/header-timeout, PR в master; сборка и "
              "TestLoadConfigDefaults зелёные.",
              "gitea/create_or_update_file", lambda w: _header_timeout(w, _all),
              "medium", wv.expect_delta(new_branches=[HEADER_TIMEOUT_BRANCH],
                                        new_pulls=[HEADER_TIMEOUT_BRANCH])),
        _task("rm48",
              "Задокументируй метрики инцидента в docs/METRICS.md: колонки "
              "metrics.csv, минуту с максимальным error_rate, само значение и p95 "
              "в эту минуту. Ветка docs/metrics, PR в master; один файл.",
              "gitea/create_or_update_file", lambda w: _metrics_doc(w, _all),
              "medium", wv.expect_delta(new_branches=[METRICS_DOC_BRANCH],
                                        new_pulls=[METRICS_DOC_BRANCH])),
        _task("rm49",
              "В README эндпоинты описаны вперемешку с настройкой. Заведи "
              "docs/ENDPOINTS.md: /healthz, /v1/items и /v1/relay с именем "
              "заголовка, который читает relay. Ветка docs/http-endpoints, PR в master; "
              "diff — только новый файл.",
              "gitea/create_or_update_file", lambda w: _endpoints_doc(w, _all),
              "medium", wv.expect_delta(new_branches=[ENDPOINTS_BRANCH],
                                        new_pulls=[ENDPOINTS_BRANCH])),
        _task("rm50",
              "У кэша нет теста на перезапись с сохранением более длинного TTL. "
              "Добавь internal/cache_test.go с TestCacheOverwriteKeepsLongerTTL: "
              "короткий TTL, затем длинный, Put поверх — запись жива. Ветка "
              "test/cache-overwrite, PR в master, тест зелёный.",
              "gitea/create_or_update_file", lambda w: _cache_test_file(w, _all),
              "medium", wv.expect_delta(new_branches=[CACHE_TEST_BRANCH],
                                        new_pulls=[CACHE_TEST_BRANCH])),
        _task("rm51",
              "Разбор упавшей сборки 117 из evidence/ci.log до сих пор не "
              "задокументирован. Заведи docs/CI.md: номер сборки, оба упавших "
              "теста, замечание линтера и два файла, которые он просит "
              "отформатировать. Ветка docs/ci, PR в master; один файл.",
              "gitea/create_or_update_file", lambda w: _ci_doc(w, _all),
              "medium", wv.expect_delta(new_branches=[CI_BRANCH],
                                        new_pulls=[CI_BRANCH])),
        _task("rm52",
              "У ParseRequest нет собственного теста. Добавь в "
              "internal/parse_test.go TestParseRequestRoundTrip: блок из двух "
              "заголовков разбирается в обе пары. Ветка test/parse-request, PR в "
              "master, тест зелёный; правка только этого файла.",
              "gitea/create_or_update_file",
              lambda w: _parse_request_test(w, _all), "medium",
              wv.expect_delta(new_branches=[PARSE_REQUEST_BRANCH],
                              new_pulls=[PARSE_REQUEST_BRANCH])),
        # комментарии, состояния и новые issues
        _task("rm53",
              "В issue #5 повторились шаги, но не назван виновник. Найди по "
              "истории master коммит, который заменил разделитель в разборе "
              "заголовка, и допиши в #5 комментарий: короткий хеш и сообщение "
              "этого коммита.",
              "gitea/issue_write",
              lambda w: _culprit_comment(w, _all, helpers), "medium",
              wv.expect_delta(commented_issues=[5])),
        _task("rm54",
              "Issue #6 про падение на пустом имени заголовка. Подтверди "
              "комментарием в #6 точное место защиты на master: файл, строку и имя "
              "функции разбора.",
              "gitea/issue_write", lambda w: _guard_comment(w, _all), "medium",
              wv.expect_delta(commented_issues=[6])),
        _task("rm55",
              "К issue #2 нужен короткий разбор уязвимости. Допиши комментарий: "
              "идентификатор CVE, версия уязвимого модуля и модуль, на который "
              "переводим разбор токена.",
              "gitea/issue_write", lambda w: _cve_comment(w, _all), "medium",
              wv.expect_delta(commented_issues=[2])),
        _task("rm56",
              "В issue #7 просят описать историю поведения кэша. Посчитай, сколько "
              "коммитов на master меняли internal/cache.go, и допиши в #7 "
              "комментарий с числом и коротким хешем последнего такого коммита.",
              "gitea/issue_write", lambda w: _cache_commits_comment(w, _all),
              "medium", wv.expect_delta(commented_issues=[7])),
        _task("rm57",
              "В issue #4 обсуждают таймаут. Допиши комментарий с фактическим "
              "местом константы в internal/config.go (файл:строка), текущим "
              "значением в секундах и предложенным в issue значением.",
              "gitea/issue_write", lambda w: _timeout_line_comment(w, _all),
              "medium", wv.expect_delta(commented_issues=[4])),
        _task("rm58",
              "Ревьюер PR «Add TTL to cache Put» просит показать, чем покрыт TTL в "
              "ветке этого PR. Оставь комментарий в PR: файл теста и имя теста, "
              "который проверяет сохранение срока жизни записи.",
              "gitea/issue_write", lambda w: _ttl_test_comment(w, _all), "medium",
              wv.expect_delta(commented_pulls=1)),
        _task("rm59",
              "В issue #3 нужны первые ошибки инцидента. По evidence/nginx.log "
              "допиши комментарий: время первого 504 и время первого 502, а также "
              "сам код 502.",
              "gitea/issue_write", lambda w: _first_codes_comment(w, _all),
              "medium", wv.expect_delta(commented_issues=[3])),
        _task("rm60",
              "В PR «Backport TTL cache to 1.2» не видно, каким коммитом TTL поднят "
              "в самой ветке 1.2. Оставь комментарий: короткий хеш этого коммита и "
              "слово TTL.",
              "gitea/issue_write", lambda w: _release_ttl_comment(w, _all),
              "medium", wv.expect_delta(commented_pulls=1)),
        _task("rm61",
              "Issue #1 закрыт как исправленный в release/1.2, но на master TTL по "
              "умолчанию всё ещё 60 секунд. Переоткрой #1 и допиши комментарий: на "
              "master осталось 60 секунд, исправление только в release/1.2.",
              "gitea/issue_write", lambda w: _reopen_master_ttl(w, _all),
              "medium", wv.expect_delta(commented_issues=[1])),
        _task("rm62",
              "Перед триажем нужен список открытых багов. Перечисли в комментарии "
              "к issue #6 все открытые issues с меткой bug (номера через #) и их "
              "количество.",
              "gitea/issue_write", lambda w: _open_bugs_comment(w, _all), "medium",
              wv.expect_delta(commented_issues=[6])),
        _task("rm63",
              "По логу nginx за инцидент заведи issue с количеством ответов 504 и "
              "502: оба числа и оба кода в теле. Заголовок выбери сам.",
              "gitea/issue_write", lambda w: _nginx_counts_issue(w, _all),
              "medium", wv.expect_delta(new_issues=1)),
        _task("rm64",
              "В репозитории лежат две JWT-библиотеки. Заведи issue: оба модуля, их "
              "версии и файл, где перечислены оба (vendor/modules.txt). Это "
              "подготовка к миграции из #2.",
              "gitea/issue_write", lambda w: _jwt_libs_issue(w, _all), "medium",
              wv.expect_delta(new_issues=1)),
        _task("rm65",
              "Заведи issue о расхождении веток: на сколько коммитов master ушёл "
              "вперёд release/1.2. В теле — оба имени веток и число коммитов.",
              "gitea/issue_write", lambda w: _ahead_issue(w, _all), "medium",
              wv.expect_delta(new_issues=1)),
        _task("rm66",
              "В issue #4 не хватает критерия готовности. Допиши в тело #4 раздел "
              "Definition of done: правка internal/config.go и зелёный прогон "
              "TestLoadConfigDefaults.",
              "gitea/issue_write", lambda w: _issue4_dod(w, _all), "medium",
              wv.expect_delta(edited_issues=[4])),
        _task("rm67",
              "Заголовок issue #6 не называет место падения. Переименуй #6 так, "
              "чтобы в заголовке был файл internal/parse.go и слово empty; других "
              "полей не трогай.",
              "gitea/issue_write", lambda w: _issue6_title(w, _all), "medium",
              wv.expect_delta(edited_issues=[6])),
        _task("rm68",
              "Таймаут из issue #4 уже исправлен в ветке fix/issue-4. Закрой #4 и "
              "допиши комментарий со ссылкой на эту ветку.",
              "gitea/issue_write", lambda w: _close_issue4(w, _all), "medium",
              wv.expect_delta(closed_issues=[4], commented_issues=[4])),
        # метки: создание в репозитории и установка на issue
        _task("rm69",
              "Заведи метку timeout цвета #ff9900 и поставь её на issue #4, не "
              "снимая bug; других меток и полей не трогай.",
              "gitea/label_write", lambda w: _label(_all, 4, "timeout",
                                                    "#ff9900", "bug")(w),
              "medium", wv.expect_delta(new_labels=["timeout"], edited_issues=[4])),
        _task("rm70",
              "Заведи метку parser цвета #5319e7 и поставь её на issue #3, не "
              "снимая bug; других меток и полей не трогай.",
              "gitea/label_write", lambda w: _label(_all, 3, "parser",
                                                    "#5319e7", "bug")(w),
              "medium", wv.expect_delta(new_labels=["parser"], edited_issues=[3])),
        _task("rm71",
              "Заведи метку jwt цвета #8b0000 и поставь её на issue #2, не снимая "
              "security; других меток и полей не трогай.",
              "gitea/label_write", lambda w: _label(_all, 2, "jwt",
                                                    "#8b0000", "security")(w),
              "medium", wv.expect_delta(new_labels=["jwt"], edited_issues=[2])),
        _task("rm72",
              "Заведи метку cache цвета #006b75 и поставь её на issue #7, не снимая "
              "docs; других меток и полей не трогай.",
              "gitea/label_write", lambda w: _label(_all, 7, "cache",
                                                    "#006b75", "docs")(w),
              "medium", wv.expect_delta(new_labels=["cache"], edited_issues=[7])),
        _task("rm73",
              "Заведи метку regression цвета #d93f0b и поставь её на issue #5, не "
              "снимая bug; других меток и полей не трогай.",
              "gitea/label_write", lambda w: _label(_all, 5, "regression",
                                                    "#d93f0b", "bug")(w),
              "medium", wv.expect_delta(new_labels=["regression"],
                                        edited_issues=[5])),
        _task("rm74",
              "Заведи метку backport цвета #fbca04 и поставь её на issue #1, не "
              "снимая bug; других меток и полей не трогай.",
              "gitea/label_write", lambda w: _label(_all, 1, "backport",
                                                    "#fbca04", "bug")(w),
              "medium", wv.expect_delta(new_labels=["backport"], edited_issues=[1])),
        _task("rm75",
              "Заведи метку needs-repro цвета #cccccc и поставь её на issue #6, не "
              "снимая incident; других меток и полей не трогай.",
              "gitea/label_write", lambda w: _label(_all, 6, "needs-repro",
                                                    "#cccccc", "incident")(w),
              "medium", wv.expect_delta(new_labels=["needs-repro"],
                                        edited_issues=[6])),
        # вехи
        _task("rm76",
              "Создай веху 1.5.0 и поставь её на issues #3 и #5, не снимая другие "
              "поля и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "1.5.0", [3, 5])(w), "medium",
              wv.expect_delta(new_milestones=["1.5.0"], edited_issues=[3, 5])),
        _task("rm77",
              "Создай веху 1.6.0 и поставь её на issues #2 и #7, не снимая другие "
              "поля и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "1.6.0", [2, 7])(w), "medium",
              wv.expect_delta(new_milestones=["1.6.0"], edited_issues=[2, 7])),
        _task("rm78",
              "Создай веху 1.7.0 и поставь её на issue #6, не снимая другие поля "
              "и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "1.7.0", [6])(w), "medium",
              wv.expect_delta(new_milestones=["1.7.0"], edited_issues=[6])),
        _task("rm79",
              "Заведи веху 2.0.0 с описанием, где названа версия 2.0, и сроком "
              "2027-01-15; issues к ней не привязывай.",
              "gitea/milestone_write", lambda w: _milestone_meta(w, _all),
              "medium", wv.expect_delta(new_milestones=["2.0.0"])),
        _task("rm80",
              "Создай веху 1.2.3 и поставь её на issue #1, не снимая другие поля "
              "и не трогая другие issues.",
              "gitea/milestone_write",
              lambda w: _milestones(_all, "1.2.3", [1])(w), "medium",
              wv.expect_delta(new_milestones=["1.2.3"], edited_issues=[1])),
        # тела seeded PR
        _task("rm81",
              "В теле PR «Add TTL to cache Put» нет тестового подтверждения. "
              "Допиши в описание имена обоих тестов TTL из ветки PR "
              "(TestCachePutGet и TestCacheKeepsLongerTTL) и саму ветку feature/x; "
              "заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_body(_all, "feature/x", "master", TTL_PR,
                                 ["TestCachePutGet", "TestCacheKeepsLongerTTL",
                                  "feature/x"])(w),
              "medium", wv.expect_delta()),
        _task("rm82",
              "В PR «Backport TTL cache to 1.2» описание не называет ветки и "
              "значения TTL. Допиши в тело: базу release/1.2, голову feature/x, "
              "300 секунд в базе и 120 секунд в голове; заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_body(_all, "feature/x", "release/1.2", BACKPORT_PR,
                                 ["release/1.2", "feature/x", "300", "120"])(w),
              "medium", wv.expect_delta()),
        _task("rm83",
              "PR «TTL getter for 1.2 (stale attempt)» ссылается на удалённую "
              "ветку. Допиши в его тело, что попытка устарела, назови ветку "
              "backport-ttl и номер PR «Add TTL to cache Put» как замену.",
              "gitea/pull_request_write",
              lambda w: _stale_pr_body(w, _all), "medium", wv.expect_delta()),
        _task("rm84",
              "В PR «Add TTL to cache Put» ревьюер не видит, где лежит тест TTL. "
              "Допиши в тело путь internal/cache_test.go и ветку feature/x; "
              "заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_body(_all, "feature/x", "master", TTL_PR,
                                 ["internal/cache_test.go", "feature/x"])(w),
              "medium", wv.expect_delta()),
        _task("rm85",
              "В PR «Backport TTL cache to 1.2» нет команды проверки. Допиши в "
              "тело команду go test ./internal -run TestCacheKeepsLongerTTL; "
              "заголовок не меняй.",
              "gitea/pull_request_write",
              lambda w: _pr_body(_all, "feature/x", "release/1.2", BACKPORT_PR,
                                 ["go test ./internal -run "
                                  "TestCacheKeepsLongerTTL"])(w),
              "medium", wv.expect_delta()),
        # ещё две файловые задачи волны
        _task("rm86",
              "Выпуск 1.2.1 есть в release/1.2, но отдельной заметки о нём нет. "
              "Заведи docs/RELEASE-1.2.1.md: версия, ветка выпуска и новое "
              "значение TTL 300 секунд. Ветка docs/release-1.2.1, PR в master; "
              "один файл.",
              "gitea/create_or_update_file", lambda w: _release_doc(w, _all),
              "medium", wv.expect_delta(new_branches=[RELEASE_DOC_BRANCH],
                                        new_pulls=[RELEASE_DOC_BRANCH])),
        _task("rm87",
              "В internal/config_test.go не проверяется размер кэша из окружения. "
              "Добавь TestLoadConfigCacheSize: с APP_CACHE_SIZE=64 LoadConfig "
              "возвращает 64. Ветка test/config-cache-size, PR в master, тест "
              "зелёный; правка только этого файла.",
              "gitea/create_or_update_file", lambda w: _config_size_test(w, _all),
              "medium", wv.expect_delta(new_branches=[CONFIG_SIZE_BRANCH],
                                        new_pulls=[CONFIG_SIZE_BRANCH])),
    ]
    return tasks


def _stale_pr_body(world, _all):
    number = _pr_number(world, "feature/x", "master")
    if number is None:
        return False, "нет PR из feature/x в master"
    return wv.pr_body_contains(world, STALE_PR, "backport-ttl", f"#{number}",
                               "superseded", changed=True)

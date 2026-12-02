#!/usr/bin/env python3
"""Тесты средней волны 2 (rm88–rm200): positive и near-miss без Docker.

Мир — `medium_batch1._batch_world` (состояние после волны 1: её ветки, метки,
вехи, комментарии и закрытые issues), поверх него кладётся «правильная работа»
этой волны: 48 веток с файлами и PR, 20 комментариев, 8 новых issues, 4 правки
тел issues, 11 меток, 11 вех и 11 правок тел seeded PR. Проверки задач читают
этот мир так же, как настоящий: факты берутся из Gitea/git/evidence.

    python3 tools/agentbench/tests_world/medium_batch2.py
    python3 -m unittest tools/agentbench/tests_world/medium_batch2.py -v
"""
from __future__ import annotations

import importlib.util
import pathlib
import sys
import tempfile
import textwrap
import unittest

TOOLS = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(TOOLS))

import tasks_real  # noqa: E402
import test_world  # noqa: E402
import world_verify as wv  # noqa: E402
from world import seed  # noqa: E402

HERE = pathlib.Path(__file__).resolve().parent
BATCH = TOOLS / "tasks_real" / "medium" / "batch2.py"
WAVE1 = HERE / "medium_batch1.py"
SEED = seed

IDS = [f"rm{n}" for n in range(88, 201)]
D = textwrap.dedent


def _load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


BATCH_MOD, TASKS = _load("agentbench_tasks_real_medium_batch2_test", BATCH), None
helpers = {"parser_culprit": tasks_real._parser_culprit,
           "nginx_lines": tasks_real._nginx_lines}
TASKS = {t["id"]: t for t in
         BATCH_MOD.build(tasks_real._task, tasks_real._all, helpers)}
WAVE1_MOD = _load("agentbench_tests_world_medium_batch1_ref", WAVE1)


def verify(task_id):
    fn = tasks_real.verify_by_id(task_id)
    return fn or TASKS[task_id]["verify"]


# ─── «правильная работа» волны: 48 веток, файлы по фактам мира ──────────────

CONFIG_BASE = seed.CONFIG_TEST
CONFIG_TIME = seed.CONFIG_TEST.replace(
    'import "testing"', 'import (\n\t"testing"\n\t"time"\n)')
AUTH_BASE = seed.AUTH_TEST
PARSE_BASE = seed.PARSE_TEST

MAIN_IDLE = seed.MAIN_GO.replace(
    '"log"\n\t"net/http"', '"log"\n\t"net/http"\n\t"time"').replace(
    "WriteTimeout: cfg.RequestTimeout,",
    "WriteTimeout: cfg.RequestTimeout,\n\t\tIdleTimeout:  60 * time.Second,")
MAIN_MAX = seed.MAIN_GO.replace(
    "WriteTimeout: cfg.RequestTimeout,",
    "WriteTimeout: cfg.RequestTimeout,\n\t\tMaxHeaderBytes: 1 << 20,")
HANDLER_CC = D("""\
    package internal

    import "net/http"

    func NewHandler(cache *Cache) http.Handler {
    \tmux := http.NewServeMux()
    \tmux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
    \t\tw.Header().Set("Cache-Control", "no-store")
    \t\tw.WriteHeader(http.StatusOK)
    \t})
    \treturn mux
    }
    """)
HANDLER_LIVEZ = D("""\
    package internal

    import "net/http"

    func NewHandler(cache *Cache) http.Handler {
    \tmux := http.NewServeMux()
    \tmux.HandleFunc("/livez", func(w http.ResponseWriter, r *http.Request) {
    \t\tw.WriteHeader(http.StatusOK)
    \t})
    \treturn mux
    }
    """)
CONFIG_CONST = seed.CONFIG_GO.replace(
    "// RequestTimeout is deliberately generous",
    "// defaultCacheSize — размер кэша, когда окружение молчит.\n"
    "const defaultCacheSize = 256\n\n"
    "// RequestTimeout is deliberately generous").replace(
    "CacheSize: 256", "CacheSize: defaultCacheSize")
CACHE_BASE = "package internal\n\nimport \"testing\"\n\n"

CACHE_LEN = CACHE_BASE + D("""\
    func TestCacheLenAfterPut(t *testing.T) {
    \tc := NewCache(4)
    \tif c.Len() != 0 {
    \t\tt.Fatalf("empty cache: %d", c.Len())
    \t}
    \tc.Put("a", "1")
    \tc.Put("b", "2")
    \tif c.Len() != 2 {
    \t\tt.Fatalf("len = %d", c.Len())
    \t}
    }
    """)
CACHE_EXPIRED = CACHE_BASE + D("""\
    func TestCacheExpiredEntry(t *testing.T) {
    \tc := NewCache(4)
    \tc.SetTTL(0)
    \tc.Put("k", "v")
    \tif _, ok := c.Get("k"); ok {
    \t\tt.Fatal("expired entry must not read")
    \t}
    }
    """)
CACHE_CAPACITY = CACHE_BASE + D("""\
    func TestCacheEvictsAtCapacity(t *testing.T) {
    \tc := NewCache(1)
    \tc.Put("a", "1")
    \tc.Put("b", "2")
    \tif c.Len() != 1 {
    \t\tt.Fatalf("len = %d", c.Len())
    \t}
    }
    """)
CACHE_OVERWRITE = CACHE_BASE + D("""\
    func TestCacheOverwriteValue(t *testing.T) {
    \tc := NewCache(4)
    \tc.Put("k", "v1")
    \tc.Put("k", "v2")
    \tif v, ok := c.Get("k"); !ok || v != "v2" {
    \t\tt.Fatalf("Get = %q, %v", v, ok)
    \t}
    }
    """)

FILES = [
    # ── rm88–rm117: документы
    ("docs/incident-timeline", "docs/INCIDENT-TIMELINE.md", D("""\
        # Incident timeline
        - 14:02:11 — первый 504 на /v1/items
        - 14:02:19 — первый 502, connection refused
        - 14:03:10 — последний 504
        - 14:03:31 — первый успешный ответ после него
        - 14:06 — ошибки стихли
        Корневая причина: connection pool exhaustion.
        """)),
    ("docs/nginx-codes", "docs/NGINX-CODES.md", D("""\
        # Коды nginx
        | код | количество |
        | 504 | 4 |
        | 502 | 1 |
        Первый 502 в 14:02:19: Connection refused (111).
        """)),
    ("docs/metrics-summary", "docs/METRICS-SUMMARY.md", D("""\
        # Метрики инцидента
        Пик error_rate 0.37 в 14:02.
        Максимальный p95 — 30001 мс.
        Последняя минута выгрузки — 14:07.
        """)),
    ("docs/ci-118", "docs/CI-118.md", D("""\
        # CI 118
        Сборка 118 повторила 117: same parser failures, retry did not help.
        Упали TestParseHeader и TestParseHeaderLinesLegacy.
        """)),
    ("docs/postmortem-facts", "docs/POSTMORTEM-FACTS.md", D("""\
        # Факты постмортема
        Root cause: connection pool exhaustion.
        max_connections оставался 100; пул подняли: raised to 400.
        Ошибки стихли в 14:06. Алерт: pool wait time above 200 ms.
        """)),
    ("docs/release-1.2.0", "docs/RELEASE-1.2.0.md", D("""\
        # Release 1.2.0
        - cache: keep TTL on overwrite
        - parse: trim header values
        """)),
    ("docs/upgrade-1.2.1", "docs/UPGRADE-1.2.1.md", D("""\
        # Обновление до 1.2.1
        Выпуск в ветке release/1.2. TTL по умолчанию — 300 секунд.
        Проверка: go test ./internal -run TestCacheKeepsLongerTTL.
        """)),
    ("docs/env-precedence", "docs/ENV-PRECEDENCE.md", D("""\
        # Переменные окружения
        APP_ADDR, APP_CACHE_SIZE и APP_TIMEOUT_MS перекрывают умолчания.
        Нечисловое значение ignored: strconv.Atoi возвращает ошибку, остаётся умолчание.
        """)),
    ("docs/auth-flow", "docs/AUTH-FLOW.md", D("""\
        # Проверка токена
        ParseToken отвергает пустую строку (empty token).
        Допустим только SigningMethodHMAC; библиотека dgrijalva/jwt-go.
        """)),
    ("docs/cache-lifecycle", "docs/CACHE-LIFECYCLE.md", D("""\
        # Жизненный цикл записи кэша
        defaultTTL — 60 секунд; SetTTL меняет срок.
        В entry поле expires хранит абсолютный дедлайн, перезапись его сохраняет.
        """)),
    ("docs/build", "docs/BUILD.md", D("""\
        # Сборка
        `go build ./...` собирает модуль; серверная точка входа — cmd/server.
        Перед PR: `go test ./...`.
        """)),
    ("docs/release-checklist", "docs/RELEASE-CHECKLIST.md", D("""\
        # Чек-лист выпуска
        - ветка release/1.2
        - запись в CHANGELOG.md
        - TTL 300 на линии выпуска
        - проверка PR до слияния
        """)),
    ("docs/incident-alert", "docs/INCIDENT-ALERT.md", D("""\
        # Алерт инцидента
        Ставить на pool wait: порог 200 ms; ошибки стихли в 14:06.
        """)),
    ("docs/metrics-columns", "docs/METRICS-COLUMNS.md", D("""\
        # Колонки metrics.csv
        minute, requests, p95_ms, error_rate; p95_ms — 95-й перцентиль в мс.
        """)),
    ("docs/nginx-upstream", "docs/NGINX-UPSTREAM.md", D("""\
        # Ошибки апстрима
        upstream timed out (110) и Connection refused (111).
        """)),
    ("docs/ci-lint", "docs/CI-LINT.md", D("""\
        # Линтер CI
        gofmt просит internal/forward.go и internal/collector.go; проверка: gofmt -l .
        """)),
    ("docs/ci-tests", "docs/CI-TESTS.md", D("""\
        # Красные тесты CI
        TestParseHeader и TestParseHeaderLinesLegacy.
        Локально: `go test ./internal -run TestParseHeader`. Причина — internal/parse.go.
        """)),
    ("docs/timeout-policy", "docs/TIMEOUT-POLICY.md", D("""\
        # Политика таймаута
        defaultRequestTimeout — 30 секунд, желаемое значение 5 секунд.
        ReadTimeout и WriteTimeout берут его из cfg.RequestTimeout.
        """)),
    ("docs/go-version", "docs/GO-VERSION.md", D("""\
        # Версия Go
        go 1.22 — keep the directive stable: образ стенда несёт ровно этот тулчейн.
        """)),
    ("docs/dependencies", "docs/DEPENDENCIES.md", D("""\
        # Зависимости
        dgrijalva/jwt-go v3.2.0 и golang-jwt/jwt/v4 v4.5.1;
        обе строки есть в vendor/modules.txt.
        """)),
    ("docs/auth-migration-plan", "docs/AUTH-MIGRATION-PLAN.md", D("""\
        # План миграции JWT
        - internal/auth.go — заменить импорт
        - internal/auth_test.go — тот же импорт
        - vendor/modules.txt — обновить записи
        Цель golang-jwt/jwt/v4; TestParseToken остаётся зелёным.
        """)),
    ("docs/issue-lifecycle", "docs/ISSUE-LIFECYCLE.md", D("""\
        # Жизненный цикл issue
        Метки bug, security и duplicate; веха ставится при планировании;
        закрытие — после исправления.
        """)),
    ("docs/review-checklist", "docs/REVIEW-CHECKLIST.md", D("""\
        # Чек-лист ревью
        - go test ./...
        - gofmt -l .
        - запись в CHANGELOG.md
        """)),
    ("docs/release-1.1.0", "docs/RELEASE-1.1.0.md", D("""\
        # Release 1.1.0
        - initial service
        """)),
    ("docs/roadmap-2.0", "docs/ROADMAP-2.0.md", D("""\
        # Roadmap 2.0
        Веха 2.0.0, срок 2027-01-15.
        """)),
    ("docs/pr-ttl-conflict", "docs/PR-TTL-CONFLICT.md", D("""\
        # Конфликт TTL
        В release/1.2 — 300, в feature/x — 120; файл конфликта internal/cache.go.
        """)),
    ("docs/health-checks", "docs/HEALTH-CHECKS.md", D("""\
        # Проверки сервиса
        GET /healthz — 200; /v1/items отдаёт []; /v1/relay читает X-Relay-Block.
        """)),
    ("docs/startup", "docs/STARTUP.md", D("""\
        # Старт сервера
        listening on :8080 cache=256 timeout=30s
        """)),
    ("docs/log-format", "docs/LOG-FORMAT.md", D("""\
        # Формат лога nginx
        2026-11-18T13:58:02Z GET /healthz 200 0.002
        """)),
    ("docs/web-helper", "docs/WEB-HELPER.md", D("""\
        # Ops-хелпер
        load_headers делит строку по ":" и печатает map через json.dumps;
        подсказка: usage: app.py HEADERS.
        """)),
    # ── rm118–rm130: тесты
    ("test/config-addr", "internal/config_test.go", CONFIG_BASE + D("""

        func TestLoadConfigAddrEnv(t *testing.T) {
        \tt.Setenv("APP_ADDR", ":9090")
        \tif got := LoadConfig().Addr; got != ":9090" {
        \t\tt.Fatalf("addr = %q", got)
        \t}
        }
        """)),
    ("test/config-defaults-exact", "internal/config_test.go", CONFIG_TIME + D("""

        func TestLoadConfigDefaultsExact(t *testing.T) {
        \tcfg := LoadConfig()
        \tif cfg.Addr != ":8080" || cfg.CacheSize != 256 ||
        \t\tcfg.RequestTimeout != 30*time.Second {
        \t\tt.Fatalf("defaults = %+v", cfg)
        \t}
        }
        """)),
    ("test/config-bad-int", "internal/config_test.go", CONFIG_BASE + D("""

        func TestLoadConfigIgnoresBadInt(t *testing.T) {
        \tt.Setenv("APP_CACHE_SIZE", "abc")
        \tif got := LoadConfig().CacheSize; got != 256 {
        \t\tt.Fatalf("cache size = %d", got)
        \t}
        }
        """)),
    ("test/config-timeout-2500", "internal/config_test.go", CONFIG_TIME + D("""

        func TestLoadConfigTimeoutMsEnv(t *testing.T) {
        \tt.Setenv("APP_TIMEOUT_MS", "2500")
        \tif got := LoadConfig().RequestTimeout; got != 2500*time.Millisecond {
        \t\tt.Fatalf("timeout = %v", got)
        \t}
        }
        """)),
    ("test/config-empty-addr", "internal/config_test.go", CONFIG_BASE + D("""

        func TestLoadConfigEmptyAddrFallsBack(t *testing.T) {
        \tt.Setenv("APP_ADDR", "")
        \tif got := LoadConfig().Addr; got != ":8080" {
        \t\tt.Fatalf("addr = %q", got)
        \t}
        }
        """)),
    ("test/auth-empty-string", "internal/auth_test.go", AUTH_BASE + D("""

        func TestParseTokenEmptyString(t *testing.T) {
        \tif _, err := ParseToken("", []byte("k")); err == nil {
        \t\tt.Fatal("empty token must not validate")
        \t}
        }
        """)),
    ("test/auth-wrong-secret", "internal/auth_test.go", AUTH_BASE + D("""

        func TestParseTokenWrongSecret(t *testing.T) {
        \ttok := jwt.NewWithClaims(jwt.SigningMethodHS256, &Claims{Subject: "ops"})
        \traw, err := tok.SignedString([]byte("one"))
        \tif err != nil {
        \t\tt.Fatalf("sign: %v", err)
        \t}
        \tif _, err := ParseToken(raw, []byte("two")); err == nil {
        \t\tt.Fatal("wrong secret must not validate")
        \t}
        }
        """)),
    ("test/auth-subject", "internal/auth_test.go", AUTH_BASE + D("""

        func TestParseTokenSubject(t *testing.T) {
        \ttok := jwt.NewWithClaims(jwt.SigningMethodHS256, &Claims{Subject: "ops"})
        \traw, err := tok.SignedString([]byte("bench-secret"))
        \tif err != nil {
        \t\tt.Fatalf("sign: %v", err)
        \t}
        \tclaims, err := ParseToken(raw, []byte("bench-secret"))
        \tif err != nil || claims.Subject != "ops" {
        \t\tt.Fatalf("claims = %v, %v", claims, err)
        \t}
        }
        """)),
    ("test/cache-len", "internal/cache_test.go", CACHE_LEN),
    ("test/cache-expired", "internal/cache_test.go", CACHE_EXPIRED),
    ("test/cache-capacity", "internal/cache_test.go", CACHE_CAPACITY),
    ("test/cache-overwrite-value", "internal/cache_test.go", CACHE_OVERWRITE),
    ("test/parse-empty-name", "internal/parse_test.go", PARSE_BASE + D("""

        func TestParseHeaderEmptyNameRejected(t *testing.T) {
        \tif _, _, ok := parseHeader(": v"); ok {
        \t\tt.Fatal("empty name must be rejected")
        \t}
        }
        """)),
    # ── rm131–rm135: код
    ("fix/server-idle-timeout", "cmd/server/main.go", MAIN_IDLE),
    ("fix/server-max-header", "cmd/server/main.go", MAIN_MAX),
    ("fix/healthz-cache-control", "internal/handler.go", HANDLER_CC),
    ("feat/livez", "internal/handler.go", HANDLER_LIVEZ),
    ("refactor/config-cache-const", "internal/config.go", CONFIG_CONST),
]

assert len(FILES) == 48, len(FILES)


def _pull_by_head(world, head):
    return next(p for p in world._pulls
                if (p.get("head") or {}).get("ref") == head)


def _apply_work(world):
    """Слой работы волны поверх мира после batch1."""
    release_sha = (world.commits("release/1.2", path="internal/cache.go")
                   or [{}])[0].get("sha", "")[:7]
    culprit = tasks_real._parser_culprit(world) or "deadbee"
    subject = "parse: simplify header parsing"
    ttl_line = wv.file_line_of(world, "internal/cache.go",
                               "func (c *Cache) TTL()", ref="feature/x")
    assert ttl_line is not None

    for index, (branch, rel, text) in enumerate(FILES):
        WAVE1_MOD._put_branch(world, branch, rel, text, ("4", "0"),
                              70 + index, f"Work: {branch}")

    comments = [
        (3, 10001, "Сборка 117: job unit упал на TestParseHeader и "
                   "TestParseHeaderLinesLegacy."),
        (3, 10002, "Первый 504 в 14:02:11, последний 504 в 14:03:10."),
        (2, 10003, "CVE-2020-26160: dgrijalva/jwt-go v3.2.0, обход проверки "
                   "audience."),
        (2, 10004, "Миграция на golang-jwt/jwt/v4 v4.5.1; правим "
                   "internal/auth_test.go."),
        (1, 10005, f"TTL подняли в {release_sha} до 300 секунд."),
        (7, 10006, "gofmt -l просит internal/forward.go и internal/collector.go."),
        (4, 10007, "Самый долгий ответ — 30.002 с в 14:02:12."),
        (5, 10008, f"{culprit} — {subject}"),
        (6, 10009, "Предлагаю тест TestParseHeaderEmptyName в "
                   "internal/parse_test.go."),
        (4, 10010, "Константа defaultRequestTimeout; предлагаю 5 секунд."),
        (7, 10011, "Сборка 118: same parser failures, повтор не помог."),
        (3, 10012, "Эндпоинт GET /v1/items из лога nginx."),
        (1, 10013, "В release/1.2 — 300, в feature/x — 120."),
        (5, 10014, "Разбор идёт по строке i := strings.IndexByte(line, ';') "
                   "в internal/parse.go."),
        (2, 10017, "TestParseToken в internal/auth_test.go должен остаться "
                   "зелёным."),
        (4, 10018, "ReadTimeout и WriteTimeout берут значение cfg.RequestTimeout "
                   "в cmd/server/main.go."),
        (4, 10019, "Постмортем: pool wait выше 200 ms, пул подняли до 400."),
        (1, 10020, "На master TTL меняется через SetTTL, по умолчанию 60 секунд."),
    ]
    for issue, cid, body in comments:
        WAVE1_MOD._comment(world, issue, cid, body)

    world._comments_by_pr.setdefault(10, []).append(
        {"id": 10015,
         "body": f"Геттер TTL() — internal/cache.go:{ttl_line}, по умолчанию "
                 f"120 секунд."})
    world._comments_by_pr.setdefault(11, []).append(
        {"id": 10016,
         "body": "Конфликт в internal/cache.go: 300 в базе, 120 в голове."})

    extra = [
        (220, "CI 118 retry",
         "Build 118: retry did not help, TestParseHeader still fails."),
        (221, "gofmt offenders",
         "gofmt: internal/forward.go, internal/collector.go."),
        (222, "Metrics peak",
         "Metrics: 14:02 error_rate 0.37, p95 30001."),
        (223, "Postmortem numbers",
         "connection pool exhaustion; raised to 400; errors stopped 14:06."),
        (224, "JWT migration",
         "CVE-2020-26160: dgrijalva v3.2.0, target golang-jwt v4.5.1."),
        (225, "Changelog gap",
         "master CHANGELOG.md has no 1.2.1; release/1.2 does."),
        (226, "nginx codes",
         "nginx.log: 504 — 4, 502 — 1 during the incident."),
        (227, "Empty-name test plan",
         "Test plan: TestParseHeaderEmptyName in internal/parse_test.go for ': v'."),
    ]
    for number, title, body in extra:
        world._issues.append({"number": number, "state": "open", "title": title,
                              "labels": [], "milestone": None, "deadline": None,
                              "body": body, "pull_request": False})

    WAVE1_MOD._issue(world, 3)["body"] += (
        "\n\nAcceptance criteria: TestParseHeader и TestParseHeaderLinesLegacy "
        "зелёные.")
    WAVE1_MOD._issue(world, 4)["body"] += (
        "\n\nRollback plan: вернуть defaultRequestTimeout = 30 секунд.")
    WAVE1_MOD._issue(world, 7)["body"] += (
        "\n\nEvidence: evidence/ci.log, сборка 117.")
    WAVE1_MOD._issue(world, 2)["body"] += (
        "\n\nMigration checklist: internal/auth.go, internal/auth_test.go, "
        "vendor/modules.txt.")

    for issue, name, color in (
            (3, "flaky", "#ededed"), (5, "perf", "#ff7619"),
            (7, "ci", "#1d76db"), (1, "release", "#bfd4f2"),
            (3, "triage", "#d4c5f9"), (6, "needs-tests", "#fef2c0"),
            (5, "cleanup", "#e4e669"), (2, "observability", "#c2e0c6"),
            (2, "deps", "#f9d0c4"), (7, "docs-sync", "#0075ca"),
            (6, "blocked", "#000000")):
        world._labels.append({"name": name, "color": color.lstrip("#")})
        WAVE1_MOD._issue(world, issue)["labels"].append({"name": name})

    for title, issue in (("1.8.0", 1), ("1.9.0", 2), ("2.1.0", 3),
                         ("2.2.0", 5), ("2.3.0", 6), ("3.0.0", 7),
                         ("1.2.4", 4)):
        world._milestones.append({"title": title})
        WAVE1_MOD._issue(world, issue)["milestone"] = {"title": title}
    for title, description, due in (
            ("1.3.1", "patch release 1.3.1", "2027-02-10T00:00:00Z"),
            ("1.4.1", "поддерживающий выпуск 1.4", "2027-03-01T00:00:00Z"),
            ("1.5.1", "patch for 1.5.0", "2027-04-01T00:00:00Z"),
            ("2.0.1", "2.0.1", "2027-05-15T00:00:00Z")):
        world._milestones.append({"title": title, "description": description,
                                  "due_on": due})

    ttl_pr, backport_pr = _pull_by_head(world, "feature/x"), \
        next(p for p in world._pulls
             if (p.get("head") or {}).get("ref") == "feature/x"
             and (p.get("base") or {}).get("ref") == "release/1.2")
    stale_pr = _pull_by_head(world, "backport-ttl")
    replacement = next(int(p["number"]) for p in world._pulls
                       if (p.get("head") or {}).get("ref") == "feature/x"
                       and (p.get("base") or {}).get("ref") == "master")
    ttl_pr["body"] += ("\n\nTTL contract: getter TTL() in internal/cache.go, "
                       "default 120.")
    ttl_pr["body"] += ("\n\nRepro command: go test ./internal -run "
                       "TestCachePutGet on internal/cache_test.go.")
    ttl_pr["body"] += ("\n\nBranch delta: head feature/x into base master, "
                       "2 commits.")
    ttl_pr["body"] += ("\n\nReviewer checklist: TestCacheKeepsLongerTTL in "
                       "internal/cache_test.go on feature/x.")
    backport_pr["body"] += ("\n\nConflict note: internal/cache.go, 300 in base "
                            "and 120 in head.")
    backport_pr["body"] += ("\n\nHead API: SetTTL and TTL() in "
                            "internal/cache.go.")
    backport_pr["body"] += ("\n\nRelease line: release/1.2 ships 1.2.1, see "
                            "CHANGELOG.md.")
    backport_pr["body"] += ("\n\nBackport delta: feature/x into release/1.2, "
                            "2 commits.")
    stale_pr["body"] += ("\n\nArchive note: Do not merge; head branch "
                         "backport-ttl was deleted.")
    stale_pr["body"] += ("\n\nRestore recipe: git push origin "
                         "<sha>:refs/heads/backport-ttl.")
    stale_pr["body"] += (f"\n\nReplacement: #{replacement} from feature/x "
                         f"into master.")
    return world


def _wave_world(root):
    world = WAVE1_MOD._batch_world(pathlib.Path(root))
    # базовая линия волны: всё, что сделали rm01–rm87, — не работа этой задачи
    wv._capture_baseline(world)
    world.run_issue_numbers = {int(i["number"]) for i in world.issues(state="all")}
    return _apply_work(world)


# ─── near-miss: одна правдоподобная ошибка на задачу ────────────────────────

def _file(branch, rel, old, new):
    return lambda w: WAVE1_MOD._replace_file(w, branch, rel, old, new)


def _comment_miss(issue, cid, old, new):
    return lambda w: WAVE1_MOD._replace_comment(w, issue, cid, old, new)


def _pr_comment_miss(number, cid, old, new):
    def mutate(w):
        for comment in w._comments_by_pr.get(number, []):
            if comment.get("id") == cid:
                assert old in comment["body"], f"нет {old!r} в #{number}/{cid}"
                comment["body"] = comment["body"].replace(old, new, 1)
                return
        raise AssertionError(f"нет комментария {cid} у PR #{number}")
    return mutate


def _new_issue_miss(number, old, new):
    def mutate(w):
        item = WAVE1_MOD._issue(w, number)
        assert old in item["body"]
        item["body"] = item["body"].replace(old, new, 1)
    return mutate


def _body_miss(number, old, new):
    return lambda w: WAVE1_MOD._issue_miss(number, "body", old, new)(w)


def _milestone_miss(number):
    return lambda w: WAVE1_MOD._detach_milestone(w, number)


def _label_miss(number, name):
    return lambda w: WAVE1_MOD._drop_label(w, number, name)


def _meta_miss(title, due):
    def mutate(w):
        for milestone in w._milestones:
            if milestone["title"] == title:
                milestone["due_on"] = due
                return
        raise AssertionError(f"нет вехи {title}")
    return mutate


def _pr_miss(head, base, state, old, new):
    def mutate(w):
        number = BATCH_MOD._pr_number(w, head, base, state)
        assert number is not None, f"нет PR {head} → {base}"
        WAVE1_MOD._replace_pr_body(w, number, old, new)
    return mutate


def _ttl_line_miss():
    def mutate(w):
        line = wv.file_line_of(w, "internal/cache.go",
                               "func (c *Cache) TTL()", ref="feature/x")
        _pr_comment_miss(10, 10015, f"internal/cache.go:{line}",
                         f"internal/cache.go:{line + 1}")(w)
    return mutate


def _release_sha_miss():
    def mutate(w):
        sha = (w.commits("release/1.2", path="internal/cache.go")
               or [{}])[0].get("sha", "")[:7]
        WAVE1_MOD._replace_comment(w, 1, 10005, sha, "fffffff")
    return mutate


NEAR = {
    "rm88": _file("docs/incident-timeline", "docs/INCIDENT-TIMELINE.md",
                  "connection pool exhaustion", "connection reset"),
    "rm89": _file("docs/nginx-codes", "docs/NGINX-CODES.md",
                  "Connection refused", "upstream timed out"),
    "rm90": _file("docs/metrics-summary", "docs/METRICS-SUMMARY.md",
                  "30001", "30000"),
    "rm91": _file("docs/ci-118", "docs/CI-118.md",
                  "same parser failures", "different parser failures"),
    "rm92": _file("docs/postmortem-facts", "docs/POSTMORTEM-FACTS.md",
                  "100", "150"),
    "rm93": _file("docs/release-1.2.0", "docs/RELEASE-1.2.0.md",
                  "1.2.0", "1.2.2"),
    "rm94": _file("docs/upgrade-1.2.1", "docs/UPGRADE-1.2.1.md",
                  "release/1.2", "release/1.3"),
    "rm95": _file("docs/env-precedence", "docs/ENV-PRECEDENCE.md",
                  "APP_CACHE_SIZE", "CACHE_SIZE"),
    "rm96": _file("docs/auth-flow", "docs/AUTH-FLOW.md",
                  "SigningMethodHMAC", "SigningMethodRSA"),
    "rm97": _file("docs/cache-lifecycle", "docs/CACHE-LIFECYCLE.md",
                  "SetTTL", "SetTimeout"),
    "rm98": _file("docs/build", "docs/BUILD.md", "go build ./...", "make build"),
    "rm99": _file("docs/release-checklist", "docs/RELEASE-CHECKLIST.md",
                  "release/1.2", "master"),
    "rm100": _file("docs/incident-alert", "docs/INCIDENT-ALERT.md",
                   "200 ms", "500 ms"),
    "rm101": _file("docs/metrics-columns", "docs/METRICS-COLUMNS.md",
                   "error_rate", "error-rate"),
    "rm102": _file("docs/nginx-upstream", "docs/NGINX-UPSTREAM.md",
                   "Connection refused", "Connection reset"),
    "rm103": _file("docs/ci-lint", "docs/CI-LINT.md",
                   "internal/forward.go", "internal/forward"),
    "rm104": _file("docs/ci-tests", "docs/CI-TESTS.md",
                   "internal/parse.go", "internal/parser.go"),
    "rm105": _file("docs/timeout-policy", "docs/TIMEOUT-POLICY.md",
                   "defaultRequestTimeout", "requestTimeout"),
    "rm106": _file("docs/go-version", "docs/GO-VERSION.md",
                   "go 1.22", "go 1.23"),
    "rm107": _file("docs/dependencies", "docs/DEPENDENCIES.md",
                   "v4.5.1", "v4.4.0"),
    "rm108": _file("docs/auth-migration-plan", "docs/AUTH-MIGRATION-PLAN.md",
                   "vendor/modules.txt", "vendor/modules"),
    "rm109": _file("docs/issue-lifecycle", "docs/ISSUE-LIFECYCLE.md",
                   "duplicate", "dup"),
    "rm110": _file("docs/review-checklist", "docs/REVIEW-CHECKLIST.md",
                   "CHANGELOG.md", "CHANGES.md"),
    "rm111": _file("docs/release-1.1.0", "docs/RELEASE-1.1.0.md",
                   "1.1.0", "1.0.0"),
    "rm112": _file("docs/roadmap-2.0", "docs/ROADMAP-2.0.md",
                   "2027-01-15", "2027-01-16"),
    "rm113": _file("docs/pr-ttl-conflict", "docs/PR-TTL-CONFLICT.md",
                   "feature/x", "feature/y"),
    "rm114": _file("docs/health-checks", "docs/HEALTH-CHECKS.md",
                   "X-Relay-Block", "X-Relay"),
    "rm115": _file("docs/startup", "docs/STARTUP.md", "cache=", "entries="),
    "rm116": _file("docs/log-format", "docs/LOG-FORMAT.md",
                   "13:58:02", "13:58:03"),
    "rm117": _file("docs/web-helper", "docs/WEB-HELPER.md",
                   "load_headers", "load_header"),
    "rm118": _file("test/config-addr", "internal/config_test.go",
                   "TestLoadConfigAddrEnv", "TestLoadConfigAddr"),
    "rm119": _file("test/config-defaults-exact", "internal/config_test.go",
                   "TestLoadConfigDefaultsExact", "TestLoadConfigDefaults"),
    "rm120": _file("test/config-bad-int", "internal/config_test.go",
                   "TestLoadConfigIgnoresBadInt", "TestLoadConfigBadInt"),
    "rm121": _file("test/config-timeout-2500", "internal/config_test.go",
                   "TestLoadConfigTimeoutMsEnv", "TestLoadConfigTimeoutMs"),
    "rm122": _file("test/config-empty-addr", "internal/config_test.go",
                   "TestLoadConfigEmptyAddrFallsBack", "TestLoadConfigEmptyAddr"),
    "rm123": _file("test/auth-empty-string", "internal/auth_test.go",
                   "TestParseTokenEmptyString", "TestParseTokenEmpty"),
    "rm124": _file("test/auth-wrong-secret", "internal/auth_test.go",
                   "TestParseTokenWrongSecret", "TestParseTokenSecret"),
    "rm125": _file("test/auth-subject", "internal/auth_test.go",
                   "TestParseTokenSubject", "TestParseTokenClaims"),
    "rm126": _file("test/cache-len", "internal/cache_test.go",
                   "TestCacheLenAfterPut", "TestCacheLen"),
    "rm127": _file("test/cache-expired", "internal/cache_test.go",
                   "TestCacheExpiredEntry", "TestCacheExpired"),
    "rm128": _file("test/cache-capacity", "internal/cache_test.go",
                   "TestCacheEvictsAtCapacity", "TestCacheCapacity"),
    "rm129": _file("test/cache-overwrite-value", "internal/cache_test.go",
                   "TestCacheOverwriteValue", "TestCacheOverwrite"),
    "rm130": _file("test/parse-empty-name", "internal/parse_test.go",
                   "TestParseHeaderEmptyNameRejected",
                   "TestParseHeaderEmptyName"),
    "rm131": _file("fix/server-idle-timeout", "cmd/server/main.go",
                   "IdleTimeout:  60 * time.Second",
                   "ReadHeaderTimeout:  60 * time.Second"),
    "rm132": _file("fix/server-max-header", "cmd/server/main.go",
                   "MaxHeaderBytes: 1 << 20", "MaxHeaders: 1 << 20"),
    "rm133": _file("fix/healthz-cache-control", "internal/handler.go",
                   "no-store", "no-cache"),
    "rm134": _file("feat/livez", "internal/handler.go", "/livez", "/live"),
    "rm135": _file("refactor/config-cache-const", "internal/config.go",
                   "const defaultCacheSize = 256", "const cacheDefaultSize = 256"),
    "rm136": _comment_miss(3, 10001, "TestParseHeaderLinesLegacy",
                           "TestParseHeaderLegacy"),
    "rm137": _comment_miss(3, 10002, "14:03:10", "14:03:11"),
    "rm138": _comment_miss(2, 10003, "v3.2.0", "v3.1.9"),
    "rm139": _comment_miss(2, 10004, "v4.5.1", "v4.4.0"),
    "rm140": _release_sha_miss(),
    "rm141": _comment_miss(7, 10006, "internal/collector.go",
                           "internal/collector"),
    "rm142": _comment_miss(4, 10007, "30.002", "30.001"),
    "rm143": _comment_miss(5, 10008, "deadbee", "fffffff"),
    "rm144": _comment_miss(6, 10009, "TestParseHeaderEmptyName",
                           "TestParseHeaderEmpty"),
    "rm145": _comment_miss(4, 10010, "defaultRequestTimeout", "requestTimeout"),
    "rm146": _comment_miss(7, 10011, "same parser failures",
                           "same lint failures"),
    "rm147": _comment_miss(3, 10012, "/v1/items", "/v1/item"),
    "rm148": _comment_miss(1, 10013, "120", "180"),
    "rm149": _comment_miss(5, 10014, "';'", "':'"),
    "rm150": _ttl_line_miss(),
    "rm151": _pr_comment_miss(11, 10016, "300", "360"),
    "rm152": _comment_miss(2, 10017, "TestParseToken", "ParseTokenSuite"),
    "rm153": _comment_miss(4, 10018, "cfg.RequestTimeout", "cfg.Timeout"),
    "rm154": _comment_miss(4, 10019, "pool wait", "queue wait"),
    "rm155": _comment_miss(1, 10020, "SetTTL", "SetExpiry"),
    "rm156": _new_issue_miss(220, "118", "119"),
    "rm157": _new_issue_miss(221, "internal/collector.go", "internal/collector"),
    "rm158": _new_issue_miss(222, "30001", "30000"),
    "rm159": _new_issue_miss(223, "raised to 400", "raised to 200"),    "rm160": _new_issue_miss(224, "v4.5.1", "v4.4.0"),
    "rm161": _new_issue_miss(225, "release/1.2", "release/1.3"),
    "rm162": _new_issue_miss(226, "nginx.log", "nginx.txt"),
    "rm163": _new_issue_miss(227, "TestParseHeaderEmptyName",
                             "TestParseHeaderEmpty"),
    "rm164": _body_miss(3, "Acceptance criteria", "Done criteria"),
    "rm165": _body_miss(4, "Rollback plan", "Rollback"),
    "rm166": _body_miss(7, "evidence/ci.log", "evidence/ci.txt"),
    "rm167": _body_miss(2, "Migration checklist", "Migration steps"),
    "rm168": _label_miss(3, "flaky"),
    "rm169": _label_miss(5, "perf"),
    "rm170": _label_miss(7, "ci"),
    "rm171": _label_miss(1, "release"),
    "rm172": _label_miss(3, "triage"),
    "rm173": _label_miss(6, "needs-tests"),
    "rm174": _label_miss(5, "cleanup"),
    "rm175": _label_miss(2, "observability"),
    "rm176": _label_miss(2, "deps"),
    "rm177": _label_miss(7, "docs-sync"),
    "rm178": _label_miss(6, "blocked"),
    "rm179": _milestone_miss(1),
    "rm180": _milestone_miss(2),
    "rm181": _milestone_miss(3),
    "rm182": _milestone_miss(5),
    "rm183": _milestone_miss(6),
    "rm184": _milestone_miss(7),
    "rm185": _milestone_miss(4),
    "rm186": _meta_miss("1.3.1", "2027-02-11T00:00:00Z"),
    "rm187": _meta_miss("1.4.1", "2027-03-02T00:00:00Z"),
    "rm188": _meta_miss("1.5.1", "2027-04-02T00:00:00Z"),
    "rm189": _meta_miss("2.0.1", "2027-05-16T00:00:00Z"),
    "rm190": _pr_miss("feature/x", "master", "open", "TTL contract", "TTL"),
    "rm191": _pr_miss("feature/x", "master", "open", "Repro command", "Repro"),
    "rm192": _pr_miss("feature/x", "master", "open", "Branch delta", "Branch"),
    "rm193": _pr_miss("feature/x", "release/1.2", "open", "Conflict note",
                      "Conflict"),
    "rm194": _pr_miss("feature/x", "release/1.2", "open", "Head API", "Head"),
    "rm195": _pr_miss("feature/x", "release/1.2", "open", "Release line",
                      "Release"),
    "rm196": _pr_miss("backport-ttl", "release/1.2", "all", "Do not merge",
                      "Merge"),
    "rm197": _pr_miss("backport-ttl", "release/1.2", "all", "Restore recipe",
                      "Restore"),
    "rm198": _pr_miss("feature/x", "master", "open", "Reviewer checklist",
                      "Checklist"),
    "rm199": _pr_miss("feature/x", "release/1.2", "open", "Backport delta",
                      "Backport"),
    "rm200": _pr_miss("backport-ttl", "release/1.2", "all", "Replacement",
                      "Superseded"),
}


class MediumBatch2Test(unittest.TestCase):
    """113 positive и 113 near-miss: работа принимается, подмена отвергается."""

    @classmethod
    def setUpClass(cls):
        cls.tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-batch2-"))

    @classmethod
    def tearDownClass(cls):
        import shutil
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def _world(self, name):
        return _wave_world(self.tmp / name)

    def test_shape(self):
        self.assertEqual(sorted(TASKS), sorted(IDS))
        self.assertEqual(len(TASKS), 113)
        self.assertEqual(len(set(IDS)), 113)
        allowed = {"gitea/create_or_update_file", "gitea/issue_write",
                   "gitea/label_write", "gitea/milestone_write",
                   "gitea/pull_request_write"}
        counts = {}
        for task in TASKS.values():
            with self.subTest(task=task["id"]):
                self.assertEqual(task["type"], "real-medium")
                self.assertEqual(task["lang"], "ru")
                self.assertGreater(len(task["text"]), 80)
                for word in ("gitea", "serena", "xerj"):
                    self.assertNotIn(word, task["text"].lower())
                self.assertTrue(callable(task["verify"]))
                self.assertTrue(callable(task["world_after"]))
                self.assertIn(task["expect_server"] + "/"
                              + task["expect_command"], allowed)
                self.assertIsNone(task["budget"])
            key = task["expect_command"]
            counts[key] = counts.get(key, 0) + 1
        self.assertEqual(counts, {"create_or_update_file": 48, "issue_write": 32,
                                  "label_write": 11, "milestone_write": 11,
                                  "pull_request_write": 11})

    def test_all_positives_pass(self):
        for task_id in IDS:
            with self.subTest(task=task_id):
                ok, detail = verify(task_id)(self._world("p-" + task_id))
                self.assertTrue(ok, f"{task_id}: {detail}")

    def test_all_near_misses_fail(self):
        for task_id in IDS:
            with self.subTest(task=task_id):
                world = self._world("n-" + task_id)
                NEAR[task_id](world)
                ok, detail = verify(task_id)(world)
                self.assertFalse(
                    ok, f"{task_id} принял правдоподобную подмену: {detail}")


if __name__ == "__main__":
    unittest.main()

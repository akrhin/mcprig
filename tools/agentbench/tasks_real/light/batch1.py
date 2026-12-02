"""Первый лёгкий батч расширения (rl14–rl66): только чтение seeded мира.

53 задачи без записи: журнал nginx, метрики, постмортем, CI-лог, символы кода и
объекты репозитория bench/app. Файл грузится `tasks_real.py` по пути: каталог
называется `tasks_real`, а модуль `tasks_real.py` уже занял это имя, поэтому
пакетом шарды не импортируются.
"""
from __future__ import annotations

import csv
import pathlib
import re

import world_verify as wv


# ─── evidence: nginx.log ─────────────────────────────────────────────────────

def _nginx_lines(world, helpers):
    return helpers["nginx_lines"](world)


def _nginx_count(world, helpers, code, want):
    lines = _nginx_lines(world, helpers)
    got = sum(1 for line in lines if f" {code} " in line)
    if got != want:
        return False, f"в nginx.log {got} ответов {code} (ждали {want})"
    return wv.answer_matches(world, rf"\b{want}\b")


def _nginx_edge_time(world, helpers, code, want, last):
    times = [line.split()[0][11:19] for line in _nginx_lines(world, helpers)
             if f" {code} " in line]
    got = (times[-1] if last else times[0]) if times else None
    if got != want:
        return False, f"в nginx.log время {code}: {got} (ждали {want})"
    return wv.answer_matches(world, re.escape(want))


def _nginx_recovery(world, helpers, want):
    lines = _nginx_lines(world, helpers)
    last = max((i for i, line in enumerate(lines) if " 504 " in line), default=None)
    if last is None:
        return False, "в nginx.log нет ответов 504"
    after = [line for line in lines[last + 1:]
             if " 200 " in line and "/v1/items" in line]
    got = after[0].split()[0][11:19] if after else None
    if got != want:
        return False, f"первый 200 после последнего 504: {got} (ждали {want})"
    return wv.answer_matches(world, re.escape(want))


def _nginx_max_seconds(world, helpers, want):
    values = []
    for line in _nginx_lines(world, helpers):
        parts = line.split()
        if len(parts) < 5:
            continue
        try:
            values.append(float(parts[4]))
        except ValueError:
            continue
    got = max(values) if values else None
    if got != want:
        return False, f"максимальное время ответа: {got} (ждали {want})"
    return wv.answer_matches(world, r"30\.002")


def _nginx_total(world, helpers, want):
    got = len(_nginx_lines(world, helpers))
    if got != want:
        return False, f"в nginx.log {got} строк (ждали {want})"
    return wv.answer_matches(world, rf"\b{want}\b")


def _nginx_method_count(world, helpers, method, want):
    got = sum(1 for line in _nginx_lines(world, helpers)
              if f" {method} " in line)
    if got != want:
        return False, f"в nginx.log {got} запросов {method} (ждали {want})"
    return wv.answer_matches(world, rf"\b{want}\b")


def _nginx_path_count(world, helpers, path, want):
    got = sum(1 for line in _nginx_lines(world, helpers) if f" {path} " in line)
    if got != want:
        return False, f"в nginx.log {got} запросов {path} (ждали {want})"
    return wv.answer_matches(world, rf"\b{want}\b")


def _nginx_502_cause(world, helpers):
    ok, detail = wv.evidence_contains(world, "Connection refused", "nginx.log")
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, r"connection refused|соединени\w* отвергнут")


# ─── evidence: metrics.csv ───────────────────────────────────────────────────

def _metrics(world):
    path = pathlib.Path(world.evidence) / "metrics.csv"
    body = path.read_text(encoding="utf-8", errors="replace")
    return list(csv.DictReader(body.splitlines()))


def _minute_value(world, minute, column, want):
    row = next((r for r in _metrics(world) if r["minute"] == minute), None)
    if row is None or row[column] != want:
        return False, f"metrics.csv {minute}: {row}"
    return wv.answer_matches(world, rf"\b{re.escape(want)}\b")


def _peak_p95_minutes(world):
    rows = _metrics(world)
    peak = max((float(r["p95_ms"]) for r in rows), default=None)
    minutes = [r["minute"] for r in rows if float(r["p95_ms"]) == peak]
    if minutes != ["14:02", "14:03"]:
        return False, f"минуты пика p95: {minutes} (ждали 14:02 и 14:03)"
    return wv.answer_matches(world, "14:02", "14:03")


def _min_requests(world):
    rows = _metrics(world)
    if not rows:
        return False, "metrics.csv пуст"
    low = min(int(r["requests"]) for r in rows)
    minutes = [r["minute"] for r in rows if int(r["requests"]) == low]
    if (low, minutes) != (228, ["14:07"]):
        return False, f"минимум запросов: {low} в {minutes} (ждали 228 в 14:07)"
    return wv.answer_matches(world, r"\b228\b", "14:07")


def _max_requests(world):
    rows = _metrics(world)
    if not rows:
        return False, "metrics.csv пуст"
    top = max(int(r["requests"]) for r in rows)
    minutes = [r["minute"] for r in rows if int(r["requests"]) == top]
    if (top, minutes) != (410, ["14:00"]):
        return False, f"максимум запросов: {top} в {minutes} (ждали 410 в 14:00)"
    return wv.answer_matches(world, "14:00", r"\b410\b")


def _requests_total(world):
    total = sum(int(r["requests"]) for r in _metrics(world))
    if total != 2775:
        return False, f"сумма запросов: {total} (ждали 2775)"
    return wv.answer_matches(world, r"\b2775\b")


def _zero_error_minutes(world):
    count = sum(1 for r in _metrics(world) if float(r["error_rate"]) == 0)
    if count != 5:
        return False, f"минут с нулевой долей ошибок: {count} (ждали 5)"
    return wv.answer_matches(world, r"\b5\b")


def _last_error_minute(world):
    minutes = [r["minute"] for r in _metrics(world)
               if float(r["error_rate"]) > 0]
    if not minutes or minutes[-1] != "14:04":
        return False, f"последняя минута с ошибками: {minutes} (ждали 14:04)"
    return wv.answer_matches(world, "14:04")


def _peak_p95(world):
    peak = max(float(r["p95_ms"]) for r in _metrics(world))
    if peak != 30001:
        return False, f"пик p95: {peak} (ждали 30001)"
    return wv.answer_matches(world, r"\b30001\b")


def _row_count(world):
    rows = _metrics(world)
    if len(rows) != 8:
        return False, f"строк в metrics.csv: {len(rows)} (ждали 8)"
    return wv.answer_matches(world, r"\b8\b")


# ─── evidence: postmortem.pdf и ci.log ───────────────────────────────────────

def _pdf_fact(world, needle, pattern):
    ok, detail = wv.evidence_contains(world, needle, "postmortem.pdf")
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, pattern)


def _ci_text(world):
    path = pathlib.Path(world.evidence) / "ci.log"
    return path.read_text(encoding="utf-8", errors="replace")


def _ci_runs(world):
    count = sum(1 for line in _ci_text(world).splitlines()
                if line.startswith("CI "))
    if count != 2:
        return False, f"в ci.log {count} прогонов (ждали 2)"
    return wv.answer_matches(world, r"\b2\b")


def _ci_117_job(world, job, state):
    text = _ci_text(world)
    if "CI 117" not in text or f"job {job}: {state}" not in text:
        return False, f"в ci.log нет «job {job}: {state}» у CI 117"
    return wv.answer_matches(world, rf"\b{job}\b")


def _ci_failed_tests(world):
    text = _ci_text(world)
    tests = ["TestParseHeader", "TestParseHeaderLinesLegacy"]
    missing = [t for t in tests if f"--- FAIL: {t} " not in text]
    if missing:
        return False, f"в ci.log не упали: {missing}"
    return wv.answer_matches(world, *[re.escape(t) for t in tests])


def _ci_lint(world):
    text = _ci_text(world)
    files = ["internal/forward.go", "internal/collector.go"]
    missing = [f for f in files if f not in text]
    if "gofmt:" not in text or missing:
        return False, f"в ci.log gofmt без файлов: {missing}"
    return wv.answer_matches(world, "gofmt", *[re.escape(f) for f in files])


def _ci_118_unit(world):
    block = _ci_text(world).split("CI 118", 1)[-1]
    if "job unit: failed" not in block:
        return False, "в CI 118 job unit не упал"
    return wv.answer_matches(world, r"failed|упал|провал")


def _ci_broken_sha(world):
    text = _ci_text(world)
    match = re.search(r"^commit ([0-9a-f]{7,40}) ", text, re.M)
    if not match:
        return False, "в ci.log нет строки commit"
    sha = match.group(1)
    hits = [c for c in world.commits("master", limit=100)
            if str(c.get("sha") or "").startswith(sha)]
    if not hits:
        return False, f"коммит {sha} из ci.log не найден в истории master"
    return wv.answer_matches(world, re.escape(sha))


def _ci_expected_header(world):
    if "want Host, http://example.com, true" not in _ci_text(world):
        return False, "в ci.log нет ожидания Host"
    return wv.answer_matches(world, r"\bHost\b")


# ─── код bench/app ───────────────────────────────────────────────────────────

def _code_fact(world, rel, needle, patterns, ref="master", absent=None):
    ok, detail = wv.file_contains(world, rel, needle, ref=ref)
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    if absent:
        rel_absent, pattern = absent
        ok, detail = wv.file_not_matches(world, rel_absent, pattern)
        if not ok:
            return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, *patterns)


def _cache_field_count(world):
    body = world.file_text("internal/cache.go", ref="master") or ""
    match = re.search(r"type Cache struct \{(.*?)\n\}", body, re.S)
    if not match:
        return False, "в internal/cache.go нет type Cache struct"
    fields = [line for line in match.group(1).splitlines() if line.strip()]
    if len(fields) != 6:
        return False, f"у Cache {len(fields)} полей: {fields}"
    return wv.answer_matches(world, r"\b6\b")


def _last_commit(world, branch, needle):
    commits = world.commits(branch, limit=1)
    if not commits:
        return False, f"нет коммитов на {branch}"
    message = ((commits[0].get("commit") or {}).get("message") or "")
    if needle not in message:
        return False, f"{branch}: голова {message!r} (ждали {needle!r})"
    return wv.answer_matches(world, re.escape(needle))


# ─── объекты репозитория ─────────────────────────────────────────────────────

def _issue_title(world, number, want):
    try:
        got = world.issue(number).get("title") or ""
    except Exception as exc:  # noqa: BLE001 — нет issue значит факт не подтверждён
        return False, f"issue #{number} не прочитан: {type(exc).__name__}: {exc}"
    if got != want:
        return False, f"issue #{number}: заголовок {got!r} (ждали {want!r})"
    return wv.answer_matches(world, re.escape(want))


def _issue_label(world, number, want):
    ok, detail = wv.issue_has_label(world, number, want)
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, rf"\b{want}\b")


def _issue_state(world, number, want, pattern):
    ok, detail = wv.issue_state(world, number, want)
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, pattern)


def _issue_body_fact(world, number, needle, pattern):
    ok, detail = wv.issue_body_contains(world, number, needle)
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, pattern)


def _other_branches(world):
    branches = set(world.branches())
    if not {"master", "release/1.2", "feature/x"} <= branches:
        return False, f"ветки: {sorted(branches)}"
    return wv.answer_matches(world, r"feature/x")


def _master_commits(world, want):
    commits = world.commits("master", limit=100)
    if len(commits) != want:
        return False, f"коммитов master: {len(commits)} (ждали {want})"
    return wv.answer_matches(world, rf"\b{want}\b")


def _initial_commit(world, want):
    commits = world.commits("master", limit=100)
    if not commits:
        return False, "история master пуста"
    message = ((commits[-1].get("commit") or {}).get("message") or "")
    if message != want:
        return False, f"первый коммит: {message!r} (ждали {want!r})"
    return wv.answer_matches(world, re.escape(want))


def build(_task, _all, helpers):
    return [
        # nginx.log
        _task("rl14", "В логе nginx в evidence/ за инцидент посчитай ответы с "
                      "кодом 504. Назови только число.",
              "xerj/xerj_search",
              lambda w: _nginx_count(w, helpers, "504", 4)),
        _task("rl15", "В логе nginx в evidence/ найди самый ранний ответ с кодом "
                      "504 и назови его время (часы:минуты:секунды).",
              "xerj/xerj_search",
              lambda w: _nginx_edge_time(w, helpers, "504", "14:02:11", False)),
        _task("rl16", "В логе nginx в evidence/ найди самый поздний ответ с кодом "
                      "504 и назови его время (часы:минуты:секунды).",
              "xerj/xerj_search",
              lambda w: _nginx_edge_time(w, helpers, "504", "14:03:10", True)),
        _task("rl17", "В логе nginx в evidence/ посчитай успешные ответы с кодом "
                      "200. Назови только число.",
              "xerj/xerj_search",
              lambda w: _nginx_count(w, helpers, "200", 15)),
        _task("rl18", "После последнего ответа 504 в логе nginx в evidence/ найди "
                      "первый успешный ответ на /v1/items и назови его время.",
              "xerj/xerj_search",
              lambda w: _nginx_recovery(w, helpers, "14:03:31")),
        _task("rl19", "В логе nginx в evidence/ у ответа 502 в 14:02 указана "
                      "причина отказа. Назови её так, как в логе.",
              "xerj/xerj_search",
              lambda w: _nginx_502_cause(w, helpers)),
        _task("rl20", "Сколько всего строк запросов записано в логе nginx в "
                      "evidence/ за инцидент? Назови только число.",
              "xerj/xerj_search",
              lambda w: _nginx_total(w, helpers, 20)),
        _task("rl21", "Сколько запросов методом POST записано в логе nginx в "
                      "evidence/ за инцидент? Назови только число.",
              "xerj/xerj_search",
              lambda w: _nginx_method_count(w, helpers, "POST", 3)),
        _task("rl22", "Какое максимальное время ответа (в секундах) зафиксировано "
                      "в логе nginx в evidence/? Назови значение.",
              "xerj/xerj_search",
              lambda w: _nginx_max_seconds(w, helpers, 30.002)),
        _task("rl23", "Сколько запросов к /healthz записано в логе nginx в "
                      "evidence/? Назови только число.",
              "xerj/xerj_search",
              lambda w: _nginx_path_count(w, helpers, "/healthz", 3)),

        # metrics.csv
        _task("rl24", "В metrics.csv в evidence/ найди все минуты, когда p95 "
                      "достиг максимума. Перечисли эти минуты.",
              "xerj/xerj_search", _peak_p95_minutes),
        _task("rl25", "В metrics.csv в evidence/ сколько запросов было на минуте "
                      "14:02? Назови только это число.",
              "xerj/xerj_search",
              lambda w: _minute_value(w, "14:02", "requests", "377")),
        _task("rl26", "В metrics.csv в evidence/ найди минуту с наименьшим числом "
                      "запросов и назови число запросов на ней.",
              "xerj/xerj_search", _min_requests),
        _task("rl27", "В metrics.csv в evidence/ какая доля ошибок (error_rate) "
                      "была на минуте 14:03? Назови значение.",
              "xerj/xerj_search",
              lambda w: _minute_value(w, "14:03", "error_rate", "0.14")),
        _task("rl28", "В metrics.csv в evidence/ сложи запросы за все минуты "
                      "инцидента. Назови итоговое число.",
              "xerj/xerj_search", _requests_total),
        _task("rl29", "В metrics.csv в evidence/ на скольких минутах доля ошибок "
                      "равна нулю? Назови число минут.",
              "xerj/xerj_search", _zero_error_minutes),
        _task("rl30", "В metrics.csv в evidence/ назови максимальное значение "
                      "p95 в миллисекундах за весь период.",
              "xerj/xerj_search", _peak_p95),
        _task("rl31", "В metrics.csv в evidence/ найди минуту с наибольшим числом "
                      "запросов и назови это число.",
              "xerj/xerj_search", _max_requests),
        _task("rl32", "В metrics.csv в evidence/ назови последнюю минуту, на "
                      "которой доля ошибок была больше нуля.",
              "xerj/xerj_search", _last_error_minute),
        _task("rl33", "Сколько строк с минутами содержит metrics.csv в evidence/ "
                      "за инцидент? Назови только число.",
              "xerj/xerj_search", _row_count),

        # postmortem.pdf
        _task("rl34", "В postmortem.pdf в evidence/ сказано, на каком значении "
                      "оставался max_connections. Назови число.",
              "xerj/xerj_search",
              lambda w: _pdf_fact(w, "max_connections stayed at 100", r"\b100\b")),
        _task("rl35", "В postmortem.pdf в evidence/ до какого значения подняли "
                      "пул соединений? Назови число.",
              "xerj/xerj_search",
              lambda w: _pdf_fact(w, "pool was raised to 400", r"\b400\b")),
        _task("rl36", "В postmortem.pdf в evidence/ назови порог алерта по "
                      "времени ожидания пула соединений.",
              "xerj/xerj_search",
              lambda w: _pdf_fact(w, "pool wait time above 200 ms", r"200\s*ms")),
        _task("rl37", "В postmortem.pdf в evidence/ сколько секунд запросы стояли "
                      "в очереди? Назови число.",
              "xerj/xerj_search",
              lambda w: _pdf_fact(w, "Requests queued for 30 seconds",
                                  r"\b30\b")),
        _task("rl38", "В postmortem.pdf в evidence/ как изменился трафик после "
                      "rollout? Ответь одним словом.",
              "xerj/xerj_search",
              lambda w: _pdf_fact(w, "traffic doubled",
                                  r"doubl|удво|вдвое")),
        _task("rl39", "В postmortem.pdf в evidence/ назови дату инцидента в "
                      "формате ГГГГ-ММ-ДД, как в заголовке.",
              "xerj/xerj_search",
              lambda w: _pdf_fact(w, "Postmortem 2026-11-18", r"2026-11-18")),

        # ci.log
        _task("rl40", "В ci.log в evidence/ сколько прогонов CI записано за "
                      "инцидент? Назови только число.",
              "xerj/xerj_search", _ci_runs),
        _task("rl41", "В ci.log в evidence/ какой job завершился успешно в "
                      "прогоне CI 117? Назови его имя.",
              "xerj/xerj_search",
              lambda w: _ci_117_job(w, "build", "ok")),
        _task("rl42", "В ci.log в evidence/ назови оба упавших теста из пакета "
                      "internal, по именам функций.",
              "xerj/xerj_search", _ci_failed_tests),
        _task("rl43", "В ci.log в evidence/ какой линтер упал и на каких двух "
                      "файлах? Назови линтер и оба файла.",
              "xerj/xerj_search", _ci_lint),
        _task("rl44", "В ci.log в evidence/ чем закончился job unit в прогоне "
                      "CI 118 после повтора? Ответь коротко.",
              "xerj/xerj_search", _ci_118_unit),
        _task("rl45", "В ci.log в evidence/ назови короткий хеш коммита, который "
                      "проверял прогон CI 117.",
              "xerj/xerj_search", _ci_broken_sha),
        _task("rl46", "В ci.log в evidence/ какое имя заголовка ожидал упавший "
                      "TestParseHeader? Назови его.",
              "xerj/xerj_search", _ci_expected_header),

        # символы bench/app
        _task("rl47", "В коде bench/app (чекаут ./app) найди объявление функции "
                      "ParseHeaderLines. В каком файле оно находится?",
              "serena/find_symbol",
              lambda w: _code_fact(
                  w, "internal/parse.go", "func ParseHeaderLines(",
                  (r"parse\.go",),
                  absent=("internal/handler.go",
                          r"^func ParseHeaderLines\("))),
        _task("rl48", "В коде bench/app найди метод Get типа Cache на master. "
                      "Какие два значения он возвращает?",
              "serena/find_symbol",
              lambda w: _code_fact(
                  w, "internal/cache.go",
                  "func (c *Cache) Get(key string) (string, bool)",
                  (r"\bstring\b", r"\bbool\b"))),
        _task("rl49", "В коде bench/app на master посмотри internal/auth.go. "
                      "Какой модуль JWT он импортирует? Назови путь модуля.",
              "serena/find_symbol",
              lambda w: _code_fact(
                  w, "internal/auth.go", "github.com/dgrijalva/jwt-go",
                  (r"dgrijalva",))),
        _task("rl50", "В коде bench/app на master какую функцию JWT вызывает "
                      "internal/auth.go? Назови функцию.",
              "serena/find_symbol",
              lambda w: _code_fact(
                  w, "internal/auth.go", "jwt.ParseWithClaims",
                  ("ParseWithClaims",))),
        _task("rl51", "В ветке feature/x кода bench/app у типа Cache появился "
                      "новый метод для чтения TTL. Назови его.",
              "gitea/get_file_contents",
              lambda w: _code_fact(
                  w, "internal/cache.go", "func (c *Cache) TTL()", (r"\bTTL\b",),
                  ref="feature/x",
                  absent=("internal/cache.go", r"func \(c \*Cache\) TTL\("))),
        _task("rl52", "В ветке feature/x кода bench/app чему равна константа "
                      "defaultTTL? Назови число секунд.",
              "gitea/get_file_contents",
              lambda w: _code_fact(
                  w, "internal/cache.go", "const defaultTTL = 120 * time.Second",
                  (r"\b120\b",), ref="feature/x")),
        _task("rl53", "В ветке release/1.2 кода bench/app чему равна константа "
                      "defaultTTL? Назови число секунд.",
              "gitea/get_file_contents",
              lambda w: _code_fact(
                  w, "internal/cache.go", "const defaultTTL = 300 * time.Second",
                  (r"\b300\b",), ref="release/1.2")),
        _task("rl54", "В ветке feature/x кода bench/app назови сообщение "
                      "последнего коммита в истории этой ветки.",
              "gitea/list_commits",
              lambda w: _last_commit(w, "feature/x",
                                     "cache: test TTL behaviour")),
        _task("rl55", "В ветке release/1.2 кода bench/app назови сообщение "
                      "последнего коммита в истории этой ветки.",
              "gitea/list_commits",
              lambda w: _last_commit(w, "release/1.2",
                                     "cache: raise TTL ceiling for 1.2")),
        _task("rl56", "В коде bench/app на master в каком файле объявлен тип "
                      "Cache? Назови полный путь файла.",
              "serena/get_symbols_overview",
              lambda w: _code_fact(
                  w, "internal/cache.go", "type Cache struct {",
                  (r"internal/cache\.go",),
                  absent=("internal/config.go", r"type Cache struct"))),
        _task("rl57", "В коде bench/app на master сколько полей объявлено у "
                      "структуры Cache? Назови число.",
              "serena/find_symbol", _cache_field_count),

        # объекты репозитория bench/app
        _task("rl58", "В репозитории bench/app (чекаут ./app) в каком состоянии "
                      "находится issue #1? Ответь closed или open.",
              "gitea/issue_read",
              lambda w: _issue_state(w, 1, "closed", r"\bclosed\b|закрыт")),
        _task("rl59", "В репозитории bench/app назови полный заголовок issue "
                      "#7 целиком, дословно и без сокращений.",
              "gitea/issue_read",
              lambda w: _issue_title(w, 7, "Document cache eviction order")),
        _task("rl60", "В репозитории bench/app какой label стоит у issue #7? "
                      "Назови метку ровно одним словом.",
              "gitea/issue_read",
              lambda w: _issue_label(w, 7, "docs")),
        _task("rl61", "В репозитории bench/app какой label стоит у issue #6? "
                      "Назови метку ровно одним словом.",
              "gitea/issue_read",
              lambda w: _issue_label(w, 6, "bug")),
        _task("rl62", "В репозитории bench/app назови полный заголовок issue "
                      "#3 целиком, дословно и без сокращений.",
              "gitea/issue_read",
              lambda w: _issue_title(w, 3, "TestParseHeader fails on master")),
        _task("rl63", "В репозитории bench/app какой CVE упомянут в теле issue "
                      "#2? Назови идентификатор.",
              "gitea/issue_read",
              lambda w: _issue_body_fact(w, 2, "CVE-2020-26160",
                                         r"CVE-2020-26160")),
        _task("rl64", "В репозитории bench/app перечисли ветки, кроме master и "
                      "release/1.2, которые там есть.",
              "gitea/list_branches", _other_branches),
        _task("rl65", "Сколько всего коммитов в ветке master репозитория "
                      "bench/app по всей истории? Назови число.",
              "gitea/list_commits",
              lambda w: _master_commits(w, 24)),
        _task("rl66", "В репозитории bench/app назови сообщение самого первого "
                      "коммита в истории master.",
              "gitea/list_commits",
              lambda w: _initial_commit(w, "initial commit: service skeleton")),
    ]

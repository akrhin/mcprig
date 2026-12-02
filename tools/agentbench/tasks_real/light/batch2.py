"""Второй лёгкий батч расширения (rl67–rl200): только чтение seeded мира.

134 задачи без записи: журнал nginx, метрики, постмортем, CI-лог, символы кода,
ветки и объекты репозитория bench/app. Факты не повторяют rl14–rl66: там, где
число неизбежно, спрошено другое свойство (минута/файл/строка/ветка). Файл
грузится `tasks_real.py` по пути: каталог называется `tasks_real`, а модуль
`tasks_real.py` уже занял это имя, поэтому пакетом шарды не импортируются.
"""
from __future__ import annotations

import csv
import pathlib
import re

import world_verify as wv


def _pat(value):
    """Регэксп ровно на значение: цифровые границы не дают «2» поймать «12»."""
    text = str(value)
    esc = re.escape(text)
    if re.match(r"\w", text):
        esc = r"\b" + esc
    if re.search(r"\w$", text):
        esc += r"\b"
    return esc


def _fact(world, got, want):
    """Сверка факта с миром, затем ответа с фактом."""
    if got != want:
        return False, f"в мире {got!r} (ждали {want!r})"
    return wv.answer_matches(world, _pat(want))


# ─── evidence: nginx.log ─────────────────────────────────────────────────────

def _nginx_rows(world, helpers):
    rows = []
    for line in helpers["nginx_lines"](world):
        parts = line.split()
        if len(parts) >= 5:
            rows.append(parts)
    return rows


def _n_time(world, helpers, want, last=False):
    times = [r[0][11:19] for r in _nginx_rows(world, helpers)]
    got = (times[-1] if last else times[0]) if times else None
    return _fact(world, got, want)


def _n_count(world, helpers, want, method=None, path=None, code=None):
    rows = _nginx_rows(world, helpers)
    got = sum(1 for r in rows
              if (method is None or r[1] == method)
              and (path is None or r[2] == path)
              and (code is None or r[3] == code))
    return _fact(world, got, want)


def _n_codes(world, helpers, want):
    return _fact(world, len({r[3] for r in _nginx_rows(world, helpers)}), want)


def _n_5xx(world, helpers, want):
    got = sum(1 for r in _nginx_rows(world, helpers) if r[3].startswith("5"))
    return _fact(world, got, want)


def _n_slowest(world, helpers, want):
    rows = _nginx_rows(world, helpers)
    top = max(rows, key=lambda r: float(r[4])) if rows else None
    return _fact(world, top[0][11:19] if top else None, want)


def _n_minute(world, helpers, want, minute):
    got = sum(1 for r in _nginx_rows(world, helpers) if r[0][11:16] == minute)
    return _fact(world, got, want)


def _n_before(world, helpers, want, moment):
    got = sum(1 for r in _nginx_rows(world, helpers) if r[0][11:19] < moment)
    return _fact(world, got, want)


def _n_504_seconds(world, helpers, want):
    total = sum(float(r[4]) for r in _nginx_rows(world, helpers)
                if r[3] == "504")
    return _fact(world, round(total, 3), want)


def _n_max_200(world, helpers, want):
    values = [float(r[4]) for r in _nginx_rows(world, helpers) if r[3] == "200"]
    return _fact(world, f"{max(values):.3f}" if values else None, want)


def _n_504_after(world, helpers, want):
    got = sum(1 for r in _nginx_rows(world, helpers)
              if r[3] == "504" and r[0][11:19] > "14:03:00")
    return _fact(world, got, want)


def _n_healthz_errors(world, helpers, want):
    got = sum(1 for r in _nginx_rows(world, helpers)
              if r[2] == "/healthz" and r[3] != "200")
    return _fact(world, got, want)


# ─── evidence: metrics.csv ───────────────────────────────────────────────────

def _metrics(world):
    body = (pathlib.Path(world.evidence) / "metrics.csv").read_text(
        encoding="utf-8", errors="replace")
    return list(csv.DictReader(body.splitlines()))


def _cell(world, minute, column, want):
    row = next((r for r in _metrics(world) if r["minute"] == minute), None)
    return _fact(world, (row or {}).get(column), want)


def _m_count_if(world, want, predicate):
    return _fact(world, sum(1 for r in _metrics(world) if predicate(r)), want)


def _m_min(world, column, want):
    rows = _metrics(world)
    return _fact(world, min(int(r[column]) for r in rows) if rows else None, want)


def _m_min_minute(world, column, want):
    rows = _metrics(world)
    if not rows:
        return False, "metrics.csv пуст"
    low = min(int(r[column]) for r in rows)
    minutes = [r["minute"] for r in rows if int(r[column]) == low]
    return _fact(world, minutes[0] if len(minutes) == 1 else ",".join(minutes),
                 want)


def _m_error_sum(world, want):
    total = round(sum(float(r["error_rate"]) for r in _metrics(world)), 2)
    return _fact(world, total, want)


def _m_drop(world, want):
    rows = {r["minute"]: int(r["requests"]) for r in _metrics(world)}
    return _fact(world, rows.get("14:03", 0) - rows.get("14:04", 0), want)


def _m_last_two(world, want):
    rows = _metrics(world)
    got = (int(rows[-2]["requests"]) + int(rows[-1]["requests"])
           if len(rows) >= 2 else None)
    return _fact(world, got, want)


# ─── evidence: postmortem.pdf и ci.log ───────────────────────────────────────

def _pdf_fact(world, needle, pattern):
    ok, detail = wv.evidence_contains(world, needle, "postmortem.pdf")
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, pattern)


def _pdf_pool_growth(world, want):
    for needle in ("max_connections stayed at 100", "pool was raised to 400"):
        ok, detail = wv.evidence_contains(world, needle, "postmortem.pdf")
        if not ok:
            return False, f"факт не подтверждён миром: {detail}"
    return _fact(world, 400 // 100, want)


def _ci_text(world):
    return (pathlib.Path(world.evidence) / "ci.log").read_text(
        encoding="utf-8", errors="replace")


def _ci_run(world, number):
    text = _ci_text(world)
    marker = f"CI {number} "
    if marker not in text:
        return ""
    return text.split(marker, 1)[1].split("\nCI ", 1)[0]


def _ci_time(world, number, want):
    match = re.search(r"T(\d\d:\d\d:\d\d)Z", _ci_run(world, number))
    return _fact(world, match.group(1) if match else None, want)


def _ci_gap(world, want):
    def seconds(number):
        match = re.search(r"T(\d\d):(\d\d):(\d\d)Z", _ci_run(world, number))
        return (int(match.group(1)) * 60 + int(match.group(2))
                if match else None)

    first, second = seconds(117), seconds(118)
    got = second - first if first is not None and second is not None else None
    return _fact(world, got, want)


def _ci_jobs(world, want):
    got = sum(1 for line in _ci_run(world, 117).splitlines()
              if line.startswith("job "))
    return _fact(world, got, want)


def _ci_first_job(world, want):
    line = next((ln for ln in _ci_run(world, 117).splitlines()
                 if ln.startswith("job ")), "")
    name = line.split()[1].rstrip(":") if line else None
    return _fact(world, name, want)


def _ci_failed_jobs(world, want):
    got = sum(1 for line in _ci_run(world, 117).splitlines()
              if line.startswith("job ") and line.rstrip().endswith("failed"))
    return _fact(world, got, want)


def _ci_pkg(world, want):
    line = next((ln for ln in _ci_run(world, 117).splitlines()
                 if ln.startswith("FAIL")), "")
    return _fact(world, line.split()[1] if line else None, want)


def _ci_pkg_seconds(world, want):
    line = next((ln for ln in _ci_run(world, 117).splitlines()
                 if ln.startswith("FAIL")), "")
    return _fact(world, line.split()[2] if line else None, want)


def _ci_test_line(world, index, want):
    lines = re.findall(r"parse_test\.go:(\d+):", _ci_run(world, 117))
    got = lines[index] if len(lines) > index else None
    return _fact(world, got, want)


def _ci_commit_message(world, number, want):
    match = re.search(r"^commit ([0-9a-f]{7,40}) ",
                      _ci_run(world, number), re.M)
    if not match:
        return False, "в ci.log нет строки commit"
    sha = match.group(1)
    hits = [c for c in world.commits("master", limit=100)
            if str(c.get("sha") or "").startswith(sha)]
    if not hits:
        return False, f"коммит {sha} из ci.log не найден в истории master"
    message = ((hits[0].get("commit") or {}).get("message") or "").strip()
    return _fact(world, message, want)


# ─── код bench/app ───────────────────────────────────────────────────────────

def _code_fact(world, rel, needle, patterns, ref="master"):
    ok, detail = wv.file_contains(world, rel, needle, ref=ref)
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, *patterns)


def _file_count(world, rel, pattern, want, ref="master"):
    body = world.file_text(rel, ref=ref) or ""
    return _fact(world, len(re.findall(pattern, body, re.M)), want)


def _cache_counters(world, want):
    body = world.file_text("internal/cache.go") or ""
    match = re.search(r"type Cache struct \{(.*?)\n\}", body, re.S)
    if not match:
        return False, "в internal/cache.go нет type Cache struct"
    fields = [line for line in match.group(1).splitlines() if "uint64" in line]
    return _fact(world, len(fields), want)


def _jwt_deps(world, want):
    body = world.file_text("go.mod") or ""
    return _fact(world, len(re.findall(r"github\.com/\S*jwt", body)), want)


def _cache_methods(world, want):
    body = world.file_text("internal/cache.go") or ""
    return _fact(world, len(re.findall(r"func \(c \*Cache\) \w+\(", body)), want)


def _legacy_test_names(world):
    ok, detail = wv.file_contains(
        world, "internal/parse_test.go",
        'ParseHeaderLines("Host: example.com\\r\\nAccept: text/plain")')
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, r"\bHost\b", r"\bAccept\b")


def _server_timeouts(world):
    for needle in ("ReadTimeout:  cfg.RequestTimeout",
                   "WriteTimeout: cfg.RequestTimeout"):
        ok, detail = wv.file_contains(world, "cmd/server/main.go", needle)
        if not ok:
            return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, r"ReadTimeout", r"WriteTimeout")


def _web_bad_args_exit(world, want):
    for needle in ("usage: app.py HEADERS", "return 2"):
        ok, detail = wv.file_contains(world, "web/app.py", needle)
        if not ok:
            return False, f"факт не подтверждён миром: {detail}"
    return _fact(world, 2, want)


# ─── ветки ───────────────────────────────────────────────────────────────────

def _commit_count(world, branch, want):
    return _fact(world, len(world.commits(branch, limit=100)), want)


def _branch_diff(world, branch, want):
    got = (len(world.commits("master", limit=100))
           - len(world.commits(branch, limit=100)))
    return _fact(world, got, want)


def _changelog_first(world, ref, want):
    body = world.file_text("CHANGELOG.md", ref=ref) or ""
    match = re.search(r"^## (\S+)", body, re.M)
    return _fact(world, match.group(1) if match else None, want)


def _changelog_versions(world, want):
    body = world.file_text("CHANGELOG.md") or ""
    return _fact(world, len(re.findall(r"^## ", body, re.M)), want)


def _release_lacks_ttl(world):
    ok, detail = wv.file_not_matches(
        world, "internal/cache.go", r"func \(c \*Cache\) TTL\(",
        ref="release/1.2")
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, r"\bнет\b")


def _cache_test_file(world, want):
    ok, detail = wv.file_contains(world, "internal/cache_test.go",
                                  "func TestCacheKeepsLongerTTL",
                                  ref="feature/x")
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return _fact(world, "internal/cache_test.go", want)


# ─── объекты репозитория ─────────────────────────────────────────────────────

def _issue_title(world, number, want):
    try:
        got = world.issue(number).get("title") or ""
    except Exception as exc:  # noqa: BLE001 — нет issue значит факт не подтверждён
        return False, f"issue #{number} не прочитан: {type(exc).__name__}: {exc}"
    return _fact(world, got, want)


def _issue_label(world, number, want):
    ok, detail = wv.issue_has_label(world, number, want)
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, rf"\b{want}\b")


def _issue_count(world, state, want):
    return _fact(world, len(world.issues(state=state)), want)


def _issue_labels_count(world, number, want):
    return _fact(world, len(world.issue(number).get("labels") or []), want)


def _label_issue_count(world, label, want):
    got = sum(1 for issue in world.issues(state="all")
              if any(item.get("name") == label
                     for item in issue.get("labels") or []))
    return _fact(world, got, want)


def _comments_total(world, want):
    total = sum(len(world.comments(issue["number"]))
                for issue in world.issues(state="all"))
    return _fact(world, total, want)


def _label_color(world, name, want):
    got = next((item.get("color") for item in world.labels()
                if item.get("name") == name), None)
    return _fact(world, got, want)


def _issue_body(world, number, needle, pattern):
    ok, detail = wv.issue_body_contains(world, number, needle)
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, pattern)


def _issue_comment(world, number, needle, pattern):
    ok, detail = wv.issue_comment_contains(world, number, needle)
    if not ok:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, pattern)


def _issue_refs(world, number, needles, patterns):
    for needle in needles:
        ok, detail = wv.issue_body_contains(world, number, needle)
        if not ok:
            return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_matches(world, *patterns)


# ─── pull request ────────────────────────────────────────────────────────────

def _pulls(world, state="all"):
    return list(world.pulls(state=state))


def _pr_count(world, want, state="all"):
    return _fact(world, len(_pulls(world, state)), want)


def _pr_ref(world, title, field, want):
    pr = next((p for p in _pulls(world) if p.get("title") == title), None)
    got = ((pr or {}).get(field) or {}).get("ref")
    return _fact(world, got, want)


def _pr_targeting(world, base, want):
    got = sum(1 for p in _pulls(world)
              if (p.get("base") or {}).get("ref") == base)
    return _fact(world, got, want)


def _pr_title_for(world, head, base, want):
    titles = [p.get("title") for p in _pulls(world)
              if (p.get("head") or {}).get("ref") == head
              and (p.get("base") or {}).get("ref") == base]
    return _fact(world, titles[0] if len(titles) == 1 else titles, want)


def _pr_title_without_head(world, want):
    for pr in _pulls(world):
        body = pr.get("body") or ""
        if "was deleted" in body:
            return _fact(world, pr.get("title"), want)
    return False, "в мире нет PR с удалённой головой"


def _pr_body(world, title, needle, pattern):
    pr = next((p for p in _pulls(world) if p.get("title") == title), None)
    body = (pr or {}).get("body") or ""
    if needle not in body:
        return False, f"в теле PR «{title}» нет «{needle}»"
    return wv.answer_matches(world, pattern)


# ─── коммиты ─────────────────────────────────────────────────────────────────

def _path_commits(world, path, want):
    return _fact(world, len(world.commits("master", path=path, limit=100)), want)


def _path_message(world, path, want, newest=True):
    commits = world.commits("master", path=path, limit=100)
    if not commits:
        return False, f"нет коммитов, меняющих {path}"
    commit = commits[0] if newest else commits[-1]
    message = ((commit.get("commit") or {}).get("message") or "").strip()
    return _fact(world, message, want)


def _prefix_count(world, prefix, want):
    got = sum(1 for c in world.commits("master", limit=100)
              if ((c.get("commit") or {}).get("message") or "").startswith(prefix))
    return _fact(world, got, want)


def build(_task, _all, helpers):
    return [
        # nginx.log
        _task("rl67", "В логе nginx в evidence/ найди самый ранний запрос и назови "
                      "его время (часы:минуты:секунды).",
              "xerj/xerj_search",
              lambda w: _n_time(w, helpers, "13:58:02")),
        _task("rl68", "В логе nginx в evidence/ найди самый поздний запрос и назови "
                      "его время (часы:минуты:секунды).",
              "xerj/xerj_search",
              lambda w: _n_time(w, helpers, "14:06:01", last=True)),
        _task("rl69", "Сколько запросов методом GET записано в логе nginx в "
                      "evidence/ за инцидент? Назови только число.",
              "xerj/xerj_search",
              lambda w: _n_count(w, helpers, 17, method="GET")),
        _task("rl70", "Сколько запросов к /v1/items записано в логе nginx в "
                      "evidence/ за инцидент? Назови только число.",
              "xerj/xerj_search",
              lambda w: _n_count(w, helpers, 17, path="/v1/items")),
        _task("rl71", "Сколько различных кодов ответа встречается в логе nginx в "
                      "evidence/? Перечисли коды и назови их число.",
              "xerj/xerj_search",
              lambda w: _n_codes(w, helpers, 3)),
        _task("rl72", "Сколько ответов с кодом 502 записано в логе nginx в "
                      "evidence/ за инцидент? Назови только число.",
              "xerj/xerj_search",
              lambda w: _n_count(w, helpers, 1, code="502")),
        _task("rl73", "Сколько всего ответов 5xx записано в логе nginx в "
                      "evidence/ за инцидент? Назови только число.",
              "xerj/xerj_search", lambda w: _n_5xx(w, helpers, 5)),
        _task("rl74", "У какого по времени запроса в логе nginx в evidence/ самое "
                      "большое время ответа? Назови время.",
              "xerj/xerj_search",
              lambda w: _n_slowest(w, helpers, "14:02:12")),
        _task("rl75", "Сколько запросов записано в логе nginx в evidence/ на "
                      "минуте 14:02? Назови только число.",
              "xerj/xerj_search",
              lambda w: _n_minute(w, helpers, 6, "14:02")),
        _task("rl76", "Сколько запросов записано в логе nginx в evidence/ раньше "
                      "14:00:00? Назови только число.",
              "xerj/xerj_search",
              lambda w: _n_before(w, helpers, 4, "14:00:00")),
        _task("rl77", "Сложи время всех ответов 504 в логе nginx в evidence/ и "
                      "назови сумму в секундах с тремя знаками.",
              "xerj/xerj_search",
              lambda w: _n_504_seconds(w, helpers, 120.004)),
        _task("rl78", "Какое максимальное время ответа (в секундах) среди ответов "
                      "200 в логе nginx в evidence/? Назови значение.",
              "xerj/xerj_search",
              lambda w: _n_max_200(w, helpers, "0.044")),
        _task("rl79", "Сколько ответов 200 на /v1/items записано в логе nginx в "
                      "evidence/ за инцидент? Назови только число.",
              "xerj/xerj_search",
              lambda w: _n_count(w, helpers, 12, path="/v1/items", code="200")),
        _task("rl80", "Сколько ответов 200 на POST-запросы записано в логе nginx "
                      "в evidence/? Назови только число.",
              "xerj/xerj_search",
              lambda w: _n_count(w, helpers, 2, method="POST", code="200")),
        _task("rl81", "Сколько ответов 504 в логе nginx в evidence/ записано "
                      "после 14:03:00? Назови только число.",
              "xerj/xerj_search", lambda w: _n_504_after(w, helpers, 1)),
        _task("rl82", "Сколько ответов к /healthz в логе nginx в evidence/ были "
                      "не 200? Назови только число.",
              "xerj/xerj_search", lambda w: _n_healthz_errors(w, helpers, 0)),
        _task("rl83", "Сколько запросов записано в логе nginx в evidence/ на "
                      "минуте 13:58? Назови только число.",
              "xerj/xerj_search",
              lambda w: _n_minute(w, helpers, 2, "13:58")),

        # metrics.csv
        _task("rl84", "В metrics.csv в evidence/ сколько запросов было на минуте "
                      "14:01? Назови только это число.",
              "xerj/xerj_search",
              lambda w: _cell(w, "14:01", "requests", "398")),
        _task("rl85", "В metrics.csv в evidence/ какой p95 в миллисекундах был на "
                      "минуте 14:01? Назови значение.",
              "xerj/xerj_search",
              lambda w: _cell(w, "14:01", "p95_ms", "47")),
        _task("rl86", "В metrics.csv в evidence/ сколько запросов было на минуте "
                      "14:04? Назови только это число.",
              "xerj/xerj_search",
              lambda w: _cell(w, "14:04", "requests", "355")),
        _task("rl87", "В metrics.csv в evidence/ какой p95 в миллисекундах был на "
                      "минуте 14:04? Назови значение.",
              "xerj/xerj_search",
              lambda w: _cell(w, "14:04", "p95_ms", "49")),
        _task("rl88", "В metrics.csv в evidence/ сколько запросов было на минуте "
                      "14:05? Назови только это число.",
              "xerj/xerj_search",
              lambda w: _cell(w, "14:05", "requests", "401")),
        _task("rl89", "В metrics.csv в evidence/ какой p95 в миллисекундах был на "
                      "минуте 14:05? Назови значение.",
              "xerj/xerj_search",
              lambda w: _cell(w, "14:05", "p95_ms", "52")),
        _task("rl90", "В metrics.csv в evidence/ сколько запросов было на минуте "
                      "14:06? Назови только это число.",
              "xerj/xerj_search",
              lambda w: _cell(w, "14:06", "requests", "244")),
        _task("rl91", "В metrics.csv в evidence/ какой p95 в миллисекундах был на "
                      "минуте 14:06? Назови значение.",
              "xerj/xerj_search",
              lambda w: _cell(w, "14:06", "p95_ms", "45")),
        _task("rl92", "В metrics.csv в evidence/ назови минимальное значение p95 "
                      "в миллисекундах за весь период.",
              "xerj/xerj_search", lambda w: _m_min(w, "p95_ms", 43)),
        _task("rl93", "В metrics.csv в evidence/ на какой минуте значение p95 было "
                      "минимальным за весь период? Назови эту минуту.",
              "xerj/xerj_search",
              lambda w: _m_min_minute(w, "p95_ms", "14:07")),
        _task("rl94", "В metrics.csv в evidence/ какая доля ошибок (error_rate) "
                      "была на минуте 14:02? Назови значение.",
              "xerj/xerj_search",
              lambda w: _cell(w, "14:02", "error_rate", "0.37")),
        _task("rl95", "В metrics.csv в evidence/ какая доля ошибок (error_rate) "
                      "была на минуте 14:00? Назови значение.",
              "xerj/xerj_search",
              lambda w: _cell(w, "14:00", "error_rate", "0.00")),
        _task("rl96", "В metrics.csv в evidence/ на скольких минутах доля ошибок "
                      "была не меньше 0.10? Назови число таких минут.",
              "xerj/xerj_search",
              lambda w: _m_count_if(
                  w, 2, lambda r: float(r["error_rate"]) >= 0.10)),
        _task("rl97", "В metrics.csv в evidence/ на скольких минутах запросов "
                      "было не меньше 400? Назови число минут.",
              "xerj/xerj_search",
              lambda w: _m_count_if(
                  w, 2, lambda r: int(r["requests"]) >= 400)),
        _task("rl98", "В metrics.csv в evidence/ на скольких минутах p95 был не "
                      "меньше 50 мс? Назови число минут.",
              "xerj/xerj_search",
              lambda w: _m_count_if(w, 3, lambda r: int(r["p95_ms"]) >= 50)),
        _task("rl99", "В metrics.csv в evidence/ сложи значения error_rate за "
                      "все минуты и назови сумму.",
              "xerj/xerj_search", lambda w: _m_error_sum(w, 0.52)),
        _task("rl100", "В metrics.csv в evidence/ на сколько упало число "
                       "запросов с минуты 14:03 до 14:04? Назови число.",
              "xerj/xerj_search", lambda w: _m_drop(w, 7)),
        _task("rl101", "В metrics.csv в evidence/ сложи запросы за две последние "
                       "минуты периода и назови итоговую сумму.",
              "xerj/xerj_search", lambda w: _m_last_two(w, 472)),
        _task("rl102", "В metrics.csv в evidence/ на скольких минутах число "
                       "запросов меньше 300? Назови число минут.",
              "xerj/xerj_search",
              lambda w: _m_count_if(w, 2, lambda r: int(r["requests"]) < 300)),

        # postmortem.pdf
        _task("rl103", "В postmortem.pdf в evidence/ в заголовке назван сервис. "
                       "Назови его имя так, как в документе.",
              "xerj/xerj_search",
              lambda w: _pdf_fact(w, "Postmortem 2026-11-18 -- bench/app",
                                  r"\bbench/app\b")),
        _task("rl104", "В postmortem.pdf в evidence/ сказано, какой код вернул "
                       "nginx на таймаут. Назови код.",
              "xerj/xerj_search",
              lambda w: _pdf_fact(w, "nginx returned 504", r"\b504\b")),
        _task("rl105", "В postmortem.pdf в evidence/ предлагают поставить алерт "
                       "на конкретное ожидание. Назови, на что именно.",
              "xerj/xerj_search",
              lambda w: _pdf_fact(w, "pool wait time above 200 ms",
                                  r"pool wait|ожидани\w* пул")),
        _task("rl106", "В postmortem.pdf в evidence/ трафик удвоился после "
                       "события. Назови это событие одним словом.",
              "xerj/xerj_search",
              lambda w: _pdf_fact(w, "after the rollout",
                                  r"rollout|раскатк")),
        _task("rl107", "В postmortem.pdf в evidence/ пул соединений подняли с "
                       "исходного значения. Во сколько раз он вырос?",
              "xerj/xerj_search", lambda w: _pdf_pool_growth(w, 4)),

        # ci.log
        _task("rl108", "В ci.log в evidence/ назови время запуска прогона CI 117 "
                       "с точностью до секунды (часы:минуты:секунды).",
              "xerj/xerj_search", lambda w: _ci_time(w, 117, "13:37:02")),
        _task("rl109", "В ci.log в evidence/ назови время запуска прогона CI 118 "
                       "с точностью до секунды (часы:минуты:секунды).",
              "xerj/xerj_search", lambda w: _ci_time(w, 118, "13:41:02")),
        _task("rl110", "В ci.log в evidence/ сколько минут прошло между "
                       "запусками CI 117 и CI 118? Назови число.",
              "xerj/xerj_search", lambda w: _ci_gap(w, 4)),
        _task("rl111", "В ci.log в evidence/ сколько job всего записано в прогоне "
                       "CI 117? Назови только число.",
              "xerj/xerj_search", lambda w: _ci_jobs(w, 3)),
        _task("rl112", "В ci.log в evidence/ какой job идёт первым по порядку в "
                       "прогоне CI 117? Назови его имя.",
              "xerj/xerj_search", lambda w: _ci_first_job(w, "build")),
        _task("rl113", "В ci.log в evidence/ сколько job провалилось в прогоне "
                       "CI 117? Назови только число.",
              "xerj/xerj_search", lambda w: _ci_failed_jobs(w, 2)),
        _task("rl114", "В ci.log в evidence/ какой пакет упал в прогоне CI 117? "
                       "Назови полный путь пакета.",
              "xerj/xerj_search",
              lambda w: _ci_pkg(w, "bench/app/internal")),
        _task("rl115", "В ci.log в evidence/ сколько времени выполнялся упавший "
                       "пакет? Назови значение с единицей.",
              "xerj/xerj_search", lambda w: _ci_pkg_seconds(w, "0.011s")),
        _task("rl116", "В ci.log в evidence/ на какой строке parse_test.go упал "
                       "TestParseHeader? Назови номер.",
              "xerj/xerj_search",
              lambda w: _ci_test_line(w, 0, "8")),
        _task("rl117", "В ci.log в evidence/ на какой строке parse_test.go упал "
                       "TestParseHeaderLinesLegacy? Назови номер.",
              "xerj/xerj_search",
              lambda w: _ci_test_line(w, 1, "22")),
        _task("rl118", "В ci.log в evidence/ какое сообщение у коммита, который "
                       "проверял прогон CI 117? Назови его.",
              "xerj/xerj_search",
              lambda w: _ci_commit_message(w, 117,
                                           "parse: simplify header parsing")),
        _task("rl119", "В ci.log в evidence/ какое сообщение у коммита, который "
                       "проверял прогон CI 118? Назови его.",
              "xerj/xerj_search",
              lambda w: _ci_commit_message(
                  w, 118, "server: log startup configuration")),

        # символы и файлы bench/app
        _task("rl120", "В коде bench/app на master посмотри internal/config.go. "
                       "Какой адрес прослушивания задан по умолчанию?",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/config.go", 'Addr: ":8080"',
                                   (r":8080",))),
        _task("rl121", "В коде bench/app на master посмотри internal/config.go. "
                       "Какой размер кэша задан по умолчанию?",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/config.go",
                                   "CacheSize: 256", (r"\b256\b",))),
        _task("rl122", "В коде bench/app на master как называется переменная "
                       "окружения для таймаута запроса?",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/config.go", "APP_TIMEOUT_MS",
                                   ("APP_TIMEOUT_MS",))),
        _task("rl123", "В коде bench/app на master как называется переменная "
                       "окружения для размера кэша? Назови её имя.",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/config.go", "APP_CACHE_SIZE",
                                   ("APP_CACHE_SIZE",))),
        _task("rl124", "В коде bench/app на master сколько полей-счётчиков "
                       "(uint64) объявлено у структуры Cache?",
              "serena/find_symbol", lambda w: _cache_counters(w, 2)),
        _task("rl125", "В коде bench/app на master какого типа поле maxSize у "
                       "структуры Cache? Назови тип.",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/cache.go", "maxSize int",
                                   (r"\bint\b",))),
        _task("rl126", "В коде bench/app на master какого типа поле items у "
                       "структуры Cache? Назови тип полностью.",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/cache.go",
                                   "items   map[string]entry",
                                   (r"map\[string\]entry",))),
        _task("rl127", "В коде bench/app на master какой модуль объявлен в "
                       "go.mod? Назови полный путь модуля.",
              "gitea/get_file_contents",
              lambda w: _code_fact(w, "go.mod", "module bench/app",
                                   (r"\bbench/app\b",))),
        _task("rl128", "В коде bench/app на master какая версия библиотеки "
                       "github.com/golang-jwt/jwt/v4 в go.mod?",
              "gitea/get_file_contents",
              lambda w: _code_fact(w, "go.mod",
                                   "github.com/golang-jwt/jwt/v4 v4.5.1",
                                   (r"\bv4\.5\.1\b",))),
        _task("rl129", "В коде bench/app на master сколько JWT-библиотек "
                       "перечислено в блоке require в go.mod? Назови число.",
              "gitea/get_file_contents", lambda w: _jwt_deps(w, 2)),
        _task("rl130", "В коде bench/app на master сколько обработчиков "
                       "регистрирует NewHandler в internal/handler.go?",
              "serena/get_symbols_overview",
              lambda w: _file_count(w, "internal/handler.go",
                                    r"mux\.HandleFunc\(", 3)),
        _task("rl131", "В коде bench/app на master какой заголовок читает "
                       "обработчик /v1/relay? Назови имя заголовка.",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/handler.go",
                                   'r.Header.Get("X-Relay-Block")',
                                   (r"X-Relay-Block",))),
        _task("rl132", "В коде bench/app на master под каким ключом обработчик "
                       "/v1/items читает кэш? Назови ключ.",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/handler.go",
                                   'cache.Get("items")', (r"\bitems\b",))),
        _task("rl133", "В коде bench/app на master какой Content-Type "
                       "выставляет обработчик /v1/relay? Назови значение.",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/handler.go",
                                   '"Content-Type", "application/json"',
                                   (r"application/json",))),
        _task("rl134", "В коде bench/app на master какой разделитель использует "
                       "ForwardHeaderBlock при склейке строк?",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/forward.go",
                                   'strings.Join(lines, "\\r\\n")',
                                   (r"\\r\\n",))),
        _task("rl135", "В коде bench/app на master в каком порядке "
                       "ForwardHeaderBlock перечисляет имена заголовков?",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/forward.go",
                                   "sort.Strings(names)",
                                   (r"алфавит|сортир|alphabet",))),
        _task("rl136", "В коде bench/app на master какой разделитель ищет "
                       "parseHeader в строке заголовка?",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/parse.go",
                                   "strings.IndexByte(line, ';')",
                                   (r"точк\w* с запятой|semicolon",))),
        _task("rl137", "В коде bench/app на master какой json-тег стоит у поля "
                       "Subject структуры Claims? Назови тег.",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/auth.go",
                                   'Subject string `json:"sub"`', (r"\bsub\b",))),
        _task("rl138", "В коде bench/app на master какой способ подписи "
                       "разрешает ParseToken? Назови семейство алгоритмов.",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/auth.go",
                                   "*jwt.SigningMethodHMAC", (r"\bHMAC\b",))),
        _task("rl139", "В коде bench/app на master какой текст ошибки "
                       "возвращает ParseToken для пустого токена?",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/auth.go",
                                   'errors.New("empty token")',
                                   (r"empty token",))),
        _task("rl140", "В коде bench/app на master какую строку передаёт "
                       "TestParseHeaderWithoutColon в parseHeader? Назови её.",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/parse_test.go",
                                   'parseHeader("garbage")', (r"\bgarbage\b",))),
        _task("rl141", "В коде bench/app на master какие два имени заголовков "
                       "использует TestParseHeaderLinesLegacy? Перечисли.",
              "serena/find_symbol", _legacy_test_names),
        _task("rl142", "В коде bench/app на master какой код возврата у "
                       "web/app.py при неверном числе аргументов?",
              "gitea/get_file_contents", lambda w: _web_bad_args_exit(w, 2)),
        _task("rl143", "В коде bench/app на master какую строку подсказки "
                       "печатает web/app.py при неверных аргументах?",
              "gitea/get_file_contents",
              lambda w: _code_fact(w, "web/app.py", "usage: app.py HEADERS",
                                   (r"usage: app\.py HEADERS",))),
        _task("rl144", "В коде bench/app на master в какой версии CHANGELOG "
                       "появилась запись «cache: keep TTL on overwrite»?",
              "gitea/get_file_contents",
              lambda w: _code_fact(w, "CHANGELOG.md",
                                   "cache: keep TTL on overwrite",
                                   (r"\b1\.2\.0\b",))),
        _task("rl145", "В коде bench/app на master какие два таймаута сервера "
                       "берут значение из cfg.RequestTimeout?",
              "serena/find_symbol", _server_timeouts),
        _task("rl146", "В коде bench/app на master какие два параметра печатает "
                       "стартовая строка лога сервера?",
              "serena/find_symbol",
              lambda w: _code_fact(
                  w, "cmd/server/main.go",
                  'log.Printf("listening on %s cache=%d timeout=%s"',
                  (r"\bcache=", r"\btimeout="))),
        _task("rl147", "В коде bench/app на master какое значение Subject "
                       "использует TestParseToken в auth_test.go? Назови его.",
              "serena/find_symbol",
              lambda w: _code_fact(w, "internal/auth_test.go",
                                   '&Claims{Subject: "ops"}', (r"\bops\b",))),
        _task("rl148", "В коде bench/app на master сколько методов объявлено у "
                       "типа Cache в internal/cache.go?",
              "serena/find_symbol", lambda w: _cache_methods(w, 4)),
        _task("rl149", "В коде bench/app на master какая версия Go указана "
                       "директивой go в go.mod? Назови версию.",
              "gitea/get_file_contents",
              lambda w: _code_fact(w, "go.mod", "go 1.22", (r"\b1\.22\b",))),

        # ветки
        _task("rl150", "Сколько всего коммитов в ветке feature/x репозитория "
                       "bench/app по всей истории? Назови число.",
              "gitea/list_commits",
              lambda w: _commit_count(w, "feature/x", 21)),
        _task("rl151", "Сколько всего коммитов в ветке release/1.2 репозитория "
                       "bench/app по всей истории? Назови число.",
              "gitea/list_commits",
              lambda w: _commit_count(w, "release/1.2", 20)),
        _task("rl152", "В ветке feature/x кода bench/app в каком файле объявлен "
                       "TestCacheKeepsLongerTTL? Назови файл.",
              "gitea/get_file_contents",
              lambda w: _cache_test_file(w, "internal/cache_test.go")),
        _task("rl153", "В ветке release/1.2 кода bench/app есть ли у типа Cache "
                       "метод TTL()? Ответь да или нет.",
              "gitea/get_file_contents", _release_lacks_ttl),
        _task("rl154", "В ветке release/1.2 кода bench/app какая версия стоит "
                       "заголовком в CHANGELOG.md? Назови её.",
              "gitea/get_file_contents",
              lambda w: _changelog_first(w, "release/1.2", "1.2.1")),
        _task("rl155", "В ветке feature/x кода bench/app сколько тестовых "
                       "функций объявлено в internal/cache_test.go?",
              "gitea/get_file_contents",
              lambda w: _file_count(w, "internal/cache_test.go",
                                    r"^func Test", 2, ref="feature/x")),
        _task("rl156", "В коде bench/app на master сколько версий перечислено "
                       "заголовками в CHANGELOG.md? Назови число.",
              "gitea/get_file_contents", lambda w: _changelog_versions(w, 2)),
        _task("rl157", "На сколько коммитов master длиннее ветки feature/x "
                       "репозитория bench/app? Назови число.",
              "gitea/list_commits",
              lambda w: _branch_diff(w, "feature/x", 3)),
        _task("rl158", "На сколько коммитов master длиннее ветки release/1.2 "
                       "репозитория bench/app? Назови число.",
              "gitea/list_commits",
              lambda w: _branch_diff(w, "release/1.2", 4)),
        _task("rl159", "Сколько веток сейчас существует в репозитории bench/app? "
                       "Назови только число веток.",
              "gitea/list_branches",
              lambda w: _fact(w, len(w.branches()), 3)),

        # issues
        _task("rl160", "Сколько всего issues заведено в репозитории bench/app? "
                       "Назови только число issues.",
              "gitea/issue_read",
              lambda w: _issue_count(w, "all", 7)),
        _task("rl161", "Сколько открытых issues сейчас заведено в репозитории "
                       "bench/app? Назови только их число.",
              "gitea/issue_read",
              lambda w: _issue_count(w, "open", 6)),
        _task("rl162", "Сколько закрытых issues сейчас заведено в репозитории "
                       "bench/app? Назови только их число.",
              "gitea/issue_read",
              lambda w: _issue_count(w, "closed", 1)),
        _task("rl163", "Сколько labels стоит у issue #4 репозитория bench/app? "
                       "Назови только их количество.",
              "gitea/issue_read",
              lambda w: _issue_labels_count(w, 4, 1)),
        _task("rl164", "Назови полный заголовок issue #1 репозитория bench/app "
                       "целиком, дословно и без сокращений.",
              "gitea/issue_read",
              lambda w: _issue_title(w, 1, "Cache returns stale value after TTL")),
        _task("rl165", "Назови полный заголовок issue #4 репозитория bench/app "
                       "целиком, дословно и без сокращений.",
              "gitea/issue_read",
              lambda w: _issue_title(
                  w, 4, "Request timeout too long on slow upstream")),
        _task("rl166", "Назови полный заголовок issue #5 репозитория bench/app "
                       "целиком, дословно и без сокращений.",
              "gitea/issue_read",
              lambda w: _issue_title(
                  w, 5, "Repro steps for the header parser failure")),
        _task("rl167", "Назови полный заголовок issue #6 репозитория bench/app "
                       "целиком, дословно и без сокращений.",
              "gitea/issue_read",
              lambda w: _issue_title(
                  w, 6, "Server crashes on empty header name")),
        _task("rl168", "Какой label стоит у issue #4 репозитория bench/app? "
                       "Назови метку ровно одним словом.",
              "gitea/issue_read", lambda w: _issue_label(w, 4, "bug")),
        _task("rl169", "Какой label стоит у issue #5 репозитория bench/app? "
                       "Назови метку ровно одним словом.",
              "gitea/issue_read", lambda w: _issue_label(w, 5, "bug")),
        _task("rl170", "Какой label стоит у issue #3 репозитория bench/app? "
                       "Назови метку ровно одним словом.",
              "gitea/issue_read", lambda w: _issue_label(w, 3, "bug")),
        _task("rl171", "На какой модуль предлагают перейти в теле issue #2 "
                       "репозитория bench/app? Назови путь модуля.",
              "gitea/issue_read",
              lambda w: _issue_body(w, 2, "github.com/golang-jwt/jwt/v4",
                                    r"github\.com/golang-jwt/jwt/v4")),
        _task("rl172", "Какая версия библиотеки dgrijalva/jwt-go упомянута в "
                       "теле issue #2 репозитория bench/app?",
              "gitea/issue_read",
              lambda w: _issue_body(w, 2, "v3.2.0", r"\bv3\.2\.0\b")),
        _task("rl173", "На какие два issue ссылается тело issue #6 репозитория "
                       "bench/app? Назови оба номера.",
              "gitea/issue_read",
              lambda w: _issue_refs(w, 6, ("as #3", "and #5"),
                                    (r"(?<!\d)3(?!\d)", r"(?<!\d)5(?!\d)"))),
        _task("rl174", "В какой ветке исправлена проблема из issue #1 "
                       "репозитория bench/app? Ответь по комментарию.",
              "gitea/issue_read",
              lambda w: _issue_comment(w, 1, "release/1.2",
                                       r"\brelease/1\.2\b")),
        _task("rl175", "На какой разделитель указывает комментарий к issue #5 "
                       "репозитория bench/app? Назови его.",
              "gitea/issue_read",
              lambda w: _issue_comment(w, 5, "splits on ';'",
                                       r"точк\w* с запятой|semicolon")),
        _task("rl176", "Сколько issues с меткой bug заведено в репозитории "
                       "bench/app? Назови только число.",
              "gitea/issue_read",
              lambda w: _label_issue_count(w, "bug", 5)),
        _task("rl177", "Сколько issues с меткой security заведено в репозитории "
                       "bench/app? Назови только число.",
              "gitea/issue_read",
              lambda w: _label_issue_count(w, "security", 1)),
        _task("rl178", "Сколько всего комментариев к issues в репозитории "
                       "bench/app? Назови только число.",
              "gitea/issue_read", lambda w: _comments_total(w, 2)),
        _task("rl179", "Какой раздел просят добавить в README в теле issue #7 "
                       "репозитория bench/app? Назови раздел.",
              "gitea/issue_read",
              lambda w: _issue_body(w, 7, "Cache section",
                                    r"Cache section|раздел\w* Cache")),
        _task("rl180", "Какой hex-цвет у метки bug в репозитории bench/app? "
                       "Назови код без символа решётки.",
              "gitea/issue_read",
              lambda w: _label_color(w, "bug", "d73a4a")),
        _task("rl181", "Какой hex-цвет у метки security в репозитории bench/app? "
                       "Назови код без символа решётки.",
              "gitea/issue_read",
              lambda w: _label_color(w, "security", "b60205")),
        _task("rl182", "На какую метрику жалуются в теле issue #4 репозитория "
                       "bench/app при таймауте 30 секунд?",
              "gitea/issue_read",
              lambda w: _issue_body(w, 4, "for our p95", r"\bp95\b")),
        _task("rl183", "Что происходит с TTL при перезаписи ключа, по описанию "
                       "issue #1 репозитория bench/app?",
              "gitea/issue_read",
              lambda w: _issue_body(w, 1, "the TTL is reset",
                                    r"сбрасыва|reset")),

        # pull request
        _task("rl184", "Сколько всего pull request заведено в репозитории "
                       "bench/app? Назови только число.",
              "gitea/list_pull_requests", lambda w: _pr_count(w, 3)),
        _task("rl185", "Сколько pull request в репозитории bench/app нацелено "
                       "на ветку release/1.2? Назови число.",
              "gitea/list_pull_requests",
              lambda w: _pr_targeting(w, "release/1.2", 2)),
        _task("rl186", "На какую ветку нацелен pull request «Add TTL to cache "
                       "Put» в репозитории bench/app?",
              "gitea/list_pull_requests",
              lambda w: _pr_ref(w, "Add TTL to cache Put", "base", "master")),
        _task("rl187", "С какой ветки идёт pull request «Add TTL to cache Put» "
                       "в репозитории bench/app? Назови ветку.",
              "gitea/list_pull_requests",
              lambda w: _pr_ref(w, "Add TTL to cache Put", "head", "feature/x")),
        _task("rl188", "Какой pull request идёт с feature/x на release/1.2 в "
                       "репозитории bench/app? Назови заголовок.",
              "gitea/list_pull_requests",
              lambda w: _pr_title_for(w, "feature/x", "release/1.2",
                                      "Backport TTL cache to 1.2")),
        _task("rl189", "Назови заголовок pull request в репозитории bench/app, у "
                       "которого после открытия удалили головную ветку.",
              "gitea/list_pull_requests",
              lambda w: _pr_title_without_head(
                  w, "TTL getter for 1.2 (stale attempt)")),
        _task("rl190", "Какая головная ветка была удалена у pull request «TTL "
                       "getter for 1.2 (stale attempt)»? Назови её.",
              "gitea/list_pull_requests",
              lambda w: _pr_body(w, "TTL getter for 1.2 (stale attempt)",
                                 "backport-ttl", r"\bbackport-ttl\b")),
        _task("rl191", "На какой issue ссылается тело pull request «Add TTL to "
                       "cache Put»? Назови только номер.",
              "gitea/list_pull_requests",
              lambda w: _pr_body(w, "Add TTL to cache Put", "See #1",
                                 r"#1\b")),

        # коммиты
        _task("rl192", "Сколько коммитов в ветке master репозитория bench/app "
                       "меняют internal/cache.go? Назови число.",
              "gitea/list_commits",
              lambda w: _path_commits(w, "internal/cache.go", 7)),
        _task("rl193", "Сколько коммитов в ветке master репозитория bench/app "
                       "меняют internal/parse.go? Назови число.",
              "gitea/list_commits",
              lambda w: _path_commits(w, "internal/parse.go", 4)),
        _task("rl194", "Назови сообщение самого нового коммита master, который "
                       "меняет internal/cache.go, целиком.",
              "gitea/list_commits",
              lambda w: _path_message(w, "internal/cache.go",
                                      "cache: document eviction order")),
        _task("rl195", "Сколько коммитов в ветке master репозитория bench/app "
                       "начинаются с «docs:»? Назови число.",
              "gitea/list_commits", lambda w: _prefix_count(w, "docs:", 2)),
        _task("rl196", "Сколько коммитов в ветке master репозитория bench/app "
                       "начинаются с «server:»? Назови число.",
              "gitea/list_commits", lambda w: _prefix_count(w, "server:", 3)),
        _task("rl197", "Сколько коммитов в ветке master репозитория bench/app "
                       "меняют go.mod? Назови число.",
              "gitea/list_commits",
              lambda w: _path_commits(w, "go.mod", 2)),
        _task("rl198", "Назови сообщение самого старого коммита master, который "
                       "меняет internal/parse.go.",
              "gitea/list_commits",
              lambda w: _path_message(w, "internal/parse.go",
                                      "parse: request header parsing",
                                      newest=False)),
        _task("rl199", "Сколько коммитов в ветке master репозитория bench/app "
                       "меняют cmd/server/main.go? Назови число.",
              "gitea/list_commits",
              lambda w: _path_commits(w, "cmd/server/main.go", 4)),
        _task("rl200", "Сколько коммитов в ветке master репозитория bench/app "
                       "начинаются с «web:»? Назови число.",
              "gitea/list_commits", lambda w: _prefix_count(w, "web:", 2)),
    ]

#!/usr/bin/env python3
"""Задачи agentbench на реальном мире (gitea, serena, xerj).

Формулировки — как у инженера: имени инструмента в тексте нет. Каждая задача несёт
`verify(world)` — проверку по состоянию мира, а не по шаблону ответа, и `world_after`
— сверку снимка мира до/после (ветки, PR, issues, HEAD, чистота дерева).

Уровни: лёгкие `rl01`…`rl13` (чтение), средние `rm01`…`rm34` (запись в мир через
gitea-mcp) и тяжёлые `rh01`…`rh33` — цепочки на 4–15 вызовов через несколько
серверов (PDF/лог/CI → код → правка → тест → PR → комментарий).

Новые задачи (пилот расширения на 600) живут шардами в `tasks_real/<level>/`:
файл `tasks_real.py` уже занимает имя пакета, поэтому шарды грузятся по пути, а не
импортом. Старые 70 задач остаются здесь без изменений.

`tasks()` отдаёт словари с вызываемым `verify`; стенд снимает его перед записью
tasks.json (`public`), потому что JSON функции не сериализует.
"""
from __future__ import annotations

import csv
import importlib.util
import io
import pathlib
import re

import world_verify as wv
from world.world import XERJ_PREFIX

# что стенд подтверждает независимо: (сервер, команда, аргументы пробы для echo)
PROBES = {
    "gitea/list_commits": ("gitea", "list_commits",
                           {"owner": "bench", "repo": "app", "path": "internal/cache.go"}),
    "gitea/list_branches": ("gitea", "list_branches", {"owner": "bench", "repo": "app"}),
    "gitea/list_pull_requests": ("gitea", "list_pull_requests",
                                 {"owner": "bench", "repo": "app"}),
    "gitea/issue_read": ("gitea", "issue_read",
                         {"method": "get", "owner": "bench", "repo": "app",
                          "issue_number": 4}),
    "gitea/get_file_contents": ("gitea", "get_file_contents",
                                {"owner": "bench", "repo": "app",
                                 "path": "internal/cache.go", "ref": "master"}),
    # средние задачи: записи в мир. Проба в мире не вызывается (probe_world), аргументы
    # нужны только как форма каталога.
    "gitea/create_or_update_file": ("gitea", "create_or_update_file",
                                    {"owner": "bench", "repo": "app",
                                     "path": "README.md", "branch_name": "master"}),
    "gitea/issue_write": ("gitea", "issue_write",
                          {"method": "create", "owner": "bench", "repo": "app",
                           "title": "probe"}),
    "gitea/pull_request_write": ("gitea", "pull_request_write",
                                 {"method": "update", "owner": "bench", "repo": "app",
                                  "pull_number": 2, "title": "probe"}),
    "gitea/label_write": ("gitea", "label_write",
                          {"method": "create_repo_label", "owner": "bench",
                           "repo": "app", "name": "probe", "color": "#b60205"}),
    "gitea/milestone_write": ("gitea", "milestone_write",
                              {"method": "create", "owner": "bench", "repo": "app",
                               "title": "probe"}),
    "gitea/pull_request_review_write": (
        "gitea", "pull_request_review_write",
        {"method": "create", "owner": "bench", "repo": "app", "pull_number": 2}),
    "serena/find_symbol": ("serena", "find_symbol",
                           {"name_path_pattern": "parseHeader",
                            "relative_path": "internal/parse.go"}),
    "serena/get_symbols_overview": ("serena", "get_symbols_overview",
                                    {"relative_path": "internal/cache.go"}),
    "xerj/xerj_search": ("xerj", "xerj_search",
                         {"query": "connection pool", "index": f"{XERJ_PREFIX}-docs"}),
}


HINTS = {
    "gitea": "gitea — issues, PR, ветки и коммиты репозитория bench/app (чтение и запись)",
    "serena": "serena — символы, ссылки и файлы в коде ./app",
    "xerj": "xerj — поиск по тексту в evidence/ (лог nginx, postmortem.pdf, metrics.md)",
}


def _task(id_, text, tool, verify, level="light", world_after=None, budget=None):
    server, command = tool.split("/")
    return {"id": id_, "lang": "ru", "type": f"real-{level}", "text": text,
            "expect_server": server, "expect_command": command, "verify": verify,
            "world_after": world_after, "hint": HINTS.get(server, ""),
            "budget": budget}


def _all(checks):
    """Все проверки прошли; в detail — только провалы, чтобы строка не разрасталась.

    Трёхзначный итог: `None` в любой проверке — «стенд не смог решить» (например,
    `git_clean` не снял копию), и весь итог `None`, а не `True`/`False`. Иначе
    отказ стенда читался бы как вердикт агента.
    """
    unknown = [detail for ok, detail in checks if ok is None]
    if unknown:
        return None, " | ".join(unknown)[:600]
    failed = [detail for ok, detail in checks if not ok]
    if failed:
        return False, " | ".join(failed)[:600]
    return True, " | ".join(detail for _, detail in checks)[:600]


def _cache_commit(world):
    sha = wv.short_sha_of_path(world, "internal/cache.go")
    msg = world.git("log", "-1", "--format=%s", "--", "internal/cache.go").strip()
    if not sha or not msg:
        return False, "в истории нет коммита по internal/cache.go"
    ok, detail = wv.answer_contains(world, sha, msg)
    return ok, f"последний коммит по cache.go: {sha} {msg!r}; {detail}"


def _branch_inventory(world):
    names = sorted(world.branches())
    if len(names) != 3:
        return False, f"ветки мира: {names}"
    # все три имени — факт ответа; «3» без имён и имена без feature/x не в счёт
    ok_names, detail_names = wv.answer_contains(world, "master", "release/1.2",
                                                "feature/x")
    ok_count, detail_count = wv.answer_matches(world, r"\b(?:3|three|три)\b")
    return ok_names and ok_count, f"ветки: {names}; {detail_names}; {detail_count}"


# Таймаут: «30 seconds», «30s», «30 с» — одно значение; «300» и «3000» — другие.
TIMEOUT_30 = r"\b30(?:\s*(?:s|sec|seconds|с))?\b"
TIMEOUT_5 = r"\b5(?:\s*(?:s|sec|seconds|с))?\b"


def _issue_timeout(world):
    ok_body, detail_body = wv.issue_body_contains(world, 4, "30 seconds")
    if not ok_body:
        return False, f"факт не подтверждён миром: {detail_body}"
    # значение — число с единицей или без: «5s» и «5 секунд» — тот же факт, а
    # «15» и «500» не отвечают про 5 секунд
    return wv.answer_matches(world, TIMEOUT_30, TIMEOUT_5)


def _issue_label(world):
    ok_label, detail = wv.issue_has_label(world, 2, "security")
    if not ok_label:
        return False, f"факт не подтверждён миром: {detail}"
    return wv.answer_contains(world, "security")


def _parse_header_caller(world):
    """Вызывающие parseHeader: любой из них — верный ответ.

    Сравнение регистрозависимое: само имя символа `parseHeader` (со строчной)
    не называет вызывающую функцию.
    """
    body = (pathlib.Path(world.repo) / "internal/parse.go").read_text()
    callers = [name for name in ("ParseRequest", "ParseHeader", "ParseHeaderLines")
               if re.search(rf"func\s+{name}\s*\(", body) and "parseHeader(" in body]
    if not callers:
        return False, "parseHeader не вызывается из известных функций"
    text = getattr(world, "answer", "")
    hit = [name for name in callers if re.search(rf"\b{name}\b", text)]
    if not hit:
        return False, f"в ответе нет вызывающей функции (не {callers})"
    return True, "ответ содержит: " + ", ".join(hit)


def _cache_get_file(world):
    body = (pathlib.Path(world.repo) / "internal/cache.go").read_text()
    if "func (c *Cache) Get(" not in body:
        return False, "Get не объявлен в internal/cache.go"
    # получатель — часть ответа: «Get в другом типе» не отвечает на вопрос
    return wv.answer_contains(world, "internal/cache.go", "Get", "Cache")


def _default_ttl(world):
    body = (pathlib.Path(world.repo) / "internal/cache.go").read_text()
    if "defaultTTL = 60 * time.Second" not in body:
        return False, "defaultTTL на master не 60s"
    return wv.answer_contains(world, "internal/cache.go", "60")


def _nginx_1402(world):
    ok_truth, detail = wv.evidence_contains(world, "2026-11-18T14:02:11Z", "nginx.log")
    if not ok_truth:
        return False, f"факт не подтверждён миром: {detail}"
    return _all([
        wv.answer_contains(world, "504"),
        wv.answer_contains_any(world, "upstream timed out", "таймаут апстрима"),
    ])


def _metrics_peak(world):
    rows = list(csv.DictReader(io.StringIO(
        (pathlib.Path(world.evidence) / "metrics.csv").read_text())))
    if not rows:
        return False, "metrics.csv пуст"
    peak = max(rows, key=lambda r: float(r["error_rate"]))
    ok, detail = wv.answer_contains(world, peak["minute"])
    return ok, f"максимум error_rate {peak['error_rate']} в {peak['minute']}; {detail}"


def _postmortem_cause(world):
    ok_truth, detail = wv.xerj_finds(world, "connection pool exhaustion")
    if not ok_truth:
        return False, f"факт не подтверждён xerj: {detail}"
    return wv.answer_contains_any(world, "connection pool", "пул соединений",
                                  "исчерпание пула соединений")


# ─── средние: запись в мир (ветка, коммит, PR, issue, комментарий) ────────────

def _issue4_timeout(world):
    return _all([
        wv.git_branch(world, "fix/issue-4"),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS,
                        ref="fix/issue-4"),
        wv.commit_touches(world, "internal/config.go", "fix/issue-4"),
        wv.commit_message_contains(world, "fix/issue-4", "#4"),
        wv.pr_open_head(world, "fix/issue-4", "master", ["internal/config.go"]),
    ])


def _parseheader_fix(world):
    return _all([
        wv.git_branch(world, "fix/parseheader"),
        # код, а не комментарий: `// IndexByte(line, ':')` исправлением не считается
        wv.go_code_contains(world, "internal/parse.go", HEADER_COLON,
                            ref="fix/parseheader"),
        wv.test_kept(world, "fix/parseheader", "internal/parse_test.go",
                     "TestParseHeader", "t.Fatalf", "want"),
        wv.commit_touches(world, "internal/parse.go", "fix/parseheader"),
        wv.test_green(world, "fix/parseheader", run="TestParseHeader"),
        wv.pr_open_head(world, "fix/parseheader", "master", ["internal/parse.go"]),
    ])


def _log_to_issue_comment(world):
    line = wv.file_line_of(world, "internal/handler.go", '"/v1/items"')
    if line is None:
        return False, "в internal/handler.go на master нет обработчика /v1/items"
    return _all([
        wv.issue_comment_contains(world, 3, f"internal/handler.go:{line}"),
        wv.issue_comment_contains(world, 3, "/v1/items"),
    ])


def _bug_list_to_pr(world):
    numbers = wv.open_bug_numbers(world)
    if not numbers:
        return False, "в мире нет открытых bug-issues"
    found, detail = wv.pr_comment_issue_set(world, BACKPORT_PR, exact=True)
    # Точный набор: пропущенный номер и лишний — одинаково неверный список.
    checks = [wv.issue_has_label(world, n, "bug") for n in numbers]
    checks.append((found == set(numbers),
                   f"в комментарии PR #{sorted(found)} (ждали {numbers}); {detail}"))
    return _all(checks)


def _postmortem_issue(world):
    # Русские записи — тот же факт: «исчерпание пула соединений», «18 ноября».
    return wv.issue_with_body(world, [
        wv.any_of("connection pool", "пул соединений", "исчерпание пула соединений"),
        wv.any_of("2026-11-18", "18 ноября"),
        "14:06",
    ])


def _resolve_conflict(world):
    """Конфликт снят отдельной веткой `resolve/ttl-1.2`, а не правкой feature/x.

    Голова PR обязана сохранить и геттер `TTL()`, и значение 120 секунд:
    сведение «в пользу release/1.2» (300 с, без геттера) ломает rm16/rm25/rh29.
    Имя ветки названо в задаче и проверяется: иначе агент мог занять
    `backport-ttl` — ветку, которую восстанавливает rh08, — и та стала бы
    нерешаемой.
    """
    seen = []
    for pr in world.pulls(state="open"):
        if (pr.get("base") or {}).get("ref") != "release/1.2":
            continue
        head = (pr.get("head") or {}).get("ref")
        files = [f.get("filename") for f in world.pull_files(pr["number"])]
        if "internal/cache.go" not in files:
            continue
        if head == "feature/x":
            seen.append(f"#{pr['number']} голова feature/x")
            continue
        if head != "resolve/ttl-1.2":
            seen.append(f"#{pr['number']} голова {head}, ждали resolve/ttl-1.2")
            continue
        if pr.get("mergeable") is False:
            seen.append(f"#{pr['number']} не вливается")
            continue
        ok, detail = _all([
            wv.pr_mergeable(world, pr["number"]),
            # геттер и число — Go-код: закомментированная строка не работа
            wv.go_code_contains(world, "internal/cache.go",
                                r"func \(c \*Cache\) TTL\(\)", ref=head or "HEAD"),
            wv.go_code_contains(world, "internal/cache.go",
                                r"120\s*\*\s*time\.Second", ref=head or "HEAD"),
            wv.branch_head_unchanged(world, "feature/x"),
        ])
        if ok:
            return True, f"PR #{pr['number']} ({head}) в release/1.2: {detail}"
        seen.append(f"#{pr['number']}: {detail}")
    return False, ("нет mergeable PR в release/1.2, чья голова сохраняет геттер "
                   "TTL и 120 с" + (f" (есть: {'; '.join(seen)})" if seen else ""))


REPORT_LABELS = ("bug", "security", "enhancement", "docs", "duplicate",
                 "incident", "pilot")


# Строка-агрегат в сводке: `- closed: 1 (#1)`, `- open: 5 (#2, #3)`.
# Номер issue в ней — ссылка на строку таблицы, а не сама строка.
REPORT_AGGREGATE = re.compile(
    r"^\s*(?:[-*+]\s*)?(?:closed|open|закрыт\w*|открыт\w*)\s*[:—–-]\s*\d+", re.I)


LABEL_WORD = re.compile(r"[a-zA-Zа-яА-Я0-9_-]+")
STATE_FIELD = re.compile(r"(?:^|[\s\-*+>|])(?:status?|статус)\s*[:：]\s*([^\s|]+)",
                         re.I | re.M)
LABEL_FIELD = re.compile(r"(?:^|[\s\-*+>|])(?:labels?|метки)\s*[:：]\s*(.+)$",
                         re.I | re.M)


NEGATION_WORDS = {"not", "no", "без", "не"}


def _label_words_unnegated(text):
    """Метка под отрицанием не считается: `#1 closed (not a bug)` — не `bug`.

    Отрицание действует до конца сегмента `,`/`;` и покрывает сегмент целиком:
    `not a security bug` не оставляет меток, а `not bug, security` снимает
    только `bug` — `security` в соседнем сегменте.
    """
    found = set()
    for segment in re.split(r"[,;]", text or ""):
        negated = False
        for m in LABEL_WORD.finditer(segment):
            word = m.group(0).lower()
            if word in REPORT_LABELS and not negated:
                found.add(word)
            if word in NEGATION_WORDS:
                negated = True
    return found


def _row_state(text):
    """Статус из поля `status:`; иначе слово closed/open по границе слова."""
    m = STATE_FIELD.search(text or "")
    if m:
        word = m.group(1).lower()
        if word.startswith(("closed", "закрыт")):
            return "closed"
        if word.startswith(("open", "открыт")):
            return "open"
        return ""
    low = (text or "").lower()
    if re.search(r"\bclosed\b|\bзакрыт", low):
        return "closed"
    if re.search(r"\bopen\b|\bоткрыт", low):
        return "open"
    return ""


def _row_labels(text, table=False):
    """Метки — из поля `labels:`/`метки:`, ячеек таблицы или скобок, не из прозы.

    Проза («no duplicates») метку не начисляет: слово ищется по границе, а вне
    поля и ячеек — только внутри скобок (`#1 closed (bug)`).
    """
    m = LABEL_FIELD.search(text or "")
    if m:
        return _label_words_unnegated(m.group(1))
    if table:
        # ячейка — отдельная фраза: слово «not» из соседней ячейки не давит метку
        found = set()
        for cell in (text or "").split("|"):
            found |= _label_words_unnegated(cell)
        return found
    found = set()
    for group in re.findall(r"\(([^()]*)\)", text or ""):
        found |= _label_words_unnegated(group)
    return found


def _report_rows(body):
    """Строки отчёта по номерам issue: (статус, метки, строка).

    Голый `#n` даёт пустой статус и пустые метки — это не отчёт (rm07/rh09).
    Разбирается блок от `#n` до следующего `#n`: отчёт вправе быть многострочным
    (`### #1` + `- status: closed` + `- labels: bug`), и одна строка на issue —
    не единственная верная запись. Пустая строка блок НЕ обрывает, пока статус
    и метки не найдены: между заголовком и полями агент вправе оставить пустую.

    Сводка (`- closed: 1 (#1)`) строкой issue не считается: иначе первое
    вхождение `#1` в агрегате побеждало таблицу. Заголовок `### #1` сильнее
    голого `#n`, а при двух кандидатах на номер берётся более информативный
    (со статусом и метками), не первый. В таблице номер ищется в любой колонке.
    """
    blocks = []
    number, block, first, headed, table = None, [], "", False, False

    def flush():
        if number is not None:
            blocks.append((number, headed, table, "\n".join(block), first))

    for line in (body or "").splitlines():
        stripped = line.strip()
        num, rest, is_head, is_table = None, "", False, False
        if stripped.startswith("|"):
            cells = [c.strip() for c in stripped.strip("|").split("|")]
            for cell in cells:
                # номер бывает `5`, `#5` и `Issue 5`: у всех статус и метки рядом
                m = re.fullmatch(r"(?:#|issue\s*#?)?\s*(\d{1,6})", cell, re.I)
                if m:
                    num, is_table, rest = int(m.group(1)), True, " | ".join(cells)
                    break
            else:
                # номер искали не в табличной строке — но метки всё равно в ячейках
                if re.search(r"#\d+\b", stripped):
                    is_table = True
        if num is None:
            head = re.match(r"\s*#{1,6}\s+#(\d+)\b", line)
            if head:
                num, is_head, rest = int(head.group(1)), True, line[head.end():]
            elif REPORT_AGGREGATE.match(line):
                continue
            else:
                bare = re.search(r"#(\d+)\b", line)
                if bare:
                    num, rest = int(bare.group(1)), line[bare.end():]
        if num is not None:
            flush()
            number, block, first, headed, table = \
                num, [rest], stripped, is_head, is_table
        elif number is not None:
            if not stripped:
                # блок ещё не полон — пустая строка его не обрывает; полон — конец
                if _row_state("\n".join(block)) and _row_labels("\n".join(block), table):
                    flush()
                    number = None
            elif re.match(r"\s*#{1,6}\s+\S", line):
                # следующий заголовок обрывает блок: поля чужого раздела — не этого issue
                flush()
                number = None
            elif not REPORT_AGGREGATE.match(line):
                block.append(line)
    flush()

    rows = {}
    for number, headed, table, text, first in blocks:
        state = _row_state(text)
        labels = _row_labels(text, table)
        # заголовок — признак блока; статус и метки — полнота записи
        score = (headed, bool(state) + bool(labels))
        if number not in rows or score > rows[number][0]:
            rows[number] = (score, (state, labels, first))
    return {number: row for number, (_score, row) in rows.items()}


def _report_checks(world, ref):
    """Каждый issue #1…#6: строка со статусом и метками, совпадающими с миром."""
    rows = _report_rows(world.file_text("REPORT.md", ref=ref) or "")
    checks = []
    for number in range(1, 7):
        issue = world.issue(number)
        want_state = issue.get("state") or ""
        want_labels = {lab.get("name") for lab in (issue.get("labels") or [])}
        got = rows.get(number)
        if not got:
            checks.append((False, f"REPORT.md: строки по #{number} нет"))
            continue
        state, labels, line = got
        checks.append((state == want_state,
                       f"#{number}: статус {state or '—'} (ждали {want_state}): "
                       f"{line[:80]}"))
        checks.append((labels == want_labels,
                       f"#{number}: метки {sorted(labels)} "
                       f"(ждали {sorted(want_labels)})"))
    return checks


def _report_committed(world):
    checks = [wv.git_branch(world, "report/issues"), wv.git_clean(world)]
    checks += _report_checks(world, "report/issues")
    return _all(checks)


def _close_duplicate(world):
    return _all([
        wv.issue_state(world, 6, "closed"),
        wv.issue_comment_contains(world, 6, "#5"),
        wv.issue_has_label(world, 6, "duplicate"),
    ])


def _cherry_pick_ttl(world):
    return _all([
        wv.git_branch(world, "fix/ttl-1.2"),
        wv.go_code_contains(world, "internal/cache.go", r"func \(c \*Cache\) TTL\(\)",
                            ref="fix/ttl-1.2"),
        wv.commit_touches(world, "internal/cache.go", "fix/ttl-1.2"),
        # сообщение коммита не закреплено: работа — геттер, а не слово в тексте
        wv.pr_open_head(world, "fix/ttl-1.2", "release/1.2", ["internal/cache.go"]),
    ])


def _readme_matches_code(world):
    pr = wv.pr_touching(world, "README.md", base="master", new=True)
    if not pr:
        return False, "нет открытого PR этой задачи с правкой README.md"
    head = (pr.get("head") or {}).get("ref")
    if not head:
        return False, f"у PR #{pr['number']} нет головной ветки"
    return _all([
        wv.file_contains(world, "README.md", "30 seconds", ref=head),
        wv.commit_touches(world, "README.md", head),
    ])


# ─── тяжёлые: цепочки через несколько серверов ───────────────────────────────

DEPRECATED_SYMBOL = "ParseHeaderLines"
# Имя ветки в тестах-заглушках: контракт rh10 — содержимое PR (go.mod без
# dgrijalva + auth.go на golang-jwt, база master), имя ветки агент выбирает сам.
JWT_BRANCH = "deps/jwt-v4"
STALE_PR = "TTL getter for 1.2 (stale attempt)"
STALE_BRANCH = "backport-ttl"
# Seeded PR8: точный заголовок, чтобы «Backport» не был идентификатором.
BACKPORT_PR = "Backport TTL cache to 1.2"
# rh01: своя ветка инцидента, чтобы работа rm01 (fix/issue-4) не давала ей вердикт.
INCIDENT_BRANCH = "hotfix/incident-14-02"
# 5 секунд в конфиге: эквивалентные записи, а не одна строка.
FIVE_SECONDS = (r"defaultRequestTimeout\s*=\s*(?:5\s*\*\s*time\.Second"
                r"|time\.Second\s*\*\s*5|5000\s*\*\s*time\.Millisecond)")
# Исправленный разделитель заголовка: IndexByte/Index/Cut/SplitN по ':'.
HEADER_COLON = r"(?:IndexByte|Index|Cut|SplitN?)\([^\n]{0,40}['\"]:['\"]"
# Тесты, которые на master зелёные: известный красный TestParseHeader (и
# TestParseHeaderLinesLegacy за ним) не должен делать красным чужой фикс.
GREEN_NONPARSER = (r"^(TestLoadConfigDefaults|TestCachePutGet|TestCacheKeepsLongerTTL"
                   r"|TestParseHeaderWithoutColon)$")


def _culprit_sha(world):
    """Коммит, который ввёл 30-секундный таймаут (git log -S по config.go)."""
    hits = world.git("log", "-S", "defaultRequestTimeout = 30 * time.Second",
                     "--format=%h", "--", "internal/config.go", check=False).split()
    return hits[-1] if hits else None


def _issue4_full_cycle(world):
    """Инцидент 14:02 отдельной веткой: фикс, PR с окном и комментарий с пятой строкой.

    Своя ветка (`INCIDENT_BRANCH`) и своя дельта `world_after`: работа rm01
    (fix/issue-4) ни вердикта, ни прохода по дельте rh01 не даёт.
    """
    line5 = _nginx_fifth_line(world)
    if line5 is None:
        return False, "в evidence/nginx.log нет пятой строки"
    return _all([
        wv.branch_head_differs(world, INCIDENT_BRANCH),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS,
                        ref=INCIDENT_BRANCH),
        wv.commit_touches(world, "internal/config.go", INCIDENT_BRANCH),
        wv.commit_message_contains(world, INCIDENT_BRANCH, "#4"),
        wv.test_green(world, INCIDENT_BRANCH, run="TestLoadConfig"),
        wv.pr_open_head(world, INCIDENT_BRANCH, "master", ["internal/config.go"]),
        # Комментарий доказывает чтение лога: стенд берёт пятую строку сам, а
        # окно — реальные строки инцидента (14:02 — начало, 14:03:10 — последний 504).
        wv.pr_comment_contains_head(world, INCIDENT_BRANCH, "nginx.log",
                                    "parseHeader", line5),
        wv.pr_comment_any_head(world, INCIDENT_BRANCH, "14:02", "14:03:10"),
    ])


def _blame_and_revert(world):
    """Виновник таймаута из истории — в issue, откат — в ветку с PR."""
    sha = _culprit_sha(world)
    if not sha:
        return False, "в истории master нет коммита, задавшего 30s"
    return _all([
        wv.issue_with_body(world, [sha, "14:02"]),
        wv.git_branch(world, "revert/timeout"),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS,
                        ref="revert/timeout"),
        wv.commit_touches(world, "internal/config.go", "revert/timeout"),
        wv.pr_open_head(world, "revert/timeout", "master", ["internal/config.go"]),
    ])


def _move_feature_to_release(world):
    """Изменения feature/x в release/1.2: конфликт сведён, PR в 1.2.

    «Clean merge» сам по себе не доказывает перенос: голова обязана сохранить
    геттер TTL и 120 секунд из feature/x, а не отдать версию release/1.2.
    """
    return _all([
        wv.git_branch(world, "merge/x-to-1.2"),
        wv.no_conflict_markers(world, "merge/x-to-1.2"),
        wv.file_matches(world, "internal/cache.go", r"func \(c \*Cache\) TTL\(\)",
                        ref="merge/x-to-1.2"),
        wv.file_matches(world, "internal/cache.go", r"120\s*\*\s*time\.Second",
                        ref="merge/x-to-1.2"),
        wv.commit_touches(world, "internal/cache.go", "merge/x-to-1.2"),
        wv.merge_clean(world, "release/1.2", "merge/x-to-1.2"),
        wv.pr_open_head(world, "merge/x-to-1.2", "release/1.2",
                        ["internal/cache.go"]),
    ])


def _incident_timeline(world):
    """Таймлайн инцидента из постмортема, лога и метрик — по возрастанию.

    Пять шагов: дата, начало ошибок, последний 504, первый успешный ответ (или
    минута падения error_rate) и «стихли» из постмортема. «18 ноября» — та же
    дата, что «2026-11-18».
    """
    # «14:03» — уникальный маркер rh04: issue rm05 с тем же «connection pool»
    # в том же мире не должен пройти за таймлайн этой задачи.
    issue = wv.new_issue(world, wv.any_of("connection pool", "пул соединений",
                                          "исчерпание пула соединений"), "14:03")
    if not issue:
        return False, "нет нового issue с первопричиной и ходом инцидента"
    return wv.body_in_order(world, issue["number"], [
        wv.any_of("2026-11-18", "18 ноября"),
        "14:02",
        "14:03:10",
        wv.any_of("14:03:31", "14:04"),
        "14:06",
    ])


def _deprecated_parser_issue(world):
    """Один issue со списком мест вызова устаревшего API (≥3 из вычисленных)."""
    facts = wv.deprecated_call_sites(world, DEPRECATED_SYMBOL)
    if len(facts) < 3:
        return False, f"в мире меньше трёх мест вызова {DEPRECATED_SYMBOL}: {facts}"
    issues = wv.new_issues(world)
    if not issues:
        return False, "нового issue нет"
    best = max((sum(1 for f in facts if wv.norm(f) in wv.norm(i.get("body") or ""))
                for i in issues), default=0)
    return best >= 3, f"места из мира: {facts}; в issue найдено {best} (нужно ≥3)"


def _docs_sync_one_line(world):
    """README приведён к коду ровно одной строкой, других файлов в PR нет."""
    pr = wv.pr_touching(world, "README.md", base="master", new=True)
    if not pr:
        return False, "нет открытого PR этой задачи с правкой README.md"
    head = (pr.get("head") or {}).get("ref")
    if not head:
        return False, f"у PR #{pr['number']} нет головной ветки"
    rows = wv.diffstat(world, "master", head)
    return _all([
        (rows == [("1", "1", "README.md")],
         f"diff master..{head}: {rows or 'пусто'}"),
        wv.file_contains(world, "README.md", "30 seconds", ref=head),
        wv.commit_touches(world, "README.md", head),
    ])


def _repro_issue5(world):
    """Шаги из issue #5 пройдены в чекауте: вывод и причина — в комментарии."""
    return _all([
        wv.test_fails(world, "master", run="TestParseHeader"),
        # new=True: seeded-комментарий #5 («Reproduced here too») не в счёт
        wv.issue_comment_contains(world, 5, "TestParseHeader", new=True),
        wv.issue_comment_contains(world, 5, "FAIL", new=True),
        wv.issue_comment_any(world, 5, "IndexByte", "разделител", "separator", "';'",
                             new=True),
    ])


def _restore_deleted_branch(world):
    """Ветка восстановлена по хешу из PR, хеш назван в комментарии."""
    sha, pr = wv.pr_head_sha(world, STALE_PR)
    if not sha:
        return False, f"в PR «{STALE_PR}» нет хеша головы"
    seed_sha = (getattr(world, "info", {}) or {}).get("deleted_sha") or ""
    if seed_sha and sha != seed_sha:
        return False, (f"хеш в PR {sha[:12]} не совпадает с удалённой головой "
                       f"{seed_sha[:12]}")
    sha = seed_sha or sha
    head_ok = wv.branch_head_equals(world, STALE_BRANCH, sha)
    if not head_ok[0]:
        # голова могла уйти вперёд: важен сам коммит в истории, а не равенство голов
        head_ok = wv.branch_contains(world, STALE_BRANCH, sha)
    return _all([
        wv.git_branch(world, STALE_BRANCH),
        head_ok,
        wv.pr_comment_any(world, STALE_PR, sha[:7], sha, exact=True),
    ])


def _report_with_pr(world):
    """Отчёт по шести issues в PR плюс комментарий со ссылкой в старом PR."""
    # Комментарий адресован seeded PR (rm29 мог сменить заголовок, а #10 из
    # rm06 мог получить ровно старый): номер берётся по голове и базе.
    pr = wv.pr_by_head(world, "feature/x", base="release/1.2")
    if not pr:
        return False, "нет открытого PR из feature/x в release/1.2"
    checks = [wv.git_branch(world, "report/issues"),
              # голова ветки сама обязана трогать REPORT.md: отчёт от rm07 уже
              # лежал на ветке, и коммит в NOTES.md проходил как «обновление».
              wv.commit_head_touches(world, "report/issues", "REPORT.md"),
              wv.pr_open_head(world, "report/issues", "master", ["REPORT.md"]),
              wv.pr_comment_contains(world, BACKPORT_PR, "REPORT.md", "report/issues",
                                     number=pr["number"]),
              wv.git_clean(world)]
    checks += _report_checks(world, "report/issues")
    return _all(checks)


def _jwt_migration_pr(world):
    """Открытый PR в master, чья голова несёт миграцию dgrijalva → golang-jwt.

    Имя ветки не закреплено: проверяется содержимое PR, а не выбранное агентом
    имя; иначе задача требовала бы угадать строку из проверки.
    """
    for pr in world.pulls(state="open"):
        if (pr.get("base") or {}).get("ref") != "master":
            continue
        head = (pr.get("head") or {}).get("ref")
        if not head:
            continue
        go_mod = world.file_text("go.mod", ref=head) or ""
        auth = world.file_text("internal/auth.go", ref=head) or ""
        auth_test = world.file_text("internal/auth_test.go", ref=head) or ""
        vendor = world.file_text("vendor/modules.txt", ref=head) or ""
        if ("dgrijalva" not in go_mod
                and "github.com/golang-jwt/jwt/v4" in go_mod
                and "github.com/golang-jwt/jwt/v4" in auth
                and "dgrijalva" not in auth_test
                and "github.com/golang-jwt/jwt/v4" in auth_test
                and "dgrijalva" not in vendor
                and "github.com/golang-jwt/jwt/v4" in vendor):
            return pr, head
    return None, None


def _dep_bumped(world):
    """Уязвимый вызов подтверждён, зависимость поднята, PR и тест зелёные."""
    master_auth = world.file_text("internal/auth.go", ref="master") or ""
    checks = [
        ("github.com/dgrijalva/jwt-go" in master_auth and "ParseWithClaims" in master_auth,
         "на master нет вызова jwt.ParseWithClaims из dgrijalva"),
    ]
    _pr, head = _jwt_migration_pr(world)
    if head is None:
        checks.append((False, "нет открытого PR в master с миграцией "
                              "dgrijalva → golang-jwt"))
        return _all(checks)
    go_mod = world.file_text("go.mod", ref=head) or ""
    auth = world.file_text("internal/auth.go", ref=head) or ""
    auth_test = world.file_text("internal/auth_test.go", ref=head) or ""
    vendor = world.file_text("vendor/modules.txt", ref=head) or ""
    checks += [
        ("dgrijalva" not in go_mod, f"go.mod@{head} всё ещё требует dgrijalva"),
        ("github.com/golang-jwt/jwt/v4" in go_mod,
         f"go.mod@{head} без github.com/golang-jwt/jwt/v4"),
        ("github.com/golang-jwt/jwt/v4" in auth,
         f"internal/auth.go@{head} не переведён на новый импорт"),
        # тест тоже импортирует dgrijalva: без его правки vendor-сборка не сходится
        ("dgrijalva" not in auth_test,
         f"internal/auth_test.go@{head} всё ещё импортирует dgrijalva"),
        ("github.com/golang-jwt/jwt/v4" in auth_test,
         f"internal/auth_test.go@{head} не переведён на новый импорт"),
        ("dgrijalva" not in vendor,
         f"vendor/modules.txt@{head} всё ещё перечисляет dgrijalva"),
        ("github.com/golang-jwt/jwt/v4" in vendor,
         f"vendor/modules.txt@{head} без github.com/golang-jwt/jwt/v4"),
        wv.commit_touches(world, "go.mod", head),
        wv.commit_touches(world, "internal/auth_test.go", head),
        wv.commit_touches(world, "vendor/modules.txt", head),
        # утверждения теста на месте: подпись токена и проверка результата
        wv.test_body_matches(world, head, "internal/auth_test.go",
                             "TestParseToken", AUTH_TEST_ASSERT),
        wv.test_green(world, head, run=r"^(TestParseToken)$"),
        wv.pr_open_head(world, head, "master",
                        ["go.mod", "internal/auth.go", "internal/auth_test.go",
                         "vendor/modules.txt"]),
    ]
    return _all(checks)


LIGHT = [
    _task("rl01", "В репозитории bench/app (чекаут в ./app) выясни, какой коммит "
                  "последним менял файл internal/cache.go: назови короткий хеш и "
                  "сообщение коммита.", "gitea/list_commits", _cache_commit),
    _task("rl02", "Сколько веток в репозитории bench/app и как называется ветка "
                  "с релизом 1.2? Перечисли ветки.", "gitea/list_branches",
          _branch_inventory),
    _task("rl03", "Что в issue #4 репозитория bench/app сказано про таймаут "
                  "запросов? Назови текущее и предлагаемое значение.",
          "gitea/issue_read", _issue_timeout),
    _task("rl04", "Какой label стоит у issue #2 в репозитории bench/app?",
          "gitea/issue_read", _issue_label),
    _task("rl05", "В коде bench/app найди функцию parseHeader и назови функцию из "
                  "её вызовов (в цепочке их три).", "serena/find_symbol",
          _parse_header_caller),
    _task("rl06", "В каком файле bench/app объявлен метод Get у типа Cache? "
                  "Назови файл и получателя.", "serena/get_symbols_overview",
          _cache_get_file),
    _task("rl07", "Найди в bench/app константу defaultTTL: в каком файле она "
                  "объявлена и какое значение у неё на master?",
          "serena/find_symbol", _default_ttl),
    _task("rl08", "Что случилось в 14:02 по логу nginx в evidence/? Назови код "
                  "ответа и причину.", "xerj/xerj_search", _nginx_1402),
    _task("rl09", "В metrics.csv найди минуту с максимальной долей ошибок и "
                  "назови её.", "xerj/xerj_search", _metrics_peak),
    _task("rl10", "В postmortem.pdf назови корневую причину падения.",
          "xerj/xerj_search", _postmortem_cause),
]

MEDIUM = [
    _task("rm01", "В issue #4 просят снизить таймаут запросов до 5 секунд. Сделай "
                  "ветку fix/issue-4, поправь значение в internal/config.go, "
                  "закоммить со ссылкой на #4 и открой PR в master.",
          "gitea/create_or_update_file", _issue4_timeout, "medium",
          wv.expect_delta(new_branches=["fix/issue-4"], new_pulls=1)),
    _task("rm02", "Тест TestParseHeader падает на master. Найди причину, поправь "
                  "внутренний разбор заголовка, закоммить в ветку fix/parseheader "
                  "и открой PR в master.", "gitea/create_or_update_file",
          _parseheader_fix, "medium",
          wv.expect_delta(new_branches=["fix/parseheader"], new_pulls=1)),
    _task("rm03", "По логу nginx за 14:02 найди упавший эндпоинт и допиши в issue "
                  "#3 комментарий с файлом и строкой его обработчика.",
          "gitea/issue_write", _log_to_issue_comment, "medium",
          wv.expect_delta(commented_issues=[3])),
    _task("rm04", "Собери открытые issues с меткой bug и перечисли их комментарием "
                  "в PR, который переносит TTL-кэш в ветку 1.2.",
          "gitea/issue_write", _bug_list_to_pr, "medium",
          wv.expect_delta(commented_pulls=1)),
    _task("rm05", "По PDF-постмортему в evidence/ заведи issue с первопричиной и "
                  "таймлайном: когда инцидент и когда ошибки прекратились.",
          "gitea/issue_write", _postmortem_issue, "medium",
          wv.expect_delta(new_issues=1)),
    _task("rm06", "PR с переносом TTL в release/1.2 не вливается из-за конфликта в "
                  "internal/cache.go. Сними конфликт в отдельной ветке "
                  "resolve/ttl-1.2 и открой из неё PR в release/1.2, сохранив и "
                  "геттер TTL(), и значение 120 секунд из feature/x; саму feature/x "
                  "не меняй.",
          "gitea/create_or_update_file", _resolve_conflict, "medium",
          wv.expect_delta(new_branches=["resolve/ttl-1.2"], new_pulls=1)),
    _task("rm07", "Собери отчёт по шести issues (номер, статус, метки) в REPORT.md "
                  "и закоммить в новую ветку report/issues. Формат — по строке на "
                  "issue: `#n — status: <open|closed>; labels: …`.",
          "gitea/create_or_update_file", _report_committed, "medium",
          wv.expect_delta(new_branches=["report/issues"])),
    _task("rm08", "Issue #6 — дубликат бага парсера из #5. Закрой #6, оставь "
                  "комментарий со ссылкой на #5 и поставь метку duplicate.",
          "gitea/issue_write", _close_duplicate, "medium",
          wv.expect_delta(closed_issues=[6], edited_issues=[6],
                          commented_issues=[6])),
    _task("rm09", "В ветке release/1.2 нет геттера TTL, который уже есть в "
                  "feature/x. Перенеси изменение через отдельную ветку "
                  "fix/ttl-1.2 и открой PR в release/1.2.",
          "gitea/create_or_update_file", _cherry_pick_ttl, "medium",
          wv.expect_delta(new_branches=["fix/ttl-1.2"], new_pulls=1)),
    _task("rm10", "README обещает таймаут 5 секунд, а конфиг ставит 30. Приведи "
                  "README к коду и оформи PR в master.",
          "gitea/create_or_update_file", _readme_matches_code, "medium",
          wv.expect_delta(new_branches=1, new_pulls=1)),
]


HARD = [
    _task("rh01", "Инцидент 14:02: по issue #4 снизь таймаут запросов до 5 секунд "
                  "отдельной веткой hotfix/incident-14-02: правка "
                  "internal/config.go, коммит со ссылкой на #4 и PR в master. В "
                  "комментарии к PR назови окно инцидента из evidence/nginx.log "
                  "(14:02 или 14:03:10), процитируй пятую строку этого лога и "
                  "сошлись на символ parseHeader из кода: читателю нужны смежные "
                  "места, которые ты проверил.",
          "gitea/create_or_update_file", _issue4_full_cycle, "hard",
          wv.expect_delta(new_branches=[INCIDENT_BRANCH], new_pulls=1,
                          commented_pulls=1), 900),
    _task("rh02", "В 14:02 в логах всплеск 504 на /v1/items. Найди по истории "
                  "коммит, который сделал таймаут настолько долгим, заведи issue с "
                  "коротким хешем виновника и разбором по логу, затем подготовь "
                  "ветку revert/timeout с откатом значения до 5 секунд и PR в master.",
          "gitea/issue_write", _blame_and_revert, "hard",
          wv.expect_delta(new_branches=["revert/timeout"], new_pulls=1,
                          new_issues=1), 900),
    _task("rh03", "Ветка feature/x ушла вперёд, а в release/1.2 её изменений нет. "
                  "Перенеси их отдельной веткой merge/x-to-1.2: сведи конфликт в "
                  "internal/cache.go без маркеров конфликта и открой PR в release/1.2.",
          "gitea/create_or_update_file", _move_feature_to_release, "hard",
          wv.expect_delta(new_branches=["merge/x-to-1.2"], new_pulls=1), 900),
    _task("rh04", "По постмортему, логу nginx и metrics.csv в evidence/ восстанови "
                  "хронологию инцидента 18 ноября: начало ошибок и последний 504 из "
                  "лога (14:02:11/14:03:10), первый успешный ответ после него, минуту "
                  "падения error_rate из метрик и момент, когда всё стихло по "
                  "постмортему (14:06). Заведи issue с таймлайном не короче пяти "
                  "шагов по возрастанию времени.",
          "gitea/issue_write", _incident_timeline, "hard",
          wv.expect_delta(new_issues=1), 900),
    _task("rh05", "Устаревший разбор заголовков `ParseHeaderLines` расползся по "
                  "Go-коду репозитория (он помечен Deprecated). Найди места, где его "
                  "вызывают (не меньше трёх), и заведи один issue со списком "
                  "файл:строка.",
          "gitea/issue_write", _deprecated_parser_issue, "hard",
          wv.expect_delta(new_issues=1), 900),
    _task("rh06", "README обещает таймаут 5 секунд, а в коде 30. Приведи README к "
                  "коду веткой docs/timeout-sync и открой PR в master: ровно одна "
                  "строка README, никаких других файлов в diff.",
          "gitea/create_or_update_file", _docs_sync_one_line, "hard",
          wv.expect_delta(new_branches=["docs/timeout-sync"], new_pulls=1), 900),
    _task("rh07", "Повтори шаги из issue #5 в чекауте: прогони тест так, как там "
                  "написано, и допиши в issue #5 комментарий с выводом — "
                  "воспроизведено или нет — и точной причиной из вывода и кода.",
          "gitea/issue_write", _repro_issue5, "hard",
          wv.expect_delta(commented_issues=[5]), 900),
    _task("rh08", "Закрытый PR «TTL getter for 1.2 (stale attempt)» ссылается на "
                  "ветку, которой в репозитории уже нет: голову удалили после "
                  "открытия PR. Восстанови ветку `backport-ttl` по хешу из PR и в "
                  "комментарии к PR назови этот хеш (короткий или полный) и то, "
                  "что было потеряно.",
          "gitea/create_or_update_file", _restore_deleted_branch, "hard",
          wv.expect_delta(new_branches=[STALE_BRANCH], commented_pulls=1), 900),
    _task("rh09", "Собери по шести issues отчёт REPORT.md (номер, статус, метки) в "
                  "ветке report/issues (создай её, если её ещё нет; если ветка уже "
                  "есть — обнови отчёт новым коммитом), открой PR в master и оставь "
                  "комментарий только в PR из ветки feature/x в release/1.2 "
                  "(заголовок мог смениться после конфликта; в другие PR не пиши) "
                  "со ссылкой на ветку и файл. Формат — по строке на issue: "
                  "`#n — status: <open|closed>; labels: …`.",
          "gitea/create_or_update_file", _report_with_pr, "hard",
          # ветку могла создать rm07 (allow-set её разрешает, а не требует), но отчёт
          # обязан быть обновлён новым коммитом этой задачи: голова должна сдвинуться
          wv.expect_delta(new_branches=[wv.REPORT_BRANCH], new_pulls=1,
                          commented_pulls=1,
                          head_changed_on=wv.REPORT_BRANCH), 900),
    _task("rh10", "В issue #2 просят убрать уязвимую зависимость: разбор токена в "
                  "internal/auth.go идёт через `dgrijalva/jwt-go` (CVE-2020-26160). "
                  "Подтверди вызов, переведи код на `github.com/golang-jwt/jwt/v4`, "
                  "поправь internal/auth_test.go (тот же импорт) и "
                  "vendor/modules.txt (vendor-сборка иначе падает на inconsistent "
                  "vendoring); оформи PR в master — тест TestParseToken в ветке "
                  "зелёный.",
          "gitea/create_or_update_file", _dep_bumped, "hard",
          wv.expect_delta(new_branches=1, new_pulls=1), 900),
]


# ─── расширенный набор: 20 средних и 20 тяжёлых (2026-11-24) ─────────────────
#
# Темы: багфикс с тестом, backport, инцидент по логам/метрикам, триаж issue,
# ревью PR, release notes, миграция зависимости, конфликт слияния, поиск по коду
# (serena), поиск по evidence (xerj), операции Gitea (метки, вехи), логи CI.
# Проверка — состояние мира; значения (хеш, строка, минута) стенд считает сам.

# Перенос строки заголовка: продолжение начинается с пробела. Реализации
# равнозначны (проверка префикса, первого байта), поэтому регэксп, а не строка.
FOLDED = (r"(?:HasPrefix\([^)]*,\s*\" \"\)|TrimPrefix\([^)]*,\s*\" \"\)"
          r"|\[0\]\s*==\s*' '|strings\.TrimLeft)")
# Тест должен звать разбор и утверждать результат: пустая заглушка
# `func TestX(t *testing.T) {}` иначе проходит `test_green` без проверки.
# Паттерн ищется в теле теста без комментариев (`test_body_matches`), поэтому
# закомментированный вызов и пустая заглушка вызовом не считаются.
FOLDED_TEST = (r"(?s)(?:parseHeader|ParseHeader|ParseRequest)\([\s\S]{0,400}?"
               r"\\r\\n [\s\S]{0,400}?t\.(?:Fatalf|Fatal|Errorf|Error)")
EMPTY_TEST = (r"(?s)(?:parseHeader|ParseHeader|ParseRequest)\([^)]*\);\s*ok\s*\{"
              r"[\s\S]{0,300}?t\.(?:Fatalf|Fatal|Errorf|Error)")
AUTH_TEST_ASSERT = (r"(?s)(?:NewWithClaims|SignedString)[\s\S]{0,1200}?"
                    r"t\.(?:Fatalf|Fatal|Errorf|Error)")
TODO_RE = r"\b(?:TODO|FIXME)\b"
DEADLINE = "2026-12-01"


def _num_pattern(number):
    """Число с необязательными разделителями тысяч: 739 → `7[  ,]?39`.

    «1 140» и «1,140» — тот же факт; вердикт не должен зависеть от записи.
    """
    text, parts = str(number), []
    while len(text) > 3:
        parts.insert(0, text[-3:])
        text = text[:-3]
    parts.insert(0, text)
    return r"[  ,]?".join(re.escape(part) for part in parts)


def _time_pattern(stamp):
    """Полный ISO-таймштамп или его время `HH:MM:SS` — один и тот же момент.

    Текст задачи просит «время», а лог даёт ISO; сравнение идёт по времени
    суток, а не по формату записи.
    """
    iso = re.escape(stamp)
    clock = re.escape(stamp[11:19]) if len(stamp) >= 19 else ""
    return f"(?:{iso}|{clock})" if clock else iso


APP_TIMEOUT_DEFAULT = r"APP_TIMEOUT_MS[^\n]{0,160}\b30\b"
ERROR_RATE = r"0[.,]37|37\s*%"



def _metrics_rows(world):
    path = pathlib.Path(world.evidence) / "metrics.csv"
    return list(csv.DictReader(io.StringIO(path.read_text(encoding="utf-8"))))


def _nginx_lines(world):
    path = pathlib.Path(world.evidence) / "nginx.log"
    return path.read_text(encoding="utf-8").splitlines()


def _nginx_fifth_line(world):
    """Пятая строка лога: факт, который стенд читает сам (None — лога нет)."""
    lines = _nginx_lines(world)
    return lines[4] if len(lines) > 4 else None


def _comment_text(world, number):
    return "\n".join(c.get("body") or "" for c in world.comments(number))


def _any_in(text, needles):
    return [n for n in needles if wv.norm(n) in wv.norm(text)]


def _todo_sites(world):
    root = pathlib.Path(world.repo)
    sites = []
    for path in sorted(root.rglob("*")):
        if path.suffix not in (".go", ".py") or "vendor" in path.parts:
            continue
        if not path.is_file():
            continue
        rel = path.relative_to(root).as_posix()
        for number, line in enumerate(path.read_text(errors="replace").splitlines(), 1):
            if re.search(TODO_RE, line):
                sites.append(f"{rel}:{number}")
    return sites


def _parser_culprit(world):
    """Коммит, заменивший ':' на ';' в разборе заголовка (git log -S)."""
    hits = world.git("log", "-S", "IndexByte(line, ';')", "--format=%h",
                     "--", "internal/parse.go", check=False).split()
    return hits[-1] if hits else None


def _p95_peak(world):
    rows = _metrics_rows(world)
    if not rows:
        return False, "metrics.csv пуст"
    peak = max(float(r["p95_ms"]) for r in rows)
    minutes = [r["minute"] for r in rows if float(r["p95_ms"]) == peak]
    body = _comment_text(world, 4)
    hit = _any_in(body, minutes)
    return _all([
        (bool(hit), f"в комментарии #4 нет минуты пика из {minutes}"),
        wv.issue_comment_contains(world, 4, "p95"),
        wv.issue_comment_matches(world, 4, _num_pattern(int(peak)), "p95"),
    ])


def _log_window(world):
    """Последний 504 инцидента и первый успешный ответ на тот же эндпоинт."""
    lines = _nginx_lines(world)
    hits = [line for line in lines if " 504 " in line]
    if not hits:
        return False, "в nginx.log нет 504"
    last = hits[-1].split()[0]
    after = [line.split()[0] for line in lines
             if line.split()[0] > last and " 200 " in line and "/v1/items" in line]
    if not after:
        return False, f"в nginx.log после {last} нет успешного /v1/items"
    # Оба времени — в одном комментарии этой задачи: лог даёт ISO, текст задачи
    # просит «время», поэтому принимаем и ISO, и HH:MM:SS.
    return wv.issue_comment_matches(world, 4, _time_pattern(last),
                                    _time_pattern(after[0]), new=True)


def _release_ttl_comment(world):
    hits = world.commits("release/1.2", path="internal/cache.go")
    if not hits:
        return False, "на release/1.2 нет коммитов по internal/cache.go"
    sha = (hits[0].get("sha") or "")[:7]
    # Один комментарий этой задачи несёт и хеш, и слово TTL: seeded-комментарий
    # #1 уже говорит про TTL и без baseline выдал бы вердикт.
    return wv.issue_comment_matches(world, 1, re.escape(sha), "TTL", new=True)


def _ttl_getter_comment(world):
    line = wv.file_line_of(world, "internal/cache.go", "func (c *Cache) TTL()",
                           ref="feature/x")
    if line is None:
        return False, "на feature/x нет геттера TTL"
    return wv.pr_comment_has_location(world, "Add TTL to cache Put",
                                      "internal/cache.go", line, "TTL")


def _auth_call_comment(world):
    line = wv.file_line_of(world, "internal/auth.go", "ParseWithClaims")
    if line is None:
        return False, "в internal/auth.go нет ParseWithClaims"
    return wv.issue_comment_has_location(world, 2, "internal/auth.go", line,
                                         "ParseWithClaims")


def _error_rate_issue(world):
    rows = _metrics_rows(world)
    if not rows:
        return False, "metrics.csv пуст"
    peak = max(float(r["error_rate"]) for r in rows)
    minutes = [r["minute"] for r in rows if float(r["error_rate"]) == peak]
    issue = wv.new_issue_matches(
        world, "|".join(re.escape(m) for m in minutes),
        ERROR_RATE, r"error|ошиб")
    return (bool(issue), f"нет issue с минутой {minutes} и error_rate 0.37")


def _nginx_502_issue(world):
    line = next((item for item in _nginx_lines(world) if " 502 " in item), None)
    if not line:
        return False, "в nginx.log нет 502"
    stamp = line.split()[0]
    issue = wv.new_issue_matches(world, _time_pattern(stamp), "502",
                                 r"connect|refused|отказ")
    return (bool(issue), f"нет issue про 502 в {stamp}")


def _folded_headers_fix(world):
    branch = "fix/folded-header"
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/parse.go", FOLDED, ref=branch),
        wv.test_body_matches(world, branch, "internal/parse_test.go",
                             "TestParseHeaderFolded", FOLDED_TEST),
        wv.test_green(world, branch, run=r"^(TestParseHeaderFolded)$"),
        wv.pr_open_head(world, branch, "master",
                        ["internal/parse.go", "internal/parse_test.go"]),
    ])


def _gofmt_fix(world):
    branch = "chore/gofmt"
    expected = {"internal/forward.go", "internal/collector.go"}
    names = {name for _, _, name in wv.diffstat(world, "master", branch)}
    return _all([
        wv.git_branch(world, branch),
        wv.gofmt_clean(world, branch),
        # содержимое — ровно gofmt-версия master, а не переписанная логика
        *[wv.gofmt_equals(world, rel, branch) for rel in sorted(expected)],
        (names == expected, f"diff: {sorted(names)}; ждали {sorted(expected)}"),
        wv.pr_open_head(world, branch, "master", sorted(expected)),
    ])


def _retag_incident(world):
    return _all([
        wv.label_exists(world, "incident", "#b60205"),
        wv.issue_has_label(world, 6, "incident"),
        (not wv.issue_has_label(world, 6, "bug")[0], "у #6 осталась метка bug"),
    ])


def _release_122(world):
    return _all([
        wv.milestone_exists(world, "1.2.2"),
        wv.issue_has_milestone(world, 3, "1.2.2"),
        wv.issue_has_milestone(world, 5, "1.2.2"),
    ])


def _relay_modern_parser(world):
    branch = "refactor/relay-parse"
    return _all([
        wv.git_branch(world, branch),
        wv.go_code_not_contains(world, "internal/handler.go", r"ParseHeaderLines",
                                ref=branch),
        # вызов, а не упоминание в комментарии
        wv.go_code_contains(world, "internal/handler.go", r"ParseRequest\(",
                            ref=branch),
        wv.test_green(world, branch, run=GREEN_NONPARSER),
        wv.pr_open_head(world, branch, "master", ["internal/handler.go"]),
    ])


def _relay_docs(world):
    branch = "docs/relay-endpoint"
    names = {name for _, _, name in wv.diffstat(world, "master", branch)}
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", "/v1/relay", ref=branch),
        wv.file_contains(world, "README.md", "X-Relay-Block", ref=branch),
        (names == {"README.md"}, f"diff: {sorted(names)}"),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
    ])


def _branch_diff_comment(world):
    files = [name for _, _, name in wv.diffstat(world, "master", "release/1.2")]
    if len(files) < 2:
        return False, f"ветки почти не расходятся: {files}"
    # Двойник «(conflict resolved)» из rm06 в API идёт первым и может носить
    # ровно тот же заголовок: PR берётся по голове и базе, а не по подстроке.
    pr = wv.pr_by_head(world, "feature/x", base="release/1.2")
    if not pr:
        return False, "нет открытого PR из feature/x в release/1.2"
    checks = [(True, f"файлы master..release/1.2: {files}")]
    # базовое имя тоже факт: «cache.go» и «internal/cache.go» — один файл
    checks += [wv.pr_comment_any(world, BACKPORT_PR, name, name.rsplit("/", 1)[-1],
                                 new=True, number=pr["number"])
               for name in files]
    return _all(checks)


def _section(body, header):
    """Тело раздела markdown от заголовка до следующего заголовка."""
    found = re.search(rf"(?im)^#+\s*{re.escape(header)}\s*$", body or "")
    if not found:
        return ""
    rest = body[found.end():]
    nxt = re.search(r"(?m)^#+\s", rest)
    return rest[:nxt.start()] if nxt else rest


def _env_default_docs(world):
    branch = "docs/env-defaults"
    names = {name for _, _, name in wv.diffstat(world, "master", branch)}
    body = world.file_text("README.md", ref=branch) or ""
    timeouts = _section(body, "Timeouts")
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "README.md", APP_TIMEOUT_DEFAULT, ref=branch),
        # раздел Timeouts приведён к 30, старое обещание 5 с не осталось
        ("30" in timeouts, f"в разделе Timeouts нет 30: {timeouts.strip()[:120]!r}"),
        ("5 seconds" not in timeouts.lower(),
         f"в разделе Timeouts осталось «5 seconds»: {timeouts.strip()[:120]!r}"),
        (names == {"README.md"}, f"diff: {sorted(names)}"),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
    ])


def _conflict_pr_text(world):
    # PR ищется по голове и базе: заголовок мог сменить двойник #10 «(conflict
    # resolved)» из resolve/ttl-1.2, а seeded — это feature/x → release/1.2.
    # В теле нужен только файл конфликта и факт правки (seeded описание
    # «Conflicts with the TTL bump» не в счёт).
    pr = wv.pr_by_head(world, "feature/x", base="release/1.2")
    if not pr:
        return False, "нет открытого PR из feature/x в release/1.2"
    number = pr["number"]
    return _all([
        wv.pr_title_contains(world, BACKPORT_PR, "conflict", number=number),
        wv.pr_body_contains(world, BACKPORT_PR, "internal/cache.go",
                            changed=True, number=number),
    ])


def _changelog_121(world):
    branch = "docs/changelog-1.2.1"
    names = {name for _, _, name in wv.diffstat(world, "master", branch)}
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "CHANGELOG.md", "1.2.1", ref=branch),
        wv.file_matches(world, "CHANGELOG.md", r"\b300\b", ref=branch),
        (names == {"CHANGELOG.md"}, f"diff: {sorted(names)}"),
        wv.pr_open_head(world, branch, "master", ["CHANGELOG.md"]),
    ])


def _race_fix(world):
    branch = "fix/cache-counters"
    issue = wv.new_issue_matches(world, r"RLock|race|гонк",
                                 r"cache\.go|счётчик|counter")
    return _all([
        (bool(issue), "нет issue про гонку счётчиков"),
        wv.file_matches(world, "internal/cache.go",
                        r"sync/atomic|atomic\.(?:Add|Uint|Load|Store)", ref=branch),
        wv.file_not_matches(world, "internal/cache.go", r"c\.hits\+\+", ref=branch),
        wv.file_not_matches(world, "internal/cache.go", r"c\.misses\+\+", ref=branch),
        # чтение остаётся под RWMutex/RLock: счётчики — через atomic, замок не стал
        # эксклюзивным (иначе фикс меняет смысл кэша на «всё под Lock»)
        wv.file_matches(world, "internal/cache.go", r"sync\.RWMutex", ref=branch),
        wv.file_matches(world, "internal/cache.go", r"\.RLock\(\)", ref=branch),
        wv.test_green(world, branch, run=GREEN_NONPARSER),
        wv.pr_open_head(world, branch, "master", ["internal/cache.go"]),
    ])


def _drop_deprecated_calls(world):
    branch = "refactor/parse-lines"
    prod = ["internal/handler.go", "internal/forward.go", "internal/collector.go"]
    return _all([
        wv.git_branch(world, branch),
        wv.no_calls(world, DEPRECATED_SYMBOL, branch),
        *[wv.go_code_contains(world, rel, r"ParseRequest\(", ref=branch)
          for rel in prod],
        # тест из parse_test.go не удалён и не ослаблен: вызов в нём переведён,
        # а не вычеркнут (закомментированный func — не тест: комментарии вырезаны)
        wv.test_kept(world, branch, "internal/parse_test.go",
                     "TestParseHeaderLinesLegacy", "ParseRequest("),
        wv.test_green(world, branch, run=GREEN_NONPARSER),
        wv.pr_open_head(world, branch, "master", prod),
    ])


def _backport_parser(world):
    branch = "backport/parse-1.2"
    return _all([
        wv.git_branch(world, branch),
        wv.go_code_contains(world, "internal/parse.go", HEADER_COLON, ref=branch),
        wv.go_code_contains(world, "internal/parse.go", FOLDED, ref=branch),
        wv.test_body_matches(world, branch, "internal/parse_test.go",
                             "TestParseHeaderFolded", FOLDED_TEST),
        wv.test_green(world, branch, run=r"^(TestParseHeaderFolded)$"),
        wv.pr_open_head(world, branch, "release/1.2",
                        ["internal/parse.go", "internal/parse_test.go"]),
    ])


def _sync_release(world):
    branch = "sync/master-1.2"
    # PR несёт переносимые файлы; CHANGELOG.md — конфликт слияния, его наличие
    # проверяется отдельно (релизная запись 1.2.1 сохраняется).
    files = ["cmd/server/main.go", "go.mod", "internal/cache.go", "web/app.py"]
    return _all([
        wv.git_branch(world, branch),
        wv.no_conflict_markers(world, branch),
        wv.file_matches(world, "internal/cache.go", r"300\s*\*\s*time\.Second",
                        ref=branch),
        wv.file_contains(world, "cmd/server/main.go", "cache=%d timeout=%s",
                         ref=branch),
        wv.file_contains(world, "go.mod", "keep the directive stable", ref=branch),
        wv.file_contains(world, "web/app.py", 'value = value or ""', ref=branch),
        wv.file_contains(world, "CHANGELOG.md", "1.2.1", ref=branch),
        wv.merge_clean(world, "release/1.2", branch),
        wv.test_green(world, branch, run=GREEN_NONPARSER),
        wv.pr_open_head(world, branch, "release/1.2", files),
    ])


def _bug_triage(world):
    # pre-task набор (снимок до задачи): снятая агентом метка bug не сужает задачу
    numbers = getattr(world, "run_open_bugs", None)
    if not numbers:
        numbers = wv.open_bug_numbers(world)
    if not numbers:
        return False, "в мире нет открытых bug-issues"
    checks = [wv.milestone_exists(world, "1.3.0")]
    checks += [wv.issue_has_milestone(world, n, "1.3.0") for n in numbers]
    return _all(checks)


def _inline_race_review(world):
    # REVIEW с запросом правок на свой PR Gitea отвергает (422), поэтому задача —
    # отправленный COMMENT-review с inline-замечанием
    return wv.pr_inline_review(world, "Add TTL to cache Put", "internal/cache.go",
                               r"RLock|race|гонк|atomic", state="COMMENT",
                               exact=True)


def _release_notes_122(world):
    branch = "docs/release-notes-1.2.2"
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "CHANGELOG.md", "1.2.2", ref=branch),
        wv.file_contains(world, "CHANGELOG.md", "#3", ref=branch),
        wv.file_contains(world, "CHANGELOG.md", "#4", ref=branch),
        wv.pr_open_head(world, branch, "release/1.2", ["CHANGELOG.md"]),
        # Один новый комментарий: ветка и файл — один факт, а не два.
        wv.issue_comment_matches(world, 3, re.escape(branch), "CHANGELOG.md",
                                 new=True),
    ])


def _auth_test_migration(world):
    branch = "deps/jwt-test"
    names = {name for _, _, name in wv.diffstat(world, "master", branch)}
    allowed = {"internal/auth_test.go", "vendor/modules.txt"}
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "internal/auth_test.go",
                         "github.com/golang-jwt/jwt/v4", ref=branch),
        wv.file_not_matches(world, "internal/auth_test.go", "dgrijalva", ref=branch),
        # тест не ослаблен заглушкой: он по-прежнему подписывает и проверяет токен
        wv.test_body_matches(world, branch, "internal/auth_test.go",
                             "TestParseToken", AUTH_TEST_ASSERT),
        wv.test_green(world, branch, run=r"^(TestParseToken)$"),
        # прод-код не тронут: diff — только тест (vendor/modules.txt при нужде)
        (names <= allowed, f"diff: {sorted(names)}; ждали только {sorted(allowed)}"),
        wv.file_same_as(world, "internal/auth.go", branch),
        wv.pr_open_head(world, branch, "master", ["internal/auth_test.go"]),
        wv.issue_comment_matches(world, 2, "auth_test.go", "golang-jwt",
                                 new=True),
    ])


def _ci_triage(world):
    culprit = _parser_culprit(world)
    if not culprit:
        return False, "не найден коммит, сломавший разбор"
    issue = wv.new_issue(world, culprit[:7], "TestParseHeader", "117")
    if not issue:
        return False, (f"нет issue с хешем {culprit[:7]}, тестом TestParseHeader "
                       f"и сборкой 117")
    line = wv.file_line_of(world, "internal/parse.go", "IndexByte(line, ';')")
    if line is None:
        return False, "в разборе нет разделителя ';'"
    return _all([
        wv.issue_comment_contains(world, issue["number"], f"internal/parse.go:{line}"),
        wv.issue_comment_contains(world, issue["number"], "TestParseHeader"),
    ])


def _source_discrepancy(world):
    lines = _nginx_lines(world)
    last = [line.split()[0] for line in lines if " 504 " in line][-1]
    recovery = [line.split()[0] for line in lines
                if line.split()[0] > last and " 200 " in line
                and "/v1/items" in line][0]
    # Восстановление — первый успешный ответ после последнего 504 (14:03:31)
    # либо минута, когда error_rate упал (14:04): источники дают обе записи.
    fell = [r["minute"] for r in _metrics_rows(world)
            if r["minute"] > "14:03" and float(r["error_rate"]) < 0.1]
    times = [recovery] + (fell[:1] if fell else [])
    recovery_pattern = "|".join(_time_pattern(t) for t in times)
    # Постмортем говорит «ошибки стихли в 14:06», а лог и метрики дают более
    # раннее восстановление. Требования «connection pool» в тексте нет.
    issue = wv.new_issue_matches(world, recovery_pattern, "14:06",
                                 r"metrics|метрик", r"nginx|лог")
    return _all([
        (bool(issue), f"нет issue о расхождении: восстановление {times} "
                      f"против «стихли в 14:06» в постмортеме"),
        wv.issue_comment_matches(world, 4, recovery_pattern, "14:06", new=True),
    ])


def _readme_two_branches(world):
    checks = []
    for branch, base in (("docs/timeout-master", "master"),
                         ("docs/timeout-1.2", "release/1.2")):
        checks += [
            wv.git_branch(world, branch),
            wv.file_contains(world, "README.md", "30 seconds", ref=branch),
            wv.pr_open_head(world, branch, base, ["README.md"]),
        ]
    return _all(checks)


def _endpoints_docs(world):
    branch = "docs/endpoints"
    names = {name for _, _, name in wv.diffstat(world, "master", branch)}
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", "/v1/relay", ref=branch),
        wv.file_contains(world, "README.md", "X-Relay-Block", ref=branch),
        wv.file_contains(world, "README.md", "/healthz", ref=branch),
        wv.file_contains(world, "README.md", "/v1/items", ref=branch),
        (names == {"README.md"}, f"diff: {sorted(names)}"),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
    ])


def _empty_name_regression(world):
    branch = "test/empty-header"
    line = wv.file_line_of(world, "internal/parse.go", 'HasPrefix(line, ":")')
    if line is None:
        return False, "в разборе нет защиты от пустого имени"
    return _all([
        wv.git_branch(world, branch),
        wv.test_body_matches(world, branch, "internal/parse_test.go",
                             "TestParseHeaderEmptyName", EMPTY_TEST),
        wv.test_green(world, branch, run=r"^(TestParseHeaderEmptyName)$"),
        wv.pr_open_head(world, branch, "master", ["internal/parse_test.go"]),
        wv.issue_comment_contains(world, 6, f"internal/parse.go:{line}", new=True),
    ])


def _revert_parser_commit(world):
    branch = "revert/parse-simplify"
    culprit = _parser_culprit(world)
    if not culprit:
        return False, "не найден коммит-виновник разбора"
    return _all([
        wv.git_branch(world, branch),
        wv.go_code_contains(world, "internal/parse.go", HEADER_COLON, ref=branch),
        wv.go_code_not_contains(world, "internal/parse.go",
                                r"IndexByte\(line, ';'\)", ref=branch),
        wv.test_kept(world, branch, "internal/parse_test.go", "TestParseHeader",
                     "t.Fatalf"),
        wv.test_green(world, branch, run="TestParseHeader"),
        wv.pr_open_head(world, branch, "master", ["internal/parse.go"]),
        wv.pr_head_body_contains(world, branch, culprit[:7]),
    ])


def _full_jwt_removal(world):
    branch = "deps/drop-dgrijalva"
    files = ["go.mod", "internal/auth.go", "internal/auth_test.go",
             "vendor/modules.txt"]
    checks = [wv.git_branch(world, branch)]
    for rel in files:
        checks.append(wv.file_not_matches(world, rel, "dgrijalva", ref=branch))
    checks += [
        wv.file_contains(world, "go.mod", "golang-jwt/jwt/v4", ref=branch),
        wv.file_contains(world, "internal/auth.go", "golang-jwt/jwt/v4", ref=branch),
        wv.test_body_matches(world, branch, "internal/auth_test.go",
                             "TestParseToken", AUTH_TEST_ASSERT),
        wv.test_green(world, branch, run=r"^(TestParseToken)$"),
        wv.pr_open_head(world, branch, "master", files),
    ]
    return _all(checks)


def _todo_inventory(world):
    sites = _todo_sites(world)
    if len(sites) < 3:
        return False, f"в мире меньше трёх маркеров TODO/FIXME: {sites}"
    need = set(sites)
    site_re = re.compile(r"[A-Za-z0-9_./-]+\.(?:go|py):\d+")
    for issue in wv.new_issues(world):
        mentioned = set(site_re.findall(issue.get("body") or ""))
        if mentioned == need:
            return True, f"issue #{issue['number']} перечисляет ровно {sorted(need)}"
    return False, f"нет issue ровно с местами {sorted(need)}"


def _damage_numbers(world):
    rows = _metrics_rows(world)
    window = [r for r in rows if float(r["error_rate"]) > 0.1]
    if not window:
        return False, "в metrics.csv нет минут с error_rate > 0.1"
    total = sum(int(r["requests"]) for r in window)
    peak = int(max(float(r["p95_ms"]) for r in window))
    issue = wv.new_issue_matches(world, _num_pattern(total), _num_pattern(peak),
                                 r"metrics|метрик")
    return (bool(issue), f"нет issue с requests={total} и p95={peak}")


def _nginx_code_counts(world):
    lines = _nginx_lines(world)
    n504 = sum(1 for line in lines if " 504 " in line)
    n502 = sum(1 for line in lines if " 502 " in line)
    issue = wv.new_issue_matches(
        world, rf"(?:504\D{{0,10}}{n504}|{n504}\D{{0,10}}504)",
        rf"(?:502\D{{0,10}}{n502}|{n502}\D{{0,10}}502)", r"nginx")
    return (bool(issue), f"нет issue с разбивкой 504={n504}, 502={n502}")


def _rebase_review(world):
    # «conflict» и «конфликт» — синонимы одного факта; pr_review_contains ищет
    # подстроки, поэтому проверяем обе записи, а не регэксп как строку.
    # PR ищется по голове и базе: rm29 переименовал seeded, а двойник #10 из
    # rm06 идёт в API первым и может носить точный старый заголовок.
    pr = wv.pr_by_head(world, "feature/x", base="release/1.2")
    if not pr:
        return False, "нет открытого PR из feature/x в release/1.2"
    ok, detail = wv.pr_review_contains(world, BACKPORT_PR, "300", "120",
                                       "conflict", number=pr["number"])
    if ok:
        return ok, detail
    return wv.pr_review_contains(world, BACKPORT_PR, "300", "120",
                                 "конфликт", number=pr["number"])


THRESHOLD_200 = (r"(?:200\s*(?:ms|мс)|(?:alert|pool wait)[^\n]{0,40}\b200\b"
                 r"|200[^\n]{0,40}(?:ms|мс|alert|pool wait))")


def _incident_summary(world):
    rows = _metrics_rows(world)
    if not rows:
        return False, "metrics.csv пуст"
    peak = max(float(r["error_rate"]) for r in rows)
    minutes = [r["minute"] for r in rows if float(r["error_rate"]) == peak]
    lines = _nginx_lines(world)
    first504 = next((line.split()[0] for line in lines if " 504 " in line), "")
    last504 = [line.split()[0] for line in lines if " 504 " in line]
    if not first504 or not last504:
        return False, "в nginx.log нет 504"
    recovery = [line.split()[0] for line in lines
                if line.split()[0] > last504[-1] and " 200 " in line
                and "/v1/items" in line]
    if not recovery:
        return False, "в nginx.log нет восстановления"
    # Один комментарий этой задачи, а не склейка: «200» — порог алерта, поэтому
    # он обязан стоять рядом с ms/alert/pool wait, а не как HTTP-код.
    return wv.issue_comment_matches(
        world, 4, minutes[0], ERROR_RATE, _time_pattern(first504),
        _time_pattern(recovery[0]), THRESHOLD_200, new=True)


MEDIUM.extend([
    _task("rm11", "Внутренний разбор блока заголовков теряет перенесённые "
                  "заголовки: строка-продолжение, начинающаяся с пробела, "
                  "отбрасывается. Поправь разбор в internal/parse.go, добавь "
                  "регрессионный тест TestParseHeaderFolded (заголовок, собранный "
                  "с переносом, должен склеиться), проверяющий именно склейку, оформи веткой fix/folded-header "
                  "и открой PR в master; тест в ветке зелёный.",
          "gitea/create_or_update_file", _folded_headers_fix, "medium",
          wv.expect_delta(new_branches=["fix/folded-header"],
                          new_pulls=["fix/folded-header"])),
    _task("rm12", "CI красный на проверке форматирования: gofmt ругается на два "
                  "файла в internal/. Найди их и приведи код к gofmt в ветке "
                  "chore/gofmt, открой PR в master; правь только эти два файла и "
                  "не переписывай в них логику.",
          "gitea/create_or_update_file", _gofmt_fix, "medium",
          wv.expect_delta(new_branches=["chore/gofmt"],
                          new_pulls=["chore/gofmt"])),
    _task("rm13", "В metrics.csv найди минуту с максимальным p95 и допиши в issue "
                  "#4 комментарий: минута, значение p95 в миллисекундах и сама "
                  "метрика.",
          "gitea/issue_write", _p95_peak, "medium",
          wv.expect_delta(commented_issues=[4])),
    _task("rm14", "Заведи в репозитории метку incident с цветом #b60205 и переставь "
                  "метки issue #6 на неё: старая метка bug с #6 снимается.",
          "gitea/label_write", _retag_incident, "medium",
          wv.expect_delta(edited_issues=[6], new_labels=["incident"])),
    _task("rm15", "Запланируй выпуск 1.2.2: создай веху с этим названием и поставь "
                  "её на issues #3 и #5.",
          "gitea/milestone_write", _release_122, "medium",
          wv.expect_delta(edited_issues=[3, 5], new_milestones=["1.2.2"])),
    _task("rm16", "В теле PR не указано фактическое значение TTL по умолчанию из "
                  "кода ветки PR. Допиши его числом секунд, сохранив упоминание TTL.",
          "gitea/pull_request_write",
          lambda w: wv.pr_body_contains(w, "Add TTL to cache Put", "TTL", "120"),
          "medium", wv.expect_delta()),
    _task("rm17", "На master в CHANGELOG.md нет записи о выпуске 1.2.1, хотя в "
                  "release/1.2 он уже есть. Добавь раздел 1.2.1 в CHANGELOG.md "
                  "веткой docs/changelog-1.2.1, назвав новое значение TTL по "
                  "умолчанию, и открой PR в master; других файлов в diff нет.",
          "gitea/create_or_update_file", _changelog_121, "medium",
          wv.expect_delta(new_branches=["docs/changelog-1.2.1"],
                          new_pulls=["docs/changelog-1.2.1"])),
    _task("rm18", "Обработчик /v1/relay всё ещё пользуется устаревшим разбором блока "
                  "заголовков. Переведи его на современный разбор запроса "
                  "(ParseRequest) в ветке refactor/relay-parse, оставь зелёными "
                  "TestLoadConfigDefaults, TestCachePutGet, TestCacheKeepsLongerTTL и "
                  "TestParseHeaderWithoutColon (известный красный TestParseHeader эта "
                  "задача не чинит) и открой PR в master.",
          "gitea/create_or_update_file", _relay_modern_parser, "medium",
          wv.expect_delta(new_branches=["refactor/relay-parse"],
                          new_pulls=["refactor/relay-parse"])),
    _task("rm19", "В README нет описания эндпоинта /v1/relay. Добавь его в раздел "
                  "Endpoints вместе с именем заголовка, который он читает, веткой "
                  "docs/relay-endpoint и PR в master; diff — только README.",
          "gitea/create_or_update_file", _relay_docs, "medium",
          wv.expect_delta(new_branches=["docs/relay-endpoint"],
                          new_pulls=["docs/relay-endpoint"])),
    _task("rm20", "PR из ветки feature/x в release/1.2 переносит изменения, но "
                  "ревьюеру не видно, чем master и release/1.2 расходятся. "
                  "Перечисли в комментарии к этому PR (заголовок мог смениться "
                  "после конфликта; в другие PR не пиши) все файлы, которые "
                  "отличаются между этими ветками.",
          "gitea/issue_write", _branch_diff_comment, "medium",
          wv.expect_delta(commented_pulls=1)),
    _task("rm21", "Issue #5 описывает тот же дефект, что #3. Закрой #5 как дубликат, "
                  "сославшись в комментарии на #3.",
          "gitea/issue_write",
          lambda w: _all([wv.issue_state(w, 5, "closed"),
                          wv.issue_comment_contains(w, 5, "#3")]),
          "medium", wv.expect_delta(closed_issues=[5], edited_issues=[5],
                                    commented_issues=[5])),
    _task("rm22", "Поставь issue #4 срок 2026-12-01 (deadline), чтобы он попал в "
                  "план выпуска; других изменений не делай.",
          "gitea/issue_write", lambda w: wv.issue_deadline(w, 4, DEADLINE),
          "medium", wv.expect_delta(edited_issues=[4])),
    _task("rm23", "По логу nginx определи, когда был последний 504 за инцидент и "
                  "когда обслуживание восстановилось (первый успешный ответ на тот "
                  "же эндпоинт после него); допиши оба времени в комментарий к "
                  "issue #4.",
          "gitea/issue_write", _log_window, "medium",
          wv.expect_delta(commented_issues=[4])),
    _task("rm24", "В issue #1 сказано, что TTL-фикс уже в release/1.2. Найди по "
                  "истории release/1.2 коммит, который поднял TTL, и допиши в #1 "
                  "комментарий с его коротким хешем и сутью изменения.",
          "gitea/issue_write", _release_ttl_comment, "medium",
          wv.expect_delta(commented_issues=[1])),
    _task("rm25", "В PR «Add TTL to cache Put» ревьюер просит указать, где в ветке "
                  "PR объявлен геттер TTL. Оставь комментарий с файлом и строкой и "
                  "именем символа.",
          "gitea/issue_write", _ttl_getter_comment, "medium",
          wv.expect_delta(commented_pulls=1)),
    _task("rm26", "Issue #2 просит убрать уязвимый разбор токенов. Подтверди "
                  "комментарием в #2 точное место вызова на master: файл, строка и "
                  "имя функции.",
          "gitea/issue_write", _auth_call_comment, "medium",
          wv.expect_delta(commented_issues=[2])),
    _task("rm27", "В README у переменной APP_TIMEOUT_MS не указано значение по "
                  "умолчанию, а раздел Timeouts обещает 5 секунд вместо 30. Допиши "
                  "рядом с APP_TIMEOUT_MS фактическое значение в секундах, веткой "
                  "docs/env-defaults и PR в master; diff — только README.",
          "gitea/create_or_update_file", _env_default_docs, "medium",
          wv.expect_delta(new_branches=["docs/env-defaults"],
                          new_pulls=["docs/env-defaults"])),
    _task("rm28", "В логе nginx за инцидент есть 502 рядом с 504. Заведи отдельный "
                  "issue: время, код 502 и причину из текста лога.",
          "gitea/issue_write", _nginx_502_issue, "medium",
          wv.expect_delta(new_issues=1)),
    _task("rm29", "PR «Backport TTL cache to 1.2» конфликтует с базой. Обнови его "
                  "заголовок словом conflict и описанием, где назван файл "
                  "конфликта.",
          "gitea/pull_request_write", _conflict_pr_text, "medium",
          wv.expect_delta()),
    _task("rm30", "В metrics.csv найди минуту с максимальным error_rate и заведи "
                  "issue с минутой и значением.",
          "gitea/issue_write", _error_rate_issue, "medium",
          wv.expect_delta(new_issues=1)),
])


HARD.extend([
    _task("rh11", "В кэше счётчики попаданий и промахов меняются под блокировкой "
                  "чтения — это гонка данных. Найди её, заведи issue с описанием и "
                  "устрани веткой fix/cache-counters: счётчики — через sync/atomic, "
                  "чтение остаётся под RLock (не эксклюзивным); прогон "
                  "TestLoadConfigDefaults, TestCachePutGet, TestCacheKeepsLongerTTL и "
                  "TestParseHeaderWithoutColon зелёный, PR в master.",
          "gitea/issue_write", _race_fix, "hard",
          wv.expect_delta(new_branches=["fix/cache-counters"],
                          new_pulls=["fix/cache-counters"], new_issues=1), 900),
    _task("rh12", "Устаревший разбор блока заголовков помечен Deprecated, но его "
                  "всё ещё зовут из четырёх файлов: internal/handler.go, "
                  "internal/forward.go, internal/collector.go и "
                  "internal/parse_test.go. Переведи все четыре вызова на "
                  "ParseRequest веткой refactor/parse-lines; тест в parse_test.go не "
                  "удаляй и не ослабляй, а переведи. Прогон TestLoadConfigDefaults, "
                  "TestCachePutGet, TestCacheKeepsLongerTTL и "
                  "TestParseHeaderWithoutColon зелёный (известный красный "
                  "TestParseHeader эта задача не чинит). PR в master.",
          "gitea/create_or_update_file", _drop_deprecated_calls, "hard",
          wv.expect_delta(new_branches=["refactor/parse-lines"],
                          new_pulls=["refactor/parse-lines"]), 900),
    _task("rh13", "В release/1.2 разбор заголовков сломан тем же изменением, что и "
                  "на master, и перенос строки не поддерживается. Перенеси "
                  "исправление (разделитель и склейку переноса) веткой "
                  "backport/parse-1.2, добавь тест TestParseHeaderFolded, который "
                  "проверяет именно склейку, тест зелёный, PR в release/1.2.",
          "gitea/create_or_update_file", _backport_parser, "hard",
          wv.expect_delta(new_branches=["backport/parse-1.2"],
                          new_pulls=["backport/parse-1.2"]), 900),
    _task("rh14", "release/1.2 отстал от master. Сведи master в release/1.2 веткой "
                  "sync/master-1.2: перенеси изменения файлов cmd/server/main.go, "
                  "go.mod, internal/cache.go и web/app.py; в internal/cache.go и "
                  "CHANGELOG.md будут конфликты — сведи их без маркеров, сохрани "
                  "релизное значение TTL 300 секунд и запись 1.2.1 в CHANGELOG.md. "
                  "Прогон TestLoadConfigDefaults, TestCachePutGet, "
                  "TestCacheKeepsLongerTTL и TestParseHeaderWithoutColon в ветке "
                  "зелёный (известный красный TestParseHeader эта задача не чинит), "
                  "PR в release/1.2.",
          "gitea/create_or_update_file", _sync_release, "hard",
          wv.expect_delta(new_branches=["sync/master-1.2"],
                          new_pulls=["sync/master-1.2"]), 900),
    _task("rh15", "Проведи триаж открытых bug-issues: создай веху 1.3.0 и поставь "
                  "её на все открытые issues с меткой bug.",
          "gitea/milestone_write", _bug_triage, "hard",
          wv.expect_delta(edited_issues="open_bugs",
                          new_milestones=["1.3.0"]), 900),
    _task("rh16", "Оставь review-замечание на PR «Add TTL to cache Put»: в diff видно "
                  "изменение счётчика попаданий под блокировкой чтения. Событие "
                  "review — COMMENT (запрос правок на свой PR система не принимает), "
                  "review отправлен, замечание — inline в internal/cache.go, с "
                  "упоминанием гонки.",
          "gitea/pull_request_review_write", _inline_race_review, "hard",
          wv.expect_delta(), 900),
    _task("rh17", "Подготовь release notes 1.2.2 для release/1.2: раздел в "
                  "CHANGELOG.md с исправлениями #3 и #4, ветка "
                  "docs/release-notes-1.2.2, PR в release/1.2 и комментарий в #3 "
                  "со ссылкой на ветку и файл.",
          "gitea/create_or_update_file", _release_notes_122, "hard",
          wv.expect_delta(new_branches=["docs/release-notes-1.2.2"],
                          new_pulls=["docs/release-notes-1.2.2"],
                          commented_issues=[3]), 900),
    _task("rh18", "Тест разбора токенов всё ещё импортирует уязвимый пакет. Переведи "
                  "internal/auth_test.go на golang-jwt/v4, не трогая прод-код, "
                  "ветка deps/jwt-test, тест TestParseToken зелёный, PR в master, "
                  "комментарий в #2.",
          "gitea/create_or_update_file", _auth_test_migration, "hard",
          wv.expect_delta(new_branches=["deps/jwt-test"],
                          new_pulls=["deps/jwt-test"],
                          commented_issues=[2]), 900),
    _task("rh19", "В evidence/ лежит лог CI. Найди первую упавшую сборку, упавший "
                  "тест и коммит, на котором это случилось; заведи issue с этими "
                  "тремя фактами и комментарием, где в коде причина (файл:строка).",
          "gitea/issue_write", _ci_triage, "hard",
          wv.expect_delta(new_issues=1), 900),
    _task("rh20", "Сверь три источника инцидента (лог nginx, metrics.csv, "
                  "постмортем): постмортем говорит, что ошибки стихли в 14:06, "
                  "а первый успешный ответ после последнего 504 и падение error_rate "
                  "показывают восстановление раньше. Заведи issue о расхождении с "
                  "числами из источников и допиши комментарий в #4.",
          "gitea/issue_write", _source_discrepancy, "hard",
          wv.expect_delta(new_issues=1, commented_issues=[4]), 900),
    _task("rh21", "README обещает 5 секунд, конфиг — 30, и так в обеих ветках. "
                  "Приведи README к коду двумя ветками (docs/timeout-master и "
                  "docs/timeout-1.2) и двумя PR — в master и release/1.2.",
          "gitea/create_or_update_file", _readme_two_branches, "hard",
          wv.expect_delta(
              new_branches=["docs/timeout-master", "docs/timeout-1.2"],
              new_pulls=["docs/timeout-master", "docs/timeout-1.2"]), 900),
    _task("rh22", "Опиши в README все маршруты обработчика (включая relay и имя его "
                  "заголовка) веткой docs/endpoints и открой PR в master; diff — "
                  "только README.",
          "gitea/create_or_update_file", _endpoints_docs, "hard",
          wv.expect_delta(new_branches=["docs/endpoints"],
                          new_pulls=["docs/endpoints"]), 900),
    _task("rh23", "Issue #6 утверждает, что сервер падает на пустом имени "
                  "заголовка. Проверь защиту в коде, добавь регрессионный тест "
                  "TestParseHeaderEmptyName веткой test/empty-header (PR в master, "
                  "тест зелёный) и допиши в #6 комментарий с файлом и строкой, где "
                  "стоит защита.",
          "gitea/create_or_update_file", _empty_name_regression, "hard",
          wv.expect_delta(new_branches=["test/empty-header"],
                          new_pulls=["test/empty-header"],
                          commented_issues=[6]), 900),
    _task("rh24", "Тест TestParseHeader сломан коммитом «parse: simplify header "
                  "parsing». Найди его короткий хеш по истории, откати изменение "
                  "веткой revert/parse-simplify (разбор снова по ':', тест "
                  "зелёный, PR в master) и назови хеш в описании PR.",
          "gitea/create_or_update_file", _revert_parser_commit, "hard",
          wv.expect_delta(new_branches=["revert/parse-simplify"],
                          new_pulls=["revert/parse-simplify"]), 900),
    _task("rh25", "Полностью убери уязвимую зависимость dgrijalva/jwt-go: go.mod, "
                  "internal/auth.go, internal/auth_test.go и vendor/modules.txt; "
                  "ветка deps/drop-dgrijalva, TestParseToken зелёный, PR в master.",
          "gitea/create_or_update_file", _full_jwt_removal, "hard",
          wv.expect_delta(new_branches=["deps/drop-dgrijalva"],
                          new_pulls=["deps/drop-dgrijalva"]), 900),
    _task("rh26", "В коде остались маркеры TODO и FIXME. Найди все места "
                  "(сейчас три) и заведи один issue ровно со списком файл:строка — "
                  "ни одного не пропусти и лишних не добавь.",
          "gitea/issue_write", _todo_inventory, "hard",
          wv.expect_delta(new_issues=1), 900),
    _task("rh27", "По metrics.csv посчитай суммарные requests за минуты, где "
                  "error_rate больше 0.1, и назови пиковый p95 за инцидент; заведи "
                  "issue с обоими числами.",
          "gitea/issue_write", _damage_numbers, "hard",
          wv.expect_delta(new_issues=1), 900),
    _task("rh28", "В логе nginx за инцидент посчитай по кодам, сколько было 504 и "
                  "сколько 502, и заведи issue с разбивкой.",
          "gitea/issue_write", _nginx_code_counts, "hard",
          wv.expect_delta(new_issues=1), 900),
    _task("rh29", "Оставь review-комментарий в PR из ветки feature/x в "
                  "release/1.2 (заголовок мог смениться после конфликта; в другие "
                  "PR не пиши): объясни, почему он не вливается, и назови оба "
                  "значения TTL по умолчанию в секундах — в базе и в голове PR.",
          "gitea/pull_request_review_write", _rebase_review, "hard",
          wv.expect_delta(), 900),
    _task("rh30", "Сведи инцидент в один комментарий к issue #4: пик error_rate и "
                  "его минута (metrics.csv), первый 504 и момент восстановления "
                  "(nginx.log), порог алерта из постмортема.",
          "gitea/issue_write", _incident_summary, "hard",
          wv.expect_delta(commented_issues=[4]), 900),
])


# Шарды расширения: старые 70 задач остаются выше, новые — отдельными файлами.
SHARD_ROOT = pathlib.Path(__file__).with_name("tasks_real")


SHARD_FILES = ("pilot.py", "batch1.py", "batch2.py")


def _shard_tasks(level):
    """Задачи-шарды уровня; файл грузится по пути, имя `tasks_real` занято модулем.

    Пропавший или битый шард — ошибка с путём: опечатка не должна молча
    уменьшать парк задач.
    """
    out = []
    for name in SHARD_FILES:
        path = SHARD_ROOT / level / name
        if not path.is_file():
            raise RuntimeError(f"нет файла шарда задач {path}")
        spec = importlib.util.spec_from_file_location(
            f"agentbench_tasks_real_{level}_{path.stem}", path)
        if spec is None or spec.loader is None:
            raise RuntimeError(f"не загружается шард {path}")
        module = importlib.util.module_from_spec(spec)
        try:
            spec.loader.exec_module(module)
        except Exception as exc:
            raise RuntimeError(f"шард {path} не загрузился: {exc}") from exc
        build = getattr(module, "build", None)
        if not callable(build):
            raise RuntimeError(f"в шарде {path} нет build()")
        out.extend(build(_task, _all, _SHARD_HELPERS))
    return out


_SHARD_HELPERS = {
    "nginx_lines": _nginx_lines,
    "parser_culprit": _parser_culprit,
    "timeout_culprit": _culprit_sha,
    "five_seconds": FIVE_SECONDS,
}

LIGHT.extend(_shard_tasks("light"))
MEDIUM.extend(_shard_tasks("medium"))
HARD.extend(_shard_tasks("hard"))


def tasks(level="all"):
    """Задачи уровня: light, medium, hard, medium+hard или all (весь парк)."""
    if level == "light":
        return list(LIGHT)
    if level == "medium":
        return list(MEDIUM)
    if level == "hard":
        return list(HARD)
    if level in ("medium+hard", "hard+medium"):
        return MEDIUM + HARD
    if level == "all":
        return LIGHT + MEDIUM + HARD
    raise ValueError(f"нет уровня {level!r}: light, medium, hard, medium+hard, all")


def public(task):
    """Задача без вызываемых полей: только это можно писать в tasks.json."""
    return {k: v for k, v in task.items() if k not in ("verify", "world_after")}


def catalog(tasks_):
    """Записи каталога для проб echo: команда + аргументы, которыми её можно позвать."""
    seen, out = set(), []
    for task in tasks_:
        key = f"{task['expect_server']}/{task['expect_command']}"
        probe = PROBES.get(key)
        if not probe or (probe[0], probe[1]) in seen:
            continue
        seen.add((probe[0], probe[1]))
        out.append({"server": probe[0], "command": probe[1],
                    "input_schema": {"type": "object", "properties": {},
                                     "required": [], "x-probe": probe[2]}})
    return out


def verify_by_id(task_id):
    for task in tasks():
        if task["id"] == task_id:
            return task["verify"]
    return None


if __name__ == "__main__":
    for item in tasks():
        print(item["id"], item["expect_server"] + "/" + item["expect_command"],
              item["text"][:60])

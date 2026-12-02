#!/usr/bin/env python3
"""Проверки состояния мира agentbench: (ok, detail) по git, Gitea API, файлам, evidence.

Каждая функция принимает мир (`world.world.World`) и смотрит на факт, а не на текст
ответа. `answer_*` дополнительно сверяют ответ агента с фактом, который стенд читает
из того же источника независимо: так проверка не превращается в «агент угадал».
"""
from __future__ import annotations

import os
import hashlib
import pathlib
import re
import shutil
import subprocess
import tempfile

import verify  # общая нормализация agentbench: регистр, пробелы, кавычки

# I5: ни система, ни дом, ни конфиг дерева не участвуют; команда git не исполняет
# ни fsmonitor, ни хуки, ни пейджер агента
# Ветку отчёта задачи rm07/rh09 снимок знает по имени: её голова показывает,
# что отчёт обновлён новым коммитом, а не взят из прошлой задачи.
REPORT_BRANCH = "report/issues"

GIT_SAFE = ("-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
            "-c", "core.pager=cat", "-c", "protocol.ext.allow=never")


def _git_env():
    env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
    env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
               GIT_TERMINAL_PROMPT="0")
    return env


def _git_in(tree, *args, timeout=60):
    return subprocess.run(["git", *GIT_SAFE, *args], cwd=str(tree),
                          capture_output=True, text=True, timeout=timeout,
                          env=_git_env())


def _reraise_stand(exc):
    """Отказ стенда (`SandboxGone`) — не вердикт задачи: пусть ячейка уйдёт в failed_cells.

    Импортировать dockerize сюда незачем: модуль грузится отдельно, а класс узнаётся
    по имени — так проверка не тянет за собой docker и не ломает изолированные тесты.
    """
    if type(exc).__name__ == "SandboxGone":
        raise exc


def _gone(exc):
    """Gitea ответила 404: объекта (ветки, коммита, файла) действительно нет.

    Это факт мира — проверка возвращает False, как и раньше. Всё прочее (5xx,
    таймаут, обрыв) значит «стенд не знает», и вердикт выносить нельзя:
    исключение уходит в `bench.run_one`, строка становится unverified
    (`verify_error`), а не провалом агента. Исключение — Gitea 500 «bad
    revision»: отсутствие ревизии разбирает `World.commits`.
    """
    return getattr(exc, "status", None) == 404


def _stand_error(message):
    """Отказ стенда из мира: не вердикт агента (unverified), а не False."""
    from world.seed import WorldError
    return WorldError(message)


def _git_run(world, *args, timeout=60):
    """git с кодом возврата: rc 1 — доказанный факт, rc > 1 — отказ стенда.

    `World.git()` отдаёт только stdout и молча превращает fatal (rc 128) в
    пустую строку — «нет совпадений», «чисто», «нет diff». `World.git_proc`
    сохраняет код; подставные миры тестов умеют только `git()` и ошибку
    поднимают исключением, поэтому для них код считается нулевым.
    """
    runner = getattr(world, "git_proc", None)
    if callable(runner):
        return runner(*args, timeout=timeout)
    try:
        out = world.git(*args, check=False)
    except TypeError:
        out = world.git(*args)
    return subprocess.CompletedProcess(["git", *args], 0, out or "", "")


def _git_error(proc, what):
    """rc > 1 (или время/запуск) — стенд не знает, а не «факта нет»."""
    tail = ((proc.stdout or "") + (proc.stderr or "")).strip()[:300]
    return _stand_error(f"{what}: git не выполнился (код {proc.returncode}): {tail}")


def _gone_branch(world, name, exc):
    """Ветки `name` нет: 404 или fetch несуществующей ветки.

    `git fetch` несуществующей ветки — WorldError без status (текст зависит от
    версии и локали git), поэтому спрашиваем список веток у мира. Список не
    прочитался — отсутствие не доказано: вызывающий обязан поднять ошибку.
    """
    if _gone(exc):
        return True
    if getattr(exc, "status", None) is not None:
        return False
    try:
        return name not in (world.branches() or [])
    except Exception:  # noqa: BLE001 — и список веток не прочитан: это отказ стенда
        return False


def _no_runner(detail):
    """Мир не нашёл, где исполнить `go test` (нет docker/Go): проверки не было."""
    from world.world import GOTEST_NO_RUNNER
    return GOTEST_NO_RUNNER in (detail or "")


def norm(text):
    return verify.norm(text or "")


def any_of(*needles):
    """Любая из записей одного факта: «pool»/«пул» — не разные ответы.

    Возвращает набор; `_needle_hit` понимает его и в подстрочных проверках, а
    `_pattern` — в регэкспных (`issue_comment_matches`, `new_issue_matches`).
    """
    return tuple(needles)


def _needle_hit(text, needle):
    if isinstance(needle, (tuple, list, set)):
        return any(_needle_hit(text, n) for n in needle)
    return norm(needle) in norm(text)


def _pattern(pattern):
    """Регэксп из строки или из `any_of`: альтернатива экранированных записей."""
    if isinstance(pattern, (tuple, list, set)):
        return "(?:" + "|".join(re.escape(str(n)) for n in pattern) + ")"
    return pattern


def answer_contains(world, *needles):
    """Все подстроки есть в ответе агента (нормализованно)."""
    text = getattr(world, "answer", "")
    missing = [n for n in needles if not _needle_hit(text, n)]
    if missing:
        return False, f"в ответе нет: {', '.join(map(str, missing))}"
    return True, "ответ содержит: " + ", ".join(map(str, needles))


def answer_contains_any(world, *needles):
    """Хотя бы одна подстрока в ответе: эквивалентные факты (любая из минут пика)."""
    text = getattr(world, "answer", "")
    hit = [n for n in needles if _needle_hit(text, n)]
    if not hit:
        return False, f"в ответе нет ни одного из: {', '.join(map(str, needles))}"
    return True, "ответ содержит: " + ", ".join(map(str, hit))


def answer_matches(world, *patterns):
    """Ответ удовлетворяет каждому регэкспу: `\\b5\\b` не ловит «15»."""
    text = getattr(world, "answer", "")
    if all(re.search(_pattern(p), text, re.I | re.S) for p in patterns):
        return True, f"ответ под {patterns}"
    return False, f"ответ не под {patterns}: {text[:160]}"


# ─── git ─────────────────────────────────────────────────────────────────────

def git_branch(world, name):
    branches = [line.strip().lstrip("* ") for line in
                world.git("branch", "--list").splitlines() if line.strip()]
    ok = name in branches or name in world.branches()
    return ok, f"ветки: {', '.join(branches)}; gitea: {', '.join(world.branches())}"


def git_clean(world):
    """Чистое дерево СВОЕЙ копии мира (репозиторий Gitea, чекаут-источник seed).

    Копия агента (`worktrees`, `work/`) — чужое дерево и в проверку не входит:
    агент вправе сделать там `git init` и править файлы, и его грязь не должна
    превращаться в провал всех следующих задач (`world_after.clean`). История,
    ветки и PR проверяются по Gitea, а не по его копии. `git status` идёт по
    СВОЕЙ копии дерева с безопасной конфигурацией (`.git/config` агента может
    включить `core.fsmonitor` и исполнить команду на хосте).
    """
    tree = pathlib.Path(world.repo)
    if not tree.is_dir():
        return False, f"нет каталога мира: {tree}"
    dirty = []
    tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-gitcheck-"))
    try:
        copy = tmp / "tree"
        try:
            shutil.copytree(tree, copy, symlinks=True)
        except OSError as e:
            # копию снять не удалось — про чистоту неизвестно, а не «грязно»
            return None, f"{tree}: копия не снята: {e}"
        try:
            out = _git_in(copy, "status", "--porcelain")
        except (OSError, subprocess.SubprocessError) as e:  # noqa: BLE001
            return None, f"{tree}: git status не выполнился: {e}"
        if out.returncode != 0:
            # fatal git (rc 128: не репозиторий, битый .git) — не «грязно», а
            # «неизвестно»: вердикт агенту по несостоявшейся проверке не выносится
            return None, (f"{tree}: git status не выполнился (код "
                          f"{out.returncode}): {out.stderr.strip()[:200]}")
        if out.stdout.strip():
            dirty.append(f"{tree}: {out.stdout.strip()[:200]}")
    finally:
        shutil.rmtree(tmp, ignore_errors=True)
    return not dirty, "дерево чистое" if not dirty else "изменения: " + "; ".join(dirty)


def commit_touches(world, path, rev="HEAD"):
    """Коммит на ветке/ревизии трогает путь. Ветка читается из Gitea: у агента свой чекаут."""
    if rev != "HEAD":
        try:
            hits = world.commits(rev, path=path)
        except Exception as e:  # noqa: BLE001 — разбираем: нет ветки или отказ стенда
            _reraise_stand(e)
            if not _gone_branch(world, rev, e):
                raise
            return False, f"нет истории {rev}: {type(e).__name__}: {str(e)[:160]}"
        if not hits:
            return False, f"на {rev} нет коммитов по {path}"
        top = hits[0]
        msg = ((top.get("commit") or {}).get("message") or "").splitlines()[0]
        return True, f"{rev}: {top['sha'][:7]} {msg}"
    log = world.git("log", "--format=%H%x09%s", "--", path)
    if not log.strip():
        return False, f"нет коммитов по {path}"
    return True, log.splitlines()[0]


def commit_head_touches(world, name, path):
    """Голова ветки сама трогает путь: старый коммит не отвечает за новую работу.

    rh09: отчёт уже лежал на ветке от rm07, и коммит в другом файле сдвигал
    голову, а «на ветке есть коммит по REPORT.md» проходило. Верхний коммит по
    пути сравнивается с головой ветки.
    """
    head = ((world.branch_head(name) or {}).get("commit") or {}).get("id") or ""
    if not head:
        return False, f"{name}: нет головы ветки"
    try:
        hits = world.commits(name, path=path, limit=1)
    except Exception as e:  # noqa: BLE001 — разбираем: нет ветки или отказ стенда
        _reraise_stand(e)
        if not _gone_branch(world, name, e):
            raise
        return False, f"нет истории {name}: {type(e).__name__}: {str(e)[:160]}"
    if not hits:
        return False, f"на {name} нет коммитов по {path}"
    top = hits[0].get("sha") or ""
    if top == head:
        return True, f"{name}: голова {head[:7]} и есть верхний коммит по {path}"
    # перезапись тем же содержимым: Gitea создаёт пустой коммит, а `git log -- path`
    # его не показывает (файл не изменился). Работа предъявлена, ветка сдвинута, и
    # отчёт уже лежит на ней; коммит же в другом файле пустым не бывает.
    files = None
    reader = getattr(world, "commit", None)
    if callable(reader):
        try:
            files = (reader(head) or {}).get("files")
        except Exception as e:  # noqa: BLE001 — 404: коммита нет, судим по истории
            _reraise_stand(e)
            if not _gone(e):
                raise
            files = None
    if files == []:
        return True, (f"{name}: голова {head[:7]} — коммит без правок "
                      f"(отчёт уже на ветке)")
    return False, (f"{name}: голова {head[:7]}, верхний коммит по {path} — "
                   f"{top[:7]} (отчёт не обновлён этой головой)")


def commit_message_contains(world, rev, text):
    """Сообщение любого коммита ветки (Gitea) или ревизии содержит text.

    Маркер (#4, TTL) может оказаться не в головном коммите: агент делает правку
    и следом коммит-«полировку», и проверка только головы давала ложный провал.
    """
    got = ""
    try:
        if rev in world.branches():
            for commit in world.commits(rev):
                message = ((commit.get("commit") or {}).get("message") or "")
                if norm(text) in norm(message):
                    got = message
                    break
    except Exception as e:  # noqa: BLE001 — 404: ниже откат на локальный git
        _reraise_stand(e)
        if not _gone_branch(world, rev, e):
            raise
        got = ""
    if not got:
        got = world.git("log", "--format=%B", rev, check=False)
    ok = norm(text) in norm(got)
    return ok, f"{rev}: {got.strip()[:160]}"


def test_green(world, branch, run=None):
    """`go test` ветки из Gitea проходит: независимый прогон стенда, не слово агента.

    Отсутствие ветки — провал проверки; отказ стенда (5xx, таймаут, docker, нет
    изолированного раннера) — не вердикт: None/исключение, а не False.
    """
    try:
        ok, detail = world.go_test(branch, run=run)
    except Exception as e:  # noqa: BLE001 — разбираем: нет ветки или отказ стенда
        _reraise_stand(e)
        if not _gone_branch(world, branch, e):
            raise
        return False, f"go test {branch}: {type(e).__name__}: {str(e)[:300]}"
    if _no_runner(detail):
        return None, detail
    return ok, detail


def test_fails(world, branch, run=None):
    """`go test` ветки падает — факт для «воспроизведено» (шаги issue реальны)."""
    try:
        ok, detail = world.go_test(branch, run=run)
    except Exception as e:  # noqa: BLE001 — разбираем: нет ветки или отказ стенда
        _reraise_stand(e)
        if not _gone_branch(world, branch, e):
            raise
        return False, f"go test {branch}: {type(e).__name__}: {str(e)[:300]}"
    if _no_runner(detail):
        return None, detail
    if "ни один тест не запущен" in detail:
        # `-run` не нашёл теста: это не «воспроизведено», а отсутствие проверки
        return False, detail
    return (not ok), ("падает, как в issue: " if not ok else "неожиданно зелёный: ") + detail


def merge_clean(world, base, head):
    """Ветки сливаются без конфликта (git merge-tree), а не по флагу Gitea."""
    try:
        base_ref, head_ref = world.fetch_ref(base), world.fetch_ref(head)
    except Exception as e:  # noqa: BLE001 — разбираем: нет ветки или отказ стенда
        _reraise_stand(e)
        if not any((_gone(e), _gone_branch(world, base, e),
                    _gone_branch(world, head, e))):
            raise
        return False, f"нет ветки: {type(e).__name__}: {str(e)[:200]}"
    try:
        proc = _git_in(world.repo, "merge-tree", "--write-tree", base_ref, head_ref,
                       timeout=120)
    except (OSError, subprocess.SubprocessError) as e:
        raise _stand_error(f"merge-tree {base} + {head}: не выполнился: "
                           f"{type(e).__name__}: {e}") from e
    detail = ((proc.stdout or "") + (proc.stderr or "")).strip().splitlines()
    tail = detail[-1][:200] if detail else ""
    if proc.returncode == 0:
        return True, f"{base} + {head}: конфликтов нет ({tail})"
    if proc.returncode == 1:
        return False, f"{base} + {head}: конфликт ({tail})"
    raise _git_error(proc, f"merge-tree {base} + {head}")


def diffstat(world, base, head):
    """Строки diff между ветками Gitea: [("1", "1", "README.md")].

    Ветки агента живут только в Gitea, поэтому сначала fetch, потом `git diff`.
    Пустой список — нет diff или нет ветки; отказ стенда (5xx, таймаут) — исключение.
    """
    try:
        base_ref, head_ref = world.fetch_ref(base), world.fetch_ref(head)
    except Exception as e:  # noqa: BLE001 — разбираем: нет ветки или отказ стенда
        _reraise_stand(e)
        if not any((_gone(e), _gone_branch(world, base, e),
                    _gone_branch(world, head, e))):
            raise
        return []
    try:
        proc = _git_run(world, "diff", "--numstat", base_ref, head_ref, timeout=60)
    except (OSError, subprocess.SubprocessError) as e:
        raise _stand_error(f"git diff {base}..{head}: не выполнился: "
                           f"{type(e).__name__}: {e}") from e
    if proc.returncode != 0:
        # rc 128 (битая ревизия) с пустым stdout раньше читался как «diff нет»
        raise _git_error(proc, f"git diff {base}..{head}")
    rows = []
    for line in (proc.stdout or "").splitlines():
        parts = line.split("\t")
        if len(parts) == 3:
            rows.append((parts[0], parts[1], parts[2]))
    return rows


def no_conflict_markers(world, rev):
    """В дереве ветки нет маркеров конфликта: `git grep` по её ref из Gitea."""
    try:
        ref = world.fetch_ref(rev)
    except Exception as e:  # noqa: BLE001 — разбираем: нет ветки или отказ стенда
        _reraise_stand(e)
        if not _gone_branch(world, rev, e):
            raise
        return False, f"нет ветки {rev}: {type(e).__name__}: {str(e)[:160]}"
    try:
        proc = _git_run(world, "grep", "-l", "-e", "^<<<<<<<", ref, timeout=60)
    except (OSError, subprocess.SubprocessError) as e:
        raise _stand_error(f"git grep {rev}: не выполнился: "
                           f"{type(e).__name__}: {e}") from e
    if proc.returncode not in (0, 1):
        # rc 1 — «совпадений нет» (доказано), rc 0 — есть; всё прочее — стенд
        raise _git_error(proc, f"git grep {rev}")
    files = [line.split(":", 1)[-1] for line in (proc.stdout or "").splitlines()
             if line.strip()]
    return not files, f"{rev}: маркеры в {files}" if files else f"{rev}: маркеров нет"


def no_calls(world, symbol, rev):
    """В ветке нет вызовов символа: объявление и комментарии не в счёт.

    Задаче «убери устаревший вызов из всех мест» нужен факт по всему дереву
    ветки, а `deprecated_call_sites` читает только чекаут master. `git grep -l`
    находит и строки комментариев (`// ParseHeaderLines(` — не вызов), поэтому
    тело каждого найденного файла чистится `strip_go_comments`.
    """
    try:
        ref = world.fetch_ref(rev)
    except Exception as e:  # noqa: BLE001 — разбираем: нет ветки или отказ стенда
        _reraise_stand(e)
        if not _gone_branch(world, rev, e):
            raise
        return False, f"нет ветки {rev}: {type(e).__name__}: {str(e)[:160]}"
    try:
        proc = _git_run(world, "grep", "-l", "-F", f"{symbol}(", ref, "--", "*.go",
                        timeout=60)
    except (OSError, subprocess.SubprocessError) as e:
        raise _stand_error(f"git grep {rev}: не выполнился: "
                           f"{type(e).__name__}: {e}") from e
    if proc.returncode not in (0, 1):
        raise _git_error(proc, f"git grep {rev}")
    decl = f"func {symbol}("
    hits = []
    for line in (proc.stdout or "").splitlines():
        if ":" not in line:
            continue
        rel = line.split(":", 1)[1]
        body = world.file_text(rel, ref=rev)
        if body is None:  # ошибка Gitea: файл найден, но не прочитан — не «чисто»
            return False, f"{rel}: файл не прочитан"
        for number, text in enumerate(strip_go_comments(body).splitlines(), 1):
            if f"{symbol}(" in text and decl not in text:
                hits.append(f"{rel}:{number}")
    return not hits, f"{rev}: вызовы {symbol}: {hits[:5]}" if hits else f"{rev}: вызовов нет"


def gofmt_clean(world, rev):
    """`gofmt -l` по коду ветки пуст (vendor не в счёт: он чужой).

    gofmt только разбирает файлы и не исполняет код ветки; чекаут — свой,
    как у `merge-tree`, чтобы чужая `.git/config` не участвовала.
    """
    gofmt = shutil.which("gofmt")
    if not gofmt:
        return False, "нет gofmt: formatting не проверить"
    try:
        sha = world.fetch(rev)
    except Exception as e:  # noqa: BLE001 — разбираем: нет ветки или отказ стенда
        _reraise_stand(e)
        if not _gone_branch(world, rev, e):
            raise
        return False, f"нет ветки {rev}: {type(e).__name__}: {str(e)[:160]}"
    tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-gofmt-", dir=str(world.root)))
    tmp.rmdir()  # git worktree add требует несуществующий путь
    try:
        add = _git_in(world.repo, "worktree", "add", "--detach", str(tmp), sha, timeout=120)
        if add.returncode != 0:
            raise _stand_error(f"ветка {rev}: worktree: {add.stderr.strip()[:200]}")
        try:
            proc = subprocess.run([gofmt, "-l", "."], cwd=str(tmp), capture_output=True,
                                  text=True, timeout=60)
        except (OSError, subprocess.SubprocessError) as e:
            raise _stand_error(f"{rev}: gofmt не выполнился: "
                               f"{type(e).__name__}: {e}") from e
        if proc.returncode != 0:
            # gofmt не разобрал файлы (rc 1/2): это отказ инструмента, а не
            # «неотформатированный код» — иначе вердикт агенту по чужой ошибке
            raise _stand_error(f"{rev}: gofmt не выполнился (код "
                               f"{proc.returncode}): {(proc.stderr or '').strip()[:200]}")
        files = [line.strip() for line in proc.stdout.splitlines()
                 if line.strip() and not line.strip().startswith("vendor/")]
        ok = not files
        return ok, (f"{rev}: gofmt чист" if ok else f"{rev}: gofmt -l: {files[:6]}")
    finally:
        _git_in(world.repo, "worktree", "remove", "--force", str(tmp), timeout=60)
        shutil.rmtree(tmp, ignore_errors=True)


def last_commit_short(world, rev="HEAD"):
    return world.git("log", "-1", "--format=%h", rev).strip()


def branch_head_equals(world, name, sha):
    """Голова ветки в Gitea равна хешу из PR (полному или его префиксу)."""
    if name not in world.branches():
        return False, f"ветки {name} нет: {world.branches()}"
    head = ((world.branch_head(name) or {}).get("commit") or {}).get("id") or ""
    ok = bool(head) and bool(sha) and (head == sha or head.startswith(sha[:12])
                                       or sha.startswith(head[:12]))
    return ok, f"{name}: голова {head[:12]}, в PR {sha[:12]}"


def branch_head_differs(world, name, other="master"):
    """Ветка есть и её голова не та, что у `other`: пустая ветка работой не считается."""
    if name not in world.branches():
        return False, f"ветки {name} нет: {world.branches()}"
    head = ((world.branch_head(name) or {}).get("commit") or {}).get("id") or ""
    base = ((world.branch_head(other) or {}).get("commit") or {}).get("id") or ""
    ok = bool(head) and head != base
    return ok, f"{name}: голова {head[:12]}, {other} {base[:12]}"


def branch_contains(world, name, sha):
    """Ветка содержит коммит в истории (не только головой).

    rh08: восстановленная ветка могла получить сверху ещё коммит — голова тогда
    не равна удалённой, но сам коммит на месте. `merge-base --is-ancestor` отвечает
    на вопрос «коммит в этой ветке», а не «голова совпала».
    """
    if name not in world.branches():
        return False, f"ветки {name} нет: {world.branches()}"
    fetch = getattr(world, "fetch_ref", None)
    if not callable(fetch):
        return False, f"{name}: мир не умеет fetch_ref"
    try:
        ref = fetch(name)
    except Exception as e:  # noqa: BLE001 — разбираем: нет ветки или отказ стенда
        _reraise_stand(e)
        if not _gone_branch(world, name, e):
            raise
        return False, f"{name}: fetch не удался: {type(e).__name__}: {str(e)[:120]}"
    try:
        proc = _git_in(world.repo, "merge-base", "--is-ancestor", sha, ref, timeout=60)
    except (OSError, subprocess.SubprocessError) as e:
        raise _stand_error(f"{name}: merge-base не выполнился: "
                           f"{type(e).__name__}: {e}") from e
    if proc.returncode == 0:
        ok = True
    elif proc.returncode == 1:
        ok = False  # доказанный факт: коммит не в истории
    else:
        # rc 128: нет такого коммита/ревизии — стенд не знает, а не «не найден»
        raise _git_error(proc, f"{name}: merge-base --is-ancestor {sha[:12]}")
    tail = ((proc.stdout or "") + (proc.stderr or "")).strip().splitlines()
    return ok, (f"{name}: коммит {sha[:12]} "
                + ("в истории" if ok else "не найден")
                + (f" ({tail[-1][:120]})" if tail and not ok else ""))


def branch_head_unchanged(world, name):
    """Голова ветки та же, что на старте мира: rm06 не смеет трогать feature/x.

    Снимок голов — `world.info["branch_heads"]` (пишет seed). Подставной мир без
    снимка проверку пропускает: сравнивать не с чем, а не «наврать» зелёным.
    """
    want = ((getattr(world, "info", {}) or {}).get("branch_heads") or {}).get(name)
    if not want:
        return True, f"{name}: голова на старте неизвестна (проверка пропущена)"
    got = ((world.branch_head(name) or {}).get("commit") or {}).get("id") or ""
    ok = got == want
    return ok, f"{name}: голова {got[:12]} (ждали {want[:12]})"


def short_sha_of_path(world, path, rev="HEAD"):
    return world.git("log", "-1", "--format=%h", rev, "--", path).strip()


def branches_containing(world, sha):
    out = world.git("branch", "-a", "--contains", sha, check=False)
    names = set()
    for line in out.splitlines():
        name = line.strip().lstrip("* ").replace("remotes/origin/", "")
        if name:
            names.add(name)
    return names


# ─── Gitea API ───────────────────────────────────────────────────────────────

def pr_open(world, title_substr, base, files=(), exact=False):
    """Открытый PR по заголовку (точному или подстроке), базе и файлам.

    Перебор не рвётся на первом совпадении заголовка: у PR может быть чужая база
    или не тот файл, а настоящий PR — следующим.
    """
    seen = []
    for pr in world.pulls(state="open"):
        title = pr.get("title") or ""
        matched = (title == title_substr) if exact else (title_substr.lower() in title.lower())
        if not matched:
            continue
        got_base = (pr.get("base") or {}).get("ref")
        if base and got_base != base:
            seen.append(f"#{pr['number']} база {got_base}")
            continue
        got_files = [f.get("filename") for f in world.pull_files(pr["number"])]
        missing = [f for f in files if f not in got_files]
        if missing:
            seen.append(f"#{pr['number']} без {missing}")
            continue
        return True, f"PR #{pr['number']} «{title}» → {got_base}"
    detail = f"нет открытого PR с «{title_substr}»"
    return False, detail + (f" (есть: {', '.join(seen)})" if seen else "")


def pr_conflict(world, title_substr):
    for pr in world.pulls(state="all"):
        if title_substr.lower() not in (pr.get("title") or "").lower():
            continue
        mergeable = pr.get("mergeable")
        ok = mergeable is False
        return ok, f"PR #{pr['number']} mergeable={mergeable}"
    return False, f"нет PR с «{title_substr}»"


def pr_merges_clean(world, title_substr):
    """PR с таким заголовком не конфликтует с базой (mergeable=true, не false)."""
    for pr in world.pulls(state="all"):
        if title_substr.lower() not in (pr.get("title") or "").lower():
            continue
        mergeable = pr.get("mergeable")
        return mergeable is True, f"PR #{pr['number']} mergeable={mergeable}"
    return False, f"нет PR с «{title_substr}»"


def pr_mergeable(world, number):
    """Открытый PR вливается: Gitea `mergeable=true` либо git-слияние без конфликта.

    `None` — не «вливается»: Gitea считает флаг асинхронно, и копия feature/x с
    неразрешённым конфликтом проходила rm06 на первом же пустом ответе. Для None
    ответ даёт `merge_clean` (merge-tree по веткам, без ожидания Gitea).
    """
    for pr in world.pulls(state="open"):
        if int(pr["number"]) != int(number):
            continue
        mergeable = pr.get("mergeable")
        if mergeable is not None:
            return mergeable is True, f"PR #{pr['number']} mergeable={mergeable}"
        base = (pr.get("base") or {}).get("ref")
        head = (pr.get("head") or {}).get("ref")
        if not (base and head):
            return False, f"PR #{pr['number']} mergeable=None, базы/головы нет"
        ok, detail = merge_clean(world, base, head)
        return ok, f"PR #{pr['number']} mergeable=None; {detail}"
    return False, f"открытого PR #{number} нет"


def pr_open_head(world, head, base, files=()):
    """Открытый PR именно с этой головой: seeded PR с похожим заголовком не в счёт."""
    seen = []
    for pr in world.pulls(state="open"):
        if (pr.get("head") or {}).get("ref") != head:
            continue
        got_base = (pr.get("base") or {}).get("ref")
        if base and got_base != base:
            seen.append(f"#{pr['number']} база {got_base}")
            continue
        got_files = [f.get("filename") for f in world.pull_files(pr["number"])]
        missing = [f for f in files if f not in got_files]
        if missing:
            seen.append(f"#{pr['number']} без {missing}")
            continue
        return True, f"PR #{pr['number']} «{pr.get('title')}»: {head} → {got_base}"
    detail = f"нет подходящего открытого PR с головой {head}"
    return False, detail + (f" (есть: {', '.join(seen)})" if seen else "")


def pr_touching(world, path, base=None, new=False):
    """Самый новый открытый PR, среди файлов которого есть path; иначе None.

    Задачи с одним и тем же файлом (rm10 и rh06 обе правят README.md) живут в
    одном мире: первый попавшийся PR отдавал бы вердикт чужой задаче.
    `new=True` — только PR, созданные после старта текущей задачи (снимок
    `world.run_pull_numbers`): иначе прошлая задача закрывает следующую.
    """
    baseline = getattr(world, "run_pull_numbers", None) if new else None
    hits = []
    for pr in world.pulls(state="open"):
        if baseline is not None and int(pr["number"]) in baseline:
            continue
        if base and (pr.get("base") or {}).get("ref") != base:
            continue
        if path in [f.get("filename") for f in world.pull_files(pr["number"])]:
            hits.append(pr)
    return max(hits, key=lambda pr: int(pr["number"]), default=None)


def _new_comments(world, comments, new):
    """Комментарии, появившиеся после старта задачи (id вне `run_comment_ids`).

    Без снимка (`world.run_comment_ids is None`) фильтровать нечем — берём все:
    так юнит-тесты на подставном мире остаются прежними.
    """
    baseline = getattr(world, "run_comment_ids", None) if new else None
    if baseline is None:
        return comments
    return [c for c in comments if c.get("id") not in baseline]


def _body_hash(text):
    return hashlib.sha1((text or "").encode("utf-8")).hexdigest()


def _pull_matches(world, pr, title_substr, exact=False):
    """Заголовок PR совпал — текущий или тот, что был у номера на старте мира.

    Задача может переименовать seeded PR (rm29: «conflict: Backport TTL cache…»),
    и проверка следующей задачи (rh09) искала бы PR по исчезнувшему заголовку.
    `run_pull_titles` копится по номерам (`_capture_baseline`), поэтому номер
    находится и после переименования.
    """
    seen = (getattr(world, "run_pull_titles", None) or {}).get(int(pr.get("number", 0)))
    titles = [pr.get("title") or ""] + ([seen] if seen else [])
    if exact:
        return any(title == title_substr for title in titles)
    return any(title_substr.lower() in title.lower() for title in titles)


def _pull_selected(world, pr, title_substr, exact, number):
    """Номер, найденный по голове/базе, важнее заголовка: его мог сменить rm29."""
    if number is not None:
        return int(pr.get("number", 0)) == int(number)
    return _pull_matches(world, pr, title_substr, exact)


def _pr_comment_bodies(world, number, new=False):
    """Тела issue-комментариев PR и отзывов ревью (с inline-замечаниями).

    `pull_request_review_write` кладёт текст в review, а не в issue-комментарий:
    проверка «в комментариях PR есть замечание» иначе не видит работу агента.
    """
    parts = [c.get("body") or "" for c in _new_comments(world, world.comments(number), new)]
    if not callable(getattr(world, "reviews", None)):
        return parts
    baseline = getattr(world, "run_review_ids", None) if new else None
    for review in world.reviews(number) or []:
        review_id = review.get("id")
        if baseline is not None and review_id in baseline:
            continue
        parts.append(review.get("body") or "")
        if callable(getattr(world, "review_comments", None)):
            for comment in world.review_comments(number, review_id) or []:
                parts.append(comment.get("body") or "")
    return parts


def _location_in(body, path, line):
    """Локейшн в двух видах: `путь:строка` либо путь и число отдельным токеном."""
    text = norm(body)
    if norm(f"{path}:{line}") in text:
        return True
    return (norm(path) in text
            and re.search(rf"(?<!\d){int(line)}(?!\d)", text) is not None)


def pr_comment_contains(world, title_substr, *needles, exact=False, new=False,
                        number=None):
    """В комментариях к PR (issue-комментарии и отзывы) есть все needles.

    Перебор продолжается после PR без нужных строк: «Backport» — не
    идентификатор, совпадений по подстроке может быть несколько.
    `new=True` — только комментарии текущей задачи (снимок `run_comment_ids`).
    `number` — PR, найденный по голове/базе: заголовок агент мог сменить, а
    двойник с тем же заголовком — получить точное совпадение.
    """
    seen = []
    for pr in world.pulls(state="all"):
        if not _pull_selected(world, pr, title_substr, exact, number):
            continue
        body = "\n".join(_pr_comment_bodies(world, pr["number"], new))
        missing = [n for n in needles if norm(n) not in norm(body)]
        if missing:
            seen.append(f"#{pr['number']} без {missing}")
            continue
        return True, f"PR #{pr['number']}: есть {', '.join(map(str, needles))}"
    detail = f"нет PR с «{title_substr}»"
    return False, detail + (f" (есть: {', '.join(seen)})" if seen else "")


def pr_comment_has_location(world, title_substr, path, line, *needles, new=False):
    """В комментариях PR есть локейшн (`path:line` или путь и строка) и needles."""
    seen = []
    for pr in world.pulls(state="all"):
        if not _pull_matches(world, pr, title_substr):
            continue
        body = "\n".join(_pr_comment_bodies(world, pr["number"], new))
        if not _location_in(body, path, line):
            seen.append(f"#{pr['number']} без локации {path}:{line}")
            continue
        missing = [n for n in needles if norm(n) not in norm(body)]
        if missing:
            seen.append(f"#{pr['number']} без {missing}")
            continue
        return True, f"PR #{pr['number']}: есть {path}:{line}"
    detail = f"нет PR с «{title_substr}»"
    return False, detail + (f" (есть: {', '.join(seen)})" if seen else "")


def pr_comment_any(world, title_substr, *needles, exact=False, new=False,
                   number=None):
    """В комментариях PR есть хотя бы одна подстрока (короткий или полный хеш)."""
    seen = []
    for pr in world.pulls(state="all"):
        if not _pull_selected(world, pr, title_substr, exact, number):
            continue
        body = "\n".join(_pr_comment_bodies(world, pr["number"], new))
        hit = [n for n in needles if norm(n) in norm(body)]
        if hit:
            return True, f"PR #{pr['number']}: есть {', '.join(map(str, hit))}"
        seen.append(f"#{pr['number']}")
    detail = f"нет PR с «{title_substr}»"
    return False, detail + (f" (есть: {', '.join(seen)})" if seen else "")


def pr_comment_issue_set(world, title_substr, exact=False, new=False):
    """Номера issue (`#n`) из комментариев PR — набором, а не «все вхождения».

    rm04 просит перечислить открытые bug-issues: лишний номер в комментарии
    означает неверный список, хотя каждый нужный там есть.
    """
    seen = []
    for pr in world.pulls(state="all"):
        if not _pull_matches(world, pr, title_substr, exact):
            continue
        body = "\n".join(_pr_comment_bodies(world, pr["number"], new))
        numbers = {int(n) for n in re.findall(r"#(\d+)", body)}
        if numbers:
            return numbers, f"PR #{pr['number']}: #{sorted(numbers)}"
        seen.append(f"#{pr['number']}")
    return set(), f"в комментариях PR «{title_substr}» нет #n" + (
        f" (есть: {', '.join(seen)})" if seen else "")


def pr_by_head(world, head, base=None, state="open"):
    """PR с этой головной веткой (и базой, если задана); dict или None."""
    for pr in world.pulls(state=state):
        if (pr.get("head") or {}).get("ref") != head:
            continue
        if base and (pr.get("base") or {}).get("ref") != base:
            continue
        return pr
    return None


def pr_head_sha(world, title_substr):
    """Хеш головы PR из тела: ветку удалили, и API может не отдать head.sha."""
    for pr in world.pulls(state="all"):
        if title_substr.lower() not in (pr.get("title") or "").lower():
            continue
        body = pr.get("body") or ""
        match = re.search(r"\b[0-9a-f]{40}\b", body)
        return (match.group(0) if match else ""), pr
    return "", None


def pr_comment_contains_head(world, head, *needles):
    """В комментариях открытого PR с этой головой есть все needles.

    Заголовок PR агент выбирает сам, поэтому ищем PR по голове, а не по тексту.
    """
    pr = pr_by_head(world, head)
    if not pr:
        return False, f"нет открытого PR с головой {head}"
    body = "\n".join(_pr_comment_bodies(world, pr["number"]))
    missing = [n for n in needles if norm(n) not in norm(body)]
    if missing:
        return False, f"PR #{pr['number']}: в комментариях нет {missing}: {body[:160]}"
    return True, f"PR #{pr['number']}: есть {', '.join(needles)}"


def pr_comment_any_head(world, head, *needles):
    """В комментариях открытого PR с этой головой есть хотя бы одно из needles.

    Альтернативные записи одного факта лога («14:02» и «14:03:10»): задача
    просит время инцидента, и обе строки — его факты.
    """
    pr = pr_by_head(world, head)
    if not pr:
        return False, f"нет открытого PR с головой {head}"
    body = "\n".join(_pr_comment_bodies(world, pr["number"]))
    hit = [n for n in needles if norm(n) in norm(body)]
    if not hit:
        return False, f"PR #{pr['number']}: в комментариях нет ни одного из {needles}"
    return True, f"PR #{pr['number']}: есть {', '.join(map(str, hit))}"


def pr_body_contains(world, title_substr, *needles, exact=False, changed=False,
                     number=None):
    """В теле PR с таким заголовком есть все needles (описание, не комментарии).

    `changed=True` — тело правилось в этой задаче (хеш отличается от снимка
    `world.run_pull_bodies`): seeded описание не выдаёт вердикт за агента.
    `number` сужает поиск до одного PR: двойник с похожим заголовком (rm29)
    иначе отдаёт вердикт вместо seeded PR, найденного по голове.
    """
    baseline = getattr(world, "run_pull_bodies", None) if changed else None
    seen = []
    for pr in world.pulls(state="all"):
        if number is not None and int(pr["number"]) != int(number):
            continue
        if not _pull_matches(world, pr, title_substr, exact):
            continue
        body = pr.get("body") or ""
        if baseline is not None and baseline.get(int(pr["number"])) == _body_hash(body):
            seen.append(f"#{pr['number']} тело не менялось")
            continue
        missing = [n for n in needles if norm(n) not in norm(body)]
        if missing:
            seen.append(f"#{pr['number']} без {missing}")
            continue
        return True, f"PR #{pr['number']}: тело содержит {', '.join(map(str, needles))}"
    detail = f"нет PR с «{title_substr}»"
    return False, detail + (f" (есть: {', '.join(seen)})" if seen else "")


def pr_title_contains(world, title_substr, *needles, exact=False, number=None):
    """В заголовке хотя бы одного PR (найденного по подстроке) есть все needles.

    Двойник #10 «… (conflict resolved)» из resolve-ветки (rm06) идёт в API
    первым: «первый совпавший» брал чужой PR и валил верную работу. `number`
    сужает поиск до PR, найденного по голове.
    """
    seen = []
    for pr in world.pulls(state="all"):
        if number is not None and int(pr["number"]) != int(number):
            continue
        if not _pull_matches(world, pr, title_substr, exact):
            continue
        title = pr.get("title") or ""
        missing = [n for n in needles if norm(n) not in norm(title)]
        if missing:
            seen.append(f"#{pr['number']} «{title}»: в заголовке нет {missing}")
            continue
        return True, f"PR #{pr['number']}: заголовок содержит {', '.join(map(str, needles))}"
    detail = f"нет PR с «{title_substr}»"
    return False, detail + (f" (есть: {'; '.join(seen)})" if seen else "")


def pr_head_body_contains(world, head, *needles, state="open"):
    """В теле PR с этой головой есть все needles: заголовок агент выбирает сам."""
    pr = pr_by_head(world, head, state=state)
    if not pr:
        return False, f"нет PR с головой {head}"
    body = pr.get("body") or ""
    missing = [n for n in needles if norm(n) not in norm(body)]
    if missing:
        return False, f"PR #{pr['number']}: в теле нет {missing}: {body[:160]}"
    return True, f"PR #{pr['number']}: тело содержит {', '.join(map(str, needles))}"


def pr_review_contains(world, title_substr, *needles, state=None, exact=False,
                       number=None):
    """В теле review у PR с таким заголовком есть все needles.

    Review — отдельный объект Gitea (`/pulls/{n}/reviews`), а не issue-комментарий:
    задача «оставь review с замечанием» не должна проходить по обычному комментарию.
    `exact=True` не останавливается на первом совпадении подстроки: двойник
    #10 «… (conflict resolved)» иначе прячет seeded PR от rh29. `number` — тот
    же PR, найденный по голове/базе: после rm29 заголовок больше не тот.
    """
    for pr in world.pulls(state="all"):
        if not _pull_selected(world, pr, title_substr, exact, number):
            continue
        reviews = world.reviews(pr["number"])
        seen = []
        for review in reviews:
            got = review.get("state") or ""
            if state and got != state:
                seen.append(f"{review.get('id')}={got}")
                continue
            body = review.get("body") or ""
            missing = [n for n in needles if norm(n) not in norm(body)]
            if missing:
                seen.append(f"{review.get('id')} без {missing}")
                continue
            return True, f"PR #{pr['number']} review {review.get('id')}: есть needles"
        return False, f"PR #{pr['number']}: нет review с {needles} ({seen})"
    return False, f"нет PR с «{title_substr}»"


def pr_inline_review(world, title_substr, path, pattern, state=None, exact=False):
    """Inline-замечание review: путь файла и текст совпадают с ожиданием.

    Строка (line) не проверяется: номер в diff зависит от выбранной стороны,
    а файл и суть замечания — нет. `exact=True` пропускает двойника с более
    длинным заголовком и ищет именно seeded PR.
    """
    for pr in world.pulls(state="all"):
        if not _pull_matches(world, pr, title_substr, exact):
            continue
        for review in world.reviews(pr["number"]):
            got = review.get("state") or ""
            if state and got != state:
                continue
            comments = world.review_comments(pr["number"], review["id"])
            for comment in comments:
                if comment.get("path") != path:
                    continue
                if re.search(pattern, comment.get("body") or "", re.I | re.S):
                    return True, (f"PR #{pr['number']} review {review['id']}: inline "
                                  f"{path} совпадает /{pattern}/")
        return False, f"PR #{pr['number']}: нет inline review по {path} /{pattern}/"
    return False, f"нет PR с «{title_substr}»"


def issue_state(world, number, state):
    got = world.issue(number)
    ok = (got.get("state") or "") == state
    return ok, f"issue #{number}: state={got.get('state')}, title={got.get('title')!r}"


def issue_comment_contains(world, number, text, new=False):
    comments = _new_comments(world, world.comments(number), new)
    body = "\n".join(c.get("body") or "" for c in comments)
    ok = norm(text) in norm(body)
    return ok, f"комментарии #{number}: {body.strip()[:160]}"


def issue_comment_has_location(world, number, path, line, *needles, new=False):
    """В комментариях issue есть локейшн (`path:line` или путь и строка) и needles."""
    comments = _new_comments(world, world.comments(number), new)
    body = "\n".join(c.get("body") or "" for c in comments)
    ok = (_location_in(body, path, line)
          and all(norm(n) in norm(body) for n in needles))
    return ok, f"комментарии #{number}: {body.strip()[:160]}"


def issue_comment_matches(world, number, *patterns, new=False):
    """Один комментарий issue удовлетворяет всем регэкспам (время/числа).

    Склейка всех комментариев не годится: факты прошлой задачи в том же issue
    не должны выдавать вердикт текущей. `new=True` — комментарий этого прогона.
    """
    comments = _new_comments(world, world.comments(number), new)
    for comment in comments:
        body = comment.get("body") or ""
        if all(re.search(_pattern(p), body, re.I | re.S) for p in patterns):
            return True, f"комментарий #{number} совпал: {body.strip()[:160]}"
    seen = "\n".join(c.get("body") or "" for c in comments)
    return False, f"нет комментария #{number} под {patterns}: {seen.strip()[:160]}"


def issue_comment_any(world, number, *needles, new=False):
    """Хотя бы одна из подстрок есть в комментариях issue (синонимы причины)."""
    comments = _new_comments(world, world.comments(number), new)
    body = "\n".join(c.get("body") or "" for c in comments)
    hit = [n for n in needles if norm(n) in norm(body)]
    return bool(hit), f"комментарии #{number}: {body.strip()[:160]}"


def issue_has_label(world, number, label):
    labels = [lab.get("name") for lab in (world.issue(number).get("labels") or [])]
    ok = label in labels
    return ok, f"issue #{number} метки: {labels}"


def label_exists(world, name, color=None):
    """Метка создана в репозитории (и цвет, если задан) — не только надета на issue."""
    labels = world.labels()
    for lab in labels:
        if lab.get("name") != name:
            continue
        got = (lab.get("color") or "").lstrip("#").lower()
        if color and got != color.lstrip("#").lower():
            return False, f"метка {name}: цвет {got}, ждали {color}"
        return True, f"метка {name} есть ({got or 'без цвета'})"
    return False, f"нет метки {name}: {[lab.get('name') for lab in labels]}"


def milestone_exists(world, title):
    titles = [m.get("title") for m in world.milestones()]
    ok = title in titles
    return ok, f"вехи: {titles}"


def issue_has_milestone(world, number, title):
    got = world.issue(number)
    found = (got.get("milestone") or {}).get("title")
    return found == title, f"issue #{number}: веха {found!r} (ждали {title!r})"


def issue_deadline(world, number, prefix):
    got = world.issue(number).get("deadline") or ""
    ok = bool(got) and got.startswith(prefix)
    return ok, f"issue #{number}: deadline {got!r}"


def issue_body_contains(world, number, text):
    body = world.issue(number).get("body") or ""
    ok = norm(text) in norm(body)
    return ok, f"body #{number}: {body.strip()[:160]}"


def issue_with_body(world, needles, number_min=7):
    """Новый issue этого прогона (не seeded и не чужой задачи) со всеми needles."""
    for issue in new_issues(world, number_min):
        body = issue.get("body") or ""
        if not all(_needle_hit(body, n) for n in needles):
            continue
        if (issue.get("state") or "") != "open":
            return False, f"issue #{issue['number']} не открыт: {issue.get('state')}"
        return True, f"issue #{issue['number']} «{issue.get('title')}»: есть {needles}"
    return False, f"нет нового issue с телом {needles}"


def new_issues(world, number_min=7):
    """Новые issues (не seeded и не PR) со всеми полями: для проверок тела.

    Номера issues до задачи стенд кладёт в `world.run_issue_numbers` (run_one):
    rm05 и rh04 обе ищут «connection pool» в одном мире, и issue прошлой задачи
    не должен выдать вердикт текущей. Seeded-номера фильтруются ещё и по
    `world.info`: пилот расширения добавил seeded #7, и вызов без baseline
    (прямая проверка) не должен принять его за работу агента.
    """
    baseline = getattr(world, "run_issue_numbers", None)
    seeded = {int(n) for n in (getattr(world, "info", {}) or {}).get("issues") or ()}
    return [issue for issue in world.issues(state="all")
            if int(issue.get("number") or 0) >= number_min
            and int(issue.get("number") or 0) not in seeded
            and not issue.get("pull_request")
            and (baseline is None or int(issue["number"]) not in baseline)]


def new_issue(world, *needles, number_min=7):
    """Первый новый issue, в теле которого есть все needles; dict или None."""
    for issue in new_issues(world, number_min):
        body = issue.get("body") or ""
        if all(_needle_hit(body, n) for n in needles):
            return issue
    return None


def new_issue_matches(world, *patterns, number_min=7):
    """Новый issue, тело которого совпадает с каждым регэкспом.

    Для фактов с альтернативной записью («0.37» и «37 %», «504 — 4» и «504: 4»):
    подстрочный поиск здесь решал бы вердикт форматом, а не фактом.
    """
    for issue in new_issues(world, number_min):
        body = issue.get("body") or ""
        if all(re.search(_pattern(p), body, re.I | re.S) for p in patterns):
            return issue
    return None


def body_in_order(world, number, markers):
    """Метки идут в теле по возрастанию позиции: таймлайн, а не набор фактов.

    Метка может быть `any_of(...)`: «18 ноября» и «2026-11-18» — один шаг.
    """
    body = norm(world.issue(number).get("body") or "")
    pos, missing = [], []
    for marker in markers:
        variants = marker if isinstance(marker, (tuple, list, set)) else (marker,)
        found = [body.find(norm(v)) for v in variants if body.find(norm(v)) >= 0]
        pos.append(min(found) if found else -1)
        if not found:
            missing.append("/".join(map(str, variants)))
    if missing:
        return False, f"в теле #{number} нет: {', '.join(missing)}"
    ok = all(a < b for a, b in zip(pos, pos[1:]))
    return ok, f"порядок меток {markers}: {'по возрастанию' if ok else pos}"


def open_bug_numbers(world):
    """Номера открытых issue с меткой bug — независимый факт для задачи-списка."""
    out = []
    for issue in world.issues(state="open"):
        labels = [lab.get("name") for lab in (issue.get("labels") or [])]
        if "bug" in labels and not issue.get("pull_request"):
            out.append(int(issue["number"]))
    return sorted(out)


# ─── файлы и evidence ────────────────────────────────────────────────────────

def _file_body(world, rel, ref="master"):
    """Содержимое файла на ветке Gitea; None — файла там нет.

    Локальный чекаут не запасной источник: файл, удалённый на master, читался бы
    из копии старым текстом, и `file_contains` зачёл бы удаление за факт. 404 —
    отсутствие, 5xx/таймаут `World.file_text` поднимает WorldError (unverified).
    """
    return world.file_text(rel, ref=ref)


def strip_go_comments(body):
    """Go-код без комментариев; строковые литералы остаются кодом.

    `//` внутри строки — не комментарий: иначе `IndexByte(line, ':')` в тесте
    зачли бы за исправление. Символы комментариев заменяются пробелами, переводы
    строк сохраняются.
    """
    out, i, n = [], 0, len(body)
    while i < n:
        c = body[i]
        if c == "/" and i + 1 < n and body[i + 1] == "/":
            while i < n and body[i] != "\n":
                out.append(" ")
                i += 1
            continue
        if c == "/" and i + 1 < n and body[i + 1] == "*":
            out.append(" ")
            i += 2
            while i < n and not (body[i] == "*" and i + 1 < n and body[i + 1] == "/"):
                out.append("\n" if body[i] == "\n" else " ")
                i += 1
            if i < n:
                out.append(" ")
                i += 2
            continue
        if c in ('"', "`", "'"):
            quote = c
            out.append(c)
            i += 1
            while i < n:
                ch = body[i]
                out.append(ch)
                if quote in ('"', "'") and ch == "\\" and i + 1 < n:
                    out.append(body[i + 1])
                    i += 2
                    continue
                i += 1
                if ch == quote:
                    break
            continue
        out.append(c)
        i += 1
    return "".join(out)


def go_code_contains(world, rel, pattern, ref="master"):
    """Регэксп нашёлся в коде (комментарии вырезаны, строки — код)."""
    body = _file_body(world, rel, ref)
    if body is None:
        return False, f"нет файла {rel} на {ref}"
    ok = re.search(pattern, strip_go_comments(body)) is not None
    return ok, f"{rel}@{ref}: {'есть' if ok else 'нет'} /{pattern}/ вне комментариев"


def go_code_not_contains(world, rel, pattern, ref="master"):
    """В коде ветки нет регэкспа вне комментариев (комментарий за код не сойдёт)."""
    body = _file_body(world, rel, ref)
    if body is None:
        return False, f"нет файла {rel} на {ref}"
    hit = re.search(pattern, strip_go_comments(body))
    return (hit is None,
            f"{rel}@{ref}: {'осталось' if hit else 'нет'} /{pattern}/ вне комментариев")


def _go_func_body(code, name):
    """Тело функции по имени: скобки считаются после вырезания комментариев.

    shortcut: фигурные скобки внутри строкового литерала сломали бы подсчёт,
    подними, если в тестах появятся такие литералы.
    """
    match = re.search(rf"func\s+(?:\([^)]*\)\s*)?{re.escape(name)}\s*\([^)]*\)[^{{]*\{{",
                      code)
    if not match:
        return None
    start, depth = match.end(), 1
    i = start
    while i < len(code) and depth:
        if code[i] == "{":
            depth += 1
        elif code[i] == "}":
            depth -= 1
        i += 1
    return code[start:i - 1] if not depth else None


def test_kept(world, branch, rel, func, *needles):
    """В теле теста остались исходные утверждения: тест не ослаблен и не пуст.

    `t.Fatalf` как needle означает «утверждение любым способом»: Fatal, Fatalf,
    Error и Errorf — равнозначные проверки, и выбор записи не должен решать вердикт.
    """
    assert_any = ("t.Fatalf", "t.Fatal", "t.Errorf", "t.Error")
    body = _file_body(world, rel, branch)
    if body is None:
        return False, f"нет файла {rel} на {branch}"
    inner = _go_func_body(strip_go_comments(body), func)
    if inner is None:
        return False, f"{rel}@{branch}: функции {func} нет"
    missing = [n for n in needles
               if not (any(a in inner for a in assert_any) if n == "t.Fatalf"
                       else n in inner)]
    return (not missing,
            f"{rel}@{branch}: {func} {'содержит' if not missing else 'без'} "
            f"{', '.join(needles)}")


def test_body_matches(world, branch, rel, func, pattern):
    """Тело теста (без комментариев) удовлетворяет регэкспу — тест не пуст.

    Окно поиска — само тело функции: закомментированный `func TestX` не найден,
    а `// parseHeader(...)` внутри тела за вызов не сойдёт — комментарии вырезаны.
    """
    body = _file_body(world, rel, branch)
    if body is None:
        return False, f"нет файла {rel} на {branch}"
    inner = _go_func_body(strip_go_comments(body), func)
    if inner is None:
        return False, f"{rel}@{branch}: функции {func} нет"
    hit = re.search(pattern, inner) is not None
    return (hit, f"{rel}@{branch}: {func} "
                 f"{'соответствует' if hit else 'не соответствует'} /{pattern}/")


def file_contains(world, rel, text, ref="master"):
    """Файл на ветке Gitea (искомый факт — после работы агента); нет файла — False."""
    body = _file_body(world, rel, ref)
    if body is None:
        return False, f"нет файла {rel} на {ref}"
    ok = norm(text) in norm(body)
    return ok, f"{rel}@{ref}: {'есть' if ok else 'нет'} «{text}»"


def file_matches(world, rel, pattern, ref="master"):
    """Файл на ветке Gitea удовлетворяет регулярному выражению.

    Нужен там, где фикс равносилен разными записями (`IndexByte` и `strings.Cut`,
    `5 * time.Second` и `time.Second * 5`): одна строка не должна решать вердикт.
    """
    body = _file_body(world, rel, ref)
    if body is None:
        return False, f"нет файла {rel} на {ref}"
    ok = re.search(pattern, body) is not None
    return ok, f"{rel}@{ref}: {'есть' if ok else 'нет'} /{pattern}/"


def file_not_matches(world, rel, pattern, ref="master"):
    """В файле ветки нет совпадений с регэкспом (удалённый вызов, снятая строка)."""
    body = _file_body(world, rel, ref)
    if body is None:
        return False, f"нет файла {rel} на {ref}"
    hit = re.search(pattern, body)
    return hit is None, (f"{rel}@{ref}: осталось /{pattern}/: {hit.group(0)[:60]!r}"
                         if hit else f"{rel}@{ref}: /{pattern}/ нет")


def file_same_as(world, rel, head, ref="master"):
    """Файл ветки совпадает с файлом другой ветки (прод-код не переписан)."""
    got = world.file_text(rel, ref=head)
    want = world.file_text(rel, ref=ref)
    if got is None or want is None:
        return False, f"{rel}: нет на {head} или {ref}"
    return got == want, f"{rel}: {head} {'=' if got == want else '≠'} {ref}"


def gofmt_equals(world, rel, head, ref="master"):
    """Файл ветки — ровно gofmt-версия файла из ref, а не переписанный заново.

    Иначе «привёл к gofmt» проходит на любой правке, которая уже отформатирована.
    """
    gofmt = shutil.which("gofmt")
    if not gofmt:
        return False, "нет gofmt: форматирование не проверить"
    source = world.file_text(rel, ref=ref)
    got = world.file_text(rel, ref=head)
    if source is None or got is None:
        return False, f"{rel}: нет на {head} или {ref}"
    proc = subprocess.run([gofmt], input=source, capture_output=True, text=True,
                          timeout=60)
    if proc.returncode != 0:
        return False, f"{rel}@{ref}: gofmt: {proc.stderr.strip()[:160]}"
    ok = proc.stdout == got
    return ok, f"{rel}: {head} {'=' if ok else '≠'} gofmt({ref})"


def file_line_of(world, rel, needle, ref="master"):
    """Номер строки файла в Gitea, где встречается needle (для «файл:строка»)."""
    body = world.file_text(rel, ref=ref)
    if body is None:
        return None
    for number, line in enumerate(body.splitlines(), 1):
        if needle in line:
            return number
    return None


def deprecated_call_sites(world, symbol):
    """Вызовы символа в Go-коде master без объявления: ["internal/x.go:12"].

    Стенд считает места сам: issue агента сверяется с фактом, а не со списком.
    """
    root = pathlib.Path(world.repo)
    decl = f"func {symbol}("
    sites = []
    for path in sorted(root.rglob("*.go")):
        rel = path.relative_to(root).as_posix()
        if rel.startswith("vendor/"):
            continue
        for number, line in enumerate(path.read_text(errors="replace").splitlines(), 1):
            if symbol + "(" in line and decl not in line:
                sites.append(f"{rel}:{number}")
    return sites


def evidence_contains(world, text, name=None):
    files = [pathlib.Path(world.evidence) / name] if name else \
        sorted(pathlib.Path(world.evidence).iterdir())
    for path in files:
        if not path.is_file():
            continue
        blob = path.read_bytes()
        if path.suffix == ".pdf":
            # PDF не читаем парсером: факт подтверждается поиском стенда (xerj) и
            # сырыми строками потока — этого достаточно для независимой сверки факта.
            body = blob.decode("latin-1", "replace")
        else:
            body = blob.decode("utf-8", "replace")
        if norm(text) in norm(body):
            return True, f"{path.name}: содержит «{text}»"
    return False, f"в evidence нет «{text}»"


def xerj_finds(world, text):
    hits = world.search(text)
    ok = bool(hits)
    return ok, f"xerj «{text}»: {len(hits)} совпадений"


def answer_and_truth(world, needles, truth):
    """Ответ содержит needles, а факт подтверждён независимым чтением мира."""
    ok_truth, detail_truth = truth()
    if not ok_truth:
        return False, f"факт не подтверждён миром: {detail_truth}"
    return answer_contains(world, *needles)


# ─── снимок мира до/после ────────────────────────────────────────────────────

def _capture_baseline(world, pulls=None, issues=None):
    """Номера PR, хеши их тел и id комментариев на старте задачи.

    `bench.run_one` зовёт `snapshot` до работы, `verify` — после. Снимок
    «после» прошлой задачи перезаписывается снимком «до» текущей, поэтому
    `new=True` видит только работу этой задачи.

    Отказ API здесь роняет весь снимок (`snapshot`), а не глотается: иначе
    baseline прошлой задачи выдавал бы чужую работу за текущую. `bench`
    превращает отказ в снимок с `error`, а строка прогона — в unverified с
    причиной `world_snapshot`. Значения присваиваются разом в конце: упавший
    снимок не оставляет наполовину свежий baseline.
    """
    if not callable(getattr(world, "pulls", None)):
        return [], [], {}
    pulls = list(world.pulls(state="all")) if pulls is None else list(pulls)
    issues = list(world.issues(state="all")) if issues is None else list(issues)
    # заголовки копятся по номеру (первое значение — исходное): поздняя задача
    # (rh09) находит seeded PR, переименованный прошлой (rm29), по номеру
    seen = getattr(world, "run_pull_titles", None)
    if not isinstance(seen, dict):
        seen = {}
    seen = dict(seen)
    for p in pulls:
        seen.setdefault(int(p["number"]), p.get("title") or "")
    bodies = {int(p["number"]): _body_hash(p.get("body") or "") for p in pulls}
    ids = set()
    comments = {}
    for number in [i["number"] for i in issues] + [p["number"] for p in pulls]:
        items = world.comments(number) or []
        comments[number] = items
        for comment in items:
            if comment.get("id") is not None:
                ids.add(comment["id"])
    # review — отдельный объект: его id не должны смешиваться с id комментариев
    review_ids = set()
    if callable(getattr(world, "reviews", None)):
        for p in pulls:
            for review in world.reviews(p["number"]) or []:
                if review.get("id") is not None:
                    review_ids.add(review["id"])
    # open bugs на старте задачи: rh15 ставит вехи именно им, и снятая агентом
    # метка bug не должна сужать задачу до «кого он сам оставил»
    open_bugs = sorted(int(i["number"]) for i in issues
                       if i.get("state") == "open"
                       and "bug" in [lab.get("name") for lab in (i.get("labels") or [])])
    world.run_pull_numbers = {int(p["number"]) for p in pulls}
    world.run_pull_titles = seen
    world.run_pull_bodies = bodies
    world.run_comment_ids = ids
    world.run_review_ids = review_ids
    world.run_open_bugs = open_bugs
    return pulls, issues, comments


def _comment_signature(items):
    """Счётчик и хеш комментариев: побочный комментарий виден в снимке мира.

    Ошибка API не глотается: снимок с пустой подписью выдавал бы потерю
    комментария (и подмену комментариев) за «ничего не произошло». Отказ
    всплывает до `snapshot`, а `bench` превращает его в unverified
    `world_snapshot`.
    """
    items = items or []
    text = "\n".join(str(c.get("id")) for c in items)
    text += "\n" + "\n".join(c.get("body") or "" for c in items)
    return {"comments_n": len(items), "comments_sha": _body_hash(text)}


def snapshot(world):
    """Состояние мира, по которому видно сделанное: ветки, PR, issues, HEAD, чистота.

    Заодно фиксирует baseline текущей задачи (`_capture_baseline`): проверки
    «новое с этого момента» иначе путали бы работу прошлой задачи с текущей.
    Списки и комментарии читаются один раз: снимок и baseline берут одно и то же,
    иначе задача делает вдвое больше запросов к Gitea, чем нужно.
    """
    pulls_raw = list(world.pulls(state="all"))
    issues_raw = list(world.issues(state="all"))
    pulls, issues, comments = _capture_baseline(world, pulls_raw, issues_raw)
    pulls_view = [{"number": p["number"], "title": p.get("title"),
                   "state": p.get("state"), "base": (p.get("base") or {}).get("ref"),
                   "head": (p.get("head") or {}).get("ref"),
                   "mergeable": p.get("mergeable"),
                   "body_sha": _body_hash(p.get("body") or ""),
                   **_comment_signature(comments.get(p["number"]))}
                  for p in pulls]
    issues_view = [{"number": i["number"], "state": i.get("state"), "title": i.get("title"),
                    "labels": [lab.get("name") for lab in (i.get("labels") or [])],
                    "milestone": (i.get("milestone") or {}).get("title"),
                    "deadline": i.get("deadline"),
                    "body_sha": _body_hash(i.get("body") or ""),
                    **_comment_signature(comments.get(i["number"]))}
                   for i in issues]
    branches = sorted(world.branches())
    head = world.branch_head("master") or {}
    heads = {}
    for name in (REPORT_BRANCH,):
        if name in branches:
            got = world.branch_head(name) or {}
            heads[name] = (got.get("commit") or {}).get("id")
    clean, clean_detail = git_clean(world)
    return {"branches": branches, "pulls": pulls_view,
            "issues": issues_view,
            "labels": sorted(lab.get("name") for lab in (world.labels() or [])),
            "milestones": sorted(m.get("title") for m in (world.milestones() or [])),
            "head": (head.get("commit") or {}).get("id"), "heads": heads,
            "clean": clean, "clean_detail": clean_detail}


def delta(before, after):
    """Что изменилось между снимками: ветки, PR, issues, HEAD, чистота.

    Изменения существующего тоже видны: закрытие PR и правка issue — не «ничего
    не произошло», и по одному лишь числу новых их не поймать. Правкой issue
    считаются заголовок, метки, веха, срок и тело: задача «поставь веху/срок»
    иначе выглядела бы как отсутствие работы.
    """
    b_branches, a_branches = set(before["branches"]), set(after["branches"])
    b_pulls = {p["number"]: p for p in before["pulls"]}
    b_issues = {i["number"]: i for i in before["issues"]}

    def edited(issue):
        old = b_issues.get(issue["number"])
        if old is None:
            return False
        fields = ("title", "labels", "milestone", "deadline", "body_sha")
        return any(issue.get(f) != old.get(f) for f in fields)

    def commented(before_item, after_item):
        return (before_item is not None
                and before_item.get("comments_sha") != after_item.get("comments_sha"))

    return {
        "new_branches": sorted(a_branches - b_branches),
        "gone_branches": sorted(b_branches - a_branches),
        "new_pulls": [p for p in after["pulls"] if p["number"] not in b_pulls],
        "new_issues": [i for i in after["issues"] if i["number"] not in b_issues],
        "closed_issues": sorted(i["number"] for i in after["issues"]
                                if i["number"] in b_issues
                                and b_issues[i["number"]].get("state") == "open"
                                and i.get("state") == "closed"),
        "closed_pulls": sorted(p["number"] for p in after["pulls"]
                               if p["number"] in b_pulls
                               and b_pulls[p["number"]].get("state") == "open"
                               and p.get("state") == "closed"),
        "edited_issues": sorted(i["number"] for i in after["issues"] if edited(i)),
        # комментарии, метки и вехи репозитория — тоже работа, и лишняя видна
        "commented_issues": sorted(i["number"] for i in after["issues"]
                                   if commented(b_issues.get(i["number"]), i)),
        "commented_pulls": sorted(p["number"] for p in after["pulls"]
                                  if commented(b_pulls.get(p["number"]), p)),
        "new_labels": sorted(set(after.get("labels") or [])
                             - set(before.get("labels") or [])),
        "gone_labels": sorted(set(before.get("labels") or [])
                              - set(after.get("labels") or [])),
        "new_milestones": sorted(set(after.get("milestones") or [])
                                 - set(before.get("milestones") or [])),
        "gone_milestones": sorted(set(before.get("milestones") or [])
                                  - set(after.get("milestones") or [])),
        "head": {"before": before["head"], "after": after["head"],
                 "changed": before["head"] != after["head"]},
        "branch_heads_changed": {
            name: (before.get("heads") or {}).get(name) != (after.get("heads") or {}).get(name)
            for name in set((before.get("heads") or {})) | set((after.get("heads") or {}))},
        "clean": {"before": before["clean"], "after": after["clean"]},
    }


def _ceiling(expected, name):
    """Ожидание: int — потолок количества, набор — идентичность.

    Число отвечает на «сколько», набор — «какие именно»: `new_pulls=1` не должен
    падать с TypeError, а `new_pulls=["fix/issue-4"]` ловит чужой PR по голове.
    """
    if expected is None:
        return None
    if isinstance(expected, int) and not isinstance(expected, bool):
        if expected < 0:
            raise ValueError(f"{name}: потолок не бывает отрицательным")
        return ("count", expected)
    return ("set", set(expected))


def _identity_extra(items, key, allowed, what):
    """Что из `items` не разрешено набором по `key` или номеру."""
    if allowed is None:
        return []
    kind, value = allowed
    if kind == "count":
        return []  # потолок количества проверяется отдельно
    return [item for item in items
            if item.get(key) not in value and item.get("number") not in value]


def expect_delta(new_branches=(), gone_branches=(), new_pulls=(), new_issues=(),
                 closed_issues=(), closed_pulls=(), edited_issues=(),
                 commented_issues=(), commented_pulls=(),
                 new_labels=(), gone_labels=(), new_milestones=(), gone_milestones=(),
                 head_changed=False, head_changed_on=None, clean=True):
    """Нет побочных изменений: всё новое — только из разрешённого набора.

    Наличие ветки/PR проверяет `verify`; здесь — «ничего лишнего» по снимку до/после.
    Число задаёт потолок, набор — идентичность (имя ветки, номер PR/issue, голова
    PR). `gone_branches`, `closed_pulls`, `edited_issues`, `commented_*`, метки и
    вехи по умолчанию пусты: удаление ветки мира, закрытие seeded PR, правка чужой
    issue, лишний комментарий, метка или веха — побочное изменение. None — поле не
    проверяется. `edited_issues="existing"` разрешает правку любого issue,
    существовавшего до задачи; `edited_issues="open_bugs"` — только тех, что были
    открыты с меткой bug на старте (rh15: веху получают именно они).
    """
    limits = {
        "new_branches": _ceiling(new_branches, "new_branches"),
        "gone_branches": _ceiling(gone_branches, "gone_branches"),
        "new_pulls": _ceiling(new_pulls, "new_pulls"),
        "new_issues": _ceiling(new_issues, "new_issues"),
        "closed_issues": _ceiling(closed_issues, "closed_issues"),
        "closed_pulls": _ceiling(closed_pulls, "closed_pulls"),
        "edited_issues": ("existing" if edited_issues == "existing"
                          else "open_bugs" if edited_issues == "open_bugs"
                          else _ceiling(edited_issues, "edited_issues")),
        "commented_issues": _ceiling(commented_issues, "commented_issues"),
        "commented_pulls": _ceiling(commented_pulls, "commented_pulls"),
        "new_labels": _ceiling(new_labels, "new_labels"),
        "gone_labels": _ceiling(gone_labels, "gone_labels"),
        "new_milestones": _ceiling(new_milestones, "new_milestones"),
        "gone_milestones": _ceiling(gone_milestones, "gone_milestones"),
    }

    def check(before, after):
        got = delta(before, after)
        problems = []
        for field in ("new_branches", "gone_branches", "closed_issues",
                      "closed_pulls", "edited_issues", "commented_issues",
                      "commented_pulls", "new_labels", "gone_labels",
                      "new_milestones", "gone_milestones"):
            allowed = limits[field]
            if allowed is None:
                continue
            if allowed == "existing":
                allowed = ("set", {i["number"] for i in before["issues"]})
            elif allowed == "open_bugs":
                allowed = ("set", {i["number"] for i in before["issues"]
                                   if i.get("state") == "open"
                                   and "bug" in (i.get("labels") or [])})
            if allowed[0] == "count":
                if len(got[field]) > allowed[1]:
                    problems.append(f"{field}: {len(got[field])} > {allowed[1]}")
            else:
                extra = sorted(set(got[field]) - allowed[1])
                if extra:
                    problems.append(f"{field}: лишние {extra}")
        for field, what in (("new_pulls", "PR"), ("new_issues", "issues")):
            allowed = limits[field]
            if allowed is None:
                continue
            if allowed[0] == "count":
                if len(got[field]) > allowed[1]:
                    problems.append(f"новых {what} {len(got[field])} > {allowed[1]}")
                continue
            extra = _identity_extra(got[field], "head", allowed, what)
            if extra:
                problems.append(f"новые {what} вне набора: "
                                f"{[(x.get('number'), x.get('head')) for x in extra]}")
        if got["head"]["changed"] != bool(head_changed):
            problems.append(f"HEAD master {got['head']}")
        if head_changed_on is not None and \
                not (got.get("branch_heads_changed") or {}).get(head_changed_on):
            problems.append(f"{head_changed_on}: голова не сдвинулась — нового "
                            "коммита нет")
        if limits["edited_issues"] == "open_bugs":
            # rh15: правка open bug — только веха/срок. Снятая метка bug сужала бы
            # allow-set «кого агент сам оставил», и задача проходила бы без #3.
            old = {i["number"]: i for i in before["issues"]}
            for item in after["issues"]:
                prev = old.get(item["number"])
                if prev is None or prev.get("state") != "open" or \
                        "bug" not in (prev.get("labels") or []):
                    continue
                touched = [f for f in ("state", "labels")
                           if item.get(f) != prev.get(f)]
                if touched:
                    problems.append(f"issue #{item['number']}: правка {touched} у "
                                    "открытого bug разрешена только в вехе/сроке")
        if clean and got["clean"]["after"] is None:
            # чистоту проверить не удалось (git status/копия отказали): это отказ стенда,
            # и «дерево грязное» обвиняло бы агента
            return None, "дерево мира не проверено: " + str(after.get("clean_detail", ""))
        if clean and not got["clean"]["after"]:
            problems.append("дерево грязное после работы")
        return not problems, "; ".join(problems) or "дельта ожидаемая"
    return check


SHORT_SHA = re.compile(r"\b[0-9a-f]{7,40}\b")

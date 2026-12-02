#!/usr/bin/env python3
"""Статистика прогонов agentbench v2.

Вход: DIR/runs.jsonl и DIR/calls.jsonl (контракт — docs/history/proposals/0004-agentbench-v2.md,
разделы «Что записываем» и «Контракты данных»). Если файлов в DIR нет, берутся ВСЕ
совместимые DIR/runs/*/runs.jsonl — раскладка, которую создаёт bench.py (по каталогу
на вызов `--only`).

Выход: DIR/stats.json и DIR/runs.csv. Имя `stats.json` намеренно не `summary.json`:
`summary.json` в каталоге прогона пишет bench.py (config/cells/judge/degraded), и его
метаданные (`degraded`, `judge`, `verify`) переносятся в stats.json как `bench`.

Считает: долю успеха по ячейкам с кластерным бутстрап-ДИ по задачам (основной) и с
интервалом Уилсона (наивный, прогоны как независимые); парный точный тест Мак-Немара
по одинаковым задачам с разницей долей и 95 % ДИ; медиану/p95 времени с бутстрап-ДИ
(10 000 ресэмплов, фиксированный seed); ICC с разложением вариации на задачу / повтор /
остаток и design effect; поправку Холма; агрегаты по классам ошибок из calls.jsonl.

Только stdlib: statistics, random, math, csv, json.
"""
from __future__ import annotations

import argparse
import csv
import glob
import json
import math
import os
import random
import statistics
import sys
import time
from collections import defaultdict

Z95 = 1.959963984540054
BOOT = 10000
SEED = 20261119
MIN_DISCORDANT = 10  # меньше — нормальная аппроксимация ДИ не считается
MIN_BOOTSTRAP_DISCORDANT = 8  # перцентильный бутстрап: меньше — вырожденные ресэмплы

RUN_FIELDS = [
    "run_id", "arm", "model", "agent", "tier", "profile", "task_id", "type", "seed",
    "started_at", "ended_at", "exit_code", "wall_ms", "answer_correct", "called_target",
    "steps", "meta_calls", "invoke_calls", "failed_calls", "arg_errors",
    "tokens_in", "tokens_out", "cost", "transcript_path",
    "isolated", "auth",  # условия прогона: без них изолированный и хостовый не отличить
]


# ---------------------------------------------------------------- статистика

def wilson(k, n, z=Z95):
    """Наивный интервал Уилсона 95 % для доли k/n (прогоны считаются независимыми)."""
    if n <= 0:
        return [0.0, 1.0]
    p = k / n
    d = 1.0 + z * z / n
    center = (p + z * z / (2.0 * n)) / d
    half = z * math.sqrt(p * (1.0 - p) / n + z * z / (4.0 * n * n)) / d
    lo = max(0.0, center - half)
    hi = 1.0 if 1.0 - center - half < 1e-12 else center + half
    return [0.0 if lo < 1e-12 else lo, min(1.0, hi)]


def cluster_bootstrap_ci(rows, boot=BOOT, seed=SEED):
    """ДИ доли успеха с ресэмплингом кластеров (task_id), а не прогонов.

    Повторы одной задачи коррелированы: 180 прогонов при 60 задачах — это 60
    независимых кластеров. Один кластер не даёт ширины интервала: [None, None], 1 —
    иначе [p, p] выглядел бы как измеренная точность.
    Возвращает (интервал, число кластеров).
    """
    if boot < 1:
        raise ValueError("число бутстрап-ресэмплов должно быть >= 1")
    clusters = defaultdict(list)
    for i, r in enumerate(rows):
        v = run_ok(r)
        if v is None:
            continue  # без вердикта прогон не входит ни в один кластер
        key = r.get("task_id")
        if key is None:
            key = f"__run{i}"
        clusters[key].append(v)
    keys = sorted(clusters, key=str)
    if not keys:
        return [None, None], 0
    if len(keys) == 1:
        return [None, None], 1
    rnd = random.Random(seed)
    n = len(keys)
    samples = []
    for _ in range(boot):
        picked = [keys[rnd.randrange(n)] for _ in range(n)]
        ok = sum(sum(clusters[k]) for k in picked)
        total = sum(len(clusters[k]) for k in picked)
        samples.append(ok / total)
    samples.sort()
    return [samples[int(0.025 * boot)], samples[min(boot - 1, int(0.975 * boot))]], n


def mcnemar_exact(b, c):
    """Точный двусторонний тест Мак-Немара.

    b — пар «A успех, B провал», c — «A провал, B успех». Дискордантные пары
    делятся по биномиальному закону с p=0,5: p = 2 * P(X <= min(b, c)), X ~ Bin(b+c, 0,5).
    Без аппроксимации хи-квадрат и без scipy.
    """
    n = b + c
    if n == 0:
        return 1.0
    # целые, не 2.0 ** n: float переполняется уже на n = 1024
    tail_num = sum(math.comb(n, i) for i in range(min(b, c) + 1))
    return min(1.0, 2 * tail_num / (2 ** n))


def paired_diff(b, c, n, z=Z95):
    """Разница долей (b-c)/n и её 95 % ДИ.

    Возвращает (diff, ci, note). ci=None и note — причина: мало дискордантных пар
    либо край (b == 0 или c == 0 при b+c >= MIN_DISCORDANT): нормальная
    аппроксимация там даёт ложную уверенность.
    """
    if n <= 0:
        return 0.0, None, "ДИ не оценим: нет пар"
    diff = (b - c) / n
    if b + c < MIN_DISCORDANT:
        return diff, None, "ДИ не оценим: мало пар"
    if b == 0 or c == 0 or diff in (-1.0, 1.0):
        return diff, None, "ДИ не оценим: край"
    var = (b + c) - (b - c) ** 2 / n
    se = math.sqrt(max(var, 0.0)) / n
    return diff, [max(-1.0, diff - z * se), min(1.0, diff + z * se)], None


def quantile(values, q):
    """Эмпирический квантиль (без интерполяции): ближайший порядок сверху."""
    s = sorted(values)
    if not s:
        return None
    i = max(0, min(len(s) - 1, int(math.ceil(q * len(s))) - 1))
    return s[i]


def bootstrap_ci(values, stat=statistics.median, n_boot=BOOT, seed=SEED):
    """Бутстрап-ДИ 95 % (перцентильный). Константа сходится к самой себе."""
    vals = [v for v in values if isinstance(v, (int, float))]
    if not vals:
        return [None, None]
    if len(set(vals)) == 1:
        return [vals[0], vals[0]]
    if n_boot < 1:
        raise ValueError("число бутстрап-ресэмплов должно быть >= 1")
    rnd = random.Random(seed)
    n = len(vals)
    samples = []
    for _ in range(n_boot):
        samples.append(stat([vals[rnd.randrange(n)] for _ in range(n)]))
    samples.sort()
    lo = samples[int(0.025 * n_boot)]
    hi = samples[min(n_boot - 1, int(0.975 * n_boot))]
    return [lo, hi]


def bootstrap_mean_ci(values, boot=BOOT, seed=SEED):
    """Перцентильный бутстрап-ДИ среднего по кластерам.

    [None, None] при меньше чем двух кластерах: один кластер ширины не даёт.
    """
    vals = [v for v in values if v is not None]
    if len(vals) < 2:
        return [None, None]
    if boot < 1:
        raise ValueError("число бутстрап-ресэмплов должно быть >= 1")
    rnd = random.Random(seed)
    n = len(vals)
    samples = []
    for _ in range(boot):
        samples.append(statistics.mean(vals[rnd.randrange(n)] for _ in range(n)))
    samples.sort()
    return [samples[int(0.025 * boot)], samples[min(boot - 1, int(0.975 * boot))]]


def holm(pvals):
    """Поправка Холма; скорректированные p в исходном порядке."""
    m = len(pvals)
    order = sorted(range(m), key=lambda i: pvals[i])
    adj = [0.0] * m
    running = 0.0
    for rank, i in enumerate(order):
        val = min(1.0, (m - rank) * pvals[i])
        running = max(running, val)
        adj[i] = running
    return adj


# ---------------------------------------------------------------- данные

def run_ok(row):
    """1/0 — вердикт прогона, None — вердикта нет (таймаут, unverified, answer_correct=null).

    Раньше при answer_correct=null шёл откат на called_target, и оборванный прогон,
    успевший позвать нужный тул, попадал в успех. Таймаут и непроверенный прогон
    ничего не измерили: они выходят из доли успеха и из парных сравнений, а их
    число публикуется отдельным знаменателем (answerable_n/timeout_n/unverified_n).
    """
    if is_harness(row) or is_timeout(row) or row.get("unverified"):
        return None
    v = row.get("answer_correct")
    return None if v is None else (1 if v else 0)


HARNESS_KINDS = ("harness",)


def is_harness(row):
    """Прогон измерял стенд, а не агента: отказ стенда, уже записанный как harness.

    Такие строки не ответ агента: они выходят из доли успеха и из парных сравнений,
    иначе провал прокси становится «агент не смог». Таймаут сюда не входит: это
    отдельная категория, иначе строка считалась бы дважды.
    `transport_failure` из потока событий сюда больше не входит: поток пишет сам
    агент, и событие `provider.transport` в его stdout выводило прогон из
    знаменателя. Признак стенда — только структурный отказ супервизора (SandboxGone
    → failed_cells).
    """
    if is_interrupted(row):
        return False
    if is_timeout(row):
        return False
    return row.get("failure_kind") in HARNESS_KINDS


TIMEOUT_EXITS = (-1,)


def is_interrupted(row):
    """Прогон оборван сигналом стенда (SIGTERM): не таймаут задачи и не провал агента.

    Такой прогон выходит из доли успеха, но и таймаутом не считается: иначе обрыв
    стенда читался бы как «агент не уложился».
    """
    return bool(row.get("interrupted") or row.get("failure_kind") == "interrupted")


def is_timeout(row):
    """Прогон оборван таймаутом: стенд ставит -1 (структурный `TimeoutExpired`).

    137 (SIGKILL) сам по себе таймаутом не считается: убить процесс может OOM или
    демон, и такой прогон — провал агента (`agent_killed`) в знаменателе. 124 —
    код, который может вернуть сам агент, и стенд его не ставит: таймаутом он не
    считается (оболочка стенда шлёт KILL, а не TERM).
    Текст stderr — не признак: агент пишет его сам (`timeout 300s`), и такая строка
    выводила прогон из знаменателя. Источник таймаута — только код стенда.
    """
    if is_interrupted(row):
        return False
    return row.get("exit_code") in TIMEOUT_EXITS


def exclusion_reason(row):
    """Причина исключения пары из McNemar: `timeout` или `unverified`, иначе None.

    Правило предрегистрации 600 пар: таймаут задачи и непроверенный прогон —
    данные, а не отказ стенда: пара с таким плечом выходит из парного теста
    целиком и описывается отдельно. Отказ стенда (`harness`) и обрыв сюда не
    входят — это поломка прибора, а не исключение пары.
    """
    if is_harness(row) or is_interrupted(row):
        return None
    if is_timeout(row):
        return "timeout"
    if row.get("unverified"):
        return "unverified"
    return None


def verdict_stats(rows):
    """Сколько прогонов с вердиктом и без: K — знаменатель основной доли."""
    n = len(rows)
    interrupted = sum(1 for r in rows if is_interrupted(r))
    timed = sum(1 for r in rows if is_timeout(r))
    harness = sum(1 for r in rows if is_harness(r))
    ok = sum(1 for r in rows if run_ok(r) == 1)
    answered = sum(1 for r in rows if run_ok(r) is not None)
    return {"n": n, "answerable_n": answered, "k": ok, "harness_n": harness,
            "timeout_n": timed, "interrupted_n": interrupted,
            "unverified_n": max(0, n - answered - timed - harness - interrupted)}


def unverified_by_reason(rows):
    """Разбивка непроверенных прогонов по причине (`unverified_reason` в строке).

    Считается по тому же множеству, что `unverified_n`: таймаут, обрыв и harness
    сюда не входят, иначе сумма не сходилась бы с ним. Строки старых прогонов без
    причины идут в "unknown" — ноль вместо неё скрыл бы дыру в диагностике.
    """
    out = {}
    for r in rows:
        if run_ok(r) is not None or is_harness(r) or is_timeout(r) or is_interrupted(r):
            continue
        key = r.get("unverified_reason") or "unknown"
        out[key] = out.get(key, 0) + 1
    return dict(sorted(out.items(), key=lambda kv: (-kv[1], kv[0])))


def task_type(row):
    return row.get("type") or row.get("task_type")


def tier_sort(values):
    """Числовые уровни парка (5, 10, 30, 50) — по значению, прочие — по строке."""
    def key(v):
        try:
            return (0, float(v))
        except (TypeError, ValueError):
            return (1, str(v))
    return sorted(values, key=key)


def load_jsonl(path):
    """Строки JSONL и число отброшенных (битых) строк — молча не теряем."""
    out, bad = [], 0
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            try:
                out.append(json.loads(line))
            except json.JSONDecodeError:
                bad += 1
    return out, bad


IDENT_FIELDS = ("bench_version", "seed", "arms", "models", "agent", "verify",
                "tasks", "real_level", "task_count", "reps", "servers", "profiles",
                "isolated", "auth", "binary_sha256", "verifier_sha256",
                "config_sha256")


def read_summary(summary_path):
    """summary.json как словарь; None — файла нет, он битый или это не объект."""
    try:
        with open(summary_path, encoding="utf-8") as fh:
            data = json.load(fh)
    except (OSError, json.JSONDecodeError):
        return None
    return data if isinstance(data, dict) else None


def run_identity(data):
    """Условия прогона — то, что не меняется от `--only`.

    tasks_sha256 и catalog_sha256 считаются по урезанному `--only` набору и у
    каждой задачи свои: это выборка, а не условие. Условие — версия стенда, seed,
    плечи, модели, агент, режим проверки, парк, изоляция, бинари, verifier и
    конфиг opencode. Разошлось — прогоны несовместимы.
    """
    if not isinstance(data, dict):
        return None
    cfg = data.get("config") if isinstance(data.get("config"), dict) else {}
    hashes = data.get("hashes") if isinstance(data.get("hashes"), dict) else {}

    def canon(value):
        return json.dumps(value, sort_keys=True, ensure_ascii=False)

    seed = cfg.get("seed")
    if seed is None:
        seed = hashes.get("seed")
    return (hashes.get("bench_version"), seed, canon(cfg.get("arms")),
            canon(cfg.get("models")), cfg.get("agent"), cfg.get("verify"),
            cfg.get("tasks"), cfg.get("real_level"), cfg.get("task_count"),
            cfg.get("reps"), canon(cfg.get("servers")), canon(cfg.get("profiles")),
            data.get("isolated"), data.get("auth"),
            canon(hashes.get("binary_sha256")), hashes.get("verifier_sha256"),
            canon(hashes.get("config_sha256")))


def _skip_reason(data, rows):
    """Почему каталог прогона не идёт в сводку: сбой прибора — не данные."""
    if data is None:
        return "нет читаемого summary.json — условия прогона не проверить"
    failed = data.get("failed_cells") or {}
    if failed:
        detail = ", ".join(f"{k}: {str(v)[:120]}" for k, v in sorted(failed.items()))
        return "ячейка упала — " + detail
    if not rows:
        return "прогонов нет"
    return None


def instrumentation_problems(data):
    """Что сводке мешает в этом summary: уборка, битые строки, пробы, снимок мира.

    Возвращает список строк, а не bool: `stats.py` обязан назвать источник.
    Пустой список — прибор чист.
    """
    if not isinstance(data, dict):
        return []
    out = []
    for key in ("cleanup_errors", "scrub_errors"):
        for item in data.get(key) or []:
            out.append(f"{key}: {str(item)[:200]}")
    for key in ("bad_lines", "probe_errors", "world_snapshot_runs", "reap_left_runs"):
        if data.get(key):
            out.append(f"{key}: {data[key]}")
    return out


def _task_complete(rows, task):
    """У задачи есть обе руки с вердиктом: иначе каталог — частичная попытка."""
    arms = {r.get("arm") for r in rows
            if r.get("task_id") == task and run_ok(r) is not None}
    return {"baseline", "improved"} <= arms


def _task_map(rows):
    return {r.get("task_id") for r in rows if r.get("task_id") is not None}


def find_inputs(directory, used_dirs=None, problems=None):
    """runs.jsonl/calls.jsonl в DIR либо ВСЕ совместимые DIR/runs/*/runs.jsonl.

    Один вызов `bench.py run --only <id>` пишет свой `runs/<ts>/`, поэтому
    раскладка 600 пар — 600 каталогов под одним DIR. Совместимые складываются в
    порядке имён (метка времени — хронология): разные tasks_sha256/catalog_sha256
    у них по построению, это не разные условия. Условия сравниваются по
    IDENT_FIELDS; разошлись (другой bench_version, seed, модель, плечи, бинари,
    конфиг) — ValueError, как и раньше.

    Каталог с упавшей ячейкой (`failed_cells`), пустой или без summary.json не
    входит в сводку: это сбой прибора, а не измерение. Задача, посчитанная
    дважды при одних условиях, — отказ: 600 вызовов дают ровно 1200 строк.
    """
    runs_path = os.path.join(directory, "runs.jsonl")
    calls_path = os.path.join(directory, "calls.jsonl")
    if os.path.exists(runs_path):
        if used_dirs is not None:
            used_dirs.append(directory)
        return [runs_path], ([calls_path] if os.path.exists(calls_path) else [])
    subs = sorted(glob.glob(os.path.join(directory, "runs", "*", "runs.jsonl")))
    if not subs:
        return [], []
    groups = {}
    for path in subs:
        run_dir = os.path.dirname(path)
        data = read_summary(os.path.join(run_dir, "summary.json"))
        rows, _ = load_jsonl(path)
        why = _skip_reason(data, rows)
        if why:
            print(f"предупреждение: {run_dir} в сводку не идёт: {why}",
                  file=sys.stderr)
            if problems is not None:
                problems.append(f"{run_dir} в сводку не идёт: {why}")
            continue
        groups.setdefault(run_identity(data), []).append((run_dir, rows))
    if not groups:
        return [], []
    if len(groups) > 1:
        items = list(groups.items())
        a_ident, a_dirs = items[0]
        b_ident, _ = items[1]
        diff = [name for name, a, b in zip(IDENT_FIELDS, a_ident, b_ident) if a != b]
        raise ValueError(
            f"в {directory}/runs несколько прогонов с разными условиями "
            f"({', '.join(diff) or '?'}): каталоги {os.path.basename(a_dirs[0][0])} "
            f"и {os.path.basename(items[1][1][0][0])} — считайте их по отдельности, "
            "указав каталог конкретного прогона")
    used = next(iter(groups.values()))
    status = {}
    for run_dir, rows in used:
        data = read_summary(os.path.join(run_dir, "summary.json"))
        status[run_dir] = {"rows": rows, "dirty": instrumentation_problems(data),
                           "tasks": _task_map(rows)}
    # Дубли задач: повторный прогон после сбоя оставляет в $OUT и частичный, и
    # полный каталог. Полный и чистый вытесняет частичный/грязный; два годных
    # каталога одной задачи — по-прежнему отказ (1201 строка).
    chosen = {}
    by_task = {}
    for run_dir, st in status.items():
        for task in st["tasks"]:
            by_task.setdefault(task, []).append(run_dir)
    for task, dirs in sorted(by_task.items()):
        if len(dirs) < 2:
            continue
        good = [d for d in dirs if not status[d]["dirty"]
                and _task_complete(status[d]["rows"], task)]
        if len(good) == 1:
            keep = good[0]
            chosen[task] = keep
            for run_dir in dirs:
                if run_dir == keep:
                    continue
                why = ("не чист: " + "; ".join(status[run_dir]["dirty"])
                       if status[run_dir]["dirty"] else "пара неполная")
                print(f"предупреждение: задача {task}: каталог {run_dir} {why}, "
                      f"беру {keep}", file=sys.stderr)
            continue
        raise ValueError(
            f"задача {task} посчитана дважды при одних условиях "
            f"({', '.join(os.path.basename(d) for d in dirs)}): "
            "600 вызовов дают ровно 1200 строк — уберите лишний каталог")
    dropped = set()
    for run_dir, st in status.items():
        if run_dir in chosen.values():
            continue
        if st["tasks"] and all(task in chosen for task in st["tasks"]):
            dropped.add(run_dir)
        elif any(task in chosen for task in st["tasks"]):
            raise ValueError(
                f"каталог {run_dir} делит задачи с другими каталогами "
                f"({', '.join(sorted(t for t in st['tasks'] if t in chosen))}): "
                "разрезать runs.jsonl нельзя — уберите лишний каталог")
    used = [(d, st["rows"]) for d, st in status.items() if d not in dropped]
    if used_dirs is not None:
        used_dirs.extend(d for d, _ in used)
    return ([os.path.join(d, "runs.jsonl") for d, _ in used],
            [os.path.join(d, "calls.jsonl") for d, _ in used
             if os.path.exists(os.path.join(d, "calls.jsonl"))])


def load_runs(runs_paths):
    runs, bad = [], 0
    for p in runs_paths:
        rows, nbad = load_jsonl(p)
        runs.extend(rows)
        bad += nbad
    return runs, bad


def load_calls(calls_paths):
    calls, bad = [], 0
    for p in calls_paths:
        rows, nbad = load_jsonl(p)
        calls.extend(rows)
        bad += nbad
    return calls, bad


def find_summary(directory, warn=True):
    """summary.json от bench.py: DIR/summary.json либо самый свежий DIR/runs/*/summary.json.

    Несколько каталогов прогонов — берём свежий по mtime и предупреждаем; одинаковое
    время у двух самых свежих — выбрать нельзя, ValueError.
    """
    direct = os.path.join(directory, "summary.json")
    if os.path.exists(direct):
        return direct
    subs = glob.glob(os.path.join(directory, "runs", "*", "summary.json"))
    if not subs:
        return None
    if len(subs) == 1:
        return subs[0]
    dated = sorted((os.path.getmtime(p), p) for p in subs)
    if dated[-1][0] == dated[-2][0]:
        same = sorted(p for t, p in dated if t == dated[-1][0])
        raise ValueError(
            "несколько summary.json с одинаковым временем (" + ", ".join(same) +
            f") в {directory}/runs — какой свежий, не выбрать; уберите лишние каталоги")
    if warn:
        print(f"предупреждение: summary.json несколько, взят самый свежий: {dated[-1][1]}",
              file=sys.stderr)
    return dated[-1][1]


def _read_summary_file(path):
    if not path:
        return None
    try:
        with open(path, encoding="utf-8") as fh:
            data = json.load(fh)
    except (OSError, json.JSONDecodeError):
        return None
    return data if isinstance(data, dict) else None


META_KEYS = ("config", "n_transcript", "judge", "degraded", "bad_lines",
             "failed_cells", "unverified_runs", "probe_errors", "harness_errors", "n_runs", "n_calls", "cells",
             "hashes", "config_sha256_unique", "isolated", "auth", "docker", "image", "opencode", "egress",
             "rebuild_image", "quota", "actual", "interrupted_runs",
             "probe_sources", "calls_source_mismatch", "journal_broken_runs",
             "calls_untrusted_runs", "untrusted_runs", "cleanup_errors", "scrub_errors",
             "world_snapshot_runs", "reap_left_runs", "injected_failures",
             "exit_nonzero", "timeouts", "no_attribution_runs")
META_SUM = ("n_transcript", "n_runs", "n_calls", "bad_lines", "unverified_runs",
            "probe_errors", "harness_errors", "interrupted_runs", "injected_failures",
            "exit_nonzero", "timeouts", "calls_source_mismatch", "journal_broken_runs",
            "calls_untrusted_runs", "untrusted_runs", "no_attribution_runs",
            "world_snapshot_runs", "reap_left_runs")


def bench_metadata(directory, run_dirs=None):
    """Метаданные из summary.json, который пишет bench.py (схема bench, не наша).

    `--dir` на раскладке 600 пар — 600 summary.json: счётчики и списки ошибок
    складываются по ВСЕМ вошедшим каталогам (один свежий терял cleanup_errors
    соседей), остальные поля — из свежего. `run_dirs` передаёт stats.main: там
    уже известны вошедшие каталоги, и/или прямо каталог с runs.jsonl.
    """
    summaries = []
    if run_dirs:
        for run_dir in run_dirs:
            path = os.path.join(run_dir, "summary.json")
            data = _read_summary_file(path)
            if data is not None:
                summaries.append((run_dir, path, data))
    else:
        path = find_summary(directory)
        data = _read_summary_file(path)
        if data is not None:
            summaries.append((directory, path, data))
    if not summaries:
        return {}
    dated = []
    for run_dir, path, data in summaries:
        try:
            mtime = os.path.getmtime(path)
        except OSError:
            mtime = 0
        dated.append((mtime, run_dir, path, data))
    if len(dated) > 1:
        _, _, base_path, base = max(dated, key=lambda row: (row[0], row[1]))
    else:
        _, base_path, base = dated[0][1:]
    meta = {"present": True, "path": base_path}
    for key in META_KEYS:
        if key in base:
            meta[key] = base[key]
    verify = base.get("verify")
    if verify is None and isinstance(base.get("config"), dict):
        verify = base["config"].get("verify")
    if verify is not None:
        meta["verify"] = verify
    if len(summaries) > 1:
        meta["paths"] = [path for _, path, _ in summaries]
        for key in META_SUM:
            known = [d[key] for _, _, d in summaries if isinstance(d.get(key), (int, float))]
            if known:
                meta[key] = sum(known)
        for key in ("cleanup_errors", "scrub_errors"):
            items = []
            for run_dir, _, data in summaries:
                for item in data.get(key) or []:
                    items.append(f"{os.path.basename(run_dir)}: {str(item)[:200]}")
            if items:
                meta[key] = items
        for key in ("failed_cells", "degraded"):
            merged = {}
            for run_dir, _, data in summaries:
                value = data.get(key)
                if isinstance(value, dict) and value:
                    for name, item in value.items():
                        merged[f"{os.path.basename(run_dir)}/{name}"] = item
            if merged:
                meta[key] = merged
    return meta


# ---------------------------------------------------------------- анализ

def icc_decompose(rows):
    """Разложение вариации на задачу / повтор / остаток.

    «Задача» — кластер (task_id + tier + profile + model + agent): повтором считается
    только повторный прогон той же задачи в той же ячейке, а не другой уровень парка.
    Задачи с одним повтором не оценивают шум и отбрасываются — их число в `dropped`,
    уникальные task_id — в `dropped_tasks`; при `dropped > 0` двухфакторное
    разложение недостоверно, остаётся ICC(1).
    """
    raw = defaultdict(list)
    for r in rows:
        if run_ok(r) is None:
            continue  # таймаут/непроверенный: шум не оценивает
        key = (r.get("task_id"), r.get("tier"), r.get("profile"),
               r.get("model"), r.get("agent"))
        raw[key].append(run_ok(r))
    dropped_keys = [k for k, v in raw.items() if k[0] is None or len(v) < 2]
    dropped = len(dropped_keys)
    dropped_tasks = sorted({k[0] for k in dropped_keys if k[0] is not None}, key=str)
    groups = {k: v for k, v in raw.items() if k[0] is not None and len(v) >= 2}
    base = {"tasks": len(groups), "dropped": dropped, "dropped_tasks": dropped_tasks,
            "observations": sum(len(v) for v in groups.values())}
    if len(groups) < 2:
        return dict(base, method="none", icc=None, variance={}, share={})
    n = len(groups)
    lens = sorted({len(v) for v in groups.values()})
    allv = [x for v in groups.values() for x in v]
    gm = sum(allv) / len(allv)
    if len(lens) == 1 and dropped == 0:
        k = lens[0]
        ss_task = k * sum((sum(v) / k - gm) ** 2 for v in groups.values())
        ss_rep = n * sum((sum(v[j] for v in groups.values()) / n - gm) ** 2 for j in range(k))
        ss_total = sum((x - gm) ** 2 for x in allv)
        ss_err = max(0.0, ss_total - ss_task - ss_rep)
        ms_task = ss_task / (n - 1)
        ms_rep = ss_rep / (k - 1) if k > 1 else 0.0
        df_err = (n - 1) * (k - 1)
        ms_err = ss_err / df_err if df_err > 0 else 0.0
        vc_task = max(0.0, (ms_task - ms_err) / k)
        vc_rep = max(0.0, (ms_rep - ms_err) / n)
        vc_err = max(0.0, ms_err)
        total = vc_task + vc_rep + vc_err
        return dict(base, method="two-way", k=k,
                    variance={"task": vc_task, "rep": vc_rep, "residual": vc_err},
                    share={"task": vc_task / total if total else 0.0,
                           "rep": vc_rep / total if total else 0.0,
                           "residual": vc_err / total if total else 0.0},
                    icc=vc_task / total if total else 0.0)
    # несбалансированный план (или были отброшенные задачи): ICC(1)
    n_all = len(allv)
    k_bar = n_all / n
    ss_between = sum(len(v) * (sum(v) / len(v) - gm) ** 2 for v in groups.values())
    ss_within = sum(sum((x - sum(v) / len(v)) ** 2 for x in v) for v in groups.values())
    msb = ss_between / (n - 1)
    msw = ss_within / (n_all - n) if n_all > n else 0.0
    denom = msb + (k_bar - 1) * msw
    icc = (msb - msw) / denom if denom > 0 else 0.0
    return dict(base, method="one-way", k_mean=k_bar,
                variance={"task": max(0.0, (msb - msw) / k_bar), "residual": max(0.0, msw)},
                share={"task": max(0.0, icc), "rep": None, "residual": max(0.0, 1.0 - icc)},
                icc=max(0.0, min(1.0, icc)))


def classify_call(call):
    """Класс ошибки вызова MCP по failed/error_text/truncated."""
    if call.get("truncated"):
        return "truncated"
    if not call.get("failed"):
        return None
    text = str(call.get("error_text") or "").lower()
    if any(w in text for w in ("timeout", "timed out", "deadline")):
        return "timeout"
    if any(w in text for w in ("refused", "reset", "unreachable", "connect")):
        return "transport"
    if any(w in text for w in ("invalid", "schema", "argument", "param", "missing")):
        return "arguments"
    if any(w in text for w in ("500", "502", "503", "504", "internal", "server error")):
        return "server"
    return "other"


def error_stats(runs, calls):
    by_class = defaultdict(int)
    for c in calls:
        cls = classify_call(c)
        if cls:
            by_class[cls] += 1
    total = len(calls)
    failed = sum(1 for c in calls if c.get("failed"))
    truncated = sum(1 for c in calls if c.get("truncated"))
    # журнал не хранит признак усечения — это null, а не «0 усечённых»
    truncated_unknown = sum(1 for c in calls if c.get("truncated") is None)
    truncated_known = total - truncated_unknown
    return {
        "calls": total,
        "failed": failed,
        "failed_rate": failed / total if total else None,
        "truncated": truncated,
        "truncated_unknown": truncated_unknown,
        "truncated_rate": truncated / truncated_known if truncated_known else None,
        "by_class": dict(sorted(by_class.items())),
        "rates": {k: (v / total if total else 0.0) for k, v in sorted(by_class.items())},
        "arg_errors": sum(int(r.get("arg_errors") or 0) for r in runs),
        "failed_calls_recorded": sum(int(r.get("failed_calls") or 0) for r in runs),
    }


def cell_key(row):
    return (row.get("arm"), row.get("agent"), str(row.get("tier")), row.get("profile"),
            row.get("model"), task_type(row))


def icc_lookup_key(arm, agent, model):
    return "|".join(str(x) for x in (arm, agent, model))


def icc_units(runs):
    """ICC на группу (arm, agent, model): одна ICC на плечо размазывала шум по моделям."""
    groups = defaultdict(list)
    for r in runs:
        groups[(r.get("arm"), r.get("agent"), r.get("model"))].append(r)
    out = {}
    for (arm, agent, model), rs in groups.items():
        v = icc_decompose(rs)
        v.update(arm=arm, agent=agent, model=model)
        out[icc_lookup_key(arm, agent, model)] = v
    return out


def rate_of(vs):
    """Доля успеха среди вердиктных прогонов; нет вердиктных — None, а не 0 %."""
    return vs["k"] / vs["answerable_n"] if vs["answerable_n"] else None


def wilson_of(vs):
    """Уилсон только при ненулевом знаменателе: иначе поле в артефакт не попадает."""
    return {"wilson": wilson(vs["k"], vs["answerable_n"])} if vs["answerable_n"] else {}


def cells(runs, icc_map, boot=BOOT, seed=SEED):
    groups = defaultdict(list)
    for r in runs:
        groups[cell_key(r)].append(r)
    out = []
    for key in sorted(groups, key=lambda k: tuple(str(x) for x in k)):
        rs = groups[key]
        n = len(rs)
        vs = verdict_stats(rs)
        cluster_ci, n_tasks = cluster_bootstrap_ci(rs, boot, seed)
        # повторы на задачу — по прогонам с вердиктом: строки без вердикта знаменатель не инфлируют
        reps = vs["answerable_n"] / n_tasks if n_tasks else None
        icc_entry = icc_map.get(icc_lookup_key(key[0], key[1], key[4])) or {}
        icc = icc_entry.get("icc")
        source = "own" if icc is not None else "assumed-0"
        icc = icc if icc is not None else 0.0
        row = {"arm": key[0], "agent": key[1], "tier": key[2], "profile": key[3],
               "model": key[4], "task_type": key[5], "n": n,
               "answerable_n": vs["answerable_n"], "n_tasks": n_tasks, "k": vs["k"],
               "tasks_total": len({r.get("task_id") for r in rs}), "tasks_verdict": n_tasks,
               "timeout_n": vs["timeout_n"], "unverified_n": vs["unverified_n"],
               "interrupted_n": vs["interrupted_n"],
               "harness_n": vs["harness_n"],
               # нулевой знаменатель — «не измерено», а не 0 %: доли нет, Уилсона нет
               "rate": rate_of(vs), **wilson_of(vs),
               "cluster_ci": cluster_ci,
               "reps": reps, "icc_used": icc, "icc_source": source,
               "design_effect": 1.0 + (reps - 1.0) * icc if reps is not None else None}
        walls = [r.get("wall_ms") for r in rs if isinstance(r.get("wall_ms"), (int, float))]
        if walls:
            row["p50"] = statistics.median(walls)
            row["p50_ci"] = bootstrap_ci(walls, statistics.median, boot, seed)
            row["p95"] = quantile(walls, 0.95)
            row["p95_ci"] = bootstrap_ci(walls, lambda v: quantile(v, 0.95), boot, seed)
        out.append(row)
    return out


def rating_by(runs, dim, boot=BOOT, seed=SEED):
    groups = defaultdict(list)
    for r in runs:
        groups[(r.get("arm"), r.get("agent"), r.get(dim))].append(r)
    out = []
    for key in sorted(groups, key=lambda k: tuple(str(x) for x in k)):
        rs = groups[key]
        n = len(rs)
        vs = verdict_stats(rs)
        cluster_ci, n_tasks = cluster_bootstrap_ci(rs, boot, seed)
        out.append({"arm": key[0], "agent": key[1], dim: key[2], "n": n,
                    "answerable_n": vs["answerable_n"], "n_tasks": n_tasks, "k": vs["k"],
                    "tasks_total": len({r.get("task_id") for r in rs}),
                    "tasks_verdict": n_tasks,
                    "timeout_n": vs["timeout_n"], "unverified_n": vs["unverified_n"],
                    "interrupted_n": vs["interrupted_n"], "harness_n": vs["harness_n"],
                    "rate": rate_of(vs), **wilson_of(vs), "cluster_ci": cluster_ci})
    return out


def build_task_pairs(runs, arm_a, arm_b, scope=None):
    """Пары по задачам: (доля успехов A, доля успехов B) после усреднения повторов.

    Ключ задачи — (tier, profile, model, agent, seed, task_id); rep сюда не входит,
    иначе 180 прогонов при 60 задачах считались бы 180 независимыми парами. seed
    в ключе обязателен: при двух seed задачи одного id — разные задачи, а без него
    они склеились бы в одну пару. Прогоны без вердикта (таймаут, unverified) в пару
    не входят вовсе, а ключ с таким прогоном исключается целиком — усреднение
    оставшихся повторов подменило бы правило исключения (prereg 600, «Правило
    исключения пар»).
    """
    table = defaultdict(lambda: defaultdict(list))
    excluded = set()
    for r in runs:
        if r.get("arm") not in (arm_a, arm_b):
            continue
        if scope and any(str(r.get(d)) != v for d, v in scope.items()):
            continue
        key = (r.get("tier"), r.get("profile"), r.get("model"), r.get("agent"),
               r.get("seed"), r.get("task_id"))
        v = run_ok(r)
        if v is None:
            if exclusion_reason(r):
                excluded.add(key)
            continue
        table[key][r.get("arm")].append(v)
    pairs = []
    for key in sorted(table, key=lambda k: tuple(str(x) for x in k)):
        if key in excluded:
            continue
        arms = table[key]
        if arm_a in arms and arm_b in arms:
            a = sum(arms[arm_a]) / len(arms[arm_a])
            b = sum(arms[arm_b]) / len(arms[arm_b])
            pairs.append((a, b))
    return pairs


def _pairs_signature(pairs):
    """Отпечаток среза: по нему видно, что срез не отличается от общего."""
    bb = sum(1 for x, y in pairs if x > y)
    cc = sum(1 for x, y in pairs if y > x)
    both = sum(1 for x, y in pairs if x == 1 and y == 1)
    return (len(pairs), both, bb, cc,
            round(statistics.mean(x for x, _ in pairs), 12),
            round(statistics.mean(y for _, y in pairs), 12))


def mcnemar_tests(runs, arms, boot=BOOT, seed=SEED):
    scopes = [("все прогоны", {})]
    for dim in ("tier", "profile", "model", "type", "agent"):
        vals = sorted({str(r.get(dim)) for r in runs if r.get(dim) is not None})
        for v in vals:
            scopes.append((f"{dim}={v}", {dim: v}))
    tests = []
    for i, a in enumerate(arms):
        for b in arms[i + 1:]:
            overall = build_task_pairs(runs, a, b, {})
            if not overall:
                continue
            published = set()
            for label, scope in scopes:
                pairs = overall if not scope else build_task_pairs(runs, a, b, scope)
                if not pairs:
                    continue
                signature = _pairs_signature(pairs)
                # Срез, совпавший с общим (одна модель, один агент, один tier),
                # дублировал бы строку и раздувал поправку Холма.
                if signature in published:
                    continue
                published.add(signature)
                bb = sum(1 for x, y in pairs if x > y)
                cc = sum(1 for x, y in pairs if y > x)
                n = len(pairs)
                diffs = [x - y for x, y in pairs]
                diff = statistics.mean(diffs)
                if bb + cc == 0:
                    ci, note = None, "ДИ не оценим: нет дискордантных пар"
                elif bb + cc < MIN_BOOTSTRAP_DISCORDANT:
                    ci, note = None, f"ДИ не оценим: мало дискордантных пар: b+c={bb + cc}"
                elif bb == 0 or cc == 0:
                    ci, note = None, "ДИ не оценим: край"
                elif n < 2:
                    ci, note = None, "ДИ не оценим: одна задача"
                else:
                    ci, note = bootstrap_mean_ci(diffs, boot, seed), None
                both = sum(1 for x, y in pairs if x == 1 and y == 1)
                tests.append({
                    "arm_a": a, "arm_b": b, "scope": label,
                    "n_tasks": n, "both_ok": both,
                    "b": bb, "c": cc, "discordant": bb + cc,
                    "rate_a": statistics.mean(x for x, _ in pairs),
                    "rate_b": statistics.mean(y for _, y in pairs),
                    "diff": diff, "diff_ci": ci, "diff_ci_note": note,
                    "p_value": mcnemar_exact(bb, cc),
                })
    if tests:
        for t, adj in zip(tests, holm([t["p_value"] for t in tests])):
            t["p_holm"] = adj
            t["significant"] = adj < 0.05
    return tests


def token_stats(runs):
    """Токены и стоимость только по прогонам с известным источником.

    Прогоны с tokens_source == "none" (и без поля вовсе) не значат «ноль токенов»:
    их значения подставлены нулями, поэтому cost для них — null, а не измеренный ноль.
    """
    sourced = [r for r in runs if r.get("tokens_source") not in (None, "none")]
    costs = [r.get("cost") for r in sourced if isinstance(r.get("cost"), (int, float))]
    return {
        "n_with_source": len(sourced),
        "n_without_source": len(runs) - len(sourced),
        "tokens_in": sum(r.get("tokens_in") or 0 for r in sourced) if sourced else None,
        "tokens_out": sum(r.get("tokens_out") or 0 for r in sourced) if sourced else None,
        "cost": sum(costs) if costs else None,
    }


# только отказ самого парка: missing required/invalid argument — ошибки аргументов агента
INJECTED_MARKERS = ("upstream 500",)


def is_injected(item):
    """Отказ внедрил стенд, а не агент: пометка парка в начале текста ошибки.

    Регистр не важен: `Upstream 500` — тот же отказ, что `upstream 500`, иначе строка
    прогона считала бы его injected, а «Итог» — нет.
    """
    text = str(item.get("error_text") or "").casefold()
    return bool(item.get("failed")) and any(text.startswith(m.casefold())
                                            for m in INJECTED_MARKERS)


def integrity(runs, calls, bench, bad_lines=0):
    """Целостность прогона: что записалось, что упало, что не проверено."""
    n = len(runs)
    exit_bad = sum(1 for r in runs if r.get("exit_code") not in (None, 0))
    timeouts = sum(1 for r in runs if is_timeout(r))
    injected = sum(1 for c in calls if is_injected(c))
    # одно определение с «Итогом»: прогоны без вердикта, таймауты сюда не входят
    vs = verdict_stats(runs)
    unverified = vs["unverified_n"]
    probes = bench.get("probe_errors")
    if probes is None:
        probes = sum(1 for r in runs if r.get("probe_error"))
    bad = (bench.get("bad_lines") or 0) + bad_lines

    # summary.json нет или поле в нём не записано — «н/д», а не измеренный ноль:
    # частичный summary.json не должен читаться как «упавших ячеек 0»
    def field(key):
        return bench[key] if key in bench else None

    return {
        "n_runs": n,
        "n_transcript": bench.get("n_transcript"),
        "bad_lines": bad,
        "failed_cells": field("failed_cells"),
        "unverified_runs": unverified,
        "unverified_by_reason": unverified_by_reason(runs),
        "probe_errors": probes,
        "injected_failures": injected,
        "degraded": field("degraded"),
        "exit_nonzero": exit_bad,
        "exit_nonzero_rate": exit_bad / n if n else 0.0,
        "timeouts": timeouts,
        "timeouts_rate": timeouts / n if n else 0.0,
        "interrupted_n": vs["interrupted_n"],
        "harness_n": vs["harness_n"],
        # источник вердикта: канал nonce пробы (journal/stdout) и расхождения журнала
        "probe_sources": field("probe_sources"),
        "calls_source_mismatch": field("calls_source_mismatch"),
        "journal_broken_runs": field("journal_broken_runs"),
        "calls_untrusted_runs": field("calls_untrusted_runs"),
        "untrusted_runs": field("untrusted_runs"),
    }


def arm_summary(arm, rows, boot=BOOT, seed=SEED):
    """Итог плеча: доля успеха по прогонам с вердиктом, без вердикта — счётчиком."""
    vs = verdict_stats(rows)
    cluster_ci, verdict_tasks = cluster_bootstrap_ci(rows, boot, seed)
    return {"arm": arm, "n": len(rows),
            "n_tasks": verdict_tasks,
            "tasks_total": len({r.get("task_id") for r in rows if r.get("task_id")}),
            "tasks_verdict": verdict_tasks,
            "answerable_n": vs["answerable_n"], "k": vs["k"],
            "timeout_n": vs["timeout_n"], "unverified_n": vs["unverified_n"],
            "interrupted_n": vs["interrupted_n"],
            "harness_n": vs["harness_n"],
            "rate": rate_of(vs), **wilson_of(vs),
            "cluster_ci": cluster_ci}


def analyze(runs, calls, boot=BOOT, seed=SEED, bench=None, bad_lines=0):
    # изолированный и хостовый прогон — разные условия: общая доля по ним врёт
    modes = {r.get("isolated") for r in runs if r.get("isolated") is not None}
    if len(modes) > 1:
        raise ValueError("в одной сводке смешаны изолированные и хостовые прогоны "
                         "(isolated true и false) — считайте их раздельно")
    arms = sorted({str(r.get("arm")) for r in runs if r.get("arm") is not None})
    agents = sorted({str(r.get("agent")) for r in runs if r.get("agent") is not None})
    walls = [r.get("wall_ms") for r in runs if isinstance(r.get("wall_ms"), (int, float))]
    n = len(runs)
    vs = verdict_stats(runs)
    overall_cc, overall_tasks = cluster_bootstrap_ci(runs, boot, seed)

    by_arm = defaultdict(list)
    for r in runs:
        by_arm[r.get("arm")].append(r)
    icc_map = icc_units(runs)

    summary = {
        "generated_at": time.strftime("%Y-%m-%dT%H:%M:%S"),
        "params": {"boot": boot, "seed": seed},
        "n_runs": n,
        "n_calls": len(calls),
        "n_tasks": len({r.get("task_id") for r in runs if r.get("task_id") is not None}),
        "arms": arms,
        "agents": agents,
        "models": sorted({str(r.get("model")) for r in runs if r.get("model") is not None}),
        "tiers": tier_sort({str(r.get("tier")) for r in runs if r.get("tier") is not None}),
        "profiles": sorted({str(r.get("profile")) for r in runs if r.get("profile") is not None}),
        "task_types": sorted({str(task_type(r)) for r in runs if task_type(r) is not None}),
        "overall": {"n": n, "n_tasks": overall_tasks,
                    "tasks_total": len({r.get("task_id") for r in runs
                                        if r.get("task_id") is not None}),
                    "tasks_verdict": overall_tasks,
                    "answerable_n": vs["answerable_n"], "k": vs["k"],
                    "rate": rate_of(vs), **wilson_of(vs), "cluster_ci": overall_cc,
                    "timeout_n": vs["timeout_n"], "interrupted_n": vs["interrupted_n"],
                    "unverified_n": vs["unverified_n"],
                    "unverified_by_reason": unverified_by_reason(runs),
                    "harness_n": vs["harness_n"]},
        "arms_summary": [],
        "cells": cells(runs, icc_map, boot, seed),
        "rating_by_tier": rating_by(runs, "tier", boot, seed),
        "rating_by_model": rating_by(runs, "model", boot, seed),
        "rating_by_type": rating_by(runs, "type", boot, seed),
        "mcnemar": mcnemar_tests(runs, arms, boot, seed),
        "time": {},
        "icc": icc_map,
        "errors": error_stats(runs, calls),
        "tokens": token_stats(runs),
        "bench": bench or {},
        "integrity": integrity(runs, calls, bench or {}, bad_lines),
        "verify": _verify_modes(runs, bench or {}),
    }
    summary["arms_summary"] = [arm_summary(a, rs, boot, seed)
                               for a, rs in sorted(by_arm.items(), key=lambda kv: str(kv[0]))]
    if walls:
        p50 = statistics.median(walls)
        p95 = quantile(walls, 0.95)
        summary["time"] = {
            "n": len(walls), "p50": p50, "p50_ci": bootstrap_ci(walls, statistics.median, boot, seed),
            "p95": p95, "p95_ci": bootstrap_ci(walls, lambda v: quantile(v, 0.95), boot, seed),
        }
    return summary


def _verify_modes(runs, bench):
    modes = set()
    for r in runs:
        if r.get("verify"):
            modes.add(str(r["verify"]))
    if isinstance(bench.get("verify"), str):
        modes.add(bench["verify"])
    cfg = bench.get("config")
    if isinstance(cfg, dict) and cfg.get("verify"):
        v = cfg["verify"]
        if isinstance(v, str):
            modes.add(v)
        elif isinstance(v, (list, tuple)):
            modes.update(str(x) for x in v)
    return sorted(modes)


def write_csv(runs, path):
    extras = sorted({k for r in runs for k in r} - set(RUN_FIELDS))
    fields = RUN_FIELDS + extras
    with open(path, "w", newline="", encoding="utf-8") as fh:
        w = csv.DictWriter(fh, fieldnames=fields, extrasaction="ignore")
        w.writeheader()
        for r in runs:
            row = {f: r.get(f) for f in fields}
            if r.get("tokens_source") == "none":
                row["cost"] = None  # подставленный ноль — не измеренная стоимость
            w.writerow(row)


def mark_stale(directory):
    """Старый stats.json при неудачном пересчёте — в stats.json.stale.

    Иначе отчёт прочитал бы прежние числа как свежие: каталог, который сейчас
    не пересчитался, ничем не отличается от каталога, который пересчитался.
    """
    path = os.path.join(directory, "stats.json")
    if os.path.exists(path):
        try:
            os.replace(path, path + ".stale")
        except OSError as exc:
            # не смогли убрать старый файл — говорим вслух: иначе отчёт прочтёт
            # прежние числа как свежие
            print(f"предупреждение: не удалось убрать {path} в .stale: {exc}",
                  file=sys.stderr)


def main(argv=None):
    ap = argparse.ArgumentParser(description="Статистика прогонов agentbench")
    ap.add_argument("--dir", required=True, help="каталог прогона (runs.jsonl, calls.jsonl)")
    ap.add_argument("--seed", type=int, default=SEED, help="seed бутстрапа")
    ap.add_argument("--boot", type=int, default=BOOT, help="число бутстрап-ресэмплов")
    args = ap.parse_args(argv)
    if args.boot < 1:
        print("ошибка: --boot должно быть >= 1", file=sys.stderr)
        return 2

    used_dirs = []
    problems = []
    try:
        runs_paths, calls_paths = find_inputs(args.dir, used_dirs, problems)
    except ValueError as exc:
        mark_stale(args.dir)
        print(f"ошибка: {exc}", file=sys.stderr)
        return 2
    if not runs_paths:
        mark_stale(args.dir)
        print(f"прогонов нет: runs.jsonl не найден в {args.dir}", file=sys.stderr)
        return 2
    runs, bad_runs = load_runs(runs_paths)
    if not runs:
        mark_stale(args.dir)
        print(f"прогонов нет: runs.jsonl в {args.dir} пуст", file=sys.stderr)
        return 2
    calls, bad_calls = load_calls(calls_paths)
    # ошибки прибора — по всем вошедшим каталогам, а не по одному свежему summary
    for run_dir in used_dirs:
        data = _read_summary_file(os.path.join(run_dir, "summary.json"))
        problems.extend(f"{os.path.basename(run_dir)}: {item}"
                        for item in instrumentation_problems(data))
    if bad_runs + bad_calls:
        problems.append(f"битые строки в runs/calls.jsonl: {bad_runs + bad_calls}")
    try:
        bench = bench_metadata(args.dir, used_dirs)
        summary = analyze(runs, calls, boot=args.boot, seed=args.seed, bench=bench,
                          bad_lines=bad_runs + bad_calls)
    except ValueError as exc:
        mark_stale(args.dir)
        print(f"ошибка: {exc}", file=sys.stderr)
        return 2
    summary["instrumentation_problems"] = list(problems)
    out = os.path.join(args.dir, "stats.json")
    csv_out = os.path.join(args.dir, "runs.csv")
    # неудачный пересчёт не должен оставлять старый stats.json как свежий:
    # пишем рядом и подменяем разом только после успеха
    tmp_json, tmp_csv = out + ".tmp", csv_out + ".tmp"
    with open(tmp_json, "w", encoding="utf-8") as fh:
        json.dump(summary, fh, ensure_ascii=False, indent=1)
    write_csv(runs, tmp_csv)
    os.replace(tmp_json, out)
    os.replace(tmp_csv, csv_out)

    ov = summary["overall"]
    wilson = ov.get("wilson") or [None, None]
    if ov.get("answerable_n"):
        rate_str = f"{ov['rate']:.3f}"
    else:
        rate_str = "нет вердиктов — не измерено"
    cc = ov["cluster_ci"]
    if cc and cc[0] is not None:
        cc_text = f"[{cc[0]:.3f}; {cc[1]:.3f}]"
    elif ov["n_tasks"] == 0:
        cc_text = "ДИ не оценим: задач нет"
    elif ov["n_tasks"] == 1:
        cc_text = "ДИ не оценим: одна задача"
    else:
        cc_text = "ДИ не оценим"
    wilson_text = (f"[{wilson[0]:.3f}; {wilson[1]:.3f}]"
                   if wilson and wilson[0] is not None else "—")
    print(f"прогонов {ov['n']}, с вердиктом {ov['answerable_n']}, задач {ov['n_tasks']}, "
          f"успех {ov['k']}/{ov['answerable_n']} = {rate_str} "
          f"ДИ кластерный {cc_text} "
          f"наивный {wilson_text}")
    print(f"без вердикта: таймаут {ov.get('timeout_n')}, обрыв {ov.get('interrupted_n')}, "
          f"harness {ov.get('harness_n')}, непроверено {ov.get('unverified_n')}")
    # причина непроверенности: без неё null-вердикт не отличить от отказа стенда
    ubr = ov.get("unverified_by_reason") or {}
    if ubr:
        print("непроверено по причинам: " + ", ".join(f"{k} {v}" for k, v in ubr.items()))
    total = (ov["answerable_n"] + ov["timeout_n"] + ov["interrupted_n"]
             + ov["harness_n"] + ov["unverified_n"])
    if total != ov["n"]:
        print(f"предупреждение: категории дают {total}, а прогонов {ov['n']}",
              file=sys.stderr)
    print(f"ячеек {len(summary['cells'])}, сравнений {len(summary['mcnemar'])}, "
          f"вызовов {summary['n_calls']}")
    sig = [t for t in summary["mcnemar"] if t.get("significant")]
    print(f"значимых после Холма: {len(sig)}")
    print(f"записано: {out}, {os.path.join(args.dir, 'runs.csv')}")
    if problems:
        print("ОТКАЗ: сводка снята, но прогон не чист:", file=sys.stderr)
        for item in problems:
            print(f"  {item}", file=sys.stderr)
    # нулевой знаменатель — не «выполнено»: файл записан, но доля не измерена
    return 2 if not ov.get("answerable_n") or problems else 0


if __name__ == "__main__":
    sys.exit(main())

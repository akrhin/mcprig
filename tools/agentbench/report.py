#!/usr/bin/env python3
"""Отчёт agentbench v2: report.md из stats.json.

    python3 tools/agentbench/stats.py  --dir DIR
    python3 tools/agentbench/report.py --dir DIR [--figs DIR/figs]

Пишет DIR/report.md: таблица по ячейкам с кластерным ДИ (бутстрап по задачам) и
наивным Уилсоном, времена с бутстрап-ДИ, парные сравнения плеч (точный Мак-Немар,
поправка Холма) с абзацем на каждое, ICC и design effect, классы ошибок, ссылки на
SVG, раздел «что не проверено».

`stats.json` обязателен: если его нет, а прогоны в каталоге есть — ошибка «сначала
stats.py». Пустой каталог (нет ни stats.json, ни прогонов) даёт отчёт «прогонов нет».
`summary.json` здесь читается только как метаданные bench.py (degraded/judge).
"""
from __future__ import annotations

import argparse
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import stats as S  # noqa: E402

FIGURE_NAMES = [
    ("success-by-tier.svg", "успех по числу серверов"),
    ("time-p50-p95.svg", "время p50/p95 по ячейкам"),
    ("latency-ccdf.svg", "CCDF задержек вызовов"),
    ("meta-share.svg", "доля meta-вызовов"),
    ("tokens-per-task.svg", "токены на задачу"),
    ("errors-by-class.svg", "ошибки по классам"),
    ("detail-vs-success.svg", "успех по detail"),
]

EMPTY = {
    "n_runs": 0, "n_calls": 0, "n_tasks": 0, "arms": [], "agents": [], "models": [],
    "tiers": [], "profiles": [], "task_types": [],
    "params": {"boot": S.BOOT, "seed": S.SEED},
    "overall": {"n": 0, "n_tasks": 0, "k": 0, "rate": None, "wilson": None,
                "cluster_ci": [None, None]},
    "arms_summary": [], "cells": [], "mcnemar": [], "time": {}, "icc": {},
    "errors": {"calls": 0, "failed": 0, "failed_rate": None, "truncated": 0,
               "truncated_unknown": 0, "truncated_rate": None, "by_class": {},
               "rates": {}, "arg_errors": 0},
    "tokens": {}, "integrity": {}, "bench": {}, "verify": [],
}


def pct(x):
    return "—" if x is None else f"{100.0 * x:.1f} %"


def rate_text(x):
    """Нулевой знаменатель — не 0 %, а «не измерено»."""
    return "— (не измерено)" if x is None else pct(x)


def num(x, digits=0):
    return "—" if x is None else f"{x:.{digits}f}"


def ci(pair, digits=1):
    if not pair or pair[0] is None:
        return "—"
    return f"[{100.0 * pair[0]:.{digits}f}; {100.0 * pair[1]:.{digits}f}]"


def cluster_ci_text(pair, n_tasks):
    """Кластерный ДИ или честная причина, почему его нет."""
    if pair and pair[0] is not None:
        if n_tasks is not None and n_tasks < 10:
            return ci(pair) + " (мало кластеров)"
        return ci(pair)
    if n_tasks == 1:
        return "ДИ не оценим: одна задача"
    if n_tasks is not None and n_tasks < 10:
        return "ДИ не оценим: мало кластеров"
    return "—"


def ms_ci(value, pair):
    if value is None:
        return "—"
    return f"{num(value)} {ci_ms(pair)}"


def ci_ms(pair):
    if not pair or pair[0] is None:
        return "—"
    return f"[{num(pair[0])}; {num(pair[1])}]"


def load(directory):
    """stats.json обязателен. Возвращает (summary, runs, error_message)."""
    stats_path = os.path.join(directory, "stats.json")
    try:
        runs_paths, calls_paths = S.find_inputs(directory)
    except ValueError as exc:
        # смешанные условия в runs/* — та же понятная ошибка, что у stats.py, а не traceback
        return None, [], f"ошибка: {exc}"
    if os.path.exists(stats_path):
        with open(stats_path, encoding="utf-8") as fh:
            return json.load(fh), S.load_runs(runs_paths)[0], None
    if runs_paths:
        return None, S.load_runs(runs_paths)[0], (
            f"stats.json нет в {directory} — сначала "
            f"`python3 tools/agentbench/stats.py --dir {directory}`")
    return dict(EMPTY), [], None


def verdict_line(ov):
    """Главная доля считается только по прогонам с вердиктом."""
    n = ov.get("n") or 0
    answered = ov.get("answerable_n", n)
    timed = ov.get("timeout_n") or 0
    unv = ov.get("unverified_n") or 0
    harness = ov.get("harness_n") or 0
    interrupted = ov.get("interrupted_n") or 0
    blind = n - answered
    if not blind:
        return f"Все {n} прогонов с вердиктом — основная доля считается по {answered}.\n"
    parts = [f"таймаут {timed}", f"непроверено {unv}"]
    if harness:
        parts.append(f"harness {harness}")  # без него B = T + U + H + I не сходится
    if interrupted:
        parts.append(f"обрыв стенда {interrupted}")
    return (f"из {n} прогонов {blind} без вердикта ({', '.join(parts)}), "
            f"основная доля считается по {answered}.\n")


def cells_table(summary):
    lines = [
        "| плечо | агент | серверов | профиль | модель | тип | n | с вердиктом | "
        "задач (вердикт/всего) | успех | "
        "ДИ кластерный | ДИ Уилсона (наивный) | p50, мс [ДИ] | p95, мс [ДИ] |",
        "|---|---|---|---|---|---|---|---|---|---|---|---|---|---|",
    ]
    for c in summary["cells"]:
        lines.append(
            f"| {c['arm']} | {c.get('agent')} | {c['tier']} | {c['profile']} | {c['model']} | "
            f"{c['task_type']} | {c['n']} | {c.get('answerable_n')} | "
            f"{c.get('tasks_verdict')}/{c.get('tasks_total')} | "
            f"{rate_text(c.get('rate'))} | "
            f"{cluster_ci_text(c.get('cluster_ci'), c.get('n_tasks'))} | "
            f"{ci(c.get('wilson'))} | "
            f"{ms_ci(c.get('p50'), c.get('p50_ci'))} | {ms_ci(c.get('p95'), c.get('p95_ci'))} |")
    return "\n".join(lines)


def comparison_paragraph(t):
    diff_pp = 100.0 * t["diff"]
    verdict = "значимо" if t["significant"] else "не значимо"
    n_tasks = t.get("n_tasks", t.get("n_pairs"))
    if t.get("scope") != "все прогоны":
        # срез — подгруппа: p не поправлен на множественность поиска срезов,
        # и заявлять по нему эффект нельзя
        verdict += " (подгруппа, без мощности)"
    if t.get("diff_ci"):
        ci_text = (f"95 % ДИ [{100.0 * t['diff_ci'][0]:+.1f}; "
                   f"{100.0 * t['diff_ci'][1]:+.1f}]")
    else:
        ci_text = t.get("diff_ci_note") or "ДИ не оценим"
    return (f"- **{t['arm_a']} против {t['arm_b']}**, разрез «{t['scope']}»: "
            f"парная подвыборка {n_tasks} задач, дискордантных по задаче {t['discordant']} "
            f"(только первое плечо лучше — {t['b']}, только второе — {t['c']}); "
            f"доли по ней: {t['arm_a']} {pct(t.get('rate_a'))} из {n_tasks} задач, "
            f"{t['arm_b']} {pct(t.get('rate_b'))} из {n_tasks} задач, "
            f"разница (A минус B) {diff_pp:+.1f} п.п. {ci_text}, "
            f"p Мак-Немара = {t['p_value']:.4f}, p Холма = {t['p_holm']:.4f} — {verdict} "
            f"на уровне 0,05.")


def _unit_label(v):
    return " / ".join(str(p) for p in (v.get("arm"), v.get("model"), v.get("agent"))
                      if p is not None)


def icc_block(icc):
    rows, skipped = [], []
    for key, v in icc.items():
        if not v or v.get("icc") is None:
            if v:
                skipped.append(f"{_unit_label(v)}: групп с повторами {v.get('tasks', 0)}, "
                               f"кластеров без повторов {v.get('dropped', 0)}")
            continue
        share = v.get("share") or {}
        rows.append(
            f"| {_unit_label(v)} | {v['tasks']} | {v.get('k') or num(v.get('k_mean'), 2)} | "
            f"{v.get('method')} | {v.get('dropped', 0)} | {num(v.get('icc'), 3)} | "
            f"{pct(share.get('task'))} | {pct(share.get('rep'))} | {pct(share.get('residual'))} |")
    if not rows:
        return "_ICC не считается: " + ("; ".join(skipped) if skipped else "повторов нет") + "._"
    head = [
        "| плечо / модель / агент | групп | повторов | метод | кластеров без повторов | ICC | "
        "доля задачи | доля повтора | остаток |",
        "|---|---|---|---|---|---|---|---|---|",
    ]
    tail = ""
    if skipped:
        tail = "\nНе оценены: " + "; ".join(skipped) + "."
    return "\n".join(head + rows) + tail


def errors_block(err):
    lines = ["| класс | вызовов | доля от всех вызовов |", "|---|---|---|"]
    for cls, cnt in err["by_class"].items():
        lines.append(f"| {cls} | {cnt} | {pct(err['rates'].get(cls))} |")
    unknown = err.get("truncated_unknown", 0)
    if err.get("truncated_rate") is None:
        trunc = f"усечённых ответов н/д (журнал не хранит признак; неизвестно у {unknown})"
    else:
        trunc = (f"усечённых ответов {err['truncated']} ({pct(err['truncated_rate'])})"
                 + (f", признак неизвестен у {unknown}" if unknown else ""))
    lines.append(f"\nВсего вызовов {err['calls']}, отказов {err['failed']} "
                 f"({pct(err['failed_rate']) if err.get('failed_rate') is not None else 'н/д'}), "
                 f"{trunc}, ошибок аргументов по runs.jsonl "
                 f"{err['arg_errors']}.")
    if err["by_class"].get("other"):
        # «other» — не таймаут, не транспорт, не аргументы и не 5xx: отказ есть,
        # а маркера причины в тексте нет. Текст лежит в calls.jsonl (`error_text`).
        lines.append("\nКласс `other` — отказы вызова, в чьём `error_text` нет ни "
                     "`timeout`/`deadline`, ни `refused`/`connect`, ни "
                     "`invalid`/`argument`/`missing`, ни 5xx: причину стенд не "
                     "узнал и не классифицировал; смотреть `error_text` в "
                     "`calls.jsonl`.")
    return "\n".join(lines)


def degraded_text(deg, quota=None, actual=None):
    """degraded из summary.json — dict «ячейка → типы» или число; сырой dict не печатаем.

    Рядом — фактические типы против квоты: «деградаций нет» само по себе не говорит,
    сколько прогонов каждого типа дошло до счёта.
    """
    if deg is None:
        text = "н/д (в summary.json поля нет)"
    elif isinstance(deg, dict):
        if not deg:
            text = "нет"
        else:
            parts = []
            for cell, types in sorted(deg.items(), key=lambda kv: str(kv[0])):
                if isinstance(types, (list, tuple)):
                    parts.append(f"{cell}: {', '.join(str(t) for t in types)}")
                else:
                    parts.append(f"{cell}: {types}")
            text = f"{len(deg)} ячеек — " + "; ".join(parts)
    elif deg:
        text = str(deg)
    else:
        text = "нет"
    if isinstance(quota, dict) and isinstance(actual, dict) and quota:
        text += "; типы actual/quota " + quota_text(quota, actual)
    return text


def quota_text(quota, actual):
    """Сколько прогонов какого типа реально пришло против квоты: «ячейка: T1 12/12»."""
    parts = []
    for cell, want in sorted(quota.items(), key=lambda kv: str(kv[0])):
        if not isinstance(want, dict):
            continue
        got = actual.get(cell) if isinstance(actual.get(cell), dict) else {}
        detail = ", ".join(f"{t} {got.get(t, 0)}/{want[t]}" for t in sorted(want))
        if detail:
            parts.append(f"{cell}: {detail}")
    return "; ".join(parts) or "—"


def chance_agreement(pairs):
    """Случайное согласие двух оценок 1–5: сумма произведений маргинальных долей."""
    n = len(pairs)
    if not n:
        return None
    labels = (1, 2, 3, 4, 5)
    pa = {k: sum(1 for a, _ in pairs if a == k) / n for k in labels}
    pb = {k: sum(1 for _, b in pairs if b == k) / n for k in labels}
    return sum(pa[k] * pb[k] for k in labels)


def judge_text(judge):
    """Самосогласие судьи: повтор той же модели — повторяемость, а не валидность.

    «Каппа 1.0» на перекошенной выборке не значит «судья верен»: при всех оценках в
    одном классе каппа вообще не считается, а высокое сырое согласие говорит лишь о
    том, что модель повторяет себя. Поэтому рядом печатаются доля совпадений,
    случайное согласие и то, каких оценок в выборке нет.
    """
    kappa = judge.get("kappa")
    pairs = judge.get("pairs_total", judge.get("doubles"))
    min_pairs = judge.get("min_pairs")
    meets = judge.get("meets_target")
    target = judge.get("target")
    bits = []
    if pairs is not None:
        bits.append(f"пар {pairs}"
                    + (f" (нужно ≥ {min_pairs})" if min_pairs is not None else ""))
    if meets is not None:
        bits.append("цель" + (f" {target}" if target is not None else "")
                    + (" достигнута" if meets else " не достигнута"))
    tail = (" (" + ", ".join(bits) + ")") if bits else ""
    scores = [tuple(p) for p in (judge.get("pair_scores") or [])
              if isinstance(p, (list, tuple)) and len(p) == 2]
    agreement = judge.get("agreement")
    if scores and agreement is not None:
        chance = chance_agreement(scores)
        if kappa is not None:
            kappa_txt = f"{kappa:.3f}"
        elif chance is not None and chance >= 1.0:
            kappa_txt = "н/д (все оценки в одном классе)"
        else:
            kappa_txt = "н/д"
        agree = sum(1 for a, b in scores if a == b)
        missing = [k for k in (1, 2, 3, 4, 5) if not any(k in p for p in scores)]
        hole = (f"; оценок {', '.join(map(str, missing))} в выборке нет"
                if missing else "")
        chance_txt = "н/д" if chance is None else f"{chance:.3f}"
        return (f"самосогласие судьи: {agree}/{len(scores)} (повтор той же модели, "
                f"temperature 0); agreement {agreement:.3f}, каппа {kappa_txt} при "
                f"случайном согласии {chance_txt}; это повторяемость, а не валидность"
                f"{hole}{tail}")
    if kappa is not None:
        return f"каппа судьи {num(kappa, 3)}{tail}"
    return "судья без каппы" + tail


def bench_block(bench):
    if not bench:
        return []
    parts = []
    if "degraded" in bench or bench.get("quota"):
        parts.append("деградаций " + degraded_text(bench.get("degraded"),
                                                    bench.get("quota"), bench.get("actual")))
    judge = bench.get("judge")
    if isinstance(judge, dict):
        parts.append(judge_text(judge))
    quota, actual = bench.get("quota"), bench.get("actual")
    if "degraded" not in bench and isinstance(quota, dict) and quota:
        parts.append("типы actual/quota " + quota_text(quota, actual))
    if not parts:
        return []
    return ["## Состояние стенда\n", "Из summary.json bench.py: " + ", ".join(parts) + ".\n"]


def isolation_block(bench):
    """Условия прогона: без них изолированный и хостовый прогон выглядят одинаково."""
    if not bench:
        return []
    isolated = bench.get("isolated")
    auth = bench.get("auth")
    if isolated is None and auth is None:
        return []
    docker = bench.get("docker") or {}
    image = (bench.get("image") or {}).get("id")
    egress = bench.get("egress") or {}
    parts = [f"изоляция: {'да' if isolated else 'НЕТ (--allow-unisolated)'}",
             f"креденшелы: {auth or '—'}"]
    if isolated:
        parts.append("демон: rootless" if docker.get("rootless") else "демон: ROOTFUL")
        if docker.get("context"):
            parts.append(f"контекст {docker['context']}")
        if image:
            parts.append(f"образ {short_sha(image)}")
        if egress.get("allow"):
            parts.append("egress " + ", ".join(f"{h}:{'/'.join(map(str, egress.get('ports') or [443]))}"
                                               for h in egress["allow"]))
    return ["## Условия прогона\n", ", ".join(parts) + ".\n"]


def short_sha(value):
    return f"`{str(value)[:12]}…`" if value else "—"


def sha_text(values):
    """Одно значение хеша либо перечень, если ячейки разошлись."""
    if not values:
        return "— (нет данных)"
    if len(values) == 1:
        return short_sha(values[0])
    return "разные: " + ", ".join(short_sha(v) for v in values)


def hashes_block(bench):
    """Какими входами получены числа: по хешам видно, что прогон можно повторить."""
    hashes = bench.get("hashes") or {}

    def values(value):
        """Хеш — строка (`verifier_sha256`) либо словарь по плечам/файлам."""
        items = [value] if isinstance(value, str) else list((value or {}).values())
        return sorted({str(v) for v in items if v})

    # seed и версия стенда входы не фиксируют: нужен хотя бы один content-хеш
    content = ("tasks_sha256", "catalog_sha256", "binary_sha256", "rubric_sha256",
               "verifier_sha256")
    if not any(values(hashes.get(k)) for k in content):
        if not bench.get("present"):
            reason = "summary.json нет"
        elif not hashes:
            reason = "в summary.json нет `hashes`"
        else:
            reason = "в `hashes` нет ни одного content-хеша (только seed/версия)"
        return ["## Зафиксированные входы\n",
                f"входы не зафиксированы: {reason} — числа не привязаны к задачам, "
                "каталогу и бинарю, повтор прогона не проверить.\n"]

    binary = hashes.get("binary_sha256") or {}
    binary_text = ", ".join(f"{name} {short_sha(sha)}"
                            for name, sha in sorted(binary.items())) or "—"
    unique = bench.get("config_sha256_unique") or {}
    config_text = ", ".join(f"{name} {len(s) or 1} хеш(а)" for name, s in sorted(unique.items()))
    lines = [
        "## Зафиксированные входы\n",
        "входы зафиксированы: tasks/catalog/binary/rubric sha256 — по ним видно, "
        "с какими задачами, каталогом и бинарём получены числа; сам прогон они "
        "не воспроизводят.\n",
        f"- задачи: {sha_text(values(hashes.get('tasks_sha256')))}",
        f"- каталог: {sha_text(values(hashes.get('catalog_sha256')))}",
        f"- проверки мира (`world_verify.py`, `tasks_real.py`, "
        f"`world/seed.py`, `world/world.py`): "
        f"{sha_text([hashes['verifier_sha256']] if hashes.get('verifier_sha256') else [])}",
        f"- бинари: {binary_text}",
        f"- рубрика судьи: {sha_text(values(hashes.get('rubric_sha256')))}",
        f"- seed {hashes.get('seed')}, bench {hashes.get('bench_version') or '—'}\n",
    ]
    if config_text:
        lines.append(f"- конфиг opencode (различных хешей за прогон): {config_text}")
    lines.append("- пересчитать хеш задач/каталога: "
                 "`canon_sha256(json.load(open('cells/<cell>/tasks.json')))` совпадает "
                 "с `hashes.tasks_sha256[<cell>]` (и так же для catalog.json)")
    return lines


def money(value):
    return "—" if value is None else f"{value:.4f}"


def cost_block(summary, bench):
    """Стоимость прогонов и отдельно — стоимость модели-судьи."""
    tok = summary.get("tokens") or {}
    judge = bench.get("judge") or {}
    show = lambda v: "н/д" if v is None else v  # noqa: E731 — «неизвестно» ≠ ноль
    lines = [
        "## Стоимость\n",
        f"Прогоны: токенов вход {show(tok.get('tokens_in'))}, "
        f"выход {show(tok.get('tokens_out'))}, "
        f"деньги {money(tok.get('cost'))} (источник есть у {tok.get('n_with_source')} "
        f"прогонов, нет у {tok.get('n_without_source')}).",
    ]
    if judge:
        votes = judge.get("votes") or 1
        lines.append(
            f"Судья {judge.get('model')}"
            f"{f', голосов {votes} (медиана)' if votes > 1 else ''}: "
            f"токенов вход {judge.get('judge_tokens_in')}, "
            f"выход {judge.get('judge_tokens_out')}, деньги {money(judge.get('judge_cost'))} "
            f"— отдельно от прогонов, в их cost не входят.")
    else:
        verify = set(summary.get("verify") or [])
        if not bench.get("present"):
            lines.append("Судья: стоимость н/д — summary.json нет, вызывался ли он, неизвестно.")
        elif "judge" in verify:
            lines.append("Судья: verify=judge, но в summary.json нет его метаданных — "
                         "стоимость н/д.")
        else:
            lines.append("Судья не вызывался (verify без judge) — его стоимость нулевая.")
    lines.append("")
    return lines


def integrity_block(it):
    if not it:
        return []
    fc = it.get("failed_cells")
    if fc is None:
        failed_text = "н/д (в summary.json поля нет)"
    else:
        failed_text = str(len(fc))
        if fc:
            failed_text += " (" + "; ".join(f"{k}: {v}" for k, v in sorted(fc.items())) + ")"
    n_transcript = it.get("n_transcript")
    bad = it.get("bad_lines")

    def show(value):
        return "н/д" if value is None else value

    src = it.get("probe_sources")
    if src is None:
        src_text = "н/д"
    else:
        src_text = ", ".join(f"{k} {v}" for k, v in
                             sorted(src.items(), key=lambda kv: str(kv[0]))) or "нет"
    # причина непроверенности: строки summary.json старых прогонов её не несут
    reasons = it.get("unverified_by_reason") or {}
    reason_lines = ([f"Непроверенные по причинам: "
                     f"{', '.join(f'{k} {v}' for k, v in reasons.items())}."]
                    if reasons else [])
    lines = [
        "## Целостность\n",
        f"Прогонов {it.get('n_runs')}, транскриптов "
        f"{'н/д' if n_transcript is None else n_transcript}, "
        f"битых строк журнала {'н/д' if bad is None else bad}.",
        f"Упавших ячеек {failed_text}.",
        f"Непроверенных прогонов {it.get('unverified_runs')}; "
        f"проба тула не удалась {it.get('probe_errors')} раз, отказов стенда "
        f"{it.get('harness_n')}, отказов парка (upstream 500) "
        f"{it.get('injected_failures')}; ошибки аргументов агента — отдельно, в «Ошибках».",
        *reason_lines,
        f"Деградации типов задач: {degraded_text(it.get('degraded'))}.",
        f"Источник вердикта: {src_text}; расхождений источников "
        f"{show(it.get('calls_source_mismatch'))}; прогонов с битым журналом "
        f"{show(it.get('journal_broken_runs'))}; untrusted {show(it.get('untrusted_runs'))}.",
        *( [f"Учёт вызовов по самоотчёту (журнала парка нет): "
            f"{it['calls_untrusted_runs']} прогон(ов) real — «ни одного вызова» "
            "не доказывает обход стенда."]
           if it.get("calls_untrusted_runs") else []),
        f"Прогонов с exit_code != 0: {it.get('exit_nonzero')} "
        f"({pct(it.get('exit_nonzero_rate'))}); таймаутов {it.get('timeouts')} "
        f"({pct(it.get('timeouts_rate'))}); обрыв стенда сигналом {it.get('interrupted_n')}.\n",
    ]
    return lines


def not_checked(summary, runs):
    items = []
    models = summary.get("models") or []
    if len(models) <= 1:
        items.append(f"Одна модель ({models[0] if models else '—'}) — перенос на другую модель не проверен (H6 открыта).")
    verify = set(summary.get("verify") or [])
    for r in runs:
        if r.get("verify"):
            verify.add(str(r["verify"]))
    if not verify:
        items.append("Поля verify в записях нет — не проверено, настоящий ли ответ или эхо.")
    elif verify <= {"echo"}:
        items.append("Проверка только эхо (verify=echo): понял ли агент ответ, не измерялось; "
                     "серверы синтетические.")
    else:
        items.append(f"Режимы проверки в данных: {', '.join(sorted(verify))}; рубрика судьи и "
                     f"каппа Коэна в отчёте не пересчитывались.")
    if not any(r.get("detail") or r.get("variant") for r in runs):
        items.append("Уровней detail в данных нет — экономия каталога против успеха не проверена (H4 открыта).")
    icc_vals = [v for v in (summary.get("icc") or {}).values() if v]
    if not any(v.get("icc") is not None for v in icc_vals):
        dropped = sum(v.get("dropped", 0) for v in icc_vals)
        dropped_tasks = set()
        for v in icc_vals:
            dropped_tasks.update(v.get("dropped_tasks") or [])
        items.append(f"Повторов на задачу нет или их меньше двух (кластеров без повторов "
                     f"{dropped}, уникальных задач {len(dropped_tasks)}) — "
                     f"шум повторов не оценён (ICC пуст).")
    tok = summary.get("tokens") or {}
    if tok.get("n_without_source"):
        items.append(f"Токены: у {tok['n_without_source']} прогонов нет источника "
                     f"(нет tokens_source или tokens_source=none) — исключены из графика "
                     f"токенов, cost у них null.")
    if summary.get("n_calls", 0) == 0:
        items.append("calls.jsonl пуст — классы ошибок и CCDF задержек не построены.")
    items.append("Транскрипты агента не разбирались: рассуждения и токены на сообщение вне отчёта.")
    items.append("Сравнение внутри одной задачи на разных seed не выполнено — знак эффекта между seed не проверен.")
    return "\n".join(f"- {x}" for x in items)


def build(directory, summary, runs, figs_dir=None):
    figs_dir = figs_dir or os.path.join(directory, "figs")
    if summary["n_runs"] == 0:
        out = ["# agentbench — отчёт по прогонам\n",
               f"Каталог прогона: `{os.path.abspath(directory)}`. Прогонов нет: "
               f"runs.jsonl отсутствует или пуст.\n",
               "## Что не проверено\n",
               "- Прогонов нет — ни одна гипотеза не проверена числами.\n"]
        return "\n".join(out)

    boot = (summary.get("params") or {}).get("boot", S.BOOT)
    seed = (summary.get("params") or {}).get("seed", S.SEED)
    out = ["# agentbench — отчёт по прогонам\n",
           f"Каталог прогона: `{os.path.abspath(directory)}`. "
           f"Прогонов {summary['n_runs']} (задач {summary.get('n_tasks')}), "
           f"вызовов MCP {summary['n_calls']}, сформировано {summary['generated_at']}.\n",
           f"Плечи: {', '.join(summary['arms']) or '—'}; "
           f"агенты: {', '.join(summary.get('agents') or []) or '—'}; "
           f"модели: {', '.join(summary['models']) or '—'}; "
           f"парки: {', '.join(summary['tiers']) or '—'}; "
           f"профили: {', '.join(summary['profiles']) or '—'}; "
           f"типы задач: {', '.join(summary['task_types']) or '—'}.\n",
           f"Интервалы успеха: кластерный бутстрап по задачам ({boot} ресэмплов, seed {seed}) — "
           f"основной; Уилсон — наивный (прогоны как независимые, завышает точность при "
           f"повторах одной задачи).\n"]

    ov = summary["overall"]
    out.append("## Итог\n")
    n_tasks = ov.get("n_tasks") or 0
    note = " (мало кластеров: бутстрап-ДИ — ориентир, не оценка)" if n_tasks < 10 else ""
    answered = ov.get("answerable_n", ov["n"])
    out.append(f"Успех {ov['k']} из {answered} прогонов с вердиктом = {rate_text(ov.get('rate'))}, "
               f"кластерный ДИ {cluster_ci_text(ov.get('cluster_ci'), n_tasks)}{note}, "
               f"наивный Уилсон {ci(ov.get('wilson'))} на {n_tasks} задачах.\n")
    out.append(verdict_line(ov))
    out.append("| плечо | n | с вердиктом | задач (вердикт/всего) | успех | ДИ кластерный | ДИ Уилсона |")
    out.append("|---|---|---|---|---|---|---|")
    for a in summary.get("arms_summary") or []:
        out.append(f"| {a['arm']} | {a['n']} | {a.get('answerable_n')} | "
                   f"{a.get('tasks_verdict')}/{a.get('tasks_total')} | "
                   f"{rate_text(a.get('rate'))} | "
                   f"{cluster_ci_text(a.get('cluster_ci'), a.get('n_tasks'))} | "
                   f"{ci(a.get('wilson'))} |")
    out.append("")
    arms = summary.get("arms_summary") or []
    if len(arms) > 1:
        itt = ", ".join(f"{a['arm']} {a.get('k', 0)}/{a['n']}" for a in arms)
        out.append(f"ITT (все прогоны плеча; прогон без вердикта — провал в "
                   f"знаменателе): {itt}. Доля из таблицы выше считается по прогонам "
                   f"с вердиктом — это другой знаменатель, числа не смешивать.\n")

    out.append("## Ячейки\n")
    out.append(cells_table(summary))
    out.append("")

    out.append("## Сравнения плеч (парный точный Мак-Немар, поправка Холма)\n")
    tests = summary.get("mcnemar") or []
    if tests:
        out.append("Доли и разница в этом разделе — по **парной подвыборке**: только задачи, "
                   "где вердикт есть у обоих плеч; знаменатель у каждой доли указан. "
                   "ITT (все прогоны плеча, прогоны без вердикта — провал в знаменателе) — "
                   "в таблице «Итог».\n")
        for t in tests:
            out.append(comparison_paragraph(t))
        out.append("")
        out.append("| A | B | разрез | задач | b | c | разница A−B, п.п. | 95 % ДИ | p | p Холма | значимо |")
        out.append("|---|---|---|---|---|---|---|---|---|---|---|")
        for t in tests:
            ci_text = (f"[{100.0 * t['diff_ci'][0]:+.1f}; {100.0 * t['diff_ci'][1]:+.1f}]"
                       if t.get("diff_ci") else t.get("diff_ci_note") or "—")
            out.append(f"| {t['arm_a']} | {t['arm_b']} | {t['scope']} | {t.get('n_tasks')} | "
                       f"{t['b']} | {t['c']} | {100.0 * t['diff']:+.1f} | {ci_text} | "
                       f"{t['p_value']:.4f} | {t['p_holm']:.4f} | "
                       f"{'да' if t['significant'] else 'нет'}"
                       f"{' (подгруппа)' if t.get('scope') != 'все прогоны' else ''} |")
        out.append("")
        out.append("Срезы кроме «все прогоны» дублируют общий, когда разрез не различает "
                   "прогоны, и потому не печатаются; оставшиеся — подгруппы: их p не "
                   "поправлен на поиск срезов, доказательством эффекта они не считаются.\n")
    else:
        out.append("Сравнивать нечего: в данных одно плечо или нет сопоставимых задач.")
    out.append("")

    tm = summary.get("time") or {}
    out.append("## Время\n")
    if tm:
        out.append(f"По {tm['n']} прогонам (включая таймауты и прогоны без вердикта): "
                   f"медиана {num(tm['p50'])} мс "
                   f"(95 % бутстрап-ДИ [{num(tm['p50_ci'][0])}; {num(tm['p50_ci'][1])}]), "
                   f"p95 {num(tm['p95'])} мс "
                   f"(95 % бутстрап-ДИ [{num(tm['p95_ci'][0])}; {num(tm['p95_ci'][1])}]), "
                   f"{boot} ресэмплов, seed {seed}.")
        out.append("")
    else:
        out.append("_wall_ms в данных отсутствует._\n")

    out.append("## Повторяемость (ICC) и design effect\n")
    out.append("Разложение вариации ответа на задачу / повтор / остаток; ICC — доля дисперсии, "
               "приходящаяся на задачу. design effect = 1 + (R−1)·ICC показывает, во сколько "
               "раз наивный ДИ уже честного.\n")
    out.append(icc_block(summary.get("icc") or {}))
    out.append("")
    de = [c.get("design_effect") for c in summary.get("cells") or [] if c.get("design_effect") is not None]
    if de:
        own = [c for c in summary.get("cells") or [] if c.get("icc_source") == "own"]
        if own:
            out.append(f"design effect по ячейкам: от {min(de):.2f} до {max(de):.2f} "
                       f"(ICC оценён по повторам).\n")
        else:
            out.append(f"design effect по ячейкам от {min(de):.2f} до {max(de):.2f}: ICC "
                       f"не оценён (нет повторов), принят 0 — поправка на кластеры не применена.\n")

    out.append("## Ошибки вызовов\n")
    out.append(errors_block(summary["errors"]))
    out.append("")

    out.extend(integrity_block(summary.get("integrity") or {}))

    out.extend(isolation_block(summary.get("bench") or {}))

    out.extend(bench_block(summary.get("bench") or {}))

    out.extend(hashes_block(summary.get("bench") or {}))

    out.extend(cost_block(summary, summary.get("bench") or {}))

    out.append("## Графики\n")
    rel = os.path.relpath(figs_dir, directory)
    for name, title in FIGURE_NAMES:
        path = os.path.join(figs_dir, name)
        mark = "" if os.path.exists(path) else " (не построен)"
        out.append(f"- [{title}]({os.path.join(rel, name)}){mark}")
    out.append("")

    out.append("## Что не проверено\n")
    out.append(not_checked(summary, runs))
    out.append("")
    return "\n".join(out)


def main(argv=None):
    ap = argparse.ArgumentParser(description="Отчёт agentbench → report.md")
    ap.add_argument("--dir", required=True, help="каталог прогона со stats.json")
    ap.add_argument("--out", default=None, help="путь report.md (по умолчанию DIR/report.md)")
    ap.add_argument("--figs", default=None, help="каталог с SVG (по умолчанию DIR/figs)")
    args = ap.parse_args(argv)
    summary, runs, err = load(args.dir)
    if err:
        print(err, file=sys.stderr)
        return 2
    text = build(args.dir, summary, runs, args.figs)
    path = args.out or os.path.join(args.dir, "report.md")
    with open(path, "w", encoding="utf-8") as fh:
        fh.write(text)
    print(path)
    return 0


if __name__ == "__main__":
    sys.exit(main())

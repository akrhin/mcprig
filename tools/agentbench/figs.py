#!/usr/bin/env python3
"""Графики agentbench v2: SVG из stats.json / runs.jsonl / calls.jsonl.

    python3 tools/agentbench/stats.py --dir DIR
    python3 tools/agentbench/figs.py  --dir DIR --out figs/

Список: успех по числу серверов с кластерными усами ДИ; p50/p95 времени по ячейкам;
CCDF задержек вызовов; доля meta-вызовов; токены на задачу; ошибки по классам (стек);
успех по `detail` с объёмом каталога — только если в данных есть уровни detail.
"""
from __future__ import annotations

import argparse
import json
import os
import statistics
import sys
from collections import defaultdict

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt  # noqa: E402

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import stats as S  # noqa: E402

FIGSIZE = (8, 5)
DPI = 110


def load(directory):
    """Возвращает (data, runs, calls, error): ошибка вместо traceback на смешанных условиях."""
    stats_path = os.path.join(directory, "stats.json")
    try:
        runs_paths, calls_paths = S.find_inputs(directory)
    except ValueError as exc:
        return None, [], [], f"ошибка: {exc}"
    runs = S.load_runs(runs_paths)[0]
    calls = S.load_calls(calls_paths)[0]
    if os.path.exists(stats_path):
        with open(stats_path, encoding="utf-8") as fh:
            data = json.load(fh)
    else:
        data = S.analyze(runs, calls)
    return data, runs, calls, None


def tier_sort(values):
    return S.tier_sort(values)


def series_label(arm, agent, summary):
    if len(summary.get("agents") or []) > 1:
        return f"{arm}/{agent}"
    return str(arm)


def merge_note(summary):
    parts = []
    if len(summary.get("profiles") or []) > 1:
        parts.append("профили объединены")
    if len(summary.get("models") or []) > 1:
        parts.append("модели объединены")
    return (" (" + ", ".join(parts) + ")") if parts else ""


def placeholder(name, out, note="нет данных"):
    fig, ax = plt.subplots(figsize=FIGSIZE, dpi=DPI)
    ax.axis("off")
    ax.text(0.5, 0.5, note, ha="center", va="center", fontsize=12, wrap=True)
    save(fig, name, out)


def save(fig, name, out):
    path = os.path.join(out, name)
    fig.tight_layout()
    fig.savefig(path, format="svg")
    plt.close(fig)
    print(path)


def fig_success_by_tier(data, out):
    rows = data.get("rating_by_tier") or []
    if not rows:
        return placeholder("success-by-tier.svg", out)
    agents = data.get("agents") or []
    tiers = tier_sort({str(r["tier"]) for r in rows})
    series = sorted({(str(r["arm"]), str(r.get("agent"))) for r in rows})
    fig, ax = plt.subplots(figsize=FIGSIZE, dpi=DPI)
    for arm, agent in series:
        pts = {str(r["tier"]): r for r in rows if str(r["arm"]) == arm and str(r.get("agent")) == agent}
        xs, ys, lo, hi = [], [], [], []
        for i, t in enumerate(tiers):
            r = pts.get(t)
            if not r or r.get("rate") is None:
                continue  # нет вердиктных прогонов — точки нет, а не ноль
            ci = r.get("cluster_ci") or r.get("wilson")
            xs.append(i)
            ys.append(r["rate"])
            # кластерный ДИ не оценим (одна задача / мало кластеров) — точка без усов
            if ci and ci[0] is not None:
                lo.append(r["rate"] - ci[0])
                hi.append(ci[1] - r["rate"])
            else:
                lo.append(0.0)
                hi.append(0.0)
        if xs:
            ax.errorbar(xs, ys, yerr=[lo, hi], marker="o", capsize=4,
                        label=series_label(arm, agent, data))
    ax.set_xticks(range(len(tiers)))
    ax.set_xticklabels(tiers)
    ax.set_xlabel("серверов в парке")
    ax.set_ylabel("доля успеха")
    ax.set_ylim(0, 1.02)
    ax.set_title("Успех по числу серверов (усы — кластерный ДИ 95 %)" + merge_note(data))
    if len(series) > 1:
        ax.legend()
    ax.grid(alpha=0.3)
    save(fig, "success-by-tier.svg", out)


def fig_time(data, runs, out):
    groups = defaultdict(list)
    for r in runs:
        w = r.get("wall_ms")
        if isinstance(w, (int, float)):
            groups[(r.get("arm"), r.get("agent"), str(r.get("tier")))].append(w)
    if not groups:
        return placeholder("time-p50-p95.svg", out)
    labels = sorted(groups, key=lambda k: (str(k[0]), tier_sort([k[2]])[0]))
    p50 = [statistics.median(groups[k]) for k in labels]
    p95 = [S.quantile(groups[k], 0.95) for k in labels]
    xs = range(len(labels))
    fig, ax = plt.subplots(figsize=FIGSIZE, dpi=DPI)
    ax.bar([x - 0.18 for x in xs], p50, width=0.36, label="p50")
    ax.bar([x + 0.18 for x in xs], p95, width=0.36, label="p95")
    ax.set_xticks(list(xs))
    ax.set_xticklabels([f"{series_label(a, g, data)}\n{t}" for a, g, t in labels], fontsize=8)
    ax.set_ylabel("время, мс")
    ax.set_title("Время прогона p50/p95 по плечу и числу серверов" + merge_note(data))
    ax.legend()
    ax.grid(alpha=0.3, axis="y")
    save(fig, "time-p50-p95.svg", out)


def fig_ccdf(calls, out):
    ms = sorted(c.get("ms") for c in calls
                if isinstance(c.get("ms"), (int, float)) and c["ms"] > 0)
    if len(ms) < 2:
        return placeholder("latency-ccdf.svg", out)
    n = len(ms)
    ys = [(n - i) / n for i in range(n)]
    fig, ax = plt.subplots(figsize=FIGSIZE, dpi=DPI)
    ax.step(ms, ys, where="post", color="#1f77b4")
    ax.set_xscale("log")
    ax.set_xlabel("задержка вызова, мс (лог)")
    ax.set_ylabel("доля вызовов с задержкой не меньше t")
    ax.set_title(f"CCDF задержек вызовов (n={n})")
    ax.grid(alpha=0.3, which="both")
    save(fig, "latency-ccdf.svg", out)


def fig_meta(data, runs, out):
    groups = defaultdict(lambda: [0, 0])
    for r in runs:
        meta = int(r.get("meta_calls") or 0)
        inv = int(r.get("invoke_calls") or 0)
        if meta + inv == 0:
            continue
        g = groups[(r.get("arm"), r.get("agent"), str(r.get("tier")))]
        g[0] += meta
        g[1] += inv
    if not groups:
        return placeholder("meta-share.svg", out)
    series = sorted({(str(k[0]), str(k[1])) for k in groups})
    tiers = tier_sort({k[2] for k in groups})
    fig, ax = plt.subplots(figsize=FIGSIZE, dpi=DPI)
    width = 0.8 / max(len(series), 1)
    for j, (arm, agent) in enumerate(series):
        xs, ys = [], []
        for i, t in enumerate(tiers):
            g = groups.get((arm, agent, t))
            if not g:
                continue
            xs.append(i + (j - (len(series) - 1) / 2) * width)
            ys.append(g[0] / (g[0] + g[1]) if g[0] + g[1] else 0)
        if xs:
            ax.bar(xs, ys, width=width, label=series_label(arm, agent, data))
    ax.set_xticks(range(len(tiers)))
    ax.set_xticklabels(tiers)
    ax.set_xlabel("серверов в парке")
    ax.set_ylabel("доля meta-вызовов")
    ax.set_ylim(0, 1.02)
    ax.set_title("Доля вызовов навигации (meta) от всех вызовов MCP" + merge_note(data))
    if len(series) > 1:
        ax.legend()
    ax.grid(alpha=0.3, axis="y")
    save(fig, "meta-share.svg", out)


def fig_tokens(data, runs, out):
    groups = defaultdict(list)
    skipped = 0
    for r in runs:
        # нет поля tokens_source — источник неизвестен, как и "none": ноль не рисуем
        if r.get("tokens_source") in (None, "none"):
            skipped += 1
            continue
        ti, to = r.get("tokens_in"), r.get("tokens_out")
        if isinstance(ti, (int, float)) or isinstance(to, (int, float)):
            groups[(r.get("arm"), r.get("agent"), str(r.get("tier")))].append((ti or 0) + (to or 0))
    groups = {k: v for k, v in groups.items() if v}
    note = f"; без источника токенов исключено {skipped}" if skipped else ""
    if not groups:
        return placeholder("tokens-per-task.svg", out,
                           "нет прогонов с известным источником токенов")
    labels = sorted(groups, key=lambda k: (str(k[0]), tier_sort([k[2]])[0]))
    fig, ax = plt.subplots(figsize=FIGSIZE, dpi=DPI)
    positions = range(len(labels))
    bp = ax.boxplot([groups[k] for k in labels], positions=list(positions), widths=0.5,
                    patch_artist=True)
    for patch in bp["boxes"]:
        patch.set_facecolor("#9ecae1")
    ax.set_xticks(list(positions))
    ax.set_xticklabels([f"{series_label(a, g, data)}\n{t}" for a, g, t in labels], fontsize=8)
    ax.set_ylabel("токены (вход + выход) на задачу")
    ax.set_title("Токены на задачу по плечу и числу серверов" + merge_note(data) + note)
    ax.grid(alpha=0.3, axis="y")
    save(fig, "tokens-per-task.svg", out)


def fig_errors(calls, runs, out):
    if not calls:
        return placeholder("errors-by-class.svg", out)
    run_arm = {r.get("run_id"): r.get("arm") for r in runs if r.get("run_id")}
    by_arm = defaultdict(lambda: defaultdict(int))
    for c in calls:
        arm = c.get("arm") or run_arm.get(c.get("run_id")) or "все"
        cls = S.classify_call(c)
        if cls:
            by_arm[str(arm)][cls] += 1
    if not by_arm:
        return placeholder("errors-by-class.svg", out)
    classes = sorted({c for v in by_arm.values() for c in v})
    arms = sorted(by_arm)
    fig, ax = plt.subplots(figsize=FIGSIZE, dpi=DPI)
    bottom = [0] * len(arms)
    for cls in classes:
        vals = [by_arm[a].get(cls, 0) for a in arms]
        ax.bar(arms, vals, bottom=bottom, label=cls)
        bottom = [b + v for b, v in zip(bottom, vals)]
    ax.set_ylabel("вызовов")
    ax.set_title("Ошибки вызовов по классам")
    if classes:
        ax.legend(fontsize=8)
    ax.grid(alpha=0.3, axis="y")
    save(fig, "errors-by-class.svg", out)


DETAILS = ["names", "signatures", "brief", "full"]
BYTES_FIELDS = ["catalog_bytes", "detail_bytes", "catalog_chars", "catalog_tokens", "detail_tokens"]


def fig_detail(runs, out):
    groups = defaultdict(list)
    for r in runs:
        d = r.get("detail") or r.get("variant")
        if d in DETAILS:
            groups[str(d)].append(r)
    if not groups:
        return None
    labels, rates, lo, hi = [], [], [], []
    for label in [l for l in DETAILS if l in groups]:
        rows = groups[label]
        vals = [S.run_ok(r) for r in rows]
        vals = [v for v in vals if v is not None]  # без вердикта — не провал
        if not vals:
            continue  # нет вердиктов на уровне — уровня нет на графике, а не 0 %
        ci = S.cluster_bootstrap_ci(rows)[0]
        rate = sum(vals) / len(vals)
        labels.append(label)
        rates.append(rate)
        if ci and ci[0] is not None:
            lo.append(rate - ci[0])
            hi.append(ci[1] - rate)
        else:
            lo.append(0.0)
            hi.append(0.0)  # ДИ не оценим — столбец без усов
    if not labels:
        return placeholder("detail-vs-success.svg", out, "нет вердиктов по уровням detail")
    field = next((f for f in BYTES_FIELDS if any(isinstance(r.get(f), (int, float)) for r in runs)), None)
    bytes_means = None
    if field:
        bytes_means = []
        for label in labels:
            vals = [r[field] for r in groups[label] if isinstance(r.get(field), (int, float))]
            bytes_means.append(statistics.mean(vals) if vals else 0)
    if bytes_means:
        fig, (ax, ax2) = plt.subplots(1, 2, figsize=FIGSIZE, dpi=DPI)
    else:
        fig, ax = plt.subplots(figsize=FIGSIZE, dpi=DPI)
        ax2 = None
    ax.bar(range(len(labels)), rates, yerr=[lo, hi], capsize=4, color="#74c476")
    ax.set_xticks(range(len(labels)))
    ax.set_xticklabels(labels)
    ax.set_ylim(0, 1.02)
    ax.set_xlabel("уровень detail")
    ax.set_ylabel("доля успеха")
    ax.set_title("Успех по detail (усы — кластерный ДИ 95 %)")
    ax.grid(alpha=0.3, axis="y")
    if ax2 is not None:
        ax2.bar(range(len(labels)), bytes_means, color="#9ecae1")
        ax2.set_xticks(range(len(labels)))
        ax2.set_xticklabels(labels)
        ax2.set_xlabel("уровень detail")
        ax2.set_ylabel(f"объём каталога, {field.split('_')[-1]}")
        ax2.set_title("Объём каталога по detail")
        ax2.grid(alpha=0.3, axis="y")
    save(fig, "detail-vs-success.svg", out)
    return "detail-vs-success.svg"


def main(argv=None):
    ap = argparse.ArgumentParser(description="Графики agentbench (SVG)")
    ap.add_argument("--dir", required=True, help="каталог прогона с stats.json/runs.jsonl")
    ap.add_argument("--out", default="figs", help="куда писать SVG")
    args = ap.parse_args(argv)

    data, runs, calls, err = load(args.dir)
    if err:
        print(err, file=sys.stderr)
        return 2
    os.makedirs(args.out, exist_ok=True)
    fig_success_by_tier(data, args.out)
    fig_time(data, runs, args.out)
    fig_ccdf(calls, args.out)
    fig_meta(data, runs, args.out)
    fig_tokens(data, runs, args.out)
    fig_errors(calls, runs, args.out)
    fig_detail(runs, args.out)
    return 0


if __name__ == "__main__":
    sys.exit(main())

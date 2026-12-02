#!/usr/bin/env python3
"""Куда уходит время прогона: разбор по слоям.

Отвечает на три вопроса по каталогу с результатами стенда (`runs/`):
  1. сколько стенных секунд ушло на сами вызовы инструментов, а сколько — на ходы модели;
  2. верен ли хвост задержек: первый вызов сервера (холодный старт ребёнка) против повторных;
  3. какие инструменты и какие отказы формируют хвост.

Запуск:
    python3 tools/agentbench/attribution.py /tmp/opencode/.../runs/<ts>
"""

from __future__ import annotations

import collections
import json
import pathlib
import statistics
import sys

import stats as S


def read(path: pathlib.Path) -> list[dict] | None:
    """None — файла нет (это не «0 записей»); список — записи, битые строки пропущены."""
    if not path.exists():
        return None
    out = []
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if line:
            try:
                out.append(json.loads(line))
            except json.JSONDecodeError:
                pass
    return out


def pct(values: list[float], q: float) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    idx = min(len(ordered) - 1, max(0, int(q * len(ordered)) - 1))
    return ordered[idx]


def main() -> int:
    if len(sys.argv) < 2:
        print(__doc__)
        return 2
    run = pathlib.Path(sys.argv[1])
    runs = read(run / "runs.jsonl")
    calls = read(run / "calls.jsonl")
    transcript = read(run / "transcript.jsonl")
    if not runs:
        print(f"нет runs.jsonl в {run}")
        return 1
    calls_present = calls is not None
    transcript_present = transcript is not None
    calls = calls or []
    transcript = transcript or []

    wall = sum(r.get("wall_ms") or 0 for r in runs) / 1000
    tool = sum(c.get("ms") or 0 for c in calls) / 1000
    turns = sum(1 for t in transcript if t.get("role") == "assistant")
    tokens_in = sum(r.get("tokens_in") or 0 for r in runs)
    tokens_out = sum(r.get("tokens_out") or 0 for r in runs)
    timeouts = sum(1 for r in runs if S.is_timeout(r))
    failed = sum(1 for c in calls if c.get("failed"))

    calls_text = f"{len(calls)} вызовов" if calls_present else "calls.jsonl нет"
    turns_text = f"{turns} ходов модели" if transcript_present else "transcript.jsonl нет"
    print(f"прогон {run.name}: {len(runs)} прогонов, {calls_text}, {turns_text}")
    print(f"  стена {wall:.0f} с = {wall / len(runs):.0f} с на прогон")
    if wall > 0:
        print(f"  вызовы инструментов {tool:.1f} с = {100 * tool / wall:.1f} % стены")
        print(f"  остальное — ходы модели и простой: {wall - tool:.0f} с = {100 * (wall - tool) / wall:.1f} %")
    else:
        print(f"  вызовы инструментов {tool:.1f} с; стена 0 с — проценты не считаются")
    if turns:
        print(f"  ходов модели {turns / len(runs):.1f} на прогон, {wall * 1000 / turns:.0f} мс на ход")
    else:
        print(f"  ходов модели {turns / len(runs):.1f} на прогон; мс на ход не считаются — ходов нет")
    print(f"  токены {tokens_in / len(runs):.0f} вход / {tokens_out / len(runs):.0f} выход на прогон")
    if calls_present:
        print(f"  таймаутов {timeouts}, отказов инструментов {failed} ({100 * failed / max(len(calls), 1):.0f} % вызовов)")

    if not calls_present:
        print("\ncalls.jsonl нет — холодный старт, хвост и классы отказов не считаются")
    else:
        # холодный старт ребёнка против повторных вызовов: ключ — ячейка, плечо и сервер.
        # Без ячейки второй прогон (другое плечо/парк) выглядел «тёплым», хотя ребёнок
        # сервера там поднимался впервые; мета-вызовы mcprig детей не поднимают.
        first: dict[tuple, dict] = {}
        later: list[dict] = []
        for call in calls:
            if call.get("server") == "mcprig":
                continue
            key = (call.get("cell_key"), call.get("arm"), call.get("server"))
            if key not in first:
                first[key] = call
            else:
                later.append(call)
        cold = [c.get("ms") or 0 for c in first.values()]
        warm = [c.get("ms") or 0 for c in later]
        cells = len({c.get("cell_key") for c in calls if c.get("server") != "mcprig"})
        print(f"\nхолодный старт ребёнка (ключ: ячейка, плечо, сервер): "
              f"n_cold={len(cold)}, n_warm={len(warm)}, ячеек {cells}")
        if cold and warm:
            print(f"  n={len(cold)} p50={statistics.median(cold):.0f} мс p90={pct(cold, 0.9):.0f} max={max(cold):.0f}")
            print("повторные вызовы:")
            print(f"  n={len(warm)} p50={statistics.median(warm):.0f} мс p90={pct(warm, 0.9):.0f} max={max(warm):.0f}")

        # кто формирует хвост вызовов
        by_tool: dict[str, list[float]] = collections.defaultdict(list)
        for call in calls:
            by_tool[str(call.get("tool"))].append(call.get("ms") or 0)
        top = sorted(by_tool.items(), key=lambda kv: -sum(kv[1]))[:6]
        print("\nхвост вызовов по инструментам (сумма времени убыв.):")
        for name, values in top:
            print(f"  {name:<34} n={len(values):<4} сумма {sum(values) / 1000:6.1f} с  p50 {statistics.median(values):5.0f}  max {max(values):6.0f}")

        # отказы: классы те же, что считает stats.py, — по одному определению на проект
        failed_by_class = collections.Counter()
        injected = 0
        for call in calls:
            cls = S.classify_call(call)
            if cls:
                failed_by_class[cls] += 1
            if call.get("injected"):
                injected += 1
        arg_errors = sum(int(r.get("arg_errors") or 0) for r in runs)
        print(f"\nклассы вызовов (stats.classify_call; truncated — усечение, не отказ): "
              f"отказов парка {injected}, ошибок аргументов агента {arg_errors}")
        for cls, count in sorted(failed_by_class.items()):
            print(f"  {cls:<10} {count}")

    slow_runs = sorted(runs, key=lambda r: -(r.get("wall_ms") or 0))[:3]
    print("\nсамые долгие прогоны:")
    for r in slow_runs:
        mine = sum(c.get("ms") or 0 for c in calls if c.get("run_id") == r.get("run_id")) / 1000
        print(f"  {r.get('run_id')}: стена {(r.get('wall_ms') or 0) / 1000:.0f} с, вызовы {mine:.1f} с, exit {r.get('exit_code')}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

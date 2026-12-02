#!/usr/bin/env python3
"""Пересуд сохранённых ответов без прогона агента: согласие судьи с собой.

Ответы берутся из runs.jsonl (`answer_text` — та самая финальная реплика, которую
судил основной прогон), рубрики — из tasks.json. Каждый ответ судится дважды.

    python3 tools/agentbench/kappa_offline.py <run_dir> --model opencode-go/x \\
        [--limit N] [--out kappa-offline.json]
"""
import argparse
import collections
import json
import pathlib

import bench  # рядом лежит: скрипт запускают из своего каталога
import verify


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("run_dir")
    ap.add_argument("--model", required=True)
    ap.add_argument("--limit", type=int, default=0)
    ap.add_argument("--out", default="kappa-offline.json")
    args = ap.parse_args()
    run = pathlib.Path(args.run_dir)
    tasks = {t.get("id"): t for t in json.loads((run / "tasks.json").read_text())}
    rows = [json.loads(l) for l in (run / "runs.jsonl").read_text().splitlines() if l.strip()]
    # answer_text в runs.jsonl: тот же текст, что судил основной прогон, а не весь
    # транскрипт (склейка промежуточных реплик делала из пересуда другой ответ)
    rows = [r for r in rows if r.get("answer_quality") is not None
            and str(r.get("answer_text") or "").strip()]
    if args.limit:
        rows = rows[: args.limit]
    pairs, scores, skipped = [], [], 0
    api_key = bench.judge_api_key()  # режим api: судья зовётся с хоста
    for r in rows:
        task = tasks.get(r["task_id"]) or {}
        answer = str(r.get("answer_text") or "")
        rubric = (task.get("check") or {}).get("rubric") or ""
        got = []
        for n in (1, 2):
            res = verify.run_judge(task.get("text", ""), rubric, answer,
                                   bench.session_id_for("kappa-offline", n,
                                                        r["run_id"], args.model),
                                   model=args.model, api_key=api_key)
            got.append(res.get("score"))
        if None in got:
            skipped += 1
            continue
        scores.extend(got)
        pairs.append(tuple(got))
    kappa = verify.cohen_kappa(pairs)
    report = bench.kappa_report(pairs)
    out = {
        "run_dir": str(run),
        "model": args.model,
        "pairs": len(pairs),
        "skipped": skipped,
        "kappa": kappa,
        "agreement": report["agreement"],
        "kappa_binary": report["kappa_binary"],
        "scores": dict(sorted(collections.Counter(scores).items())),
        "disagreements": [p for p in pairs if p[0] != p[1]],
    }
    pathlib.Path(args.out).write_text(json.dumps(out, ensure_ascii=False, indent=2))
    print(json.dumps({k: out[k] for k in ("model", "pairs", "skipped", "kappa",
                                  "agreement", "kappa_binary", "scores")},
                     ensure_ascii=False))


if __name__ == "__main__":
    main()

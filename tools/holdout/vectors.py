#!/usr/bin/env python3
"""Векторы каталога и запросов для замеров ранжирования.

Каталог и запросы берутся из замороженных снимков репозитория, поэтому файл
векторов воспроизводим: тот же каталог + та же модель дают те же числа.

    python3 tools/holdout/vectors.py --out /tmp/emb-holdout.json
    python3 tools/holdout/vectors.py --queries search --out /tmp/emb-eval.json

Нужен OpenAI-совместимый эндпоинт эмбеддингов (по умолчанию LiteLLM на
127.0.0.1:8787). Модель — `--model`, размерность файл не задаёт: её видно по
первому вектору.
"""

import argparse
import hashlib
import json
import pathlib
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parents[2]
TESTDATA = ROOT / "internal/mcpserver/testdata"
SNAPSHOTS = {
    "search": ("search_catalog.json", "search_queries.json"),
    "holdout": ("search_catalog.json", "search_holdout.json"),
}


def embed(api, model, texts, batch):
    out = []
    for i in range(0, len(texts), batch):
        body = json.dumps({"model": model, "input": texts[i : i + batch]}).encode()
        req = urllib.request.Request(api, data=body, headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=180) as r:
            out += [d["embedding"] for d in json.load(r)["data"]]
    return out


def sha256(payload):
    return hashlib.sha256(json.dumps(payload, sort_keys=True).encode()).hexdigest()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--queries", choices=sorted(SNAPSHOTS), default="holdout")
    ap.add_argument("--out", required=True)
    ap.add_argument("--api", default="http://127.0.0.1:8787/v1/embeddings")
    ap.add_argument("--model", default="perplexity/pplx-embed-v1-0.6b")
    ap.add_argument("--batch", type=int, default=20)
    a = ap.parse_args()

    cat_name, q_name = SNAPSHOTS[a.queries]
    tools = json.loads((TESTDATA / cat_name).read_text())
    queries = json.loads((TESTDATA / q_name).read_text())["queries"]

    tool_text = [f"{t['server']} {t['command']} {t.get('description', '')}" for t in tools]
    tool_vecs = embed(a.api, a.model, tool_text, a.batch)
    query_vecs = embed(a.api, a.model, [q["query"] for q in queries], a.batch)

    out = {
        "model": a.model,
        "snapshot": {"catalog": cat_name, "queries": q_name},
        "inputs_sha256": sha256({"tools": tool_text, "queries": [q["query"] for q in queries]}),
        "tools": [[t["server"], t["command"], v] for t, v in zip(tools, tool_vecs)],
        "queries": [[q["query"], q["want"], q["lang"], v] for q, v in zip(queries, query_vecs)],
    }
    pathlib.Path(a.out).write_text(json.dumps(out))
    print(f"{a.out}: {len(tool_vecs)} инструментов, {len(query_vecs)} запросов, "
          f"dim {len(tool_vecs[0])}, inputs_sha256 {out['inputs_sha256'][:16]}")


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Сколько байт отдаёт парк на каждом уровне detail (E1: объём ответа list_commands).

Поднимает собранный mcprig с готовым servers.json, шлёт initialize и четыре
`list_commands`, пишет размеры ответов в JSON.

    python3 tools/agentbench/e1vol.py --bin bench/mcprig-improved \\
        --config e1vol/servers.json --data-dir e1vol/state \\
        [--port 9755] [--token bench-token] [--out e1vol/bytes.json]
"""
import argparse
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--bin", required=True, help="собранный бинарь mcprig")
    ap.add_argument("--config", required=True, help="servers.json парка")
    ap.add_argument("--data-dir", required=True, help="MCPRIG_DATA_DIR процесса")
    ap.add_argument("--out", required=True, help="куда писать размеры ответов")
    ap.add_argument("--port", type=int, default=9755)
    ap.add_argument("--token", default="bench-token")
    a = ap.parse_args()

    proc = subprocess.Popen([a.bin, "-config", a.config], stdout=subprocess.PIPE,
                            stderr=subprocess.STDOUT, text=True,
                            env={**os.environ, "MCPRIG_DATA_DIR": a.data_dir})
    url = f"http://127.0.0.1:{a.port}/mcp"

    def post(payload, sid=None):
        data = json.dumps(payload).encode()
        req = urllib.request.Request(url, data=data, method="POST")
        req.add_header("Content-Type", "application/json")
        req.add_header("Accept", "application/json, text/event-stream")
        req.add_header("Authorization", f"Bearer {a.token}")
        if sid:
            req.add_header("Mcp-Session-Id", sid)
        try:
            r = urllib.request.urlopen(req, timeout=30)
            return r, r.read()
        except urllib.error.HTTPError as e:
            return e, e.read()

    try:
        sid = None
        for attempt in range(40):
            try:
                r, body = post({"jsonrpc": "2.0", "id": 1, "method": "initialize",
                                "params": {"protocolVersion": "2026-07-28", "capabilities": {},
                                           "clientInfo": {"name": "vol", "version": "1"}}})
                if r.status != 200:
                    raise RuntimeError(f"init {r.status} {body[:200]}")
                sid = r.headers.get("Mcp-Session-Id")
                break
            except Exception:
                time.sleep(0.5)
        else:
            print("server not up")
            print(proc.stdout.read()[-2000:])
            return 1
        post({"jsonrpc": "2.0", "method": "notifications/initialized"}, sid)
        out = {}
        for level in ("names", "brief", "signatures", "full"):
            r, body = post({"jsonrpc": "2.0", "id": 2, "method": "tools/call",
                            "params": {"name": "list_commands", "arguments": {"detail": level}}}, sid)
            # без проверки статуса тело 401/500 попало бы в «объём каталога»
            if r.status != 200:
                print(f"ошибка: list_commands {level}: HTTP {r.status} {body[:200]!r}",
                      file=sys.stderr)
                return 1
            if b'"error"' in body:
                print(f"ошибка: list_commands {level}: JSON-RPC error: {body[:200]!r}",
                      file=sys.stderr)
                return 1
            out[level] = len(body)
            print(level, len(body))
        if not out.get("full"):
            print("ошибка: ответ full пуст — отношение считать нельзя", file=sys.stderr)
            return 1
        with open(a.out, "w", encoding="utf-8") as fh:
            json.dump(out, fh)
        print("relation brief/full=%.2f names/full=%.2f"
              % (out["brief"] / out["full"], out["names"] / out["full"]))
        return 0
    finally:
        # сервер гасим в любом исходе, включая ранний return и исключение
        proc.terminate()
        try:
            proc.wait(timeout=20)
        except subprocess.TimeoutExpired:
            proc.kill()


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
"""Live regression of existing mcprig surface on the acceptance build:
BM25 search, invoke_command, catalog meta-tools, resources/prompts exposure,
set start/stop. Independent of the repo's Go tests."""
import json, os, sys, time, urllib.request, urllib.error

BASE = "http://127.0.0.1:9280"
ROOT = "/tmp/opencode/skills-accept"
LOG = ROOT + "/logs/acc-regression.json"
results = []


def rec(name, ok, detail=""):
    results.append({"name": name, "pass": bool(ok), "detail": str(detail)[:600]})
    print(("PASS  " if ok else "FAIL  ") + name + ("" if ok else " — " + str(detail)))


def http(method, url, body=None, headers=None, timeout=120):
    data = None
    if body is not None:
        data = body if isinstance(body, bytes) else json.dumps(body).encode()
    req = urllib.request.Request(url, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()


def api(method, path, body=None):
    st, out = http(method, BASE + path, body)
    try:
        return st, json.loads(out)
    except Exception:
        return st, out.decode("utf-8", "replace")


def jrpc(port, token, method, params, rid=7):
    st, raw = http("POST", "http://127.0.0.1:%d/mcp" % port,
                   {"jsonrpc": "2.0", "id": rid, "method": method, "params": params},
                   {"Authorization": "Bearer " + token, "Accept": "application/json, text/event-stream"})
    text = raw.decode("utf-8", "replace")
    try:
        return st, json.loads(text)
    except Exception:
        for line in text.splitlines():
            if line.strip().startswith("data:"):
                try:
                    return st, json.loads(line[5:].strip())
                except Exception:
                    pass
    return st, {"_raw": text}


def tool(port, token, name, args):
    st, msg = jrpc(port, token, "tools/call", {"name": name, "arguments": args})
    if "error" in msg:
        return None, msg
    parts = [c.get("text", "") for c in msg.get("result", {}).get("content", [])]
    return "".join(parts), msg


def scratch(name):
    p = os.path.join(ROOT, "logs", name)
    open(p, "w").write("scratch\n")
    return p


def main():
    api("DELETE", "/api/sets/reg")
    for nm in ("fix", "rp"):
        api("DELETE", "/api/servers/" + nm)
    st, out = api("POST", "/api/servers", {"name": "fix", "command": [ROOT + "/testmcp"],
                                           "description": "acceptance fixture"})
    rec("reg create server fix", st in (200, 201), (st, out))
    st, out = api("POST", "/api/servers", {"name": "rp", "command": ["python3", ROOT + "/acc/resprompt.py"],
                                           "expose": ["resources", "prompts"]})
    rec("reg create server rp with expose resources+prompts", st in (200, 201), (st, out))
    st, out = api("POST", "/api/sets", {"name": "reg", "servers": ["fix", "rp"], "port": 9183})
    rec("reg create set reg", st in (200, 201), (st, out))
    st, out = api("POST", "/api/sets/reg/start")
    rec("reg start set reg", st == 200 and out.get("running"), (st, out))
    st, sv = api("GET", "/api/state")
    s = [x for x in sv["sets"] if x["id"] == "reg"][0]
    port = s["port"]
    st, k = api("POST", "/api/sets/reg/keys", {"label": "acc-reg"})
    token = k["token"]
    st, init = jrpc(port, token, "initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                                "clientInfo": {"name": "acc", "version": "1"}})
    rec("reg initialize on set endpoint", st == 200 and "result" in init, st)

    st, msg = jrpc(port, token, "tools/list", {})
    names = [t["name"] for t in msg.get("result", {}).get("tools", [])]
    rec("reg meta-tools advertised", all(n in names for n in
        ("list_servers", "list_commands", "describe_commands", "invoke_command", "search_tools", "read_resource", "get_prompt")), names)

    text, msg = tool(port, token, "list_servers", {})
    rec("reg list_servers names fix and rp", text and "fix" in text and "rp" in text, (text or "")[:300])

    text, msg = tool(port, token, "list_commands", {"server": "fix"})
    rec("reg list_commands shows echo/fail", text and "echo" in text and "fail" in text, (text or "")[:300])

    text, msg = tool(port, token, "describe_commands", {"server": "fix", "command_names": ["echo"]})
    rec("reg describe_commands echo signature includes text", text and "text" in text, (text or "")[:300])

    text, msg = tool(port, token, "invoke_command", {"server": "fix", "command_name": "echo", "parameters": {"text": "ECHO-REG-7315"}})
    rec("reg invoke_command returns downstream output", text is not None and "ECHO-REG-7315" in text, (text or msg))

    text, msg = tool(port, token, "search_tools", {"query": "echo text back"})
    ok = False
    kind = ""
    try:
        out = json.loads(text)
        hits = out.get("results", [])
        ok = any(h.get("command_name") == "echo" and h.get("server") == "fix" for h in hits)
        kind = next((h.get("score_kind") for h in hits if h.get("command_name") == "echo"), "")
        if not ok:
            kind = "no-hit:" + json.dumps(hits)[:200]
    except Exception as e:
        kind = "parse:" + str(e) + (text or "")[:200]
    rec("reg search_tools BM25 finds echo with score_kind=bm25", ok and kind == "bm25", kind)

    text, msg = tool(port, token, "read_resource", {"server": "rp", "uri": "test://alpha"})
    rec("reg read_resource returns downstream resource body", text is not None and "RESOURCE-ALPHA-BODY-9142" in text, (text or msg))

    text, msg = tool(port, token, "get_prompt", {"server": "rp", "name": "greet"})
    rec("reg get_prompt returns downstream prompt body", text is not None and "PROMPT-GREET-BODY-6271" in text, (text or msg))

    text, msg = tool(port, token, "list_resources", {"server": "rp"})
    rec("reg list_resources shows test://alpha", text is not None and "test://alpha" in text, (text or msg))
    text, msg = tool(port, token, "list_prompts", {"server": "rp"})
    rec("reg list_prompts shows greet", text is not None and "greet" in text, (text or msg))

    st, out = api("POST", "/api/sets/reg/stop")
    rec("reg stop set via panel", st == 200 and not out.get("running", True), (st, out))
    time.sleep(1)
    alive = True
    try:
        http("GET", "http://127.0.0.1:%d/healthz" % port, timeout=2)
    except Exception:
        alive = False
    rec("reg stopped set no longer answers", not alive)
    st, out = api("POST", "/api/sets/reg/start")
    rec("reg restart set via panel", st == 200 and out.get("running"), (st, out))

    with open(LOG, "w") as f:
        json.dump(results, f, indent=1, ensure_ascii=False)
    bad = [r for r in results if not r["pass"]]
    print("\n%d checks, %d FAIL" % (len(results), len(bad)))
    for r in bad:
        print("FAILED:", r["name"], "—", r["detail"])
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())

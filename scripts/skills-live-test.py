#!/usr/bin/env python3
"""Live proof: opencode with experimental.mcp_skills loads mcprig's own skills.

Needs an isolated opencode serve instance, e.g.:

  XDG_CONFIG_HOME=... XDG_DATA_HOME=... XDG_CACHE_HOME=... XDG_STATE_HOME=... \
  OPENCODE_PASSWORD=test opencode serve --hostname 127.0.0.1 --port 4099

with an opencode.json that sets `experimental.mcp_skills: true` and an MCP
server named `mcprig` running `mcprig stdio --config <set.json>`.

  python3 scripts/skills-live-test.py --base http://127.0.0.1:4099 --dir /tmp/work \\
      --server mcprig --skill mcprig-usage
"""
import argparse
import base64
import json
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

fails = []


def check(cond, msg):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        fails.append(msg)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:4099")
    ap.add_argument("--dir", required=True, help="work directory passed as ?directory=")
    ap.add_argument("--server", default="mcprig", help="MCP server name in the opencode config")
    ap.add_argument("--skill", default="mcprig-usage", help="expected skill name")
    ap.add_argument("--description-substring", default="mcprig MCP proxy",
                    help="substring the registered description must contain")
    ap.add_argument("--body-substring", default="list_servers",
                    help="substring the SKILL.md body must contain")
    ap.add_argument("--file", action="append", default=[],
                    metavar="RELPATH=SOURCE",
                    help="also fetch RELPATH of the skill and compare it byte-for-byte "
                         "with the local SOURCE file; may repeat")
    ap.add_argument("--password", default="test")
    args = ap.parse_args()
    extra_files = []
    for spec in args.file:
        rel, sep, source = spec.partition("=")
        if not sep or not rel or not source:
            ap.error(f"--file wants RELPATH=SOURCE, got {spec!r}")
        with open(source, "rb") as fh:
            extra_files.append((rel, fh.read()))

    auth = "Basic " + base64.b64encode(f"opencode:{args.password}".encode()).decode()

    def req(method, path, body=None, timeout=15):
        url = args.base + path
        data = None if body is None else json.dumps(body).encode()
        r = urllib.request.Request(url, data=data, method=method)
        r.add_header("Authorization", auth)
        if data is not None:
            r.add_header("Content-Type", "application/json")
        try:
            with urllib.request.urlopen(r, timeout=timeout) as resp:
                return resp.status, resp.read()
        except urllib.error.HTTPError as e:
            return e.code, e.read()

    q = "?directory=" + urllib.parse.quote(args.dir, safe="")
    for _ in range(40):
        try:
            code, _ = req("GET", "/api/info" + q, timeout=2)
            if code == 200:
                break
        except Exception:
            pass
        time.sleep(0.5)
    else:
        print("FAIL opencode did not start")
        return 1
    print("PASS opencode server is up")

    for _ in range(40):
        code, raw = req("GET", "/api/mcp" + q, timeout=5)
        if code == 200 and any(x.get("name") == args.server for x in json.loads(raw).get("data", [])):
            break
        time.sleep(0.5)
    code, raw = req("POST", f"/api/experimental/mcp/{args.server}/connect" + q, timeout=20)
    if code == 404:
        time.sleep(1)
        code, raw = req("POST", f"/api/experimental/mcp/{args.server}/connect" + q, timeout=20)
    check(code in (200, 204), f"MCP server connect (http {code})")

    code, raw = req("POST", "/api/session" + q, {"title": "skills-live"}, timeout=20)
    check(code == 200, f"session create (http {code})")

    # the skill transform runs asynchronously once a session exists
    want = f"{args.server}:{args.skill}"
    mine = []
    for _ in range(40):
        code, raw = req("GET", "/api/skill" + q)
        skills = json.loads(raw)["data"] if code == 200 else []
        mine = [s for s in skills if s.get("id", "").startswith(args.server + ":")]
        if any(s.get("id") == want for s in mine):
            break
        time.sleep(0.5)
    check(code == 200, f"/api/skill (http {code})")
    print("registered MCP skills:", [s["id"] for s in mine])
    check(any(s.get("id") == want for s in mine), f"{want} is registered")
    s = next((x for x in mine if x.get("id") == want), None)
    if s is not None:
        check(s.get("name") == want, "display name is the registration id")
        check(args.description_substring in s.get("description", ""), "description came from frontmatter")
        check(s.get("path", "").startswith(f"skill://{want}/"), "virtual path is skill://<id>/SKILL.md")
        sid = urllib.parse.quote(s["id"], safe="")
        code, raw = req("GET", f"/api/experimental/skill/{sid}/file/SKILL.md" + q, timeout=20)
        body = raw.decode("utf-8", "replace")
        check(code == 200, f"read SKILL.md through opencode (http {code})")
        if code == 200:
            check("# " in body, "SKILL.md body served (frontmatter stripped)")
            check(args.body_substring in body, "body contains the expected text")
        for rel, source in extra_files:
            path = "/".join(urllib.parse.quote(part, safe="") for part in rel.split("/"))
            code, got = req("GET", f"/api/experimental/skill/{sid}/file/{path}" + q, timeout=20)
            check(code == 200, f"read {rel} through opencode (http {code})")
            if code == 200:
                check(got == source, f"{rel} served byte-for-byte ({len(got)} bytes)")

    print("\nRESULT:", "PASS" if not fails else f"FAIL ({len(fails)})")
    return 0 if not fails else 1


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
"""Live proof: two downstream testskills servers expose the SAME skill name
through one mcprig set, and opencode registers both under unique names.

Prepare an isolated opencode (opencode 2.4.2) with `experimental.mcp_skills:
true` and one MCP server named `mcprig` running a set config whose two stdio
servers both carry `expose: ["skills"]`:

  {"servers": [
    {"name": "sk-a", "command": ["/path/testskills"],
     "env": {"TESTSKILLS_DIR": "/tmp/live-a"}, "expose": ["skills"]},
    {"name": "sk-b", "command": ["/path/testskills"],
     "env": {"TESTSKILLS_DIR": "/tmp/live-b"}, "expose": ["skills"]}
  ]}

Both TESTSKILLS_DIRs contain the same skill directory name (default `shared`)
with different bodies. Start opencode on an isolated port and point the driver
at it:

  XDG_CONFIG_HOME=... XDG_DATA_HOME=... XDG_CACHE_HOME=... XDG_STATE_HOME=... \
  OPENCODE_PASSWORD=test opencode serve --hostname 127.0.0.1 --port 4099

  python3 scripts/skills-aggregator-live-test.py --base http://127.0.0.1:4099 \\
      --dir /tmp/work --server mcprig --skills sk-a=/tmp/live-a \\
      --skills sk-b=/tmp/live-b

mcprig namespaces the colliding skills as skill://mcprig/sk-a/shared/SKILL.md
and skill://mcprig/sk-b/shared/SKILL.md; opencode, seeing one opencode-level
skill name `mcprig:shared` twice, derives unique ids from the last two URI
segments: `mcprig:sk-a.shared` and `mcprig:sk-b.shared`. The driver asserts
both, reads each SKILL.md through opencode and compares the served bytes and
their sha256 with the local files.
"""
import argparse
import base64
import hashlib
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


def parse_frontmatter(path):
    with open(path, "rb") as fh:
        raw = fh.read()
    text = raw.decode("utf-8")
    if not text.startswith("---\n"):
        raise SystemExit(f"{path}: SKILL.md does not start with ---")
    end = text.find("\n---", 4)
    if end < 0:
        raise SystemExit(f"{path}: SKILL.md frontmatter has no closing ---")
    fm = {}
    for line in text[4:end].splitlines():
        if ": " in line:
            key, value = line.split(": ", 1)
            value = value.strip()
            if len(value) >= 2 and value[0] == '"' and value[-1] == '"':
                value = json.loads(value)
            fm[key.strip()] = value
    body = text[end + len("\n---"):].lstrip("\n")
    return raw, text, fm, body


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:4099")
    ap.add_argument("--dir", required=True, help="work directory passed as ?directory=")
    ap.add_argument("--server", default="mcprig", help="opencode MCP server name")
    ap.add_argument("--skills", action="append", required=True, metavar="SERVER=DIR",
                    help="downstream server name and its testskills directory; repeat")
    ap.add_argument("--skill-name", default="shared", help="colliding skill directory name")
    ap.add_argument("--password", default="test")
    args = ap.parse_args()

    locals_ = []
    for spec in args.skills:
        name, sep, root = spec.partition("=")
        if not sep or not name or not root:
            ap.error(f"--skills wants SERVER=DIR, got {spec!r}")
        path = f"{root.rstrip('/')}/{args.skill_name}/SKILL.md"
        raw, text, fm, body = parse_frontmatter(path)
        locals_.append({
            "server": name,
            "raw": raw,
            "text": text,
            "body": body,
            "fm": fm,
            "id": f"{args.server}:{name}.{args.skill_name}",
        })
    names = [s["id"] for s in locals_]
    check(len(set(names)) == len(names), f"expected ids are unique ({names})")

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
        code, _ = req("GET", "/api/info" + q, timeout=2)
        if code == 200:
            break
        time.sleep(0.5)
    else:
        print("FAIL opencode did not start")
        return 1
    print("PASS opencode server is up")

    code, raw = req("GET", "/api/mcp" + q, timeout=5)
    connected = False
    for _ in range(40):
        if code == 200:
            for item in json.loads(raw).get("data", []):
                status = item.get("status") or {}
                if item.get("name") == args.server and status.get("status") == "connected":
                    connected = True
        if connected:
            break
        time.sleep(0.5)
        code, raw = req("GET", "/api/mcp" + q, timeout=5)
    check(connected, f"MCP server {args.server} is connected")

    code, _ = req("POST", "/api/session" + q, {"title": "skills-aggregation-live"}, timeout=20)
    check(code == 200, f"session create (http {code})")

    # the skill transform runs asynchronously once a session exists
    want = set(names)
    mine = []
    for _ in range(40):
        code, raw = req("GET", "/api/skill" + q)
        skills = json.loads(raw)["data"] if code == 200 else []
        mine = [s for s in skills if s.get("id", "").startswith(args.server + ":")]
        if want <= {s.get("id") for s in mine}:
            break
        time.sleep(0.5)
    check(code == 200, f"/api/skill (http {code})")
    print("registered MCP skills:", [s["id"] for s in mine])
    check(want <= {s.get("id") for s in mine}, f"both colliding skills registered ({sorted(want)})")
    check(len({s.get("id") for s in mine if s.get("id") in want}) == len(want),
          "the two registrations have unique ids")
    check(all(s.get("path", "").startswith(f"skill://{s['id']}/") for s in mine),
          "each virtual path is skill://<id>/SKILL.md")

    for local in locals_:
        skill = next((x for x in mine if x.get("id") == local["id"]), None)
        check(skill is not None, f"{local['id']} is registered")
        if skill is None:
            continue
        check(skill.get("name") == local["id"], "display name is the registration id")
        check(local["fm"].get("description", "") in skill.get("description", ""),
              f"{local['id']} description came from its downstream frontmatter")
        sid = urllib.parse.quote(skill["id"], safe="")
        code, got = req("GET", f"/api/experimental/skill/{sid}/file/SKILL.md" + q, timeout=20)
        check(code == 200, f"read {local['id']} SKILL.md (http {code})")
        if code != 200:
            continue
        text = got.decode("utf-8", "replace")
        # opencode may serve the whole file or the body with frontmatter cut;
        # both are checked against the same local file. The body it cuts keeps
        # one blank line where the frontmatter ended.
        served = text.lstrip("\n")
        forms = {
            "file": local["text"],
            "body": local["body"].lstrip("\n"),
        }
        matched = next((kind for kind, value in forms.items() if served == value), None)
        check(matched is not None,
              f"{local['id']} SKILL.md matches the local file ({len(served)} bytes)")
        if matched is None:
            continue
        want_digest = "sha256:" + hashlib.sha256(forms[matched].encode("utf-8")).hexdigest()
        got_digest = "sha256:" + hashlib.sha256(served.encode("utf-8")).hexdigest()
        check(got_digest == want_digest,
              f"{local['id']} sha256 matches the local {matched} ({got_digest[:19]}…)")

    print("\nRESULT:", "PASS" if not fails else f"FAIL ({len(fails)})")
    return 0 if not fails else 1


if __name__ == "__main__":
    sys.exit(main())

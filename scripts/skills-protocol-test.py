#!/usr/bin/env python3
"""Protocol regression for mcprig skills (A1): discover -> list -> get -> read.

Speaks raw JSON-RPC over stdio, the way an MCP client does, and verifies the
size/sha256 of every file against the manifest the way opencode's skills client
does. The skill `mcprig-usage` must be present and its SKILL.md body readable.

    python3 scripts/skills-protocol-test.py --binary ./mcprig --config /tmp/empty.json

The config file may be `{"servers":[]}`: the skills surface does not need a
downstream server.
"""
import argparse
import base64
import hashlib
import json
import os
import subprocess
import sys
import tempfile

META = {
    "io.modelcontextprotocol/protocolVersion": "2026-07-28",
    "io.modelcontextprotocol/clientInfo": {"name": "protocol-test", "version": "0.1.0"},
    "io.modelcontextprotocol/clientCapabilities": {
        "extensions": {"io.modelcontextprotocol/skills": {}}
    },
}
SKILLS_EXT = "io.modelcontextprotocol/skills"

fails = []


def check(cond, msg):
    print(("PASS " if cond else "FAIL ") + msg)
    if not cond:
        fails.append(msg)


class Client:
    def __init__(self, binary, config, stderr_path):
        self.p = subprocess.Popen(
            [binary, "stdio", "--config", config],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=open(stderr_path, "wb"),
            text=True,
            bufsize=1,
        )
        self.id = 0

    def call(self, method, params):
        self.id += 1
        req = {"jsonrpc": "2.0", "id": self.id, "method": method, "params": params}
        self.p.stdin.write(json.dumps(req) + "\n")
        self.p.stdin.flush()
        line = self.p.stdout.readline()
        if not line:
            raise RuntimeError(f"{method}: server closed stdout")
        msg = json.loads(line)
        if "error" in msg:
            raise RuntimeError(f"{method}: {msg['error']}")
        return msg["result"]

    def call_expect_error(self, method, params):
        self.id += 1
        req = {"jsonrpc": "2.0", "id": self.id, "method": method, "params": params}
        self.p.stdin.write(json.dumps(req) + "\n")
        self.p.stdin.flush()
        line = self.p.stdout.readline()
        if not line:
            return None, "server closed stdout"
        msg = json.loads(line)
        return (msg.get("error"), msg.get("error", "")) if "error" in msg else (None, msg)

    def close(self):
        try:
            self.p.stdin.close()
        except Exception:
            pass
        self.p.terminate()
        try:
            self.p.wait(timeout=5)
        except subprocess.TimeoutExpired:
            self.p.kill()


def parse_frontmatter(text):
    if not text.startswith("---\n"):
        return None
    end = text.find("\n---", 4)
    if end < 0:
        return None
    parsed = {}
    for line in text[4:end].splitlines():
        if ": " in line:
            k, v = line.split(": ", 1)
            v = v.strip()
            if len(v) >= 2 and v[0] == '"' and v[-1] == '"':
                v = json.loads(v)
            parsed[k.strip()] = v
    return parsed


def check_entry(c, s):
    uri = s["uri"]
    check(uri.endswith("/SKILL.md"), f"skill uri ends /SKILL.md ({uri})")
    root = uri[: -len("SKILL.md")].rstrip("/")
    name = root.rsplit("/", 1)[-1]
    check(s["frontmatter"]["name"] == name, f"frontmatter.name matches directory segment ({name})")
    desc = s["frontmatter"].get("description", "")
    check(1 <= len(desc) <= 1024, "description length within 1..1024")
    res = s.get("resources")
    check(isinstance(res, list) and len(res) >= 1, "resources lists at least SKILL.md")
    if not isinstance(res, list):
        return
    uris = [r["uri"] for r in res]
    check(uri in uris, "resources[] includes the skill URI itself")
    for r in res:
        check(
            r["digest"].startswith("sha256:")
            and len(r["digest"]) == 71
            and all(ch in "0123456789abcdef" for ch in r["digest"][7:]),
            f"digest is sha256:<64 lowercase hex> ({r['uri']})",
        )
        check(isinstance(r["size"], int) and r["size"] >= 0, f"size is a non-negative integer ({r['uri']})")

    got = c.call("skills/get", {"uri": uri, "_meta": META})
    check(got.get("resultType") == "complete", f"skills/get resultType=complete ({name})")
    check(got.get("skill") == s, f"skills/get returns the same entry as skills/list ({name})")

    manifest = {r["uri"]: r for r in res}
    for r in res:
        read = c.call("resources/read", {"uri": r["uri"], "_meta": META})
        contents = read.get("contents", [])
        check(len(contents) == 1, f"resources/read returns one content item ({r['uri']})")
        if len(contents) != 1:
            continue
        item = contents[0]
        check(item.get("uri") == r["uri"], f"resources/read echoes the URI ({r['uri']})")
        check(not ("text" in item and "blob" in item),
              f"content carries either text or blob, never both ({r['uri']})")
        # Клиент opencode выбирает ветку по наличию text: blob — base64, и
        # digest/size считаются по декодированным байтам.
        if "blob" in item:
            raw = base64.b64decode(item["blob"])
            text = None
        else:
            text = item.get("text", "")
            raw = text.encode("utf-8")
        try:
            raw.decode("utf-8")
            valid_utf8 = True
        except UnicodeDecodeError:
            valid_utf8 = False
        check(valid_utf8 or "blob" in item,
              f"non-UTF-8 bytes arrive as blob ({r['uri']})")
        digest = "sha256:" + hashlib.sha256(raw).hexdigest()
        check(len(raw) == r["size"], f"size matches ({r['uri']}, {len(raw)} bytes)")
        check(digest == r["digest"], f"sha256 matches the manifest ({r['uri']})")
        if r["uri"] == uri:
            check(text is not None, "SKILL.md arrives as text, not blob")
            if text is not None:
                fm = parse_frontmatter(text)
                check(fm == s["frontmatter"], "frontmatter of SKILL.md equals the manifest")
    return manifest


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--binary", required=True, help="path to the built mcprig")
    ap.add_argument("--config", required=True, help='set config, e.g. {"servers":[]}')
    ap.add_argument("--stderr", default=os.path.join(tempfile.gettempdir(), "mcprig-skills-protocol-stderr.log"))
    args = ap.parse_args()
    os.makedirs(os.path.dirname(args.stderr) or ".", exist_ok=True)

    c = Client(args.binary, args.config, args.stderr)
    try:
        disc = c.call("server/discover", {"_meta": META})
        caps = disc.get("capabilities", {})
        check("2026-07-28" in disc.get("supportedVersions", []), "server/discover supports 2026-07-28")
        check(caps.get("resources") is not None, "capabilities.resources declared")
        check(caps.get("logging") is not None, "capabilities.logging declared (not lost)")
        ext = caps.get("extensions", {}).get(SKILLS_EXT)
        check(ext is not None, f"capabilities.extensions[{SKILLS_EXT}] declared")
        check(isinstance(ext, dict), "extension settings is an object")

        lst = c.call("skills/list", {"_meta": META})
        check(lst.get("resultType") == "complete", "skills/list resultType=complete")
        check(isinstance(lst.get("ttlMs"), int), "skills/list ttlMs is int")
        check(lst.get("cacheScope") in ("public", "private"), "skills/list cacheScope valid")
        skills = lst.get("skills", [])
        check(len(skills) >= 1, "skills/list returns at least one skill")
        names = [s.get("frontmatter", {}).get("name") for s in skills]
        check("mcprig-usage" in names, f"mcprig-usage is listed (got {names})")
        for s in skills:
            check_entry(c, s)

        code, msg = c.call_expect_error("skills/get", {"uri": "skill://mcprig/no-such-skill/SKILL.md", "_meta": META})
        check(code is not None, f"unknown skill URI is an error ({msg})")
    finally:
        c.close()
    print("\nRESULT:", "PASS" if not fails else f"FAIL ({len(fails)} checks)")
    return 0 if not fails else 1


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
"""Skills acceptance A1/A2/B1/B2 over the panel API + MCP wire.

Standalone, no repo test helpers: drives the same HTTP endpoints a user's
panel and client would. Writes results to logs/acc-<name>.json and prints a
PASS/FAIL line per check.
"""
import hashlib, json, os, shutil, sys, time, urllib.request, urllib.error

BASE = "http://127.0.0.1:9280"
ROOT = "/tmp/opencode/skills-accept"
DATA = ROOT + "/acc/skills-panel/data"
TESTSKILLS = ROOT + "/testskills"
LOG = ROOT + "/logs/acc-skills.json"
results = []


def rec(name, ok, detail=""):
    results.append({"name": name, "pass": bool(ok), "detail": str(detail)[:600]})
    print(("PASS  " if ok else "FAIL  ") + name + (" — " + str(detail) if detail and not ok else ""))


def http(method, path, body=None, base=BASE, headers=None, raw=False, timeout=60):
    url = path if path.startswith("http") else base + path
    data = None
    if body is not None:
        data = body if isinstance(body, bytes) else json.dumps(body).encode()
    req = urllib.request.Request(url, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    for k, v in (headers or {}).items():
        req.add_header(k, v)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            out = r.read()
            return r.status, out
    except urllib.error.HTTPError as e:
        return e.code, e.read()


def api(method, path, body=None):
    st, out = http(method, path, body)
    try:
        return st, json.loads(out)
    except Exception:
        return st, out.decode("utf-8", "replace")


def wait_health(base):
    for _ in range(60):
        try:
            if http("GET", base + "/healthz")[0] == 200:
                return True
        except Exception:
            pass
        time.sleep(0.3)
    return False


def mk_set(name, servers, port=None):
    st, out = api("DELETE", "/api/sets/" + name)
    body = {"name": name, "servers": servers}
    if port:
        body["port"] = port
    st, out = api("POST", "/api/sets", body)
    assert st in (200, 201), (st, out)
    return out


def start_set(name):
    st, out = api("POST", "/api/sets/%s/start" % name)
    assert st == 200 and out.get("running"), (st, out)
    st, setv = api("GET", "/api/state")
    s = [x for x in setv["sets"] if x["id"] == name][0]
    return s


def set_token(name):
    st, out = api("POST", "/api/sets/%s/keys" % name, {"label": "acc-" + name})
    assert st == 200, (st, out)
    return out["token"]


def mcp(port, token, method, params, rid):
    payload = json.dumps({"jsonrpc": "2.0", "id": rid, "method": method, "params": params}).encode()
    st, raw = http("POST", "http://127.0.0.1:%d/mcp" % port, payload,
                   headers={"Authorization": "Bearer " + token, "Accept": "application/json, text/event-stream"})
    text = raw.decode("utf-8", "replace")
    try:
        return st, json.loads(text), raw
    except Exception:
        pass
    for line in text.splitlines():
        line = line.strip()
        if line.startswith("data:"):
            try:
                return st, json.loads(line[5:].strip()), raw
            except Exception:
                continue
    return st, {"_raw": text}, raw


def init(port, token):
    st, msg, _ = mcp(port, token, "initialize", {
        "protocolVersion": "2025-06-18", "capabilities": {},
        "clientInfo": {"name": "acceptance", "version": "1"}}, 1)
    assert st == 200 and "result" in msg, (st, msg)
    return msg["result"]


def skills_list(port, token):
    st, msg, raw = mcp(port, token, "skills/list", {}, 2)
    assert st == 200 and "result" in msg, (st, msg, raw[:300])
    return msg["result"]


def read_uri(port, token, uri):
    st, msg, raw = mcp(port, token, "resources/read", {"uri": uri}, 3)
    return st, msg, raw


def content_bytes(msg):
    contents = msg["result"]["contents"]
    c = contents[0]
    if "text" in c:
        return c["text"].encode()
    import base64
    return base64.b64decode(c["blob"])


def sha(b):
    return hashlib.sha256(b).hexdigest()


def skill_map(res):
    return {s["uri"]: s for s in res.get("skills", [])}


def write_skill(root, name, body, extras=None):
    d = os.path.join(root, name)
    os.makedirs(d, exist_ok=True)
    with open(os.path.join(d, "SKILL.md"), "w") as f:
        f.write(body)
    for k, v in (extras or {}).items():
        p = os.path.join(d, k)
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "wb") as f:
            f.write(v)
    return d


def skill_body(name, desc, marker):
    return "---\nname: %s\ndescription: %s\n---\n\n# %s\n\n%s\n" % (name, desc, name, marker)


PNG = bytes.fromhex(
    "89504e470d0a1a0a0000000d49484452000000010000000108060000001f15c489"
    "0000000d4944415478da63fcffff3f030005fe02fea72d1a4e0000000049454e44ae426082")


def main():
    assert wait_health(BASE), "panel 9280 not healthy"
    os.makedirs(DATA, exist_ok=True)

    # ---------- A1: embedded skill ----------
    mk_set("main", [], 9180)
    s = start_set("main")
    port, tok = s["port"], set_token("main")
    r = init(port, tok)
    ext = ((r.get("capabilities") or {}).get("extensions") or {})
    rec("A1 discover declares io.modelcontextprotocol.skills",
        "io.modelcontextprotocol/skills" in ext, ext)
    lst = skills_list(port, tok)
    m = skill_map(lst)
    own = "skill://mcprig/mcprig-usage/SKILL.md"
    rec("A1 skills/list has %s" % own, own in m, sorted(m))
    st, msg, _ = read_uri(port, tok, own)
    body = content_bytes(msg) if st == 200 and "result" in msg else b""
    src = open(ROOT + "/internal/mcpserver/skilldata/mcprig-usage/SKILL.md", "rb").read()
    rec("A1 resources/read mcprig-usage byte-for-byte", body == src,
        "%d vs %d bytes" % (len(body), len(src)))
    rec("A1 resultType=complete + ttlMs=60000 + cacheScope=public",
        lst.get("resultType") == "complete" and lst.get("ttlMs") == 60000 and lst.get("cacheScope") == "public",
        {k: lst.get(k) for k in ("resultType", "ttlMs", "cacheScope")})

    # ---------- A2: data-dir skill, extra file, binary PNG, reload ----------
    skroot = os.path.join(DATA, "sets", "main", "skills")
    shutil.rmtree(skroot, ignore_errors=True)
    body2 = skill_body("acc-demo", "acceptance data-dir skill", "DATA-DIR-MARKER-4417")
    write_skill(skroot, "acc-demo", body2, {"notes.txt": b"extra file for acc-demo\n", "pixel.png": PNG})
    st, out = api("POST", "/api/sets/main/reload", {})
    rec("A2 panel reload (SIGHUP path) accepted", st == 200, (st, out))
    lst = skills_list(port, tok)
    m = skill_map(lst)
    uri2 = "skill://mcprig/acc-demo/SKILL.md"
    rec("A2 data-dir skill appears after reload", uri2 in m, sorted(m))
    if uri2 in m:
        res = {x["uri"]: x for x in m[uri2]["resources"]}
        rec("A2 manifest lists SKILL.md + notes.txt + pixel.png",
            len(res) == 3 and any(u.endswith("pixel.png") for u in res), sorted(res))
    st, msg, _ = read_uri(port, tok, uri2)
    rec("A2 SKILL.md bytes match disk", st == 200 and content_bytes(msg) == body2.encode(), st)
    st, msg, _ = read_uri(port, tok, "skill://mcprig/acc-demo/pixel.png")
    rec("A2 binary PNG bytes match disk (sha256)",
        st == 200 and content_bytes(msg) == PNG, st)
    # toggle off
    st, out = api("PUT", "/api/sets/main", {"skills": {"enabled": False}})
    rec("A2 PUT skills.enabled=false accepted", st == 200, (st, out))
    lst = skills_list(port, tok)
    m = skill_map(lst)
    rec("A2 disabled: only embedded skill is served", uri2 not in m and own in m, sorted(m))
    st, msg, _ = read_uri(port, tok, uri2)
    rec("A2 disabled: data-dir read refused", not (st == 200 and "result" in msg), st)
    st, out = api("PUT", "/api/sets/main", {"skills": {"enabled": True}})
    lst = skills_list(port, tok)
    rec("A2 re-enabled: data-dir skill served again", uri2 in skill_map(lst))
    st, sv = api("GET", "/api/sets/main/skills")
    names = [x.get("name") for x in sv.get("skills", [])] if isinstance(sv, dict) else []
    rec("A2 panel /api/sets/main/skills read-only list", st == 200 and "acc-demo" in names, (st, names))

    # ---------- B1: aggregator, colliding names, no expose ----------
    for nm in ("sk-a", "sk-b", "sk-plain"):
        api("DELETE", "/api/servers/" + nm)
    dirA = ROOT + "/acc/b1/a"
    dirB = ROOT + "/acc/b1/b"
    shutil.rmtree(ROOT + "/acc/b1", ignore_errors=True)
    bodyA = skill_body("shared", "alpha shared skill", "ALPHA-BODY-7391")
    bodyB = skill_body("shared", "bravo shared skill", "BRAVO-BODY-2846")
    write_skill(dirA, "shared", bodyA, {"notes.txt": b"alpha extra\n"})
    write_skill(dirB, "shared", bodyB)
    st, out = api("POST", "/api/servers", {
        "name": "sk-a", "command": [TESTSKILLS], "env": {"TESTSKILLS_DIR": dirA},
        "expose": ["skills"]})
    rec("B1 server sk-a created with expose:[skills]", st in (200, 201), (st, out))
    st, out = api("POST", "/api/servers", {
        "name": "sk-b", "command": [TESTSKILLS], "env": {"TESTSKILLS_DIR": dirB},
        "expose": ["skills"]})
    rec("B1 server sk-b created with expose:[skills]", st in (200, 201), (st, out))
    st, out = api("POST", "/api/servers", {
        "name": "sk-plain", "command": [TESTSKILLS], "env": {"TESTSKILLS_DIR": dirB}})
    rec("B1 server sk-plain created WITHOUT expose", st in (200, 201), (st, out))
    mk_set("agg", ["sk-a", "sk-b", "sk-plain"], 9181)
    s = start_set("agg")
    port, tok = s["port"], set_token("agg")
    init(port, tok)
    lst = skills_list(port, tok)
    m = skill_map(lst)
    ua, ub = "skill://mcprig/sk-a/shared/SKILL.md", "skill://mcprig/sk-b/shared/SKILL.md"
    rec("B1 both colliding downstream skills visible under unique URIs", ua in m and ub in m, sorted(m))
    rec("B1 URIs unique (map size == skills count)", len(m) == len(lst.get("skills", [])), (len(m), len(lst.get("skills", []))))
    st, msg, _ = read_uri(port, tok, ua)
    rec("B1 sk-a bytes byte-for-byte", st == 200 and content_bytes(msg) == bodyA.encode(), st)
    st, msg, _ = read_uri(port, tok, ub)
    rec("B1 sk-b bytes byte-for-byte", st == 200 and content_bytes(msg) == bodyB.encode(), st)
    st, msg, _ = read_uri(port, tok, "skill://mcprig/sk-a/shared/notes.txt")
    rec("B1 extra downstream file readable", st == 200 and content_bytes(msg) == b"alpha extra\n", st)
    man = m.get(ua, {})
    digest = sha(bodyA.encode())
    mdig = None
    for rsrc in man.get("resources", []):
        if rsrc["uri"].endswith("SKILL.md"):
            mdig = rsrc.get("digest")
    rec("B1 manifest digest matches sha256 of bytes", mdig == "sha256:" + digest, (mdig, digest))
    rec("B1 server without expose contributes nothing",
        not any("sk-plain" in u for u in m), [u for u in m if "sk-plain" in u])
    st, msg, _ = mcp(port, tok, "skills/get", {"uri": ua}, 4)
    rec("B1 skills/get resolves namespaced downstream URI", st == 200 and "result" in msg, st)

    # ---------- B2: quarantine ----------
    qroot = ROOT + "/acc/b2/skills"
    shutil.rmtree(ROOT + "/acc/b2", ignore_errors=True)
    v1 = skill_body("shared", "quarantine v1", "QUAR-V1-7420")
    v2 = skill_body("shared", "quarantine v2", "QUAR-V2-8153")
    v3 = skill_body("shared", "quarantine v3", "QUAR-V3-9326")
    qdir = write_skill(qroot, "shared", v1)
    skillmd = os.path.join(qdir, "SKILL.md")
    api("DELETE", "/api/servers/q")
    st, out = api("POST", "/api/servers", {
        "name": "q", "command": [TESTSKILLS], "env": {"TESTSKILLS_DIR": qroot},
        "expose": ["skills"]})
    mk_set("quar", ["q"], 9182)
    s = start_set("quar")
    port, tok = s["port"], set_token("quar")
    init(port, tok)
    uri = "skill://mcprig/q/shared/SKILL.md"
    lst = skills_list(port, tok)
    rec("B2 first sight auto-approved and served", uri in skill_map(lst), sorted(skill_map(lst)))
    st, msg, _ = read_uri(port, tok, uri)
    rec("B2 first read is v1", st == 200 and content_bytes(msg) == v1.encode(), st)
    lockpath = os.path.join(DATA, "sets", "quar", "skills.lock.json")
    lock = json.load(open(lockpath))
    ent = lock["skills"].get("q/shared", {})
    rec("B2 lock entry approvedBy=auto", ent.get("approvedBy") == "auto", ent)

    def restart():
        api("POST", "/api/sets/quar/restart", {})
        init(port, tok)

    open(skillmd, "w").write(v2)
    restart()
    lst = skills_list(port, tok)
    meta = lst.get("_meta", {}).get("skills", {})
    skipped = meta.get("skipped", [])
    rec("B2 changed manifest is skipped with reason",
        uri not in skill_map(lst) and any(x.get("server") == "q" for x in skipped), skipped)
    st, msg, raw = read_uri(port, tok, uri)
    leaked = b"QUAR-V2-8153" in raw
    rec("B2 changed manifest read refused without leaking bytes",
        not (st == 200 and "result" in msg) and not leaked, st)
    st, sv = api("GET", "/api/sets/quar/skills")
    changed = [x for x in sv.get("lock", []) if x.get("state") == "changed"] if isinstance(sv, dict) else []
    rec("B2 panel shows state=changed with both hashes",
        st == 200 and len(changed) == 1 and changed[0]["hash"] != changed[0]["approvedHash"], changed)

    # CLI approve
    env = dict(os.environ, MCPRIG_DATA_DIR=DATA)
    import subprocess
    p = subprocess.run([ROOT + "/mcprig", "approve", "--panel", BASE, "--set", "quar", "--skill", "q/shared"],
                       capture_output=True, text=True, env=env)
    rec("B2 CLI mcprig approve --set quar --skill q/shared exit 0", p.returncode == 0,
        (p.returncode, p.stdout[-300:], p.stderr[-300:]))
    st, msg, _ = read_uri(port, tok, uri)
    rec("B2 after CLI approve read is v2", st == 200 and content_bytes(msg) == v2.encode(), st)

    # panel approve
    open(skillmd, "w").write(v3)
    restart()
    lst = skills_list(port, tok)
    rec("B2 v3 held by quarantine before panel approve", uri not in skill_map(lst))
    st, out = api("POST", "/api/sets/quar/skills/approve", {"server": "q", "skill": "shared"})
    rec("B2 panel approve endpoint accepted", st == 200 and out.get("approved") == ["q/shared"], (st, out))
    st, msg, _ = read_uri(port, tok, uri)
    rec("B2 after panel approve read is v3", st == 200 and content_bytes(msg) == v3.encode(), st)

    # corrupt lock
    open(lockpath, "w").write("{not json")
    restart()
    lst = skills_list(port, tok)
    rec("B2 corrupt lock refuses all downstream skills", uri not in skill_map(lst), sorted(skill_map(lst)))
    st, msg, raw = read_uri(port, tok, uri)
    rec("B2 corrupt lock read refused without bytes",
        not (st == 200 and "result" in msg) and b"QUAR-V3-9326" not in raw, st)

    # leave a changed state for the panel screenshot (approve then re-change)
    os.remove(lockpath)
    restart()
    open(skillmd, "w").write(v1)
    restart()
    open(skillmd, "w").write(v2)
    restart()

    with open(LOG, "w") as f:
        json.dump(results, f, indent=1, ensure_ascii=False)
    bad = [r for r in results if not r["pass"]]
    print("\n%d checks, %d FAIL" % (len(results), len(bad)))
    for r in bad:
        print("FAILED:", r["name"], "—", r["detail"])
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())

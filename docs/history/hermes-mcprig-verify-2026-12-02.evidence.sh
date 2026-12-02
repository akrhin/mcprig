#!/usr/bin/env bash
# Read-only evidence for Hermes claims. No approvals, no config writes.
set -u
TOK=$(cat "$HOME/.config/mcprig/main.token")
MCP=http://127.0.0.1:9101/mcp
LOK=$HOME/.local/state/mcprig/sets/main/tools.lock.json
cd "$(dirname "$0")" || exit 1

call() { # $1=json body
  curl -s -m 25 -X POST "$MCP" -H 'Content-Type: application/json' \
    -H 'Accept: application/json, text/event-stream' \
    -H "Authorization: Bearer $TOK" -d "$1"
}

echo '### C1a tools.lock entry context7/resolve-library-id'
python3 - "$LOK" <<'PY'
import json,sys
d=json.load(open(sys.argv[1]))['tools']['context7/resolve-library-id']
print(json.dumps(d))
print('HAS_SEEN' if d.get('seen') else 'NO_SEEN')
PY
echo "exit=$?"

echo '### C1b live invoke context7/resolve-library-id'
OUT=$(call '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"invoke_command","arguments":{"server":"context7","command_name":"resolve-library-id","parameters":{"libraryName":"react","query":"react"}}}}')
echo "$OUT" | head -c 600
echo
echo "$OUT" | grep -q '"isError":true' && echo "RESULT=BLOCKED" || echo "RESULT=OK"

echo '### C1c approve target form exists'
~/.local/bin/mcprig approve --help 2>&1 | grep -E '^\s+-(set|all)' ; echo "exit=$?"

echo '### C2 list_servers approval field'
call '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_servers","arguments":{}}}' \
 | python3 -c 'import sys,json
for l in sys.stdin:
    if l.startswith("data: "):
        d=json.loads(l[6:]); r=json.loads(d["result"]["content"][0]["text"])
        s=r["servers"]; print("servers",len(s),"approval_values",sorted({x.get("approval") for x in s}),"unhealthy",[x["name"] for x in s if not x.get("healthy")])'
echo "exit=$?"

echo '### C3 live search_tools, RU vs EN'
for q in 'задачи на сегодня' 'трекер задач' 'поиск' 'документация' 'список задач' 'git pull request'; do
  printf '%-22s -> ' "$q"
  call "{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"search_tools\",\"arguments\":{\"query\":\"$q\",\"limit\":3}}}" \
   | python3 -c 'import sys,json
for l in sys.stdin:
    if l.startswith("data: "):
        d=json.loads(l[6:]); r=json.loads(d["result"]["content"][0]["text"])
        print("n=%d no_match=%s rerank=%s dense=%s top=%s"%(len(r.get("results") or []),r.get("no_match"),r.get("rerank"),r.get("dense"),[x["server"]+"/"+x["command_name"] for x in (r.get("results") or [])][:3]))'
done
echo "exit=$?"

echo '### C4a raw protocol resources/list'
call '{"jsonrpc":"2.0","id":4,"method":"resources/list","params":{}}' | head -c 300; echo
echo '### C4b meta-tool list_resources (no args)'
call '{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_resources","arguments":{}}}' | head -c 300; echo
echo '### C4c meta-tool list_resources server=serena'
call '{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_resources","arguments":{"server":"serena"}}}' | head -c 400; echo
echo '### C4d expose blocks in live servers.json'
python3 -c 'import json;d=json.load(open("'"$HOME"'/.local/state/mcprig/sets/main/servers.json"));print("servers",len(d["servers"]),"with_expose",[s["name"] for s in d["servers"] if s.get("expose")])'
echo "exit=$?"

echo '### C5 live search block in set'
python3 -c 'import json;d=json.load(open("'"$HOME"'/.local/state/mcprig/sets/main/servers.json"));print("search=",d.get("search"))'
echo "exit=$?"

# ha lives on :9102 under its own bearer (ha.key); main's token gets 401 there.
echo '### C2b ha list_servers (raw 9102)'
TOK=$(cat "$HOME/.config/mcprig/ha.key")
MCP=http://127.0.0.1:9102/mcp
call '{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"list_servers","arguments":{}}}' \
 | python3 -c 'import sys,json
for l in sys.stdin:
    if l.startswith("data: "):
        d=json.loads(l[6:]); r=json.loads(d["result"]["content"][0]["text"])
        s=r["servers"]
        print("ha servers",len(s),"approvals",sorted({x.get("approval") for x in s}),
              "every_healthy=%s every_unknown=%s states=%s"%(
                  all(x.get("healthy") is True for x in s),
                  all(x.get("unknown") is True for x in s),
                  sorted({str(x.get("state")) for x in s})))'
echo "exit=$?"

echo '### C3b live search_tools on ha (Hermes set), RU vs EN'
for q in 'задачи на сегодня' 'трекер задач' 'my tasks today' 'task tracker' 'на' 'статьи' 'прочитанные' 'новости'; do
  printf '%-22s -> ' "$q"
  call "{\"jsonrpc\":\"2.0\",\"id\":8,\"method\":\"tools/call\",\"params\":{\"name\":\"search_tools\",\"arguments\":{\"query\":\"$q\",\"limit\":5}}}" \
   | python3 -c 'import sys,json
for l in sys.stdin:
    if l.startswith("data: "):
        d=json.loads(l[6:]); r=json.loads(d["result"]["content"][0]["text"])
        print("n=%d no_match=%s top=%s"%(len(r.get("results") or []),r.get("no_match"),
              [x["server"]+"/"+x["command_name"] for x in (r.get("results") or [])][:3]))'
done
echo "exit=$?"

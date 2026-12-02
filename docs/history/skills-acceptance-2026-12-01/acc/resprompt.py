#!/usr/bin/env python3
"""Minimal stdio MCP fixture with one resource and one prompt, for the live
regression of resources/prompts exposure. Newline-delimited JSON-RPC 2.0."""
import json, sys

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

RES_URI = "test://alpha"
PROMPT = "greet"
for line in sys.stdin:
    line = line.strip()
    if not line:
        continue
    try:
        req = json.loads(line)
    except Exception:
        continue
    rid = req.get("id")
    method = req.get("method")
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": rid, "result": {
            "protocolVersion": req.get("params", {}).get("protocolVersion", "2025-06-18"),
            "capabilities": {"tools": {}, "resources": {}, "prompts": {}},
            "serverInfo": {"name": "resprompt", "version": "0.0.1"}}})
    elif method in ("notifications/initialized", "notifications/cancelled"):
        continue
    elif method == "ping":
        send({"jsonrpc": "2.0", "id": rid, "result": {}})
    elif method == "tools/list":
        send({"jsonrpc": "2.0", "id": rid, "result": {"tools": []}})
    elif method == "resources/list":
        send({"jsonrpc": "2.0", "id": rid, "result": {"resources": [
            {"uri": RES_URI, "name": "alpha", "mimeType": "text/plain",
             "description": "acceptance resource"}]}})
    elif method == "resources/read":
        uri = (req.get("params") or {}).get("uri", "")
        if uri != RES_URI:
            send({"jsonrpc": "2.0", "id": rid, "error": {"code": -32602, "message": "unknown resource"}})
        else:
            send({"jsonrpc": "2.0", "id": rid, "result": {"contents": [
                {"uri": RES_URI, "mimeType": "text/plain", "text": "RESOURCE-ALPHA-BODY-9142"}]}})
    elif method == "resources/templates/list":
        send({"jsonrpc": "2.0", "id": rid, "result": {"resourceTemplates": []}})
    elif method == "prompts/list":
        send({"jsonrpc": "2.0", "id": rid, "result": {"prompts": [
            {"name": PROMPT, "description": "acceptance prompt",
             "arguments": [{"name": "who", "required": False}]}]}})
    elif method == "prompts/get":
        name = (req.get("params") or {}).get("name", "")
        if name != PROMPT:
            send({"jsonrpc": "2.0", "id": rid, "error": {"code": -32602, "message": "unknown prompt"}})
        else:
            send({"jsonrpc": "2.0", "id": rid, "result": {"description": "acceptance prompt",
                "messages": [{"role": "user", "content": {"type": "text",
                    "text": "PROMPT-GREET-BODY-6271"}}]}})
    elif rid is not None:
        send({"jsonrpc": "2.0", "id": rid, "error": {"code": -32601, "message": "method not found"}})

---
name: mcprig-usage
description: "Use the mcprig MCP proxy: list_servers, list_commands, invoke_command, invoke_many, search_tools."
---
# mcprig usage

mcprig is one MCP proxy in front of many downstream servers. Tools:

- `list_servers` — what is available, with tags and a hint.
- `list_commands` — tool catalog of one server or several; use `detail` to keep the answer small.
- `describe_commands` — exact signatures for the commands you plan to call.
- `invoke_command` — call one downstream tool. Put its arguments inside `parameters`.
- `invoke_many` — up to 8 independent calls in one request.
- `search_tools` — find a command by intent when the server name is unknown.

Start with `list_servers` or `search_tools`, then `invoke_command`.

#!/usr/bin/env bash
# Run a live opencode 2.4.2 session against the acceptance set and prove the
# skill body reached the model. Args: <port> <token> <skill-id> <marker> <out>
set -uo pipefail
PORT=$1; TOKEN=$2; SKILL=$3; MARKER=$4; OUT=$5
PROJ=/tmp/opencode/skills-accept/oc-project
mkdir -p "$PROJ"
cat > "$PROJ/opencode.jsonc" <<EOF
{
  "\$schema": "https://opencode.ai/config.json",
  "experimental": {"mcp_skills": true},
  "mcp": {
    "servers": {
      "mcprig": {
        "type": "remote",
        "url": "http://127.0.0.1:$PORT/mcp",
        "oauth": false,
        "headers": {"Authorization": "Bearer $TOKEN"}
      }
    }
  }
}
EOF
cd "$PROJ" || exit 1
timeout 300 opencode run --standalone --auto --format json --print-logs --log-level debug \
  "Use the skill tool to load the skill named '$SKILL'. Then reply with the exact line from the loaded SKILL.md that contains '$MARKER'. Reply with only that line." \
  > "$OUT" 2> "$OUT.log"
echo "opencode exit=$?"
grep -c "$MARKER" "$OUT" || true

#!/usr/bin/env bash
# Contract gate: our manager against a live reference or our own product.
#   E2E_BASE=http://127.0.0.1:9091 scripts/contract-e2e.sh   # TS reference
#   E2E_BASE=http://127.0.0.1:9091 scripts/contract-e2e.sh   # mcprig panel (no auth)
#   E2E_AUTH=1 E2E_PASSWORD=<пароль> E2E_BASE=http://127.0.0.1:9091 scripts/contract-e2e.sh
#     # парольная панель: suite входит (E2E_USER, по умолчанию admin) и проверяет
#     # анонимный 401; API-контракт не меняется
# E2E_STRICT=0 downgrades the reference's known defects to log lines.
set -euo pipefail
cd "$(dirname "$0")/.."

base="${E2E_BASE:-http://127.0.0.1:9091}"
echo "contract e2e against $base"
# go test возвращает 0 и при -run без совпадений, и при SKIP: зелёным прогон
# признаётся только по строке "--- PASS: TestContract".
LOG=$(mktemp "${TMPDIR:-/tmp}/mcprig-contract-e2e.XXXXXX")
trap 'rm -f "$LOG"' EXIT
set +e
E2E_BASE="$base" E2E_STRICT="${E2E_STRICT:-1}" go test ./e2e -run 'TestContract' -count=1 -v "$@" 2>&1 | tee "$LOG"
rc=${PIPESTATUS[0]}
set -e
if [ "$rc" -ne 0 ]; then
	exit "$rc"
fi
if grep -q -- 'no tests to run' "$LOG"; then
	echo "FAIL: contract suite: no tests to run" >&2
	exit 1
fi
if ! grep -q -- '--- PASS: TestContract' "$LOG"; then
	echo "FAIL: contract suite: no --- PASS: TestContract in output (SKIP or empty run)" >&2
	exit 1
fi

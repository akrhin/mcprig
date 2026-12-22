#!/usr/bin/env bash
# Тест shellcheck: линт всех скриптов репозитория, если бинарь установлен.
set -euo pipefail
cd "$(dirname "$0")/../.." || exit 1

if ! command -v shellcheck >/dev/null 2>&1; then
  echo "SKIP shellcheck не установлен"
  exit 0
fi

shellcheck -x scripts/*.sh scripts/lib/*.sh scripts/tests/*.sh
echo "shellcheck ok"

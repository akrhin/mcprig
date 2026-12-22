#!/usr/bin/env bash
# agentbench-gate.sh — ворота перед прогоном agentbench.
#
#   bash scripts/agentbench-gate.sh            # всё: дешёвые тесты, парк, мир, docs
#   bash scripts/agentbench-gate.sh --quick    # без Docker-мира (~3 мин)
#   bash scripts/agentbench-gate.sh --log-dir /tmp/gate
#
# Вывод каждого шага пишется в docs/history/agentbench-runs/<дата>/gates/
# (или в --log-dir); путь печатается в конце, цифры ворот берутся оттуда.
# Падает с кодом 1 при первом провале и печатает, какая проверка не прошла.
# Docker-мир (test_world) поднимает Gitea/xerj на портах 9780–9796 и требует
# ~10 ГБ памяти; перед запуском скрипт проверяет свободное место и наличие
# docker. Полный прогон задач (bench.py run) этими воротами не запускается:
# он идёт отдельно и только по команде владельца.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

quick=0
log_dir=""
while [ $# -gt 0 ]; do
  case "$1" in
    --quick) quick=1 ;;
    --log-dir) log_dir="${2:?--log-dir требует путь}"; shift ;;
    --log-dir=*) log_dir="${1#*=}" ;;
    *) printf 'неизвестный аргумент: %s\n' "$1" >&2; exit 2 ;;
  esac
  shift
done
[ -n "$log_dir" ] || log_dir="docs/history/agentbench-runs/$(date +%Y-%m-%d)/gates"
mkdir -p "$log_dir" || { printf 'не создать каталог логов: %s\n' "$log_dir" >&2; exit 2; }
log_dir="$(cd "$log_dir" && pwd)"

# метка гейта: по ней уборка отличает свой остаток от контейнеров чужого прогона
gate_label="gate-$$-$(date +%s)"
export AGENTBENCH_RUN_LABEL="$gate_label"
fail=0
step() { printf '\n== %s\n' "$*"; }
ok() { printf 'ok   %s\n' "$*"; }
bad() { printf 'FAIL %s\n' "$*"; fail=1; }

step "python: компиляция"
if python3 -m py_compile tools/agentbench/*.py tools/agentbench/world/*.py \
    tools/agentbench/tasks_real/*/*.py \
    >"$log_dir/py_compile.log" 2>&1; then
  ok "py_compile"
else
  bad "py_compile — см. $log_dir/py_compile.log"
fi

step "дешёвые тесты: вердикт, статистика, egress, драйвер 600"
if python3 -m unittest tools.agentbench.test_bench tools.agentbench.test_stats \
    tools.agentbench.test_run_600 tools.agentbench.test_egress >"$log_dir/layers.log" 2>&1; then
  ok "$(grep -E '^Ran ' "$log_dir/layers.log" | tail -1)"
else
  bad "test_bench/test_stats/test_egress — см. $log_dir/layers.log"
fi

step "волна 1 расширения: без Docker"
if python3 -m unittest tools.agentbench.tests_world.light_batch1 \
    tools.agentbench.tests_world.medium_batch1 \
    tools.agentbench.tests_world.hard_batch1 >"$log_dir/wave1.log" 2>&1; then
  ok "$(grep -E '^Ran ' "$log_dir/wave1.log" | tail -1)"
else
  bad "tests_world/*_batch1 — см. $log_dir/wave1.log"
fi

step "волна 2 расширения (600 задач): без Docker"
if python3 -m unittest tools.agentbench.tests_world.light_batch2 \
    tools.agentbench.tests_world.medium_batch2 \
    tools.agentbench.tests_world.hard_batch2 >"$log_dir/wave2.log" 2>&1; then
  ok "$(grep -E '^Ran ' "$log_dir/wave2.log" | tail -1)"
else
  bad "tests_world/*_batch2 — см. $log_dir/wave2.log"
fi

step "изоляция мира: test_world_security"
if python3 -m unittest tools.agentbench.test_world_security \
    >"$log_dir/security.log" 2>&1; then
  ok "$(grep -E '^Ran ' "$log_dir/security.log" | tail -1)"
else
  bad "test_world_security — см. $log_dir/security.log"
fi

step "парк: fakefleet"
if python3 -m unittest tools.agentbench.test_fleet >"$log_dir/fleet.log" 2>&1; then
  ok "$(grep -E '^Ran ' "$log_dir/fleet.log" | tail -1)"
else
  bad "test_fleet — см. $log_dir/fleet.log"
fi

step "документация"
if bash scripts/docs-check.sh >"$log_dir/docs.log" 2>&1; then
  ok "docs-check"
else
  bad "docs-check — см. $log_dir/docs.log"
fi

if [ "$quick" = 1 ]; then
  step "мир пропущен (--quick)"
else
  step "мир на живом Gitea (Docker)"
  # POSIX df: `--output=avail -g` нет в coreutils этой версии, и guard молча не работал
  free_gib=$(df -Pk /tmp | awk 'NR==2 {print int($4 / 1048576)}')
  if ! docker info >"$log_dir/docker.log" 2>&1; then
    bad "docker недоступен — test_world не проверить, см. $log_dir/docker.log"
  elif [ "$free_gib" -lt 10 ]; then
    bad "меньше 10 ГБ свободно в /tmp (${free_gib} ГиБ)"
  elif AGENTBENCH_REQUIRE_DOCKER=1 python3 -m unittest tools.agentbench.test_world \
      >"$log_dir/world.log" 2>&1; then
    ok "$(grep -E '^Ran ' "$log_dir/world.log" | tail -1)"
  else
    bad "test_world — см. $log_dir/world.log"
  fi
fi

step "уборка: контейнеры agentbench"
# свои (метка гейта) и неизвестные — провал; чужие — предупреждение, не провал
leftovers=$(python3 -c "import sys; sys.path.insert(0, 'tools/agentbench'); \
import dockerize; own, foreign, unknown = dockerize.split_leftovers('$gate_label'); \
print(' '.join(own)); print(' '.join(foreign)); print(' '.join(unknown))" 2>&1)
rc_left=$?
own=$(printf '%s\n' "$leftovers" | sed -n 1p)
foreign=$(printf '%s\n' "$leftovers" | sed -n 2p)
unknown=$(printf '%s\n' "$leftovers" | sed -n 3p)
{
  printf 'метка гейта: %s\n' "$gate_label"
  printf 'свои: %s\n' "${own:-нет}"
  printf 'чужие: %s\n' "${foreign:-нет}"
  printf 'неизвестные: %s\n' "${unknown:-нет}"
} >"$log_dir/cleanup.log"
if [ "$rc_left" != "0" ]; then
  bad "не удалось перечислить контейнеры парка: $leftovers (см. $log_dir/cleanup.log)"
elif [ -n "$own" ]; then
  bad "свои контейнеры остались: $own (см. $log_dir/cleanup.log)"
elif [ -n "$unknown" ]; then
  bad "контейнеры без метки прогона: $unknown (fail-closed, см. $log_dir/cleanup.log)"
else
  ok "своих контейнеров нет (метка $gate_label)"
fi
if [ -n "$foreign" ]; then
  printf 'warn чужие контейнеры (не этого прогона, не трогаем): %s\n' "$foreign"
fi

printf '\nлоги ворот: %s\n' "$log_dir"
if [ "$fail" = 0 ]; then
  printf '\nворота пройдены\n'
  exit 0
fi
printf '\nворота НЕ пройдены\n'
exit 1

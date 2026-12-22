#!/usr/bin/env bash
# attestations-test.sh — релиз подписывает артефакты (GitHub OIDC provenance)
# и GHCR-образы (cosign keyless по digest) до публикации; все внешние action
# прибиты полным SHA. Сети не нужно.
set -euo pipefail
cd "$(dirname "$0")/../.."

wf=.github/workflows/release.yml
fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }

[ -f "$wf" ] || fail "нет $wf"

# Шаг по подстроке: печатает блок от "      - " до следующего шага.
step_block() {
  awk -v pat="$1" '
    function flush() { if (index(buf, pat) > 0) { print buf; found = 1; exit } }
    /^      - / { flush(); buf = $0; next }
    { buf = buf ORS $0 }
    END { if (!found && index(buf, pat) > 0) print buf }
  ' "$wf"
}
line_of() { grep -nF -- "$1" "$wf" | head -n1 | cut -d: -f1; }

# 1. Все внешние uses в release.yml — полный commit SHA.
unpinned=$(grep -E '^[[:space:]]*(- )?uses:' "$wf" |
  sed -E 's/^[[:space:]]*(- )?uses:[[:space:]]*//; s/[[:space:]]*#.*$//' |
  grep -vE '^\./' | grep -vE '@[0-9a-f]{40}$' || true)
[ -z "$unpinned" ] || fail "uses без полного SHA: $unpinned"

grep -qF 'actions/attest-build-provenance@4d101475d8b20a2381f78447822ac1eab6504dd8 # v4.2.2' "$wf" ||
  fail "attest-build-provenance не прибит к SHA v4.2.2"
grep -qF 'sigstore/cosign-installer@881c63bd87e38389154debd8331404ce7ca8a3ab # v4.1.4' "$wf" ||
  fail "cosign-installer не прибит к SHA v4.1.4"
grep -qF "cosign-release: 'v3.1.7'" "$wf" ||
  fail "cosign-release не прибит к v3.1.7"

# 2. Job release: минимальные разрешения для подписи и публикации.
perms=$(awk '
  /^  release:[[:space:]]*$/ { job = 1; next }
  job && /^  [A-Za-z0-9_-]+:[[:space:]]*$/ { job = 0 }
  job && /^    permissions:[[:space:]]*$/ { perm = 1; next }
  job && perm && /^    [^ ]/ { perm = 0 }
  job && perm { print }
' "$wf")
for p in 'contents: write' 'packages: write' 'id-token: write' 'attestations: write'; do
  printf '%s\n' "$perms" | grep -qE "^[[:space:]]+${p}$" ||
    fail "job release: нет permissions ${p}"
done

# 2b. Job release привязан к environment release: публикация ждёт одобрения.
env_line=$(awk '
  /^  release:[[:space:]]*$/ { job = 1; next }
  job && /^  [A-Za-z0-9_-]+:[[:space:]]*$/ { job = 0 }
  job && /^    environment:[[:space:]]*release[[:space:]]*$/ { print NR; exit }
' "$wf")
[ -n "$env_line" ] || fail "job release: нет environment: release"

# 3. Аттестация ассетов релиза: все файлы, до публикации, ошибка не глушится.
attest=$(step_block 'actions/attest-build-provenance')
[ -n "$attest" ] || fail "нет шага actions/attest-build-provenance"
for glob in 'dist/*.tar.gz' 'dist/checksums.txt' 'dist/*.cyclonedx.json' 'dist/digests.txt'; do
  printf '%s\n' "$attest" | grep -qF "$glob" ||
    fail "attest: subject-path не покрывает $glob"
done
# shellcheck disable=SC2016 # ${{ }} — литерал выражения GitHub Actions
printf '%s\n' "$attest" | grep -qF 'if: ${{ !inputs.images_only }}' ||
  fail "attest: должен идти только с релизом (!inputs.images_only)"
if printf '%s\n' "$attest" | grep -q 'continue-on-error'; then
  fail "attest: ошибка подписи не должна глушиться"
fi

attest_line=$(line_of 'uses: actions/attest-build-provenance@')
release_line=$(line_of '- name: Опубликовать релиз')
mcp_line=$(line_of '- name: Опубликовать в реестр MCP')
if [ -z "$release_line" ] || [ -z "$mcp_line" ]; then fail "нет шагов публикации"; fi
[ "$attest_line" -lt "$release_line" ] || fail "attest после публикации релиза"
[ "$attest_line" -lt "$mcp_line" ] || fail "attest после публикации в реестр MCP"

# 4. Подпись GHCR-образов: cosign keyless по digest из digests.txt, после push.
installer=$(step_block 'sigstore/cosign-installer')
[ -n "$installer" ] || fail "нет шага sigstore/cosign-installer"
printf '%s\n' "$installer" | grep -qF "cosign-release: 'v3.1.7'" ||
  fail "cosign-installer: нет cosign-release v3.1.7"

sign=$(step_block 'cosign sign --yes')
[ -n "$sign" ] || fail "нет шага cosign sign"
printf '%s\n' "$sign" | grep -qF 'dist/digests.txt' ||
  fail "cosign sign: digest не из dist/digests.txt"
# shellcheck disable=SC2016 # $IMAGE/$digest — литерал shell-скрипта в workflow
printf '%s\n' "$sign" | grep -qE 'cosign sign --yes "\$IMAGE@\$digest"' ||
  fail "cosign sign: нужна подпись по digest (\$IMAGE@\$digest)"
# shellcheck disable=SC2016 # $/\$ver — литералы shell-скрипта в workflow
if printf '%s\n' "$sign" | grep -qE 'cosign sign.*(--key|:\$|:\$ver)|COSIGN_PRIVATE_KEY'; then
  fail "cosign sign: недопустима подпись ключом или по mutable-тегу"
fi
if printf '%s\n' "$sign" | grep -q 'continue-on-error'; then
  fail "cosign sign: ошибка подписи не должна глушиться"
fi

installer_line=$(line_of 'uses: sigstore/cosign-installer@')
# shellcheck disable=SC2016 # $IMAGE/$digest — литерал shell-скрипта в workflow
sign_line=$(line_of 'cosign sign --yes "$IMAGE@$digest"')
push_line=$(line_of '- name: Образы в GHCR')
digests_line=$(line_of '- name: Дайджесты образов')
[ -n "$sign_line" ] || fail "нет подписи по digest"
[ "$installer_line" -lt "$sign_line" ] || fail "cosign установлен после подписи"
[ "$push_line" -lt "$sign_line" ] || fail "cosign sign до push в GHCR"
[ "$digests_line" -lt "$sign_line" ] || fail "cosign sign до шага дайджестов"
[ "$sign_line" -lt "$release_line" ] || fail "cosign sign после публикации релиза"
[ "$sign_line" -lt "$mcp_line" ] || fail "cosign sign после публикации в реестр MCP"

echo "attestations test: PASS"

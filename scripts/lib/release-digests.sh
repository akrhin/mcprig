# shellcheck shell=bash
# release-digests.sh — функции дайджестов образов GHCR для scripts/release.sh
# и шага «Дайджесты образов» в .github/workflows/release.yml.
# Подключать через source; top-level сайд-эффектов нет, совместимо с
# set -euo pipefail.

# image_digest REF — печатает sha256:... или ничего. Сначала buildx imagetools
# inspect, при падении или мусоре — docker manifest inspect --verbose.
image_digest() { # $1 = image:tag; echoes sha256:... or nothing
  local ref=$1 out
  command -v docker >/dev/null 2>&1 || return 0
  out=$(docker buildx imagetools inspect "$ref" --format '{{.Manifest.Digest}}' 2>/dev/null) || out=""
  out=$(printf '%s' "$out" | tr -d '[:space:]')
  if printf '%s' "$out" | grep -qE '^sha256:[0-9a-f]{64}$'; then
    printf '%s\n' "$out"
    return 0
  fi
  out=$(docker manifest inspect --verbose "$ref" 2>/dev/null) || out=""
  if [[ "$out" =~ \"digest\"[[:space:]]*:[[:space:]]*\"(sha256:[0-9a-f]{64})\" ]]; then
    printf '%s\n' "${BASH_REMATCH[1]}"
  fi
  return 0
}

# report_images — отчёт по пяти тегам GHCR: видимость через docker manifest
# inspect, дайджест через image_digest; нужны say/warn, gh_slug и ver.
# shellcheck disable=SC2154 # gh_slug и ver задаёт вызывающий скрипт
report_images() {
  local image="ghcr.io/$gh_slug" t digest
  if ! command -v docker >/dev/null 2>&1; then
    warn "docker not installed; image report skipped"
    return 0
  fi
  for t in "$ver-slim" "$ver-full" "$ver" latest latest-full; do
    if docker manifest inspect "$image:$t" >/dev/null 2>&1; then
      digest=$(image_digest "$image:$t")
      if [ -n "$digest" ]; then
        say "$image:$t ok ($image@$digest)"
      else
        say "$image:$t ok (digest unavailable)"
      fi
    else
      say "$image:$t not visible yet"
    fi
  done
  return 0
}

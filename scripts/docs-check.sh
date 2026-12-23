#!/usr/bin/env bash
# docs-check.sh — ворота документации: ссылки, личные пути, сироты, паритет
# языков (файлы, структура заголовков, объём), якорные факты, свежесть фактов
# из кода (TestDocs). Шаги 1–7 переносимы в другой репозиторий; шаг 8 требует
# Go-тулчейн и пакет ./internal/mcpserver — без них в чужом репозитории он
# упадёт.
#
#   bash scripts/docs-check.sh            # проверить
#   DOCS=docs EN=docs/en RU=docs/ru bash scripts/docs-check.sh
#
# Данные, а не код, живут в репозитории:
#   $DOCS/anchors.txt    must|regex|file   — строка обязана найтись в файле
#                        mustnot|regex|file — строка не должна находиться
#   $DOCS/forbidden.txt  по одному ERE на строку — запрещённые подстроки
#                        (по умолчанию: путь агентской песочницы и домашний
#                        каталог текущего пользователя; внутренние хосты проекта
#                        перечисляются в самом файле)
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

# wc -m считает символы только в UTF-8 локали; LC_ALL из окружения может быть C.
utf8_locale=""
for loc in C.UTF-8 C.utf8 en_US.UTF-8 en_US.utf8; do
  if locale -a 2>/dev/null | grep -qixF "$loc"; then utf8_locale="$loc"; break; fi
done
if [ -z "$utf8_locale" ]; then
  utf8_locale=$(locale -a 2>/dev/null | grep -iEm1 '\.utf-?8$' || true)
fi
[ -n "$utf8_locale" ] && export LC_ALL="$utf8_locale"

DOCS=${DOCS:-docs}
EN=${EN:-$DOCS/en}
RU=${RU:-$DOCS/ru}
fail=0
say() { printf '%s\n' "$*"; }
bad() { say "FAIL $*"; fail=1; }

broken=""
forbidden=""
# shellcheck disable=SC2317,SC2329 # cleanup вызывается из trap EXIT
cleanup() {
  [ -n "${broken:-}" ] && rm -f "$broken"
  [ -n "${forbidden:-}" ] && rm -f "$forbidden"
}
trap cleanup EXIT

if [ -z "$utf8_locale" ]; then
  bad "no UTF-8 locale found (wc -m would count bytes, not characters)"
  exit 1
fi

# 1. Относительные ссылки на .md должны существовать.
broken=$(mktemp)
while IFS= read -r f; do
  grep -oE '\]\([^)#]+\.md[^)]*\)' "$f" 2>/dev/null | sed -E 's/^\]\(([^)#]+).*/\1/' |
    while IFS= read -r l; do
      case "$l" in http*|mailto*) continue ;; esac
      [ -f "$(dirname "$f")/$l" ] || echo "$f -> $l"
    done
done < <(find . -name '*.md' -not -path './.git/*' -not -path '*/node_modules/*' \
           -not -path './.tmp/*' -not -path './.review/*' -not -path './vendor/*') >>"$broken"
if [ -s "$broken" ]; then bad "broken links:"; sed 's/^/  /' "$broken" | head -20
else say "ok   links resolve"; fi
rm -f "$broken"

# 2. Ничего, чего нет у читателя (включая шаблоны .github/.gitea).
forbidden=$(mktemp)
if [ -f "$DOCS/forbidden.txt" ]; then cp "$DOCS/forbidden.txt" "$forbidden"
else printf '%s\n' '/tmp/opencode' "/home/$USER/" >"$forbidden"; fi
hits=$({
  find . -name '*.md' -not -path './.git/*' -not -path '*/node_modules/*' \
    -not -path './.tmp/*' -not -path './.review/*' -not -path './vendor/*' \
    -not -path "./$DOCS/history/*" -print0
  for d in ./.github ./.gitea; do
    if [ -d "$d" ]; then find "$d" \( -name '*.yml' -o -name '*.yaml' \) -print0; fi
  done
} | xargs -0 grep -nE -f "$forbidden" 2>/dev/null)
if [ -n "$hits" ]; then bad "paths the reader cannot reach:"; printf '%s\n' "$hits" | head -10
else say "ok   no personal paths"; fi
rm -f "$forbidden"

# 3. Ни одной страницы-сироты (кроме индекса и архива).
orphans=""
while IFS= read -r f; do
  case "$f" in "$DOCS/index.md"|"$DOCS"/*/index.md|"$DOCS/history/"*) continue ;; esac
  name=$(basename "$f")
  # shellcheck disable=SC2126 # три grep -v подряд, grep -c не выразить
  refs=$(grep -rlF --include='*.md' -- "$name" . 2>/dev/null | grep -vxF "./$f" | grep -v '^./.tmp/' | grep -v '^./.review/' | wc -l)
  [ "$refs" -eq 0 ] && orphans="$orphans $f"
done < <(find "$DOCS" -name '*.md' -not -path "$DOCS/history/*" | sort)
if [ -n "$orphans" ]; then bad "orphan pages (no incoming link):$orphans"
else say "ok   no orphans"; fi

# 4. Языковые каталоги перечисляют одни и те же файлы.
if [ -d "$EN" ] && [ -d "$RU" ]; then
  diff=$(diff <(cd "$EN" && find . -name '*.md' | sort) <(cd "$RU" && find . -name '*.md' | sort))
  if [ -n "$diff" ]; then bad "language directories differ:"; printf '%s\n' "$diff" | head -10
  else say "ok   language parity"; fi
fi

# 5–6. Паритет пары EN/RU: уровни ATX-заголовков 1:1 вне fenced code blocks
# и объём по wc -m в пределах 5%.
heading_levels() {
  awk '
    function fence_len(s, ch,   n) {
      n = 0
      while (substr(s, n + 1, 1) == ch) n++
      return n
    }
    function leading_spaces(s,   n) {
      n = 0
      while (n < 4 && substr(s, n + 1, 1) == " ") n++
      return n
    }
    {
      ind = leading_spaces($0)
      line = substr($0, ind + 1)
      if (in_fence) {
        if (ind <= 3 && substr(line, 1, 1) == fch) {
          n = fence_len(line, fch)
          rest = substr(line, n + 1)
          if (n >= flen && rest ~ /^[ \t]*$/) in_fence = 0
        }
        next
      }
      if (ind <= 3 && (substr(line, 1, 3) == "```" || substr(line, 1, 3) == "~~~")) {
        fch = substr(line, 1, 1)
        flen = fence_len(line, fch)
        in_fence = 1
        next
      }
      if (ind <= 3 && line ~ /^#{1,6}([ \t]|$)/) {
        n = 0
        while (substr(line, n + 1, 1) == "#") n++
        print n
      }
    }
  ' "$1"
}

if [ -d "$EN" ] && [ -d "$RU" ]; then
  pairs=0
  heading_mismatch=""
  volume_mismatch=""
  while IFS= read -r rel; do
    if [ ! -f "$EN/$rel" ] || [ ! -f "$RU/$rel" ]; then continue; fi
    pairs=$((pairs + 1))

    en_levels=$(heading_levels "$EN/$rel")
    ru_levels=$(heading_levels "$RU/$rel")
    if [ "$en_levels" != "$ru_levels" ]; then
      en_seq=$(printf '%s' "$en_levels" | tr '\n' ' ')
      ru_seq=$(printf '%s' "$ru_levels" | tr '\n' ' ')
      en_n=$(printf '%s\n' "$en_levels" | grep -c . || true)
      ru_n=$(printf '%s\n' "$ru_levels" | grep -c . || true)
      heading_mismatch="$heading_mismatch
  $rel (EN $en_n: ${en_seq:-none}; RU $ru_n: ${ru_seq:-none})"
    fi

    en_len=$(wc -m <"$EN/$rel" | tr -d '[:space:]')
    ru_len=$(wc -m <"$RU/$rel" | tr -d '[:space:]')
    case "$en_len" in ''|*[!0-9]*) en_len=0 ;; esac
    case "$ru_len" in ''|*[!0-9]*) ru_len=0 ;; esac
    # Порог от большего файла пары (формула постановки).
    max=$((en_len > ru_len ? en_len : ru_len))
    diff=$((en_len > ru_len ? en_len - ru_len : ru_len - en_len))
    if [ "$max" -gt 0 ] && [ $((diff * 100)) -gt $((5 * max)) ]; then
      pct=$(awk -v d="$diff" -v m="$max" 'BEGIN { printf "%.2f", d * 100 / m }')
      volume_mismatch="$volume_mismatch
  $rel (EN $en_len, RU $ru_len, $pct%)"
    fi
  done < <(cd "$EN" && find . -name '*.md' | sed 's|^\./||' | sort)

  if [ -n "$heading_mismatch" ]; then
    bad "heading structure differs (EN/RU):"
    printf '%s\n' "$heading_mismatch" | sed '/^$/d; s/^/  /'
  else
    say "ok   heading structure ($pairs pairs)"
  fi
  if [ -n "$volume_mismatch" ]; then
    bad "volume differs by more than 5% (wc -m):"
    printf '%s\n' "$volume_mismatch" | sed '/^$/d; s/^/  /'
  else
    say "ok   volume within 5% (wc -m, $pairs pairs)"
  fi
fi

# 7. Якорные факты: значения, которые расходятся с кодом молча.
if [ -f "$DOCS/anchors.txt" ]; then
  n=0; miss=""
  while IFS='|' read -r mode pattern path; do
    case "$mode" in ''|\#*) continue ;; esac
    n=$((n + 1))
    case "$mode" in
      must)    grep -qE -- "$pattern" "$path" 2>/dev/null || miss="$miss
  must    $pattern  ($path)" ;;
      mustnot) grep -qE -- "$pattern" "$path" 2>/dev/null && miss="$miss
  mustnot $pattern  ($path)" ;;
      *) say "WARN unknown mode '$mode' in $DOCS/anchors.txt" ;;
    esac
  done <"$DOCS/anchors.txt"
  if [ -n "$miss" ]; then bad "anchor facts:$miss"
  else say "ok   anchors ($n)"; fi
fi

# 8. Свежесть документации: число мета-тулов, ключи конфигурации и пины версии
# выводятся из кода тестами TestDocs* (internal/mcpserver).
if ! fresh=$(go test ./internal/mcpserver -run 'TestDocs' -count=1 2>&1); then
  bad "doc freshness (code-derived facts):"; printf '%s\n' "$fresh" | tail -20
else
  say "ok   doc freshness (code-derived facts)"
fi

exit $fail

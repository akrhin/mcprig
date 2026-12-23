#!/usr/bin/env bash
# Бамп версии меняет только пины; историческая проза в install.md не трогается.
bump_version_pins() { # $1 = каталог репозитория, $2 = old, $3 = ver
  local dir=$1 old=$2 ver=$3 old_re
  old_re=${old//./\\.}
  sed -i \
    -e "s#releases/download/v${old_re}/#releases/download/v${ver}/#g" \
    -e "s#mcprig_${old_re}_#mcprig_${ver}_#g" \
    -e "s#mcprig:${old_re}#mcprig:${ver}#g" \
    -e "s#${old_re}-slim#${ver}-slim#g" \
    -e "s#${old_re}-full#${ver}-full#g" \
    -e "s#VERSION=${old_re}#VERSION=${ver}#g" \
    -e "s#\"version\": \"${old_re}\"#\"version\": \"${ver}\"#g" \
    -e "s#\`v${old_re}\`#\`v${ver}\`#g" \
    -e "s#\`${old_re}\`#\`${ver}\`#g" \
    "$dir/README.md" "$dir/README.ru.md" "$dir/docs/en/install.md" "$dir/docs/ru/install.md" "$dir/deploy/README.md" "$dir/deploy/docker-compose.yml" "$dir/server.json"
}

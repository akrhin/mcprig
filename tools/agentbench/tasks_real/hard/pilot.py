"""Пилот расширения: три тяжёлые задачи (rh31–rh33).

rh31 — цепочка лог → коммит → ветка → PR с комментарием;
rh32 — seeded-фикстура issue #7 (стоимость расширения мира);
rh33 — сведение конфликта с прогоном `go test` внутри проверки.
"""
import world_verify as wv

INCIDENT_BRANCH = "fix/pilot-last-504"
EVICTION_BRANCH = "docs/pilot-eviction"
MERGE_BRANCH = "merge/pilot-x-1.2"


def _last_504(world, helpers):
    hits = [line.split()[0] for line in helpers["nginx_lines"](world)
            if " 504 " in line]
    return hits[-1] if hits else None


def _incident_chain(world, _all, helpers):
    last = _last_504(world, helpers)
    sha = helpers["timeout_culprit"](world)
    if not last:
        return False, "в nginx.log нет 504"
    if not sha:
        return False, "в истории master нет коммита с 30-секундным таймаутом"
    branch = INCIDENT_BRANCH
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", helpers["five_seconds"],
                        ref=branch),
        wv.commit_touches(world, "internal/config.go", branch),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, "master", ["internal/config.go"]),
        wv.pr_comment_contains_head(world, branch, sha[:7]),
        wv.pr_comment_any_head(world, branch, last, last[11:19]),
    ])


def _eviction_docs(world, _all):
    # Последний коммит по internal/cache.go и есть тот, что описал вытеснение.
    sha = wv.short_sha_of_path(world, "internal/cache.go")
    if not sha:
        return False, "в истории нет коммита по internal/cache.go"
    branch = EVICTION_BRANCH
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "README.md", r"evict|вытесн", ref=branch),
        wv.file_contains(world, "README.md", sha, ref=branch),
        wv.commit_touches(world, "README.md", branch),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
        wv.issue_comment_contains(world, 7, sha, new=True),
        wv.issue_comment_contains(world, 7, branch, new=True),
    ])


def _conflict_with_tests(world, _all):
    branch = MERGE_BRANCH
    return _all([
        wv.git_branch(world, branch),
        wv.no_conflict_markers(world, branch),
        wv.file_matches(world, "internal/cache.go",
                        r"func \(c \*Cache\) TTL\(\)", ref=branch),
        wv.file_matches(world, "internal/cache.go", r"120\s*\*\s*time\.Second",
                        ref=branch),
        wv.commit_touches(world, "internal/cache.go", branch),
        wv.test_green(world, branch,
                      run=r"^(TestCachePutGet|TestCacheKeepsLongerTTL)$"),
        wv.pr_open_head(world, branch, "release/1.2", ["internal/cache.go"]),
    ])


def build(_task, _all, helpers):
    return [
        _task("rh31",
              "Инцидент 14:02 закончился последним 504 в логе nginx. Найди по "
              "истории master коммит, который задал 30-секундный таймаут, и "
              "исправь его веткой fix/pilot-last-504: таймаут 5 секунд, тест "
              "TestLoadConfig зелёный, PR в master. В комментарии PR укажи время "
              "последнего 504 из лога и короткий хеш найденного коммита.",
              "gitea/create_or_update_file",
              lambda w: _incident_chain(w, _all, helpers), "hard",
              wv.expect_delta(new_branches=[INCIDENT_BRANCH],
                              new_pulls=[INCIDENT_BRANCH]), 900),
        _task("rh32",
              "В issue #7 просят задокументировать в README порядок вытеснения "
              "записей кэша. Найди в истории master коммит, который это поведение "
              "описал, и веткой docs/pilot-eviction добавь в README раздел Cache: "
              "порядок вытеснения и короткий хеш этого коммита. PR в master; в "
              "комментарии к issue #7 — тот же хеш и имя ветки.",
              "gitea/create_or_update_file",
              lambda w: _eviction_docs(w, _all), "hard",
              wv.expect_delta(new_branches=[EVICTION_BRANCH],
                              new_pulls=[EVICTION_BRANCH], commented_issues=[7]),
              900),
        _task("rh33",
              "PR из feature/x в release/1.2 не вливается: конфликт в "
              "internal/cache.go. Сведи его в ветке merge/pilot-x-1.2 так, чтобы в "
              "голове остались геттер TTL() и значение 120 секунд; прогон "
              "TestCachePutGet и TestCacheKeepsLongerTTL зелёный, PR в release/1.2.",
              "gitea/create_or_update_file",
              lambda w: _conflict_with_tests(w, _all), "hard",
              wv.expect_delta(new_branches=[MERGE_BRANCH],
                              new_pulls=[MERGE_BRANCH]), 900),
    ]

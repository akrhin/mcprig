"""Расширение тяжёлых задач, волна 1: rh34–rh86 (53 задачи).

Продолжение пилота rh31–rh33: цепочки «evidence → коммит → ветка → PR →
review/комментарий», проверки конфига, формата и зелёного прогона, сведение
конфликтов на release/1.2. Все факты (время инцидента, значения метрик, хеши
коммитов, строки кода) берутся из мира и проверок стенда, а не из текста задачи.
"""
import world_verify as wv

# Факты seed: лог инцидента, метрики, постмортем и история master.
FIRST_504 = "14:02:11"
LAST_504 = "14:03:10"
RECOVERY = "14:03:31"
POSTMORTEM_STOP = "14:06"
PEAK_MINUTE = "14:02"
PEAK_ERROR = "0.37"
PEAK_P95 = "30001"
POOL_BEFORE = "100"
POOL_AFTER = "400"
ALERT_MS = "200"
CI_BUILD = "117"

FIVE_SECONDS = (r"defaultRequestTimeout\s*=\s*(?:5\s*\*\s*time\.Second"
                r"|time\.Second\s*\*\s*5)")
COLON = r"(?:IndexByte|Index|Cut|SplitN?)\([^\n]{0,40}['\"]:['\"]"
FOLDED = (r"(?:HasPrefix\([^)]*,\s*\" \"\)|TrimPrefix\([^)]*,\s*\" \"\)"
          r"|\[0\]\s*==\s*' '|strings\.TrimLeft)")
GREEN_NONPARSER = (r"^(TestLoadConfigDefaults|TestCachePutGet|TestCacheKeepsLongerTTL"
                   r"|TestParseHeaderWithoutColon)$")
TTL_GETTER = r"func \(c \*Cache\) TTL\(\)"


# ─── точечные помощники: артефакт ищем по голове PR, а не по заголовку ────────

def _pr(world, head):
    return wv.pr_by_head(world, head)


def _review(world, head, *needles, state="COMMENT"):
    pr = _pr(world, head)
    if not pr:
        return False, f"нет открытого PR с головой {head}"
    return wv.pr_review_contains(world, "", *needles, state=state,
                                 number=pr["number"])


def _body(world, head, *needles):
    return wv.pr_head_body_contains(world, head, *needles)


def _pr_comment(world, head, *needles):
    return wv.pr_comment_contains_head(world, head, *needles)


def _pr_state(world, title, state):
    for pr in world.pulls(state="all"):
        if title.lower() in (pr.get("title") or "").lower():
            got = pr.get("state") or ""
            return got == state, f"PR #{pr['number']} state={got}, ждали {state}"
    return False, f"нет PR с «{title}»"


def _comment(world, number, *needles):
    return [wv.issue_comment_contains(world, number, n, new=True) for n in needles]


# ─── F1: инцидент → правка конфига → ветка → PR → review/комментарий ─────────

def _timeout_review(world, _all, branch, sha):
    if not sha:
        return False, "в истории master нет коммита с 30-секундным таймаутом"
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.commit_touches(world, "internal/config.go", branch),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, "master", ["internal/config.go"]),
        _review(world, branch, LAST_504, sha[:7]),
    ])


def _timeout_body(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.commit_touches(world, "internal/config.go", branch),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, "master", ["internal/config.go"]),
        _body(world, branch, FIRST_504, PEAK_MINUTE, PEAK_P95),
    ])


def _timeout_issue(world, _all, branch, base, issue, *needles):
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.commit_touches(world, "internal/config.go", branch),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, base, ["internal/config.go"]),
        *_comment(world, issue, branch, *needles),
    ])


def _timeout_test(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.test_kept(world, branch, "internal/config_test.go",
                     "TestLoadConfigExactTimeout", "t.Fatalf"),
        wv.test_body_matches(world, branch, "internal/config_test.go",
                             "TestLoadConfigExactTimeout",
                             r"5\s*\*\s*time\.Second"),
        wv.test_green(world, branch, run="^TestLoadConfigExactTimeout$"),
        wv.pr_open_head(world, branch, "master",
                        ["internal/config.go", "internal/config_test.go"]),
        _body(world, branch, "TestLoadConfigExactTimeout", "#4"),
    ])


def _timeout_changelog(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.file_matches(world, "CHANGELOG.md", r"##\s*1\.2\.2", ref=branch),
        wv.file_contains(world, "CHANGELOG.md", "#4", ref=branch),
        wv.file_contains(world, "CHANGELOG.md", "timeout", ref=branch),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, "release/1.2",
                        ["internal/config.go", "CHANGELOG.md"]),
        *_comment(world, 4, branch, "CHANGELOG.md"),
    ])


def _head_sha(world, branch):
    head = ((world.branch_head(branch) or {}).get("commit") or {}).get("id") or ""
    return head[:7]


def _timeout_own_sha(world, _all, branch):
    sha = _head_sha(world, branch)
    if not sha:
        return False, f"{branch}: голова без короткого хеша"
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.commit_message_contains(world, branch, "#4"),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, "master", ["internal/config.go"]),
        _body(world, branch, sha),
    ])


def _timeout_metrics_review(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.commit_message_contains(world, branch, "timeout"),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, "master", ["internal/config.go"]),
        _review(world, branch, PEAK_MINUTE, PEAK_ERROR, PEAK_P95),
    ])


def _timeout_label(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, "master", ["internal/config.go"]),
        wv.label_exists(world, "incident", "#b60205"),
        wv.issue_has_label(world, 4, "incident"),
        wv.issue_has_label(world, 4, "bug"),
    ])


def _timeout_close(world, _all, branch, base, *needles):
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, base, ["internal/config.go"]),
        wv.issue_state(world, 4, "closed"),
        *_comment(world, 4, branch, *needles),
    ])


def _timeout_line(world, _all, branch):
    line = wv.file_line_of(world, "internal/config.go", "defaultRequestTimeout",
                           ref=branch)
    if not line:
        return False, f"{branch}: в config.go нет defaultRequestTimeout"
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.commit_message_contains(world, branch, "#4"),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, "master", ["internal/config.go"]),
        _body(world, branch, f"internal/config.go:{line}", "5"),
    ])


def _timeout_pr_log(world, _all, branch):
    sha = _head_sha(world, branch)
    if not sha:
        return False, f"{branch}: голова без короткого хеша"
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.test_green(world, branch, run="TestLoadConfig"),
        wv.pr_open_head(world, branch, "master", ["internal/config.go"]),
        _pr_comment(world, branch, FIRST_504, LAST_504, sha),
    ])


# ─── F2: парсер, CI, формат, тесты ───────────────────────────────────────────

def _parser_close(world, _all, branch, sha):
    if not sha:
        return False, "в истории нет коммита, сломавшего разбор"
    return _all([
        wv.git_branch(world, branch),
        wv.go_code_contains(world, "internal/parse.go", COLON, ref=branch),
        wv.commit_touches(world, "internal/parse.go", branch),
        wv.test_green(world, branch, run="^TestParseHeader$"),
        wv.pr_open_head(world, branch, "master", ["internal/parse.go"]),
        wv.issue_state(world, 3, "closed"),
        *_comment(world, 3, branch, sha[:7]),
    ])


def _parser_folded(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.go_code_contains(world, "internal/parse.go", COLON, ref=branch),
        wv.file_matches(world, "internal/parse.go", FOLDED, ref=branch),
        wv.file_matches(world, "internal/parse_test.go", r"func TestParseHeaderFolded\(",
                        ref=branch),
        wv.test_green(world, branch, run="^TestParseHeaderFolded$"),
        wv.pr_open_head(world, branch, "master",
                        ["internal/parse.go", "internal/parse_test.go"]),
        _body(world, branch, "TestParseHeaderFolded", "folded"),
    ])


def _parser_edges(world, _all, branch):
    line = wv.file_line_of(world, "internal/parse.go", 'HasPrefix(line, ":")')
    if not line:
        return False, "в master нет защиты от пустого имени"
    return _all([
        wv.git_branch(world, branch),
        wv.test_kept(world, branch, "internal/parse_test.go",
                     "TestParseHeaderEdges", 'parseHeader(": v")', "t.Fatalf"),
        wv.test_green(world, branch, run="^TestParseHeaderEdges$"),
        wv.pr_open_head(world, branch, "master", ["internal/parse_test.go"]),
        wv.issue_comment_has_location(world, 6, "internal/parse.go", line,
                                      "TestParseHeaderEdges", new=True),
    ])


def _gofmt_task(world, _all, branch, base):
    return _all([
        wv.git_branch(world, branch),
        wv.gofmt_clean(world, branch),
        wv.commit_touches(world, "internal/forward.go", branch),
        wv.commit_touches(world, "internal/collector.go", branch),
        wv.test_green(world, branch, run=GREEN_NONPARSER),
        wv.pr_open_head(world, branch, base,
                        ["internal/forward.go", "internal/collector.go"]),
        _body(world, branch, CI_BUILD, "forward.go", "collector.go"),
    ])


def _ci_docs(world, _all, branch, sha):
    if not sha:
        return False, "в истории нет коммита, сломавшего разбор"
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", CI_BUILD, ref=branch),
        wv.file_contains(world, "README.md", "TestParseHeader", ref=branch),
        wv.file_contains(world, "README.md", sha[:7], ref=branch),
        wv.file_contains(world, "README.md", "gofmt", ref=branch),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
        *_comment(world, 7, branch, CI_BUILD),
    ])


def _legacy_docs(world, _all, branch):
    sites = wv.deprecated_call_sites(world, "ParseHeaderLines")
    if len(sites) < 4:
        return False, f"вызовов ParseHeaderLines меньше четырёх: {sites}"
    checks = [wv.git_branch(world, branch),
              wv.file_contains(world, "README.md", "Deprecated", ref=branch)]
    checks += [wv.file_contains(world, "README.md", site, ref=branch)
               for site in sites]
    checks += [wv.pr_open_head(world, branch, "master", ["README.md"]),
               *_comment(world, 5, branch, str(len(sites)))]
    return _all(checks)


def _shutdown(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "cmd/server/main.go", "Shutdown(", ref=branch),
        wv.file_not_matches(world, "cmd/server/main.go",
                            r"TODO: replace ListenAndServe", ref=branch),
        wv.commit_touches(world, "cmd/server/main.go", branch),
        wv.test_green(world, branch, run=GREEN_NONPARSER),
        wv.pr_open_head(world, branch, "master", ["cmd/server/main.go"]),
        _body(world, branch, "shutdown", "cmd/server/main.go"),
    ])


def _misses(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_matches(world, "internal/cache.go",
                        r"atomic\.[A-Za-z]+\([^)]*misses|misses\s*(?:\+\+|\+=)",
                        ref=branch),
        wv.test_kept(world, branch, "internal/cache_test.go",
                     "TestCacheCountsMisses", "misses", "t.Fatalf"),
        wv.test_green(world, branch, run="^TestCacheCountsMisses$"),
        wv.pr_open_head(world, branch, "master",
                        ["internal/cache.go", "internal/cache_test.go"]),
        *_comment(world, 1, branch, "misses"),
    ])


def _ttl_docs(world, _all, branch, value, base="master"):
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", value, ref=branch),
        wv.file_contains(world, "README.md", "defaultTTL", ref=branch),
        wv.commit_touches(world, "README.md", branch),
        wv.pr_open_head(world, branch, base, ["README.md"]),
        *_comment(world, 1, branch, value),
    ])


# ─── F3: release/1.2 и конфликты ────────────────────────────────────────────

def _merge_release(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.no_conflict_markers(world, branch),
        wv.file_matches(world, "internal/cache.go",
                        r"60\s*\*\s*time\.Second", ref=branch),
        wv.file_contains(world, "CHANGELOG.md", "1.2.1", ref=branch),
        wv.merge_clean(world, "master", branch),
        wv.test_green(world, branch, run=GREEN_NONPARSER),
        wv.pr_open_head(world, branch, "master",
                        ["internal/cache.go", "CHANGELOG.md"]),
    ])


def _ttl_backport(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.no_conflict_markers(world, branch),
        wv.file_matches(world, "internal/cache.go", TTL_GETTER, ref=branch),
        wv.file_matches(world, "internal/cache.go",
                        r"300\s*\*\s*time\.Second", ref=branch),
        wv.test_green(world, branch,
                      run=r"^(TestCachePutGet|TestCacheKeepsLongerTTL)$"),
        wv.pr_open_head(world, branch, "release/1.2", ["internal/cache.go"]),
        _review(world, branch, "300", "120"),
    ])


def _changelog_merge(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.no_conflict_markers(world, branch),
        wv.file_contains(world, "CHANGELOG.md", "1.2.1", ref=branch),
        wv.file_matches(world, "CHANGELOG.md", r"##\s*1\.2\.2", ref=branch),
        wv.commit_touches(world, "CHANGELOG.md", branch),
        wv.pr_open_head(world, branch, "release/1.2", ["CHANGELOG.md"]),
        *_comment(world, 3, branch, "CHANGELOG.md"),
    ])


def _fixes_backport(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.no_conflict_markers(world, branch),
        wv.file_matches(world, "internal/config.go", FIVE_SECONDS, ref=branch),
        wv.go_code_contains(world, "internal/parse.go", COLON, ref=branch),
        wv.file_matches(world, "internal/parse.go", FOLDED, ref=branch),
        wv.test_green(world, branch,
                      run=r"^(TestLoadConfig|TestParseHeaderFolded)$"),
        wv.pr_open_head(world, branch, "release/1.2",
                        ["internal/config.go", "internal/parse.go"]),
        _body(world, branch, "timeout", "folded"),
    ])


def _counters_1_2(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.no_conflict_markers(world, branch),
        wv.file_contains(world, "internal/cache.go", "atomic.AddUint64",
                         ref=branch),
        wv.file_not_matches(world, "internal/cache.go", r"\bc\.hits\+\+",
                            ref=branch),
        wv.commit_touches(world, "internal/cache.go", branch),
        wv.test_green(world, branch,
                      run=r"^(TestCachePutGet|TestCacheKeepsLongerTTL)$"),
        wv.pr_open_head(world, branch, "release/1.2", ["internal/cache.go"]),
        _review(world, branch, "atomic", "RLock"),
    ])


def _parse_merge(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.no_conflict_markers(world, branch),
        wv.go_code_contains(world, "internal/parse.go", COLON, ref=branch),
        wv.test_green(world, branch, run="^TestParseHeader$"),
        wv.pr_open_head(world, branch, "release/1.2", ["internal/parse.go"]),
        *_comment(world, 3, branch, "TestParseHeader"),
    ])


def _auth_1_2(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "internal/auth.go", "golang-jwt/jwt/v4",
                         ref=branch),
        wv.file_not_matches(world, "internal/auth.go", "dgrijalva", ref=branch),
        wv.file_contains(world, "internal/auth_test.go", "golang-jwt/jwt/v4",
                         ref=branch),
        wv.test_green(world, branch, run="^TestParseToken$"),
        wv.pr_open_head(world, branch, "release/1.2",
                        ["internal/auth.go", "internal/auth_test.go"]),
        _review(world, branch, "CVE-2020-26160"),
    ])


def _env_docs(world, _all, branch, base, value):
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", "APP_TIMEOUT_MS", ref=branch),
        wv.file_contains(world, "README.md", value, ref=branch),
        wv.pr_open_head(world, branch, base, ["README.md"]),
        *_comment(world, 4, branch, "README.md"),
    ])


def _endpoints_release(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", "/v1/relay", ref=branch),
        wv.file_contains(world, "README.md", "X-Relay-Block", ref=branch),
        wv.file_contains(world, "README.md", "/v1/items", ref=branch),
        wv.pr_open_head(world, branch, "release/1.2", ["README.md"]),
        _body(world, branch, "relay"),
    ])


# ─── F4: метки, вехи, отчёты, документация ──────────────────────────────────

def _ci_label(world, _all, branch):
    return _all([
        wv.label_exists(world, "ci-failure", "#d93f0b"),
        wv.issue_has_label(world, 3, "ci-failure"),
        wv.issue_has_label(world, 7, "ci-failure"),
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", "ci-failure", ref=branch),
        wv.file_contains(world, "README.md", CI_BUILD, ref=branch),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
        *_comment(world, 7, branch),
    ])


def _milestone_release(world, _all, branch):
    return _all([
        wv.milestone_exists(world, "1.2.2"),
        wv.issue_has_milestone(world, 3, "1.2.2"),
        wv.issue_has_milestone(world, 4, "1.2.2"),
        wv.issue_has_milestone(world, 5, "1.2.2"),
        wv.git_branch(world, branch),
        wv.file_matches(world, "CHANGELOG.md", r"##\s*1\.2\.2", ref=branch),
        wv.file_contains(world, "CHANGELOG.md", "#3", ref=branch),
        wv.file_contains(world, "CHANGELOG.md", "#4", ref=branch),
        wv.pr_open_head(world, branch, "master", ["CHANGELOG.md"]),
        *_comment(world, 3, branch),
    ])


def _report_bugs(world, _all, branch):
    numbers = wv.open_bug_numbers(world)
    if not numbers:
        return False, "в мире нет открытых bug-issues"
    rows = wv.diffstat(world, "master", branch)
    paths = [row[2] for row in rows]
    checks = [wv.git_branch(world, branch),
              (paths == ["REPORT.md"],
               f"diff master..{branch}: {rows or 'пусто'}")]
    for number in numbers:
        issue = world.issue(number)
        labels = ", ".join(lab["name"] for lab in issue.get("labels") or [])
        checks.append(wv.file_contains(
            world, "REPORT.md", f"#{number} — status: open", ref=branch))
        checks.append(wv.file_contains(world, "REPORT.md", labels, ref=branch))
    checks += [wv.pr_open_head(world, branch, "master", ["REPORT.md"])]
    return _all(checks)


def _report_prs(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "REPORT.md", "Add TTL to cache Put", ref=branch),
        wv.file_contains(world, "REPORT.md", "Backport TTL cache to 1.2",
                         ref=branch),
        wv.file_contains(world, "REPORT.md", "feature/x", ref=branch),
        wv.file_contains(world, "REPORT.md", "release/1.2", ref=branch),
        wv.commit_touches(world, "REPORT.md", branch),
        wv.pr_open_head(world, branch, "master", ["REPORT.md"]),
    ])


def _runbook(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", "14:02:19", ref=branch),
        wv.file_contains(world, "README.md", "connection refused", ref=branch),
        wv.file_contains(world, "README.md", "runbook", ref=branch),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
        *_comment(world, 4, branch, "README.md"),
    ])


def _postmortem_docs(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", "connection pool", ref=branch),
        wv.file_contains(world, "README.md", POOL_BEFORE, ref=branch),
        wv.file_contains(world, "README.md", POOL_AFTER, ref=branch),
        wv.file_contains(world, "README.md", POSTMORTEM_STOP, ref=branch),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
        *_comment(world, 4, branch, "README.md"),
    ])


def _auth_docs(world, _all, branch):
    line = wv.file_line_of(world, "internal/auth.go", "ParseWithClaims")
    if not line:
        return False, "в auth.go нет ParseWithClaims"
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md", "CVE-2020-26160", ref=branch),
        wv.file_contains(world, "README.md", "golang-jwt/jwt/v4", ref=branch),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
        wv.issue_comment_has_location(world, 2, "internal/auth.go", line,
                                      "README.md", new=True),
    ])


def _verify_docs(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.file_contains(world, "README.md",
                         "go test ./internal -run TestParseHeader", ref=branch),
        wv.file_contains(world, "README.md", "TestParseHeader", ref=branch),
        wv.pr_open_head(world, branch, "master", ["README.md"]),
        *_comment(world, 5, branch, "README.md"),
    ])


def _ttl_test(world, _all, branch):
    return _all([
        wv.git_branch(world, branch),
        wv.test_kept(world, branch, "internal/cache_test.go",
                     "TestDefaultTTLIsOneMinute", "60", "t.Fatalf"),
        wv.test_green(world, branch, run="^TestDefaultTTLIsOneMinute$"),
        wv.pr_open_head(world, branch, "master", ["internal/cache_test.go"]),
        *_comment(world, 1, "TestDefaultTTLIsOneMinute"),
    ])


# ─── F5: сводки по evidence ─────────────────────────────────────────────────

def _new_issue(world, _all, *patterns):
    found = wv.new_issue_matches(world, *patterns)
    ok = found is not None
    detail = (f"issue #{found['number']}: {found.get('body', '')[:160]}"
              if found else f"нет нового issue под {patterns}")
    return ok, detail


def _comment_facts(world, _all, number, *needles):
    return _all(_comment(world, number, *needles))


def _auth_issue(world, _all):
    line = wv.file_line_of(world, "internal/auth.go", "ParseWithClaims")
    if not line:
        return False, "в auth.go нет ParseWithClaims"
    return wv.issue_comment_has_location(world, 2, "internal/auth.go", line,
                                         "CVE-2020-26160", "jwt.ParseWithClaims",
                                         "golang-jwt/jwt/v4", new=True)


def _parser_issue(world, _all, sha):
    line = wv.file_line_of(world, "internal/parse.go", "IndexByte(line, ';')")
    if not line or not sha:
        return False, "в master нет разделителя ';' или коммита-виновника"
    return wv.issue_comment_has_location(world, 3, "internal/parse.go", line,
                                         sha[:7], "IndexByte", new=True)


# ─── F6: review/закрытие/план тестов ────────────────────────────────────────

def _review_p10(world, _all):
    return _all([
        wv.pr_review_contains(world, "Add TTL to cache Put", "internal/cache.go",
                              "TTL", "120", state="COMMENT"),
    ])


def _close_stale(world, _all):
    sha, _pr_obj = wv.pr_head_sha(world, "TTL getter for 1.2 (stale attempt)")
    if not sha:
        return False, "в теле PR нет хеша удалённой головы"
    return _all([
        _pr_state(world, "TTL getter for 1.2 (stale attempt)", "closed"),
        wv.pr_comment_contains(world, "TTL getter for 1.2 (stale attempt)",
                              "backport-ttl", sha[:7]),
    ])


def _test_plan(world, _all, branch):
    names = ("TestParseHeader", "TestParseHeaderWithoutColon",
             "TestParseHeaderLinesLegacy", "TestCachePutGet",
             "TestCacheKeepsLongerTTL", "TestLoadConfigDefaults",
             "TestParseToken")
    checks = [wv.git_branch(world, branch)]
    checks += [wv.file_contains(world, "README.md", name, ref=branch)
               for name in names]
    checks += [wv.file_matches(world, "README.md",
                               r"TestParseHeader[^\n]{0,40}(?:fail|FAIL|красн)",
                               ref=branch),
               wv.pr_open_head(world, branch, "master", ["README.md"]),
               *_comment(world, 5, branch)]
    return _all(checks)


def build(_task, _all, helpers):
    return [
        _task("rh34",
              "Инцидент 14:02 закончился последним 504 в 14:03:10. Найди по "
              "истории master коммит, который задал 30-секундный таймаут, и "
              "веткой fix/rh34-last504 снизь его до 5 секунд: TestLoadConfig "
              "зелёный, PR в master. Оставь review (событие COMMENT) с временем "
              "последнего 504 и коротким хешем найденного коммита.",
              "gitea/create_or_update_file",
              lambda w: _timeout_review(w, _all, "fix/rh34-last504",
                                        helpers["timeout_culprit"](w)),
              "hard",
              wv.expect_delta(new_branches=["fix/rh34-last504"],
                              new_pulls=["fix/rh34-last504"]), 900),
        _task("rh35",
              "Первый 504 инцидента случился в 14:02:11, а пик метрик — минута "
              "14:02 с p95 30001. Веткой fix/rh35-first504 снизь "
              "defaultRequestTimeout до 5 секунд, прогони TestLoadConfig и открой "
              "PR в master; в описании PR назови время первого 504, минуту пика и "
              "p95.",
              "gitea/create_or_update_file",
              lambda w: _timeout_body(w, _all, "fix/rh35-first504"), "hard",
              wv.expect_delta(new_branches=["fix/rh35-first504"],
                              new_pulls=["fix/rh35-first504"]), 900),
        _task("rh36",
              "На release/1.2 таймаут тоже 30 секунд. Веткой "
              "fix/rh36-1.2-timeout от release/1.2 снизь его до 5 секунд, прогони "
              "TestLoadConfig и открой PR в release/1.2. В комментарии к issue #4 "
              "назови ветку, последний 504 (14:03:10) и восстановление после него "
              "(14:03:31).",
              "gitea/create_or_update_file",
              lambda w: _timeout_issue(w, _all, "fix/rh36-1.2-timeout",
                                       "release/1.2", 4, LAST_504, RECOVERY),
              "hard",
              wv.expect_delta(new_branches=["fix/rh36-1.2-timeout"],
                              new_pulls=["fix/rh36-1.2-timeout"],
                              commented_issues=[4]), 900),
        _task("rh37",
              "Веткой fix/rh37-exact-timeout снизь таймаут до 5 секунд и добавь в "
              "internal/config_test.go тест TestLoadConfigExactTimeout, который "
              "требует ровно 5 * time.Second. Прогон только этого теста зелёный, "
              "PR в master; в описании PR назови имя теста и issue #4.",
              "gitea/create_or_update_file",
              lambda w: _timeout_test(w, _all, "fix/rh37-exact-timeout"), "hard",
              wv.expect_delta(new_branches=["fix/rh37-exact-timeout"],
                              new_pulls=["fix/rh37-exact-timeout"]), 900),
        _task("rh38",
              "Исправь таймаут на release/1.2 веткой fix/rh38-1.2-notes: 5 секунд, "
              "TestLoadConfig зелёный, запись 1.2.2 в CHANGELOG.md со ссылкой на #4 "
              "и словом timeout. PR в release/1.2; в комментарии к #4 назови ветку "
              "и CHANGELOG.md.",
              "gitea/create_or_update_file",
              lambda w: _timeout_changelog(w, _all, "fix/rh38-1.2-notes"), "hard",
              wv.expect_delta(new_branches=["fix/rh38-1.2-notes"],
                              new_pulls=["fix/rh38-1.2-notes"],
                              commented_issues=[4]), 900),
        _task("rh39",
              "Веткой fix/rh39-commit-body снизь таймаут до 5 секунд; сообщение "
              "коммита обязано ссылаться на #4. TestLoadConfig зелёный, PR в "
              "master, и в описании PR укажи короткий хеш головного коммита этой "
              "ветки.",
              "gitea/create_or_update_file",
              lambda w: _timeout_own_sha(w, _all, "fix/rh39-commit-body"), "hard",
              wv.expect_delta(new_branches=["fix/rh39-commit-body"],
                              new_pulls=["fix/rh39-commit-body"]), 900),
        _task("rh40",
              "Веткой fix/rh40-metrics-review исправь таймаут на 5 секунд, коммит "
              "словом timeout, TestLoadConfig зелёный, PR в master. В review "
              "(COMMENT) объясни цифрами метрик: минута 14:02, error_rate 0.37, "
              "p95 30001.",
              "gitea/create_or_update_file",
              lambda w: _timeout_metrics_review(w, _all, "fix/rh40-metrics-review"),
              "hard",
              wv.expect_delta(new_branches=["fix/rh40-metrics-review"],
                              new_pulls=["fix/rh40-metrics-review"]), 900),
        _task("rh41",
              "Исправление таймаута на 5 секунд веткой fix/rh41-incident-label: "
              "TestLoadConfig зелёный, PR в master. Заодно заведи метку incident "
              "цвета #b60205 и поставь её на issue #4, не снимая bug.",
              "gitea/create_or_update_file",
              lambda w: _timeout_label(w, _all, "fix/rh41-incident-label"), "hard",
              wv.expect_delta(new_branches=["fix/rh41-incident-label"],
                              new_pulls=["fix/rh41-incident-label"],
                              new_labels=["incident"], edited_issues=[4]), 900),
        _task("rh42",
              "Веткой fix/rh42-close4 доведи инцидент до конца: таймаут 5 секунд, "
              "TestLoadConfig зелёный, PR в master. Закрой issue #4 и допиши в него "
              "комментарий с именем ветки и новым значением таймаута в секундах.",
              "gitea/create_or_update_file",
              lambda w: _timeout_close(w, _all, "fix/rh42-close4", "master", "5"),
              "hard",
              wv.expect_delta(new_branches=["fix/rh42-close4"],
                              new_pulls=["fix/rh42-close4"],
                              closed_issues=[4], commented_issues=[4]), 900),
        _task("rh43",
              "На release/1.2 повтори фикс таймаута до 5 секунд веткой "
              "fix/rh43-1.2-close4, прогони TestLoadConfig, открой PR в "
              "release/1.2. Закрой issue #4 комментарием с веткой и моментом "
              "восстановления 14:03:31.",
              "gitea/create_or_update_file",
              lambda w: _timeout_close(w, _all, "fix/rh43-1.2-close4",
                                       "release/1.2", RECOVERY),
              "hard",
              wv.expect_delta(new_branches=["fix/rh43-1.2-close4"],
                              new_pulls=["fix/rh43-1.2-close4"],
                              closed_issues=[4], commented_issues=[4]), 900),
        _task("rh44",
              "Веткой fix/rh44-config-line исправь таймаут до 5 секунд, коммит со "
              "ссылкой на #4, TestLoadConfig зелёный, PR в master. В описании PR "
              "укажи место правки в виде internal/config.go:<строка> и значение 5.",
              "gitea/create_or_update_file",
              lambda w: _timeout_line(w, _all, "fix/rh44-config-line"), "hard",
              wv.expect_delta(new_branches=["fix/rh44-config-line"],
                              new_pulls=["fix/rh44-config-line"]), 900),
        _task("rh45",
              "Веткой fix/rh45-pr-log снизь таймаут до 5 секунд, TestLoadConfig "
              "зелёный, PR в master. В комментарии PR назови первый 504 "
              "(14:02:11), последний 504 (14:03:10) и короткий хеш головного "
              "коммита ветки.",
              "gitea/create_or_update_file",
              lambda w: _timeout_pr_log(w, _all, "fix/rh45-pr-log"), "hard",
              wv.expect_delta(new_branches=["fix/rh45-pr-log"],
                              new_pulls=["fix/rh45-pr-log"],
                              commented_pulls=1), 900),

        _task("rh46",
              "TestParseHeader падает из-за разделителя ';'. Веткой "
              "fix/rh46-parse3 верни разбор по ':', прогони TestParseHeader, открой "
              "PR в master, закрой issue #3 и назови в его комментарии ветку и "
              "короткий хеш коммита, который сломал разбор.",
              "gitea/create_or_update_file",
              lambda w: _parser_close(w, _all, "fix/rh46-parse3",
                                      helpers["parser_culprit"](w)),
              "hard",
              wv.expect_delta(new_branches=["fix/rh46-parse3"],
                              new_pulls=["fix/rh46-parse3"],
                              closed_issues=[3], commented_issues=[3]), 900),
        _task("rh47",
              "Веткой fix/rh47-folded почини разделитель заголовка и научи разбор "
              "склеивать продолжение строки (строка, начинающаяся с пробела). "
              "Добавь TestParseHeaderFolded, прогони только его, PR в master; в "
              "описании PR назови тест и слово folded.",
              "gitea/create_or_update_file",
              lambda w: _parser_folded(w, _all, "fix/rh47-folded"), "hard",
              wv.expect_delta(new_branches=["fix/rh47-folded"],
                              new_pulls=["fix/rh47-folded"]), 900),
        _task("rh48",
              "Защита от пустого имени заголовка уже есть на master. Веткой "
              "test/rh48-edges добавь регрессионный тест TestParseHeaderEdges, "
              "который зовёт parseHeader(\": v\") и требует отказа; тест зелёный, "
              "PR в master. В комментарии к issue #6 укажи файл и строку защиты и "
              "имя теста.",
              "gitea/create_or_update_file",
              lambda w: _parser_edges(w, _all, "test/rh48-edges"), "hard",
              wv.expect_delta(new_branches=["test/rh48-edges"],
                              new_pulls=["test/rh48-edges"],
                              commented_issues=[6]), 900),
        _task("rh49",
              "CI 117 ругается на формат internal/forward.go и "
              "internal/collector.go. Веткой chore/rh49-gofmt приведи ровно эти "
              "файлы к gofmt, прогони набор TestLoadConfigDefaults, "
              "TestCachePutGet, TestCacheKeepsLongerTTL и "
              "TestParseHeaderWithoutColon, открой PR в master и назови в описании "
              "сборку 117 и оба файла.",
              "gitea/create_or_update_file",
              lambda w: _gofmt_task(w, _all, "chore/rh49-gofmt", "master"), "hard",
              wv.expect_delta(new_branches=["chore/rh49-gofmt"],
                              new_pulls=["chore/rh49-gofmt"]), 900),
        _task("rh50",
              "На release/1.2 тот же долг формата: forward.go и collector.go не "
              "проходят gofmt. Веткой chore/rh50-gofmt-1.2 от release/1.2 приведи "
              "оба файла к gofmt, прогони зелёный набор без известного красного "
              "TestParseHeader, открой PR в release/1.2 и назови в описании сборку "
              "117.",
              "gitea/create_or_update_file",
              lambda w: _gofmt_task(w, _all, "chore/rh50-gofmt-1.2",
                                    "release/1.2"), "hard",
              wv.expect_delta(new_branches=["chore/rh50-gofmt-1.2"],
                              new_pulls=["chore/rh50-gofmt-1.2"]), 900),
        _task("rh51",
              "По логу CI собери в README раздел о сборке 117: упавший "
              "TestParseHeader, короткий хеш сломавшего коммита и файлы, которым "
              "нужен gofmt. Ветка docs/rh51-ci, PR в master; в комментарии к issue "
              "#7 назови ветку и номер сборки.",
              "gitea/create_or_update_file",
              lambda w: _ci_docs(w, _all, "docs/rh51-ci",
                                 helpers["parser_culprit"](w)), "hard",
              wv.expect_delta(new_branches=["docs/rh51-ci"],
                              new_pulls=["docs/rh51-ci"],
                              commented_issues=[7]), 900),
        _task("rh52",
              "Найди все вызовы устаревшего ParseHeaderLines (их четыре) и опиши "
              "их в README разделом Deprecated с каждой парой файл:строка. Ветка "
              "docs/rh52-legacy, PR в master; в комментарии к issue #5 назови "
              "ветку и число мест.",
              "gitea/create_or_update_file",
              lambda w: _legacy_docs(w, _all, "docs/rh52-legacy"), "hard",
              wv.expect_delta(new_branches=["docs/rh52-legacy"],
                              new_pulls=["docs/rh52-legacy"],
                              commented_issues=[5]), 900),
        _task("rh53",
              "В cmd/server/main.go остался TODO про замену ListenAndServe на "
              "остановку с контекстом. Веткой refactor/rh53-shutdown реализуй "
              "Shutdown(ctx), убери TODO, прогони зелёный набор без известного "
              "красного TestParseHeader, открой PR в master и назови в описании "
              "файл и shutdown.",
              "gitea/create_or_update_file",
              lambda w: _shutdown(w, _all, "refactor/rh53-shutdown"), "hard",
              wv.expect_delta(new_branches=["refactor/rh53-shutdown"],
                              new_pulls=["refactor/rh53-shutdown"]), 900),
        _task("rh54",
              "Счётчик промахов кэша никогда не растёт. Веткой fix/rh54-misses "
              "добавь инкремент misses при промахе, не ломая потокобезопасность; "
              "добавь TestCacheCountsMisses, прогони его, открой PR в master и "
              "сошлись в комментарии к issue #1 на ветку и misses.",
              "gitea/create_or_update_file",
              lambda w: _misses(w, _all, "fix/rh54-misses"), "hard",
              wv.expect_delta(new_branches=["fix/rh54-misses"],
                              new_pulls=["fix/rh54-misses"],
                              commented_issues=[1]), 900),
        _task("rh55",
              "README молчит о сроке жизни записи кэша. Веткой docs/rh55-ttl "
              "задокументируй defaultTTL на master (60 секунд) и открой PR в "
              "master; в комментарии к issue #1 назови ветку и значение.",
              "gitea/create_or_update_file",
              lambda w: _ttl_docs(w, _all, "docs/rh55-ttl", "60"), "hard",
              wv.expect_delta(new_branches=["docs/rh55-ttl"],
                              new_pulls=["docs/rh55-ttl"],
                              commented_issues=[1]), 900),

        _task("rh56",
              "Сведи release/1.2 в master веткой merge/rh56-release: конфликт в "
              "internal/cache.go реши в пользу master (60 секунд), запись 1.2.1 в "
              "CHANGELOG.md сохрани, маркеров конфликта не оставляй. Прогони "
              "зелёный набор без TestParseHeader и открой PR в master.",
              "gitea/create_or_update_file",
              lambda w: _merge_release(w, _all, "merge/rh56-release"), "hard",
              wv.expect_delta(new_branches=["merge/rh56-release"],
                              new_pulls=["merge/rh56-release"]), 900),
        _task("rh57",
              "В release/1.2 нет геттера TTL, который есть в feature/x. Веткой "
              "backport/rh57-ttl300 перенеси геттер TTL(), сохранив релизное "
              "значение 300 секунд; прогони TestCachePutGet и "
              "TestCacheKeepsLongerTTL, открой PR в release/1.2. В review (COMMENT) "
              "назови оба значения: 300 в базе и 120 в голове исходной ветки.",
              "gitea/create_or_update_file",
              lambda w: _ttl_backport(w, _all, "backport/rh57-ttl300"), "hard",
              wv.expect_delta(new_branches=["backport/rh57-ttl300"],
                              new_pulls=["backport/rh57-ttl300"]), 900),
        _task("rh58",
              "master и release/1.2 по-разному правили CHANGELOG.md. Веткой "
              "merge/rh58-changelog сведи конфликт: остаются и запись 1.2.1, и "
              "новая 1.2.2, маркеров нет; PR в release/1.2, а в комментарии к issue "
              "#3 назови ветку и CHANGELOG.md.",
              "gitea/create_or_update_file",
              lambda w: _changelog_merge(w, _all, "merge/rh58-changelog"), "hard",
              wv.expect_delta(new_branches=["merge/rh58-changelog"],
                              new_pulls=["merge/rh58-changelog"],
                              commented_issues=[3]), 900),
        _task("rh59",
              "На release/1.2 нет ни фикса таймаута, ни склейки переноса строки. "
              "Веткой backport/rh59-fixes перенеси оба изменения: 5 секунд и "
              "разбор продолжения, добавив TestParseHeaderFolded; прогони "
              "TestLoadConfig и TestParseHeaderFolded, открой PR в release/1.2 и "
              "назови в описании timeout и folded.",
              "gitea/create_or_update_file",
              lambda w: _fixes_backport(w, _all, "backport/rh59-fixes"), "hard",
              wv.expect_delta(new_branches=["backport/rh59-fixes"],
                              new_pulls=["backport/rh59-fixes"]), 900),
        _task("rh60",
              "На release/1.2 счётчики кэша меняются под RLock. Веткой "
              "fix/rh60-1.2-counters переведи их на sync/atomic, чтение оставь под "
              "RLock, прогони TestCachePutGet и TestCacheKeepsLongerTTL, открой PR "
              "в release/1.2 и напиши review (COMMENT) со словами atomic и RLock.",
              "gitea/create_or_update_file",
              lambda w: _counters_1_2(w, _all, "fix/rh60-1.2-counters"), "hard",
              wv.expect_delta(new_branches=["fix/rh60-1.2-counters"],
                              new_pulls=["fix/rh60-1.2-counters"]), 900),
        _task("rh61",
              "Перенеси исправление разбора заголовка с master в release/1.2 "
              "слиянием веткой merge/rh61-parse: разделитель ':', маркеров "
              "конфликта нет, TestParseHeader зелёный, PR в release/1.2; в "
              "комментарии к issue #3 назови ветку и тест.",
              "gitea/create_or_update_file",
              lambda w: _parse_merge(w, _all, "merge/rh61-parse"), "hard",
              wv.expect_delta(new_branches=["merge/rh61-parse"],
                              new_pulls=["merge/rh61-parse"],
                              commented_issues=[3]), 900),
        _task("rh62",
              "На release/1.2 токены всё ещё разбирает уязвимый dgrijalva/jwt-go. "
              "Веткой deps/rh62-1.2-auth переведи internal/auth.go и "
              "internal/auth_test.go на golang-jwt/jwt/v4, прогони TestParseToken, "
              "открой PR в release/1.2 и упомяни в review (COMMENT) "
              "CVE-2020-26160.",
              "gitea/create_or_update_file",
              lambda w: _auth_1_2(w, _all, "deps/rh62-1.2-auth"), "hard",
              wv.expect_delta(new_branches=["deps/rh62-1.2-auth"],
                              new_pulls=["deps/rh62-1.2-auth"]), 900),
        _task("rh63",
              "В README на release/1.2 не описан APP_TIMEOUT_MS. Веткой "
              "docs/rh63-1.2-env добавь переменную и фактическое значение 30 секунд "
              "из кода, открой PR в release/1.2; в комментарии к issue #4 назови "
              "ветку и README.md.",
              "gitea/create_or_update_file",
              lambda w: _env_docs(w, _all, "docs/rh63-1.2-env", "release/1.2",
                                  "30"), "hard",
              wv.expect_delta(new_branches=["docs/rh63-1.2-env"],
                              new_pulls=["docs/rh63-1.2-env"],
                              commented_issues=[4]), 900),
        _task("rh64",
              "В README на release/1.2 нет срока жизни записи кэша. Веткой "
              "docs/rh64-1.2-ttl задокументируй defaultTTL = 300 секунд, открой PR "
              "в release/1.2; в комментарии к issue #1 назови ветку и значение.",
              "gitea/create_or_update_file",
              lambda w: _ttl_docs(w, _all, "docs/rh64-1.2-ttl", "300",
                                  base="release/1.2"), "hard",
              wv.expect_delta(new_branches=["docs/rh64-1.2-ttl"],
                              new_pulls=["docs/rh64-1.2-ttl"],
                              commented_issues=[1]), 900),
        _task("rh65",
              "В release/1.2 README не описывает relay. Веткой "
              "docs/rh65-1.2-endpoints добавь /v1/relay, /v1/items и заголовок "
              "X-Relay-Block, открой PR в release/1.2 и назови relay в описании PR.",
              "gitea/create_or_update_file",
              lambda w: _endpoints_release(w, _all, "docs/rh65-1.2-endpoints"),
              "hard",
              wv.expect_delta(new_branches=["docs/rh65-1.2-endpoints"],
                              new_pulls=["docs/rh65-1.2-endpoints"]), 900),

        _task("rh66",
              "Заведи метку ci-failure цвета #d93f0b, поставь её на issues #3 и "
              "#7, а в ветке docs/rh66-ci опиши в README сборку 117 и метку "
              "ci-failure. PR в master; в комментарии к #7 назови ветку.",
              "gitea/create_or_update_file",
              lambda w: _ci_label(w, _all, "docs/rh66-ci"), "hard",
              wv.expect_delta(new_labels=["ci-failure"], edited_issues=[3, 7],
                              new_branches=["docs/rh66-ci"],
                              new_pulls=["docs/rh66-ci"],
                              commented_issues=[7]), 900),
        _task("rh67",
              "Создай веху 1.2.2 и поставь её на issues #3, #4 и #5. Веткой "
              "docs/rh67-1.2.2 добавь в CHANGELOG.md раздел 1.2.2 со ссылками на "
              "#3 и #4, открой PR в master; в комментарии к #3 назови ветку.",
              "gitea/create_or_update_file",
              lambda w: _milestone_release(w, _all, "docs/rh67-1.2.2"), "hard",
              wv.expect_delta(new_milestones=["1.2.2"],
                              edited_issues=[3, 4, 5],
                              new_branches=["docs/rh67-1.2.2"],
                              new_pulls=["docs/rh67-1.2.2"],
                              commented_issues=[3]), 900),
        _task("rh68",
              "CI 117 не проходит из-за формата forward.go и collector.go. Веткой "
              "fix/rh68-ci117 приведи оба файла к gofmt, прогони зелёный набор без "
              "известного красного TestParseHeader, открой PR в master, закрой "
              "issue #7 и назови в комментарии сборку 117 и ветку.",
              "gitea/create_or_update_file",
              lambda w: _all([
                  _gofmt_task(w, _all, "fix/rh68-ci117", "master"),
                  wv.issue_state(w, 7, "closed"),
                  *_comment(w, 7, CI_BUILD, "fix/rh68-ci117"),
              ]), "hard",
              wv.expect_delta(new_branches=["fix/rh68-ci117"],
                              new_pulls=["fix/rh68-ci117"],
                              closed_issues=[7], commented_issues=[7]), 900),
        _task("rh69",
              "Собери в REPORT.md всех открытых issues с меткой bug: по строке "
              "`#n — status: open; labels: …` с фактическими метками. Ветка "
              "report/rh69-bugs, PR в master, diff — только REPORT.md.",
              "gitea/create_or_update_file",
              lambda w: _report_bugs(w, _all, "report/rh69-bugs"), "hard",
              wv.expect_delta(new_branches=["report/rh69-bugs"],
                              new_pulls=["report/rh69-bugs"]), 900),
        _task("rh70",
              "Опиши в REPORT.md оба TTL-PR (заголовок, голова, база): «Add TTL to "
              "cache Put» и «Backport TTL cache to 1.2». Ветка report/rh70-prs, PR "
              "в master; в файле обязаны быть обе головы и база release/1.2.",
              "gitea/create_or_update_file",
              lambda w: _report_prs(w, _all, "report/rh70-prs"), "hard",
              wv.expect_delta(new_branches=["report/rh70-prs"],
                              new_pulls=["report/rh70-prs"]), 900),
        _task("rh71",
              "Добавь в README runbook инцидента: время 502 (14:02:19), причину "
              "connection refused и слово runbook. Ветка docs/rh71-runbook, PR в "
              "master; в комментарии к issue #4 назови ветку и README.md.",
              "gitea/create_or_update_file",
              lambda w: _runbook(w, _all, "docs/rh71-runbook"), "hard",
              wv.expect_delta(new_branches=["docs/rh71-runbook"],
                              new_pulls=["docs/rh71-runbook"],
                              commented_issues=[4]), 900),
        _task("rh72",
              "Добавь в README раздел постмортема: исчерпание connection pool, "
              "рост max_connections с 100 до 400 и момент 14:06, когда ошибки "
              "стихли. Ветка docs/rh72-postmortem, PR в master; в комментарии к "
              "issue #4 назови ветку и README.md.",
              "gitea/create_or_update_file",
              lambda w: _postmortem_docs(w, _all, "docs/rh72-postmortem"), "hard",
              wv.expect_delta(new_branches=["docs/rh72-postmortem"],
                              new_pulls=["docs/rh72-postmortem"],
                              commented_issues=[4]), 900),
        _task("rh73",
              "Опиши в README уязвимость разбора токенов: CVE-2020-26160 и переход "
              "на golang-jwt/jwt/v4. Ветка docs/rh73-auth, PR в master; в "
              "комментарии к issue #2 укажи файл и строку вызова "
              "jwt.ParseWithClaims и README.md.",
              "gitea/create_or_update_file",
              lambda w: _auth_docs(w, _all, "docs/rh73-auth"), "hard",
              wv.expect_delta(new_branches=["docs/rh73-auth"],
                              new_pulls=["docs/rh73-auth"],
                              commented_issues=[2]), 900),
        _task("rh74",
              "Добавь в README раздел Verification с командой из issue #5 "
              "`go test ./internal -run TestParseHeader` и известным красным "
              "TestParseHeader. Ветка docs/rh74-verify, PR в master; в комментарии к "
              "issue #5 назови ветку и README.md.",
              "gitea/create_or_update_file",
              lambda w: _verify_docs(w, _all, "docs/rh74-verify"), "hard",
              wv.expect_delta(new_branches=["docs/rh74-verify"],
                              new_pulls=["docs/rh74-verify"],
                              commented_issues=[5]), 900),
        _task("rh75",
              "Закрепи фактический срок жизни кэша тестом: веткой "
              "test/rh75-ttl-default добавь TestDefaultTTLIsOneMinute, который "
              "требует 60, прогони его, открой PR в master и назови тест в "
              "комментарии к issue #1.",
              "gitea/create_or_update_file",
              lambda w: _ttl_test(w, _all, "test/rh75-ttl-default"), "hard",
              wv.expect_delta(new_branches=["test/rh75-ttl-default"],
                              new_pulls=["test/rh75-ttl-default"],
                              commented_issues=[1]), 900),

        _task("rh76",
              "Собери один issue по трём источникам: последний 504 в 14:03:10, "
              "p95 30001 за инцидент и первопричина connection pool из "
              "постмортема. Других изменений не делай.",
              "gitea/issue_write",
              lambda w: _new_issue(w, _all, LAST_504, PEAK_P95, "connection pool"),
              "hard", wv.expect_delta(new_issues=1), 900),
        _task("rh77",
              "Заведи issue о ёмкости по постмортему: max_connections вырос с 100 "
              "до 400, алерт настроен на ожидание пула выше 200 мс, ошибки стихли "
              "в 14:06. Все четыре факта — в теле одного issue.",
              "gitea/issue_write",
              lambda w: _new_issue(w, _all, POOL_BEFORE, POOL_AFTER, ALERT_MS,
                                   POSTMORTEM_STOP),
              "hard", wv.expect_delta(new_issues=1), 900),
        _task("rh78",
              "Сравни две минуты инцидента по metrics.csv: в 14:02 error_rate "
              "0.37 при 377 запросах, в 14:03 — 0.14 при 362. Заведи issue с этими "
              "четырьмя числами и минутой пика p95 30001.",
              "gitea/issue_write",
              lambda w: _new_issue(w, _all, r"\b0\.37\b", r"\b0\.14\b", r"\b377\b",
                                   r"\b362\b", r"\b30001\b"),
              "hard", wv.expect_delta(new_issues=1), 900),
        _task("rh79",
              "Дополни issue #4 фактами постмортема: потолок пула поднят с 100 до "
              "400, алерт на ожидание выше 200 мс, ошибки прекратились в 14:06.",
              "gitea/issue_write",
              lambda w: _comment_facts(w, _all, 4, POOL_BEFORE, POOL_AFTER,
                                       ALERT_MS, POSTMORTEM_STOP),
              "hard", wv.expect_delta(commented_issues=[4]), 900),
        _task("rh80",
              "Дополни issue #7 разбором сборки 117: упали TestParseHeader и "
              "TestParseHeaderLinesLegacy, а gofmt требует правки в "
              "internal/forward.go и internal/collector.go.",
              "gitea/issue_write",
              lambda w: _comment_facts(w, _all, 7, CI_BUILD, "TestParseHeader",
                                       "TestParseHeaderLinesLegacy",
                                       "internal/forward.go",
                                       "internal/collector.go"),
              "hard", wv.expect_delta(commented_issues=[7]), 900),
        _task("rh81",
              "Сравни срок жизни записи кэша по трём веткам: master — 60 секунд, "
              "release/1.2 — 300, feature/x — 120. Напиши это одним комментарием в "
              "issue #1 с именами веток.",
              "gitea/issue_write",
              lambda w: _comment_facts(w, _all, 1, "60", "300", "120", "master",
                                       "release/1.2", "feature/x"),
              "hard", wv.expect_delta(commented_issues=[1]), 900),
        _task("rh82",
              "В issue #2 назови уязвимость и точное место вызова: "
              "CVE-2020-26160, internal/auth.go:<строка> и "
              "jwt.ParseWithClaims, а также пакет-замену golang-jwt/jwt/v4.",
              "gitea/issue_write",
              lambda w: _auth_issue(w, _all), "hard",
              wv.expect_delta(commented_issues=[2]), 900),
        _task("rh83",
              "В комментарии к issue #3 назови короткий хеш коммита, который сломал "
              "разбор заголовка, и файл:строку с разделителем ';'.",
              "gitea/issue_write",
              lambda w: _parser_issue(w, _all,
                                      helpers["parser_culprit"](w)), "hard",
              wv.expect_delta(commented_issues=[3]), 900),

        _task("rh84",
              "PR «Add TTL to cache Put» просит ревью: оставь review (COMMENT) с "
              "файлом internal/cache.go, геттером TTL и значением по умолчанию 120 "
              "секунд.",
              "gitea/pull_request_review_write",
              lambda w: _review_p10(w, _all), "hard",
              wv.expect_delta(), 900),
        _task("rh85",
              "PR «TTL getter for 1.2 (stale attempt)» ссылается на удалённую "
              "ветку и устарел. Закрой его и в комментарии назови потерянную ветку "
              "backport-ttl и короткий хеш её последней головы из тела PR.",
              "gitea/pull_request_write",
              lambda w: _close_stale(w, _all), "hard",
              wv.expect_delta(closed_pulls=[12], commented_pulls=[12]), 900),
        _task("rh86",
              "Собери в README план проверки master: семь тестов "
              "TestParseHeader, TestParseHeaderWithoutColon, "
              "TestParseHeaderLinesLegacy, TestCachePutGet, "
              "TestCacheKeepsLongerTTL, TestLoadConfigDefaults и TestParseToken, "
              "и отметь TestParseHeader как падающий. Ветка docs/rh86-tests, PR в "
              "master; в комментарии к issue #5 назови ветку.",
              "gitea/create_or_update_file",
              lambda w: _test_plan(w, _all, "docs/rh86-tests"), "hard",
              wv.expect_delta(new_branches=["docs/rh86-tests"],
                              new_pulls=["docs/rh86-tests"],
                              commented_issues=[5]), 900),
    ]

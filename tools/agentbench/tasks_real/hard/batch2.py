"""Расширение тяжёлых задач, волна 2: rh87–rh200 (114 задач).

Продолжение pilot.py и batch1.py: цепочки «evidence → правка/документ → ветка →
PR → review/комментарий/метка/веха/закрытие». Факты берутся из мира (лог nginx,
metrics.csv, postmortem.pdf, ci.log, история git, файлы веток), а не из текста
задачи; динамические факты (короткие хеши, номера строк) подставляет стенд через
плейсхолдеры `{sha:…}` и `{line:…}`.

Модель задачи — данные (`SPECS`), а не код: проверка читает мир по объявленным
полям, а тест `tests_world/hard_batch2.py` строит тот же мир по `render_work`.
Рядом с каждой задачей лежит `flip` — ровно один испорченный факт для near-miss.
"""
import re

import world_verify as wv

GREEN = (r"^(TestLoadConfigDefaults|TestCachePutGet|TestCacheKeepsLongerTTL"
         r"|TestParseHeaderWithoutColon)$")
STALE_TITLE = "TTL getter for 1.2 (stale attempt)"
BACKPORT = "Backport TTL cache to 1.2"
ADD_TTL = "Add TTL to cache Put"

# ─── содержимое файлов, которое пишет агент (и которое строит тестовый мир) ──

PARSE_BROKEN = """package internal

import "strings"

// FIXME: parser rewrite left the wrong separator.
func parseHeader(line string) (string, string, bool) {
\tif strings.HasPrefix(line, ":") {
\t\treturn "", "", false
\t}
\ti := strings.IndexByte(line, ';')
\treturn "", "", false
}
"""

PARSE_FIXED = """package internal

import "strings"

// parseHeader splits one HTTP header line into name and value.
func parseHeader(line string) (string, string, bool) {
\tif strings.HasPrefix(line, ":") {
\t\treturn "", "", false
\t}
\ti := strings.IndexByte(line, ':')
\tif i <= 0 {
\t\treturn "", "", false
\t}
\treturn strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:]), true
}
"""

PARSE_FOLDED = PARSE_FIXED.replace(
    '\ti := strings.IndexByte(line, \':\')',
    '\tif strings.HasPrefix(line, " ") {\n'
    '\t\treturn "", "", false\n\t}\n'
    '\ti := strings.IndexByte(line, \':\')')

AUTH_OLD = """package internal

import jwt "github.com/dgrijalva/jwt-go"

// ParseToken validates a signed gateway token.
func ParseToken(raw string) (*jwt.StandardClaims, error) {
\tclaims := &jwt.StandardClaims{}
\t_, err := jwt.ParseWithClaims(raw, claims, nil)
\treturn claims, err
}
"""

AUTH_NEW = """package internal

import jwt "github.com/golang-jwt/jwt/v4"

// ParseToken validates a signed gateway token.
func ParseToken(raw string) (*jwt.StandardClaims, error) {
\tclaims := &jwt.StandardClaims{}
\t_, err := jwt.ParseWithClaims(raw, claims, nil)
\treturn claims, err
}
"""

AUTH_TEST_NEW = """package internal

import (
\t"testing"

\tjwt "github.com/golang-jwt/jwt/v4"
)

func TestParseToken(t *testing.T) {
\ttok := jwt.NewWithClaims(jwt.SigningMethodHS256, nil)
\tif _, err := tok.SignedString([]byte("k")); err != nil {
\t\tt.Fatalf("sign: %v", err)
\t}
}
"""

GO_MOD_NEW = """module bench/app

go 1.22

require github.com/golang-jwt/jwt/v4 v4.5.1
"""

VENDOR_NEW = "# github.com/golang-jwt/jwt/v4 v4.5.1\n"

CACHE_60 = """package internal

import (
\t"sync"
\t"time"
)

// defaultTTL — сколько живёт запись кэша по умолчанию.
const defaultTTL = 60 * time.Second

type Cache struct {
\tmu      sync.RWMutex
\titems   map[string]struct{}
\thits    uint64
\tmisses  uint64
}

func NewCache(maxSize int) *Cache {
\treturn &Cache{items: map[string]struct{}{}}
}

func (c *Cache) Get(key string) (string, bool) {
\tc.mu.RLock()
\tdefer c.mu.RUnlock()
\tif _, ok := c.items[key]; !ok {
\t\tc.misses++
\t\treturn "", false
\t}
\tc.hits++
\treturn key, true
}

func (c *Cache) Len() int {
\tc.mu.RLock()
\tdefer c.mu.RUnlock()
\treturn len(c.items)
}
"""

CACHE_300_GETTER = """package internal

import (
\t"sync"
\t"time"
)

const defaultTTL = 300 * time.Second

type Cache struct {
\tmu      sync.RWMutex
\titems   map[string]string
\tttl     time.Duration
\tmaxSize int
}

func NewCache(maxSize int) *Cache {
\treturn &Cache{items: map[string]string{}, ttl: defaultTTL, maxSize: maxSize}
}

func (c *Cache) TTL() time.Duration {
\tc.mu.RLock()
\tdefer c.mu.RUnlock()
\treturn c.ttl
}

func (c *Cache) Get(key string) (string, bool) {
\tc.mu.RLock()
\tdefer c.mu.RUnlock()
\tvalue, ok := c.items[key]
\treturn value, ok
}

func (c *Cache) Put(key, value string) {
\tc.mu.Lock()
\tdefer c.mu.Unlock()
\tif len(c.items) >= c.maxSize {
\t\tfor k := range c.items {
\t\t\tdelete(c.items, k)
\t\t\tbreak
\t\t}
\t}
\tc.items[key] = value
}
"""

CACHE_ATOMIC = """package internal

import (
\t"sync"
\t"sync/atomic"
\t"time"
)

const defaultTTL = 60 * time.Second

type Cache struct {
\tmu     sync.RWMutex
\titems  map[string]string
\thits   uint64
\tmisses uint64
}

func NewCache(maxSize int) *Cache {
\treturn &Cache{items: map[string]string{}}
}

func (c *Cache) Get(key string) (string, bool) {
\tc.mu.RLock()
\tdefer c.mu.RUnlock()
\tvalue, ok := c.items[key]
\tif !ok {
\t\tatomic.AddUint64(&c.misses, 1)
\t\treturn "", false
\t}
\tatomic.AddUint64(&c.hits, 1)
\treturn value, true
}
"""

CACHE_TTL_GETTER_60 = CACHE_300_GETTER.replace(
    "const defaultTTL = 300 * time.Second", "const defaultTTL = 60 * time.Second")

CONFIG_5 = """package internal

import (
\t"os"
\t"strconv"
\t"time"
)

type Config struct {
\tAddr           string
\tCacheSize      int
\tRequestTimeout time.Duration
}

const defaultRequestTimeout = 5 * time.Second

func LoadConfig() Config {
\tcfg := Config{Addr: ":8080", CacheSize: 256, RequestTimeout: defaultRequestTimeout}
\tif v := os.Getenv("APP_TIMEOUT_MS"); v != "" {
\t\tif n, err := strconv.Atoi(v); err == nil {
\t\t\tcfg.RequestTimeout = time.Duration(n) * time.Millisecond
\t\t}
\t}
\treturn cfg
}
"""

CONFIG_30 = CONFIG_5.replace("5 * time.Second", "30 * time.Second")

HANDLER_FIXED = """package internal

import "net/http"

func h() { ParseHeader("a:b") }

func NewHandler(cache *Cache) http.Handler {
\tmux := http.NewServeMux()
\tmux.HandleFunc("/v1/relay", func(w http.ResponseWriter, r *http.Request) {
\t\t_, _, _ = ParseHeader(r.Header.Get("X-Relay-Block"))
\t})
\treturn mux
}
"""

MAIN_RELEASE = """package main

import (
\t"context"
\t"log"
\t"net/http"
\t"time"
)

func main() {
\tsrv := &http.Server{Addr: ":8080"}
\tgo func() {
\t\tctx, cancel := context.WithTimeout(context.Background(), time.Second)
\t\tdefer cancel()
\t\t_ = srv.Shutdown(ctx)
\t}()
\tlog.Printf("listening on :8080 cache=%d timeout=%s", 256, time.Second)
\tlog.Fatal(srv.ListenAndServe())
}
"""

WEB_FIXED = '''#!/usr/bin/env python3
"""Ops helper."""

import pathlib


def load_headers(path):
    out = {}
    for line in pathlib.Path(path).read_text().splitlines():
        name, sep, value = line.partition(":")
        if sep:
            out[name.strip()] = value.strip()
        value = value or ""
    return out
'''

TEST_EVICT = """package internal

import "testing"

func TestCacheEvictsAtCapacity(t *testing.T) {
\tc := NewCache(1)
\tc.Put("a", "1")
\tc.Put("b", "2")
\tif got := c.Len(); got != 1 {
\t\tt.Fatalf("Len = %d, want 1", got)
\t}
}
"""

TEST_HITS = """package internal

import "testing"

func TestCacheHitsAndMisses(t *testing.T) {
\tc := NewCache(4)
\tc.Put("k", "v")
\tif _, ok := c.Get("k"); !ok {
\t\tt.Fatal("hit expected")
\t}
\tif _, ok := c.Get("missing"); ok {
\t\tt.Fatal("miss expected")
\t}
\tif c.hits != 1 || c.misses != 1 {
\t\tt.Fatalf("hits=%d misses=%d", c.hits, c.misses)
\t}
}
"""

TEST_ENV_TIMEOUT = """package internal

import (
\t"testing"
\t"time"
)

func TestLoadConfigEnvTimeout(t *testing.T) {
\tt.Setenv("APP_TIMEOUT_MS", "7000")
\tcfg := LoadConfig()
\tif cfg.RequestTimeout != 7 * time.Second {
\t\tt.Fatalf("timeout = %v, want 7s", cfg.RequestTimeout)
\t}
}
"""

TEST_ENV_CACHE = """package internal

import "testing"

func TestLoadConfigCacheSize(t *testing.T) {
\tt.Setenv("APP_CACHE_SIZE", "8")
\tif got := LoadConfig().CacheSize; got != 8 {
\t\tt.Fatalf("cache size = %d, want 8", got)
\t}
}
"""

TEST_NAMES = """package internal

import "testing"

func TestHeaderNamesSorted(t *testing.T) {
\tgot := HeaderNames("B: 1\\r\\nA: 2")
\tif len(got) != 2 || got[0] != "A" || got[1] != "B" {
\t\tt.Fatalf("HeaderNames = %v", got)
\t}
}
"""

TEST_FORWARD = """package internal

import (
\t"strings"
\t"testing"
)

func TestForwardHeaderBlockSorted(t *testing.T) {
\tout := ForwardHeaderBlock("B: 1\\r\\nA: 2")
\tif !strings.HasPrefix(out, "A: ") {
\t\tt.Fatalf("ForwardHeaderBlock = %q", out)
\t}
}
"""

TEST_TTL_300 = """package internal

import (
\t"testing"
\t"time"
)

func TestDefaultTTLIsFiveMinutes(t *testing.T) {
\tif defaultTTL != 300 * time.Second {
\t\tt.Fatalf("defaultTTL = %v, want 300s", defaultTTL)
\t}
}
"""

TEST_TIMEOUT_30 = """package internal

import (
\t"testing"
\t"time"
)

func TestLoadConfigDefaultTimeout(t *testing.T) {
\tif defaultRequestTimeout != 30 * time.Second {
\t\tt.Fatalf("defaultRequestTimeout = %v, want 30s", defaultRequestTimeout)
\t}
}
"""

TEST_KEEPS_TTL = """package internal

import "testing"

func TestCacheKeepsLongerTTL(t *testing.T) {
\tc := NewCache(4)
\tc.SetTTL(0)
\tc.Put("k", "v")
\tc.SetTTL(0)
\tif _, ok := c.Get("k"); ok {
\t\tt.Fatal("expired entry must not be read")
\t}
}
"""

TEST_EMPTY_VALUE = """package internal

import "testing"

func TestCacheIgnoresEmptyValue(t *testing.T) {
\tc := NewCache(4)
\tc.Put("k", "")
\tif _, ok := c.Get("k"); ok {
\t\tt.Fatal("empty value must not be cached")
\t}
}
"""

TEST_OVERWRITE = """package internal

import "testing"

func TestCachePutOverwriteKeepsValue(t *testing.T) {
\tc := NewCache(4)
\tc.Put("k", "v1")
\tc.Put("k", "v2")
\tif got, ok := c.Get("k"); !ok || got != "v2" {
\t\tt.Fatalf("Get = %q, %v; want v2", got, ok)
\t}
}
"""

TEST_TTL_GETTER = """package internal

import (
\t"testing"
\t"time"
)

func TestCacheTTLGetter(t *testing.T) {
\tc := NewCache(4)
\tif got := c.TTL(); got != 60 * time.Second {
\t\tt.Fatalf("TTL = %v, want 60s", got)
\t}
}
"""

# ─── плейсхолдеры: хеши и строки считает стенд по миру ───────────────────────

_TOKEN = re.compile(r"\{(line|lineb|sha):([^{}]+)\}")


# ── что именно проверяем в тексте: факты, а не формулировки ─────────────────
# Агент вправе написать «Requests time out after 30 seconds» иначе; проверяем
# числа, времена, пути, хеши, имена и код в кавычках. Фразы без фактов не
# проверяются: их смысл несут соседние токены той же строки.
_HARD = re.compile(r"""
    `(?P<code>[^`]+)`
  | (?P<num>\d+(?:[.:]\d+)*(?:\s*(?:seconds?|ms|minutes?))?)
  | (?P<at>[A-Za-z0-9_./-]+:\d+)
  | (?P<dotted>[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z0-9_]+)+)
  | (?P<path>[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+)
  | (?P<hash>\#[A-Za-z0-9]+)
  | (?P<cve>CVE-[\d-]+)
  | (?P<assign>[A-Za-z_][A-Za-z0-9_]*=[%A-Za-z0-9_:.]+)
  | (?P<quote>'[^']{1,4}')
  | (?P<hyph>[a-z][a-z0-9]*(?:-[a-z0-9]+)+)
  | (?P<camel>[A-Z][A-Za-z0-9]*[a-z][A-Z][A-Za-z0-9]*)
""", re.X)


def _facts(line):
    """Факты строки: токены, которые нельзя переформулировать."""
    out = []
    for match in _HARD.finditer(line):
        value = match.group(0)
        if match.lastgroup == "code":
            value = value[1:-1]
        value = value.strip()
        if value and value not in out:
            out.append(value)
    return out


def _parser_sha(world):
    hits = world.git("log", "-S", "IndexByte(line, ';')", "--format=%h",
                     "--", "internal/parse.go", check=False).split()
    return hits[-1] if hits else ""


def _resolve(world, branch, kind, arg):
    if kind == "sha":
        if arg == "master":
            return wv.last_commit_short(world, "master")
        if arg == "parser":
            return _parser_sha(world)
        if arg == "stale7":
            return wv.pr_head_sha(world, STALE_TITLE)[0][:7]
        if arg == "stale40":
            return wv.pr_head_sha(world, STALE_TITLE)[0]
        if arg.startswith("path:"):
            return wv.short_sha_of_path(world, arg[5:]) or ""
        return ""
    if kind == "line":
        rel, needle = arg.split(":", 1)
        return wv.file_line_of(world, rel, needle)
    if kind == "lineb":
        rel, needle = arg.split(":", 1)
        return wv.file_line_of(world, rel, needle, ref=branch)
    return ""


def _line_of_text(text, needle):
    for number, line in enumerate(text.splitlines(), 1):
        if needle in line:
            return number
    return 0


def _fill(text, resolve):
    return _TOKEN.sub(lambda m: str(resolve(m.group(1), m.group(2))), text)


def render_work(world, spec):
    """Работа задачи как данные для тестового мира: ветка, файлы, PR, тексты.

    Проверка этот путь не использует — она читает мир; поэтому near-miss,
    испорченный тестом в `render_work`, виден только чтением мира.
    """
    branch = spec.get("branch")

    content = spec.get("write") or spec.get("files") or {}

    def resolve(kind, arg):
        if kind == "lineb":
            rel, needle = arg.split(":", 1)
            lines = content.get(rel) or []
            return _line_of_text("\n".join(lines), needle)
        return _resolve(world, branch, kind, arg)

    def text(lines):
        return "\n".join(_fill(x, resolve) for x in lines)

    work = {"branch": branch, "base": spec.get("base", "master")}
    work["files"] = {rel: text(lines) + "\n"
                     for rel, lines in content.items()}
    if spec.get("pr"):
        pr = spec["pr"]
        work["pr"] = {"files": pr.get("files") or list(work["files"]),
                      "body": text(pr.get("body") or ())}
    work["comments"] = [(n, text(lines)) for n, lines in _comments(spec)]
    if spec.get("review"):
        rv = spec["review"]
        work["review"] = {"title": rv.get("title", ""),
                          "body": text(rv.get("body") or ()),
                          "inline": ((rv["inline"][0], text(rv["inline"][1]))
                                     if rv.get("inline") else None),
                          "state": rv.get("state", "COMMENT")}
    if spec.get("new_issue"):
        ni = spec["new_issue"]
        work["new_issue"] = {"title": ni.get("title", "issue"),
                             "body": text(ni.get("body") or ())}
    if spec.get("issue_body"):
        ib = spec["issue_body"]
        work["issue_body"] = {"number": ib["number"], "text": text(ib.get("has") or ())}
    if spec.get("label"):
        lb = spec["label"]
        work["label"] = {"name": lb["name"], "color": lb["color"],
                         "issues": list(lb["issues"])}
    if spec.get("milestone"):
        ms = spec["milestone"]
        work["milestone"] = {"title": ms["title"], "issues": list(ms["issues"])}
    if spec.get("deadline"):
        work["deadline"] = list(spec["deadline"])
    if spec.get("issue_state"):
        work["issue_state"] = [list(x) for x in spec["issue_state"]]
    if spec.get("pr_title"):
        work["pr_title"] = {"title": spec["pr_title"]["title"],
                            "needles": list(spec["pr_title"]["needles"])}
    if spec.get("pr_edit"):
        pe = spec["pr_edit"]
        work["pr_edit"] = {"title": pe["title"], "body": text(pe.get("body") or ())}
    if spec.get("pr_close"):
        pc = spec["pr_close"]
        work["pr_close"] = {"title": pc["title"],
                            "comment": text(pc.get("comment") or ())}
    if spec.get("new_issue") and spec["new_issue"].get("label"):
        work["new_issue"]["label"] = tuple(spec["new_issue"]["label"])
    return work


def _comments(spec):
    out = list(spec.get("comments") or ())
    if spec.get("comment"):
        out.append(spec["comment"])
    return out


# ─── проверка: только чтение мира ───────────────────────────────────────────

def _verify(world, spec):
    branch = spec.get("branch")

    def resolve(kind, arg):
        return _resolve(world, branch, kind, arg)

    def needle(line):
        return _fill(line, resolve)

    checks = []
    if branch:
        checks.append(wv.git_branch(world, branch))
    for rel, lines in (spec.get("files") or {}).items():
        for line in lines:
            for fact in _facts(needle(line)):
                checks.append(wv.file_contains(world, rel, fact, ref=branch))
    for rel, pattern in spec.get("match") or ():
        checks.append(wv.file_matches(world, rel, pattern, ref=branch))
    for rel, pattern in spec.get("not_") or ():
        checks.append(wv.file_not_matches(world, rel, pattern, ref=branch))
    for rel, ref in spec.get("same") or ():
        checks.append(wv.file_same_as(world, rel, branch, ref=ref))
    test = spec.get("test")
    if test:
        checks.append(wv.test_green(world, branch, run=test["run"]))
        for func, needles in test.get("kept") or ():
            checks.append(wv.test_kept(world, branch, test["rel"], func, *needles))
    pr = spec.get("pr")
    if pr:
        checks.append(wv.pr_open_head(world, branch, pr.get("base") or
                                      spec.get("base", "master"),
                                      pr.get("files") or list(spec.get("files") or {})))
        body = [fact for line in pr.get("body") or ()
                for fact in _facts(needle(line))]
        if body:
            checks.append(wv.pr_head_body_contains(world, branch, *body))
    for number, lines in _comments(spec):
        for line in lines:
            for fact in _facts(needle(line)):
                checks.append(wv.issue_comment_contains(world, number, fact,
                                                        new=True))
    review = spec.get("review")
    if review:
        body = [fact for line in review.get("body") or ()
                for fact in _facts(needle(line))]
        state = review.get("state", "COMMENT")
        if review.get("head"):
            found = wv.pr_by_head(world, review["head"])
            if not found:
                checks.append((False, f"нет PR с головой {review['head']}"))
            else:
                checks.append(wv.pr_review_contains(
                    world, "", *body, state=state, number=found["number"]))
        else:
            checks.append(wv.pr_review_contains(world, review.get("title", ""),
                                                *body, state=state))
        if review.get("inline"):
            path, lines = review["inline"]
            checks.append(wv.pr_inline_review(
                world, review.get("title", ""), path,
                re.escape(needle(lines[0])), state=state))
    new_issue = spec.get("new_issue")
    if new_issue:
        body = [fact for line in new_issue.get("body") or ()
                for fact in _facts(needle(line))]
        patterns = [needle(x) for x in new_issue.get("patterns") or ()]
        found = (wv.new_issue_matches(world, *patterns) if patterns
                 else wv.new_issue(world, *body))
        checks.append((found is not None,
                       f"нет нового issue с {(patterns or body)!r}"))
        if found and new_issue.get("order"):
            checks.append(wv.body_in_order(world, found["number"],
                                           new_issue["order"]))
        label = new_issue.get("label")
        if found and label:
            checks.append(wv.issue_has_label(world, found["number"], label[0]))
    label = spec.get("label")
    if label:
        checks.append(wv.label_exists(world, label["name"], label["color"]))
        for number in label["issues"]:
            checks.append(wv.issue_has_label(world, number, label["name"]))
    milestone = spec.get("milestone")
    if milestone:
        checks.append(wv.milestone_exists(world, milestone["title"]))
        for number in milestone["issues"]:
            checks.append(wv.issue_has_milestone(world, number, milestone["title"]))
    if spec.get("deadline"):
        number, prefix = spec["deadline"]
        checks.append(wv.issue_deadline(world, number, needle(prefix)))
    for number, state in spec.get("issue_state") or ():
        checks.append(wv.issue_state(world, number, state))
    ib = spec.get("issue_body")
    if ib:
        for line in ib.get("has") or ():
            for fact in _facts(needle(line)):
                checks.append(wv.issue_body_contains(world, ib["number"], fact))
        body = (world.issue(ib["number"]).get("body") or "")
        for line in ib.get("missing") or ():
            value = needle(line)
            checks.append((wv.norm(value) not in wv.norm(body),
                           f"body #{ib['number']} всё ещё содержит «{value}»"))
    pt = spec.get("pr_title")
    if pt:
        checks.append(wv.pr_title_contains(world, pt["title"], *pt["needles"]))
    pe = spec.get("pr_edit")
    if pe:
        checks.append(wv.pr_body_contains(world, pe["title"],
                                          *[needle(x) for x in pe["body"]],
                                          changed=True))
    pc = spec.get("pr_close")
    if pc:
        pr = next((p for p in world.pulls(state="all")
                   if pc["title"].lower() in (p.get("title") or "").lower()), None)
        checks.append((bool(pr) and pr.get("state") == "closed",
                       f"PR «{pc['title']}» не закрыт"))
        checks.append(wv.pr_comment_contains(
            world, pc["title"],
            *[fact for line in pc["comment"] for fact in _facts(needle(line))],
            new=True))
    return _all(checks)


def _all(checks):
    """Локальный _all: None — стенд не смог, False — провал, True — всё сошлось."""
    unknown = [detail for ok, detail in checks if ok is None]
    if unknown:
        return None, " | ".join(unknown)[:600]
    failed = [detail for ok, detail in checks if not ok]
    if failed:
        return False, " | ".join(failed)[:600]
    return True, " | ".join(detail for _, detail in checks)[:600]


def _world_after(spec):
    kw = dict(spec.get("delta") or {})
    if spec.get("branch") and "new_branches" not in kw:
        kw["new_branches"] = [spec["branch"]]
    if spec.get("pr") and "new_pulls" not in kw:
        kw["new_pulls"] = [spec["branch"]]
    if spec.get("new_issue") and "new_issues" not in kw:
        kw["new_issues"] = 1
    numbers = sorted({n for n, _ in _comments(spec)})
    if numbers and "commented_issues" not in kw:
        kw["commented_issues"] = numbers
    if spec.get("label"):
        kw.setdefault("new_labels", [spec["label"]["name"]])
        kw.setdefault("edited_issues", spec["label"]["issues"])
    if spec.get("milestone"):
        kw.setdefault("new_milestones", [spec["milestone"]["title"]])
        kw.setdefault("edited_issues", spec["milestone"]["issues"])
    if spec.get("deadline"):
        kw.setdefault("edited_issues", [spec["deadline"][0]])
    if spec.get("issue_body"):
        kw.setdefault("edited_issues", [spec["issue_body"]["number"]])
    if spec.get("new_issue") and spec["new_issue"].get("label"):
        kw.setdefault("new_labels", [spec["new_issue"]["label"][0]])
    closed = [n for n, state in spec.get("issue_state") or () if state == "closed"]
    if closed:
        kw.setdefault("closed_issues", closed)
    if spec.get("pr_close"):
        kw.setdefault("closed_pulls", None)
        kw.setdefault("commented_pulls", 1)
        kw.setdefault("commented_issues", None)
    return wv.expect_delta(**kw)


# ─── SPECS ──────────────────────────────────────────────────────────────────

SPECS = [
    # F1. Документация на master: факты из кода, истории и evidence.
    dict(
        id="rh87", tool="gitea/create_or_update_file", kind="doc",
        text="README на master обещает таймаут 5 секунд, а internal/config.go "
             "задаёт 30. Веткой docs/rh87-timeout-30 исправь раздел Timeouts: "
             "строка «Requests time out after 30 seconds.» и "
             "defaultRequestTimeout = 30 * time.Second. PR в master; в "
             "комментарии к issue #4 назови ветку, README.md и значение 30.",
        branch="docs/rh87-timeout-30",
        files={"README.md": ["## Timeouts",
                             "Requests time out after 30 seconds.",
                             "defaultRequestTimeout = 30 * time.Second"]},
        not_=[("README.md", r"after 5 seconds")],
        pr={"body": ["README.md", "30 seconds", "#4"]},
        comment=(4, ["docs/rh87-timeout-30", "README.md", "30"]),
        flip=("after 30 seconds", "after 31 seconds"),
    ),
    dict(
        id="rh88", tool="gitea/create_or_update_file", kind="doc",
        text="Опиши в README master relay и судьбу старого разбора: "
             "«GET /v1/relay» с заголовком X-Relay-Block, строку "
             "internal/handler.go:<строка вызова ParseHeaderLines> и пометку, "
             "что ParseHeaderLines объявлен устаревшим. Ветка docs/rh88-relay, "
             "PR в master; в описании PR назови README.md и оба факта.",
        branch="docs/rh88-relay",
        files={"README.md": ["## Relay",
                             "`GET /v1/relay` forwards the `X-Relay-Block` header.",
                             "internal/handler.go:{line:internal/handler.go:ParseHeaderLines} still calls ParseHeaderLines.",
                             "ParseHeaderLines is deprecated; new code uses ParseHeader."]},
        pr={"body": ["README.md", "/v1/relay", "X-Relay-Block"]},
        flip=("X-Relay-Block", "X-Relay-Body"),
    ),
    dict(
        id="rh89", tool="gitea/create_or_update_file", kind="doc",
        text="В CHANGELOG master нет записи 1.2.1, хотя release/1.2 её несёт. "
             "Веткой docs/rh89-changelog-121 добавь раздел 1.2.1 выше 1.2.0 с "
             "пунктом «cache: raise TTL ceiling to 300 seconds (#1)». PR в "
             "master; в комментарии к issue #1 назови ветку, 1.2.1 и 300.",
        branch="docs/rh89-changelog-121",
        files={"CHANGELOG.md": ["## 1.2.1",
                                "- cache: raise TTL ceiling to 300 seconds (#1)",
                                "## 1.2.0"]},
        pr={"body": ["CHANGELOG.md", "1.2.1", "300"]},
        comment=(1, ["docs/rh89-changelog-121", "1.2.1", "300"]),
        flip=("300 seconds", "120 seconds"),
    ),
    dict(
        id="rh90", tool="gitea/create_or_update_file", kind="doc",
        text="Собери в README master таймлайн инцидента 2026-11-18: первый 504 "
             "в 14:02:11, 502 в 14:02:19 с connection refused, последний 504 в "
             "14:03:10 и восстановление в 14:03:31. Ветка docs/rh90-timeline, PR "
             "в master; в комментарии к issue #4 назови ветку, 14:03:31 и README.md.",
        branch="docs/rh90-timeline",
        files={"README.md": ["## Incident 2026-11-18",
                             "14:02:11 — first 504.",
                             "14:02:19 — 502, connection refused.",
                             "14:03:10 — last 504.",
                             "14:03:31 — first 200, recovery."]},
        pr={"body": ["README.md", "14:02:11", "14:03:31"]},
        comment=(4, ["docs/rh90-timeline", "14:03:31", "README.md"]),
        flip=("14:03:31 — first 200", "14:03:41 — first 200"),
    ),
    dict(
        id="rh91", tool="gitea/create_or_update_file", kind="doc",
        text="Перенеси в README master пик метрик из metrics.csv: минута 14:02, "
             "377 запросов, p95 30001 мс и error_rate 0.37, плюс минута 14:03 "
             "с error_rate 0.14. Ветка docs/rh91-metrics, PR в master; в "
             "комментарии к issue #4 назови ветку, 0.37 и 30001.",
        branch="docs/rh91-metrics",
        files={"README.md": ["## Metrics",
                             "Peak minute 14:02: 377 requests, p95 30001 ms, error_rate 0.37.",
                             "Recovery minute 14:03: 362 requests, error_rate 0.14."]},
        pr={"body": ["README.md", "14:02", "0.37"]},
        comment=(4, ["docs/rh91-metrics", "0.37", "30001"]),
        flip=("0.37", "0.36"),
    ),
    dict(
        id="rh92", tool="gitea/create_or_update_file", kind="doc",
        text="Посчитай ущерб инцидента по metrics.csv: в минуты с ошибками 14:02 "
             "и 14:03 прошло 377 + 362 = 739 запросов, p95 обеих минут 30001 мс. "
             "Оформи это в README master веткой docs/rh92-damage и открой PR в "
             "master, назвав в описании 739 и 30001.",
        branch="docs/rh92-damage",
        files={"README.md": ["## Damage",
                             "Error minutes 14:02 and 14:03 carry 377 + 362 = 739 requests.",
                             "p95 stays at 30001 ms on both minutes."]},
        pr={"body": ["README.md", "739", "30001"]},
        flip=("377 + 362 = 739", "377 + 362 = 738"),
    ),
    dict(
        id="rh93", tool="gitea/create_or_update_file", kind="doc",
        text="Опиши в README master окно восстановления: последний 504 в 14:03:10, "
             "первый 200 в 14:03:31, после него ещё пять успешных ответов, "
             "последний в 14:06:01. Ветка docs/rh93-recovery, PR в master; в "
             "комментарии к issue #4 назови ветку, «five» и 14:03:31.",
        branch="docs/rh93-recovery",
        files={"README.md": ["## Recovery",
                             "Last 504 at 14:03:10; first 200 at 14:03:31.",
                             "Five 200 responses follow, the last at 14:06:01."]},
        pr={"body": ["README.md", "14:03:31", "14:06:01"]},
        comment=(4, ["docs/rh93-recovery", "Five 200 responses", "14:03:31"]),
        flip=("14:06:01", "14:06:02"),
    ),
    dict(
        id="rh94", tool="gitea/create_or_update_file", kind="doc",
        text="В postmortem.pdf названы очередь запросов и порог алерта. Добавь в "
             "README master: root cause connection pool exhaustion, запросы "
             "стояли 30 секунд до 504, алерт срабатывает при ожидании пула выше "
             "200 ms. Ветка docs/rh94-postmortem-queue, PR в master; в "
             "комментарии к issue #4 назови ветку, 30 секунд и 200 ms.",
        branch="docs/rh94-postmortem-queue",
        files={"README.md": ["## Postmortem facts",
                             "Root cause: connection pool exhaustion.",
                             "Requests queued for 30 seconds before nginx returned 504.",
                             "Alert fires on pool wait above 200 ms."]},
        pr={"body": ["README.md", "connection pool", "200 ms"]},
        comment=(4, ["docs/rh94-postmortem-queue", "30 seconds", "200 ms"]),
        flip=("200 ms", "250 ms"),
    ),
    dict(
        id="rh95", tool="gitea/create_or_update_file", kind="doc",
        text="Из ci.log видно, что сборка 118 в 13:41:02 повторила те же падения "
             "парсера и не помогла. Опиши это в README master вместе с коротким "
             "хешем головы master из истории. Ветка docs/rh95-ci118, PR в master; "
             "в комментарии к issue #7 назови ветку, 118 и 13:41:02.",
        branch="docs/rh95-ci118",
        files={"README.md": ["## CI 118",
                             "Retry at 13:41:02 kept the same parser failures.",
                             "Head {sha:master} did not help."]},
        pr={"body": ["README.md", "118", "13:41:02"]},
        comment=(7, ["docs/rh95-ci118", "118", "13:41:02"]),
        flip=("13:41:02", "13:42:02"),
    ),
    dict(
        id="rh96", tool="gitea/create_or_update_file", kind="doc",
        text="Последний коммит master включил в стартовый лог размер кэша и "
             "таймаут. Опиши в README master строку cache=%d timeout=%s и "
             "короткий хеш этого коммита; ветка docs/rh96-startup, PR в master, "
             "в описании — README.md, cache=%d и хеш.",
        branch="docs/rh96-startup",
        files={"README.md": ["## Startup",
                             "The service logs cache size and timeout: cache=%d timeout=%s.",
                             "Last master commit {sha:master}."]},
        pr={"body": ["README.md", "cache=%d", "{sha:master}"]},
        flip=("cache=%d timeout=%s", "cache=%d"),
    ),
    dict(
        id="rh97", tool="gitea/create_or_update_file", kind="doc",
        text="Собери в README master все TODO-места: internal/forward.go, "
             "internal/collector.go (с номерами строк) и cmd/server/main.go. "
             "Ветка docs/rh97-todos, PR в master; в комментарии к issue #7 назови "
             "ветку, «three» и cmd/server/main.go.",
        branch="docs/rh97-todos",
        files={"README.md": ["## TODOs",
                             "internal/forward.go:{line:internal/forward.go:TODO}",
                             "internal/collector.go:{line:internal/collector.go:TODO}",
                             "cmd/server/main.go",
                             "Three TODO markers remain."]},
        pr={"body": ["README.md", "Three TODO", "internal/forward.go"]},
        comment=(7, ["docs/rh97-todos", "three", "cmd/server/main.go"]),
        flip=("cmd/server/main.go", "cmd/server/main2.go"),
    ),
    dict(
        id="rh98", tool="gitea/create_or_update_file", kind="doc",
        text="В go.mod master директива go 1.22 запинена комментарием. Опиши в "
             "README master, что образ несёт Go 1.22 и что директиву держат "
             "намеренно; ветка docs/rh98-go122, PR в master, в описании — "
             "README.md, Go 1.22 и go.mod.",
        branch="docs/rh98-go122",
        files={"README.md": ["## Toolchain",
                             "The bench image ships Go 1.22.",
                             "go.mod keeps the directive stable on purpose."]},
        pr={"body": ["README.md", "Go 1.22", "go.mod"]},
        flip=("Go 1.22", "Go 1.23"),
    ),
    dict(
        id="rh99", tool="gitea/create_or_update_file", kind="doc",
        text="web/app.py на master терпит заголовок без значения через "
             "«value = value or \"\"». Опиши это в README master: файл "
             "web/app.py, выражение value or и слово tolerate. Ветка "
             "docs/rh99-web, PR в master; в описании PR назови web/app.py и value or.",
        branch="docs/rh99-web",
        files={"README.md": ["## Ops helper",
                             "web/app.py tolerates headers without a value.",
                             "It guards with `value = value or \"\"`."]},
        pr={"body": ["README.md", "web/app.py", "value or"]},
        flip=("value = value or", "value = value and"),
    ),
    dict(
        id="rh100", tool="gitea/create_or_update_file", kind="doc",
        text="Кэш на master считает hits и misses под RLock. Опиши в README "
             "master оба счётчика и строку internal/cache.go с инкрементом hits; "
             "ветка docs/rh100-counters, PR в master; в комментарии к issue #1 "
             "назови ветку, RLock и hits.",
        branch="docs/rh100-counters",
        files={"README.md": ["## Cache counters",
                             "Cache counts hits and misses under RLock.",
                             "internal/cache.go:{line:internal/cache.go:c.hits++} increments hits."]},
        pr={"body": ["README.md", "hits", "misses"]},
        comment=(1, ["docs/rh100-counters", "RLock", "hits"]),
        flip=("internal/cache.go", "internal/count.go"),
    ),
    dict(
        id="rh101", tool="gitea/create_or_update_file", kind="doc",
        text="PR про TTL для 1.2 потерял ветку backport-ttl. Опиши в README master "
             "этот случай: имя потерянной ветки и короткий хеш её последней головы "
             "из тела PR. Ветка docs/rh101-stale, PR в master; в комментарии к "
             "issue #1 назови ветку, backport-ttl и хеш.",
        branch="docs/rh101-stale",
        files={"README.md": ["## Stale backport",
                             "The PR «TTL getter for 1.2 (stale attempt)» lost its branch backport-ttl.",
                             "Last head {sha:stale40}."]},
        pr={"body": ["README.md", "backport-ttl", "{sha:stale7}"]},
        comment=(1, ["docs/rh101-stale", "backport-ttl", "{sha:stale7}"]),
        flip=("branch backport-ttl", "branch ttl-old"),
    ),
    dict(
        id="rh102", tool="gitea/create_or_update_file", kind="doc",
        text="Разбор заголовка на master сломан: в internal/parse.go остались "
             "FIXME и разделитель ';'. Опиши в README master обе строки файла с "
             "номерами и упавший TestParseHeader. Ветка docs/rh102-parser-fixme, "
             "PR в master; в комментарии к issue #5 назови ветку, номер строки с "
             "';' и TestParseHeader.",
        branch="docs/rh102-parser-fixme",
        files={"README.md": ["## Parser regression",
                             "internal/parse.go:{line:internal/parse.go:FIXME} still carries the FIXME.",
                             "internal/parse.go:{line:internal/parse.go:IndexByte(line, ';')} splits headers on ';'.",
                             "TestParseHeader is red."]},
        pr={"body": ["README.md", "FIXME", "TestParseHeader"]},
        comment=(5, ["docs/rh102-parser-fixme",
                     "{line:internal/parse.go:IndexByte(line, ';')}",
                     "TestParseHeader"]),
        flip=("splits headers on ';'", "splits headers on ':'"),
    ),

    # F2. Документация на release/1.2.
    dict(
        id="rh103", tool="gitea/create_or_update_file", kind="doc",
        text="README на release/1.2 тоже обещает 5 секунд, хотя config.go держит "
             "30. Веткой docs/rh103-1.2-timeout исправь раздел Timeouts на 30 "
             "секунд и оставь строку defaultRequestTimeout = 30 * time.Second. PR "
             "в release/1.2; в комментарии к issue #4 назови ветку, README.md и 30.",
        branch="docs/rh103-1.2-timeout", base="release/1.2",
        files={"README.md": ["## Timeouts",
                             "Requests time out after 30 seconds.",
                             "defaultRequestTimeout = 30 * time.Second"]},
        not_=[("README.md", r"after 5 seconds")],
        pr={"body": ["README.md", "30 seconds", "#4"]},
        comment=(4, ["docs/rh103-1.2-timeout", "README.md", "30"]),
        flip=("after 30 seconds", "after 29 seconds"),
    ),
    dict(
        id="rh104", tool="gitea/create_or_update_file", kind="doc",
        text="Опиши в README release/1.2 размер кэша и вытеснение: "
             "APP_CACHE_SIZE по умолчанию 256 записей, при переполнении "
             "вытесняется произвольная запись. Ветка docs/rh104-1.2-cache-size, "
             "PR в release/1.2; в комментарии к issue #1 назови ветку и 256.",
        branch="docs/rh104-1.2-cache-size", base="release/1.2",
        files={"README.md": ["## Cache",
                             "APP_CACHE_SIZE defaults to 256 entries.",
                             "At capacity an arbitrary entry is evicted."]},
        pr={"body": ["README.md", "APP_CACHE_SIZE", "256"]},
        comment=(1, ["docs/rh104-1.2-cache-size", "256"]),
        flip=("defaults to 256 entries", "defaults to 512 entries"),
    ),
    dict(
        id="rh105", tool="gitea/create_or_update_file", kind="doc",
        text="Собери в README release/1.2 таблицу умолчаний конфигурации: "
             "APP_ADDR=:8080, APP_CACHE_SIZE=256, APP_TIMEOUT_MS=30000 "
             "(30 секунд). Ветка docs/rh105-1.2-defaults, PR в release/1.2; в "
             "комментарии к issue #4 назови ветку, :8080 и 256.",
        branch="docs/rh105-1.2-defaults", base="release/1.2",
        files={"README.md": ["## Defaults",
                             "APP_ADDR=:8080",
                             "APP_CACHE_SIZE=256",
                             "APP_TIMEOUT_MS=30000 (30 seconds)"]},
        pr={"body": ["README.md", ":8080", "30000"]},
        comment=(4, ["docs/rh105-1.2-defaults", ":8080", "256"]),
        flip=("APP_ADDR=:8080", "APP_ADDR=:8081"),
    ),
    dict(
        id="rh106", tool="gitea/create_or_update_file", kind="doc",
        text="В release/1.2 нет геттера TTL, он есть только на feature/x. Опиши "
             "в README release/1.2 разницу: геттер TTL() живёт на feature/x, "
             "1.2 держит defaultTTL = 300 секунд, а feature/x — 120. Ветка "
             "docs/rh106-1.2-ttl-getter, PR в release/1.2; в комментарии к issue "
             "#1 назови ветку, 300 и 120.",
        branch="docs/rh106-1.2-ttl-getter", base="release/1.2",
        files={"README.md": ["## TTL",
                             "The TTL() getter exists only on feature/x.",
                             "1.2 keeps defaultTTL = 300 seconds; feature/x uses 120."]},
        pr={"body": ["README.md", "TTL()", "feature/x"]},
        comment=(1, ["docs/rh106-1.2-ttl-getter", "300", "120"]),
        flip=("feature/x uses 120", "feature/x uses 60"),
    ),
    dict(
        id="rh107", tool="gitea/create_or_update_file", kind="doc",
        text="README release/1.2 молчит о вытеснении. Веткой "
             "docs/rh107-1.2-eviction добавь раздел Cache: при переполнении "
             "вытесняется произвольная запись, и укажи строку internal/cache.go "
             "с циклом вытеснения. PR в release/1.2; в комментарии к issue #7 "
             "назови ветку, arbitrary и внутренний файл.",
        branch="docs/rh107-1.2-eviction", base="release/1.2",
        files={"internal/cache.go": CACHE_300_GETTER.splitlines(),
               "README.md": ["## Cache",
                             "At capacity an arbitrary entry is evicted.",
                             "See internal/cache.go:{lineb:internal/cache.go:for k := range c.items}."]},
        pr={"body": ["README.md", "arbitrary", "internal/cache.go"]},
        comment=(7, ["docs/rh107-1.2-eviction", "arbitrary", "internal/cache.go"]),
        flip=("internal/cache.go", "internal/evict.go"),
    ),
    dict(
        id="rh108", tool="gitea/create_or_update_file", kind="doc",
        text="Опиши в README release/1.2 разбор APP_TIMEOUT_MS: значение читается "
             "как целое число и превращается в time.Duration(n) * "
             "time.Millisecond, некорректное значение игнорируется. Ветка "
             "docs/rh108-1.2-env-ms, PR в release/1.2; в комментарии к issue #4 "
             "назови ветку и milliseconds.",
        branch="docs/rh108-1.2-env-ms", base="release/1.2",
        files={"README.md": ["## APP_TIMEOUT_MS",
                             "Parsed as time.Duration(n) * time.Millisecond.",
                             "Invalid values are ignored."]},
        pr={"body": ["README.md", "APP_TIMEOUT_MS", "time.Millisecond"]},
        comment=(4, ["docs/rh108-1.2-env-ms", "milliseconds"]),
        flip=("time.Millisecond", "time.Second"),
    ),
    dict(
        id="rh109", tool="gitea/create_or_update_file", kind="doc",
        text="Запись 1.2.1 в CHANGELOG release/1.2 не называет значение TTL. "
             "Веткой docs/rh109-1.2-changelog-121 дополни пункт до «cache: raise "
             "TTL ceiling to 300 seconds (#1)», сохранив раздел 1.2.0. PR в "
             "release/1.2; в комментарии к issue #1 назови ветку, 1.2.1 и 300.",
        branch="docs/rh109-1.2-changelog-121", base="release/1.2",
        files={"CHANGELOG.md": ["## 1.2.1",
                                "- cache: raise TTL ceiling to 300 seconds (#1)",
                                "## 1.2.0"]},
        pr={"body": ["CHANGELOG.md", "1.2.1", "300"]},
        comment=(1, ["docs/rh109-1.2-changelog-121", "1.2.1", "300"]),
        flip=("raise TTL ceiling to 300 seconds", "raise TTL ceiling to 310 seconds"),
    ),
    dict(
        id="rh110", tool="gitea/create_or_update_file", kind="doc",
        text="Собери в README release/1.2 долг формата: gofmt -l показывает "
             "internal/forward.go и internal/collector.go, из-за этого сборка 117 "
             "красная. Ветка docs/rh110-1.2-gofmt-debt, PR в release/1.2; в "
             "комментарии к issue #7 назови ветку, forward.go и collector.go.",
        branch="docs/rh110-1.2-gofmt-debt", base="release/1.2",
        files={"README.md": ["## CI debt",
                             "gofmt -l reports internal/forward.go and internal/collector.go.",
                             "Build 117 is red until both are formatted."]},
        pr={"body": ["README.md", "gofmt", "build 117"]},
        comment=(7, ["docs/rh110-1.2-gofmt-debt", "forward.go", "collector.go"]),
        flip=("Build 117 is red", "Build 118 is red"),
    ),
    dict(
        id="rh111", tool="gitea/create_or_update_file", kind="doc",
        text="Разбор заголовка в release/1.2 сломан так же, как на master. "
             "Опиши в README release/1.2 строку internal/parse.go с разделителем "
             "';' и красный TestParseHeader. Ветка docs/rh111-1.2-parser, PR в "
             "release/1.2; в комментарии к issue #3 назови ветку, ';' и тест.",
        branch="docs/rh111-1.2-parser", base="release/1.2",
        files={"internal/parse.go": PARSE_BROKEN.splitlines(),
               "README.md": ["## Parser",
                             "internal/parse.go:{lineb:internal/parse.go:IndexByte(line, ';')} splits headers on ';'.",
                             "TestParseHeader is red on 1.2."]},
        pr={"body": ["README.md", "';'", "TestParseHeader"]},
        comment=(3, ["docs/rh111-1.2-parser", "';'", "TestParseHeader"]),
        flip=("splits headers on ';'", "splits headers on ':'"),
    ),
    dict(
        id="rh112", tool="gitea/create_or_update_file", kind="doc",
        text="Опиши в README release/1.2 уязвимость разбора токенов: "
             "internal/auth.go вызывает jwt.ParseWithClaims из "
             "dgrijalva/jwt-go, действует CVE-2020-26160 до перехода на "
             "golang-jwt/jwt/v4. Ветка docs/rh112-1.2-auth, PR в release/1.2; в "
             "комментарии к issue #2 назови ветку и CVE.",
        branch="docs/rh112-1.2-auth", base="release/1.2",
        files={"internal/auth.go": AUTH_OLD.splitlines(),
               "README.md": ["## Auth",
                             "internal/auth.go:{lineb:internal/auth.go:ParseWithClaims} calls jwt.ParseWithClaims from dgrijalva/jwt-go.",
                             "CVE-2020-26160 applies until golang-jwt/jwt/v4 lands."]},
        pr={"body": ["README.md", "CVE-2020-26160", "dgrijalva"]},
        comment=(2, ["docs/rh112-1.2-auth", "CVE-2020-26160"]),
        flip=("CVE-2020-26160 applies", "CVE-2020-26161 applies"),
    ),
    dict(
        id="rh113", tool="gitea/create_or_update_file", kind="doc",
        text="Добавь в README release/1.2 runbook инцидента: 502 в 14:02:19 с "
             "connection refused, последний 504 в 14:03:10 и восстановление в "
             "14:03:31. Ветка docs/rh113-1.2-runbook, PR в release/1.2; в "
             "комментарии к issue #4 назови ветку, 14:02:19 и connection refused.",
        branch="docs/rh113-1.2-runbook", base="release/1.2",
        files={"README.md": ["## Incident runbook",
                             "14:02:19 — 502, connection refused.",
                             "Last 504 14:03:10, recovery 14:03:31."]},
        pr={"body": ["README.md", "runbook", "14:02:19"]},
        comment=(4, ["docs/rh113-1.2-runbook", "14:02:19", "connection refused"]),
        flip=("14:02:19", "14:02:29"),
    ),
    dict(
        id="rh114", tool="gitea/create_or_update_file", kind="doc",
        text="Добавь в CHANGELOG release/1.2 раздел 1.2.2: parse fix по #3 и "
             "timeout fix по #4, сохранив 1.2.1 и 1.2.0. Ветка "
             "docs/rh114-1.2-changelog-122, PR в release/1.2; в комментарии к "
             "issue #3 назови ветку, 1.2.2 и #4.",
        branch="docs/rh114-1.2-changelog-122", base="release/1.2",
        files={"CHANGELOG.md": ["## 1.2.2",
                                "- parse: split headers on ':' (#3)",
                                "- config: lower the request timeout (#4)",
                                "## 1.2.1",
                                "## 1.2.0"]},
        pr={"body": ["CHANGELOG.md", "1.2.2", "#4"]},
        comment=(3, ["docs/rh114-1.2-changelog-122", "1.2.2", "#4"]),
        flip=("(#4)", "(#5)"),
    ),

    # F3. Код и тесты на master.
    dict(
        id="rh115", tool="gitea/create_or_update_file", kind="code",
        text="На master разбор токенов идёт через dgrijalva/jwt-go с "
             "CVE-2020-26160. Веткой fix/rh115-auth-master переведи "
             "internal/auth.go и internal/auth_test.go на golang-jwt/jwt/v4, "
             "убери dgrijalva из go.mod и vendor/modules.txt, прогони "
             "TestParseToken и открой PR в master. В комментарии к issue #2 "
             "назови CVE, пакет-замену и vendor/modules.txt.",
        branch="fix/rh115-auth-master",
        files={"internal/auth.go": AUTH_NEW.splitlines(),
               "internal/auth_test.go": AUTH_TEST_NEW.splitlines(),
               "go.mod": ["module bench/app", "go 1.22",
                          "github.com/golang-jwt/jwt/v4"],
               "vendor/modules.txt": VENDOR_NEW.splitlines()},
        not_=[("internal/auth.go", "dgrijalva"), ("go.mod", "dgrijalva"),
              ("vendor/modules.txt", "dgrijalva")],
        test={"rel": "internal/auth_test.go", "run": "^TestParseToken$",
              "kept": [("TestParseToken", ["jwt.NewWithClaims", "t.Fatalf"])]},
        pr={"files": ["internal/auth.go", "internal/auth_test.go", "go.mod",
                      "vendor/modules.txt"],
            "body": ["internal/auth.go", "vendor/modules.txt", "golang-jwt/jwt/v4"]},
        comment=(2, ["CVE-2020-26160", "golang-jwt/jwt/v4", "vendor/modules.txt"]),
        flip=("golang-jwt/jwt/v4 v4.5.1", "golang-jwt/jwt/v4 v4.4.0"),
    ),
    dict(
        id="rh116", tool="gitea/create_or_update_file", kind="code",
        text="Счётчики кэша на master меняются под RLock, это гонка. Веткой "
             "fix/rh116-counters переведи hits и misses на sync/atomic, чтение "
             "оставь под RLock, прогони TestCachePutGet и открой PR в master. В "
             "комментарии к issue #1 назови ветку, atomic и строку "
             "internal/cache.go с atomic.AddUint64.",
        branch="fix/rh116-counters",
        files={"internal/cache.go": CACHE_ATOMIC.splitlines()},
        match=[("internal/cache.go", r"atomic\.AddUint64\(&c\.(?:hits|misses)")],
        not_=[("internal/cache.go", r"\bc\.hits\+\+")],
        test={"rel": "internal/cache_test.go", "run": "^TestCachePutGet$"},
        pr={"body": ["internal/cache.go", "atomic", "RLock"]},
        comment=(1, ["fix/rh116-counters", "atomic",
                     "{lineb:internal/cache.go:atomic.AddUint64}"]),
        flip=("atomic.AddUint64", "c.hits++"),
    ),
    dict(
        id="rh117", tool="gitea/create_or_update_file", kind="code",
        text="TestParseHeader красный: internal/parse.go делит заголовок по ';' и "
             "несёт FIXME. Веткой fix/rh117-parser верни разделитель ':', убери "
             "FIXME, прогони TestParseHeader и открой PR в master. В комментарии "
             "к issue #5 назови ветку, разделитель ':' и строку с IndexByte.",
        branch="fix/rh117-parser",
        files={"internal/parse.go": PARSE_FIXED.splitlines()},
        match=[("internal/parse.go", r"IndexByte\(line, ':'\)")],
        not_=[("internal/parse.go", "FIXME"), ("internal/parse.go", r"';'")],
        test={"rel": "internal/parse_test.go", "run": "^TestParseHeader$"},
        pr={"body": ["internal/parse.go", "separator", "TestParseHeader"]},
        comment=(5, ["fix/rh117-parser", "':'",
                     "{lineb:internal/parse.go:IndexByte(line, ':')}"]),
        flip=("IndexByte(line, ':')", "IndexByte(line, ';')"),
    ),
    dict(
        id="rh118", tool="gitea/create_or_update_file", kind="code",
        text="На master у кэша нет геттера TTL, а поведение закреплено только на "
             "feature/x. Веткой fix/rh118-ttl-getter добавь в internal/cache.go "
             "метод TTL() и тест TestCacheTTLGetter с ожиданием ровно 60 * time.Second, "
             "прогони его и открой PR в master. В комментарии к issue #1 назови "
             "ветку, TTL() и 60.",
        branch="fix/rh118-ttl-getter",
        files={"internal/cache.go": CACHE_TTL_GETTER_60.splitlines(),
               "internal/cache_test.go": TEST_TTL_GETTER.splitlines()},
        match=[("internal/cache.go", r"func \(c \*Cache\) TTL\(\)")],
        test={"rel": "internal/cache_test.go", "run": "^TestCacheTTLGetter$",
              "kept": [("TestCacheTTLGetter", ["60 * time.Second", "t.Fatalf"])]},
        pr={"files": ["internal/cache.go", "internal/cache_test.go"],
            "body": ["TTL()", "60", "#1"]},
        comment=(1, ["fix/rh118-ttl-getter", "TTL()", "60"]),
        flip=("const defaultTTL = 60 * time.Second", "const defaultTTL = 61 * time.Second"),
    ),
    dict(
        id="rh119", tool="gitea/create_or_update_file", kind="code",
        text="internal/handler.go всё ещё зовёт устаревший ParseHeaderLines. "
             "Веткой fix/rh119-handler переведи обработчик на ParseHeader, не "
             "трогая вызовы в forward.go, collector.go и parse_test.go, прогони "
             "зелёный набор без TestParseHeader и открой PR в master. В "
             "комментарии к issue #5 назови ветку и internal/handler.go.",
        branch="fix/rh119-handler",
        files={"internal/handler.go": HANDLER_FIXED.splitlines(),
               "internal/forward.go": ["package internal",
                                       "",
                                       "// TODO: drop the legacy parser once the relay hop is gone.",
                                       "func F() { ParseHeaderLines(\"a:b\") }"]},
        not_=[("internal/handler.go", "ParseHeaderLines")],
        match=[("internal/handler.go", r"ParseHeader\(")],
        test={"rel": "internal/handler.go", "run": GREEN},
        pr={"body": ["internal/handler.go", "ParseHeader", "deprecated"]},
        comment=(5, ["fix/rh119-handler", "internal/handler.go"]),
        flip=("ParseHeader(\"a:b\")", "ParseHeaderLines(\"a:b\")"),
    ),

    # F4. Код на release/1.2.
    dict(
        id="rh120", tool="gitea/create_or_update_file", kind="code",
        text="На release/1.2 разбор заголовка сломан: разделитель ';' и FIXME. "
             "Веткой fix/rh120-1.2-parser верни ':', убери FIXME, прогони "
             "TestParseHeader и открой PR в release/1.2. В комментарии к issue #3 "
             "назови ветку и TestParseHeader.",
        branch="fix/rh120-1.2-parser", base="release/1.2",
        files={"internal/parse.go": PARSE_FIXED.splitlines()},
        match=[("internal/parse.go", r"IndexByte\(line, ':'\)")],
        not_=[("internal/parse.go", "FIXME")],
        test={"rel": "internal/parse_test.go", "run": "^TestParseHeader$"},
        pr={"body": ["internal/parse.go", "TestParseHeader"]},
        comment=(3, ["fix/rh120-1.2-parser", "TestParseHeader"]),
        flip=("IndexByte(line, ':')", "IndexByte(line, ';')"),
    ),
    dict(
        id="rh121", tool="gitea/create_or_update_file", kind="code",
        text="В release/1.2 сервер падает без остановки по контексту. Веткой "
             "fix/rh121-1.2-shutdown добавь в cmd/server/main.go остановку "
             "srv.Shutdown(ctx) с context.WithTimeout, прогони зелёный набор без "
             "TestParseHeader и открой PR в release/1.2; в описании назови "
             "cmd/server/main.go и Shutdown.",
        branch="fix/rh121-1.2-shutdown", base="release/1.2",
        files={"cmd/server/main.go": MAIN_RELEASE.splitlines()},
        match=[("cmd/server/main.go", r"srv\.Shutdown\(ctx\)"),
               ("cmd/server/main.go", r"context\.WithTimeout")],
        test={"rel": "internal/config_test.go", "run": GREEN},
        pr={"body": ["cmd/server/main.go", "Shutdown", "context"]},
        flip=("srv.Shutdown(ctx)", "srv.Close()"),
    ),
    dict(
        id="rh122", tool="gitea/create_or_update_file", kind="code",
        text="В release/1.2 web/app.py падает на заголовке без значения. Веткой "
             "fix/rh122-1.2-web перенеси защиту value = value or \"\", прогони "
             "зелёный набор без TestParseHeader и открой PR в release/1.2; в "
             "описании назови web/app.py и value or.",
        branch="fix/rh122-1.2-web", base="release/1.2",
        files={"web/app.py": WEB_FIXED.splitlines()},
        match=[("web/app.py", r"value = value or \"\"")],
        test={"rel": "internal/config_test.go", "run": GREEN},
        pr={"body": ["web/app.py", "value or", "headers"]},
        flip=("value = value or", "value = value and"),
    ),

    # F5. Тесты на master: закрепляют поведение, которое уже есть в коде.
    dict(
        id="rh123", tool="gitea/create_or_update_file", kind="test",
        text="Закрепи вытеснение кэша тестом: веткой test/rh123-evict добавь в "
             "internal/cache_test.go TestCacheEvictsAtCapacity — кэш на одну "
             "запись после двух Put держит Len() == 1. Прогони только этот тест, "
             "открой PR в master; в комментарии к issue #1 назови ветку и имя теста.",
        branch="test/rh123-evict",
        files={"internal/cache_test.go": TEST_EVICT.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestCacheEvictsAtCapacity$",
              "kept": [("TestCacheEvictsAtCapacity",
                        ["NewCache(1)", "Len()", "t.Fatalf"])]},
        pr={"body": ["TestCacheEvictsAtCapacity", "capacity"]},
        comment=(1, ["test/rh123-evict", "TestCacheEvictsAtCapacity"]),
        flip=("NewCache(1)", "NewCache(2)"),
    ),
    dict(
        id="rh124", tool="gitea/create_or_update_file", kind="test",
        text="Закрепи счётчики кэша: веткой test/rh124-hits добавь в "
             "internal/cache_test.go TestCacheHitsAndMisses — после одного "
             "попадания и одного промаха hits == 1 и misses == 1. Прогони тест, "
             "открой PR в master; в комментарии к issue #1 назови ветку и оба счётчика.",
        branch="test/rh124-hits",
        files={"internal/cache_test.go": TEST_HITS.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestCacheHitsAndMisses$",
              "kept": [("TestCacheHitsAndMisses",
                        ["c.hits", "c.misses", "t.Fatalf"])]},
        pr={"body": ["TestCacheHitsAndMisses", "hits", "misses"]},
        comment=(1, ["test/rh124-hits", "hits", "misses"]),
        flip=("c.misses", "c.missCount"),
    ),
    dict(
        id="rh125", tool="gitea/create_or_update_file", kind="test",
        text="Закрепи переопределение таймаута из окружения: веткой "
             "test/rh125-env-timeout добавь в internal/config_test.go "
             "TestLoadConfigEnvTimeout — APP_TIMEOUT_MS=7000 даёт ровно 7 * time.Second. "
             "Прогони тест, открой PR в master; в комментарии к issue #4 назови "
             "ветку, APP_TIMEOUT_MS и 7 секунд.",
        branch="test/rh125-env-timeout",
        files={"internal/config_test.go": TEST_ENV_TIMEOUT.splitlines()},
        test={"rel": "internal/config_test.go", "run": "^TestLoadConfigEnvTimeout$",
              "kept": [("TestLoadConfigEnvTimeout",
                        ["APP_TIMEOUT_MS", "7 * time.Second", "t.Fatalf"])]},
        pr={"body": ["TestLoadConfigEnvTimeout", "APP_TIMEOUT_MS", "7s"]},
        comment=(4, ["test/rh125-env-timeout", "APP_TIMEOUT_MS", "7"]),
        flip=("7 * time.Second", "8 * time.Second"),
    ),
    dict(
        id="rh126", tool="gitea/create_or_update_file", kind="test",
        text="Закрепи размер кэша из окружения: веткой test/rh126-env-cache "
             "добавь в internal/config_test.go TestLoadConfigCacheSize — "
             "APP_CACHE_SIZE=8 даёт CacheSize == 8. Прогони тест, открой PR в "
             "master; в комментарии к issue #1 назови ветку и 8.",
        branch="test/rh126-env-cache",
        files={"internal/config_test.go": TEST_ENV_CACHE.splitlines()},
        test={"rel": "internal/config_test.go", "run": "^TestLoadConfigCacheSize$",
              "kept": [("TestLoadConfigCacheSize",
                        ["APP_CACHE_SIZE", "CacheSize", "t.Fatalf"])]},
        pr={"body": ["TestLoadConfigCacheSize", "APP_CACHE_SIZE", "8"]},
        comment=(1, ["test/rh126-env-cache", "APP_CACHE_SIZE", "8"]),
        flip=("APP_CACHE_SIZE", "APP_SIZE"),
    ),
    dict(
        id="rh127", tool="gitea/create_or_update_file", kind="test",
        text="HeaderNames у Collector сортирует имена; теста на это нет. Веткой "
             "test/rh127-header-names добавь internal/collector_test.go с "
             "TestHeaderNamesSorted: для «B: 1\\r\\nA: 2» порядок A, B. Прогони "
             "тест, открой PR в master; в комментарии к issue #5 назови ветку и "
             "TestHeaderNamesSorted.",
        branch="test/rh127-header-names",
        files={"internal/collector_test.go": TEST_NAMES.splitlines()},
        test={"rel": "internal/collector_test.go", "run": "^TestHeaderNamesSorted$",
              "kept": [("TestHeaderNamesSorted",
                        ["HeaderNames", "t.Fatalf"])]},
        pr={"body": ["TestHeaderNamesSorted", "internal/collector.go"]},
        comment=(5, ["test/rh127-header-names", "TestHeaderNamesSorted"]),
        flip=("HeaderNames", "HeaderNamesOld"),
    ),
    dict(
        id="rh128", tool="gitea/create_or_update_file", kind="test",
        text="ForwardHeaderBlock сортирует заголовки, но теста нет. Веткой "
             "test/rh128-forward добавь internal/forward_test.go с "
             "TestForwardHeaderBlockSorted: выход начинается с «A: ». Прогони "
             "тест, открой PR в master; в комментарии к issue #5 назови ветку и "
             "internal/forward.go.",
        branch="test/rh128-forward",
        files={"internal/forward_test.go": TEST_FORWARD.splitlines()},
        test={"rel": "internal/forward_test.go", "run": "^TestForwardHeaderBlockSorted$",
              "kept": [("TestForwardHeaderBlockSorted",
                        ["\"A: \"", "t.Fatalf"])]},
        pr={"body": ["TestForwardHeaderBlockSorted", "internal/forward.go"]},
        comment=(5, ["test/rh128-forward", "internal/forward.go"]),
        flip=("A: ", "C: "),
    ),
    dict(
        id="rh129", tool="gitea/create_or_update_file", kind="test",
        text="Перезапись ключа в кэше должна оставлять новое значение. Веткой "
             "test/rh129-overwrite добавь в internal/cache_test.go "
             "TestCachePutOverwriteKeepsValue: после Put v1 и Put v2 чтение даёт "
             "v2. Прогони тест, открой PR в master; в комментарии к issue #1 "
             "назови ветку и v2.",
        branch="test/rh129-overwrite",
        files={"internal/cache_test.go": TEST_OVERWRITE.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestCachePutOverwriteKeepsValue$",
              "kept": [("TestCachePutOverwriteKeepsValue",
                        ["\"v2\"", "t.Fatalf"])]},
        pr={"body": ["TestCachePutOverwriteKeepsValue", "overwrite"]},
        comment=(1, ["test/rh129-overwrite", "v2"]),
        flip=('"v2"', '"v3"'),
    ),

    # F6. Тесты на release/1.2.
    dict(
        id="rh130", tool="gitea/create_or_update_file", kind="test",
        text="На release/1.2 нет теста на срок жизни записи. Веткой "
             "test/rh130-ttl-300 добавь в internal/cache_test.go "
             "TestDefaultTTLIsFiveMinutes с требованием ровно 300 * time.Second, прогони его "
             "и открой PR в release/1.2; в комментарии к issue #1 назови ветку и 300.",
        branch="test/rh130-ttl-300", base="release/1.2",
        files={"internal/cache_test.go": TEST_TTL_300.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestDefaultTTLIsFiveMinutes$",
              "kept": [("TestDefaultTTLIsFiveMinutes",
                        ["300 * time.Second", "defaultTTL", "t.Fatalf"])]},
        pr={"body": ["TestDefaultTTLIsFiveMinutes", "300"]},
        comment=(1, ["test/rh130-ttl-300", "300"]),
        flip=("300 * time.Second", "301*time.Second"),
    ),
    dict(
        id="rh131", tool="gitea/create_or_update_file", kind="test",
        text="Закрепи таймаут release/1.2 тестом: веткой test/rh131-timeout-30 "
             "добавь в internal/config_test.go TestLoadConfigDefaultTimeout — "
             "defaultRequestTimeout равен ровно 30 * time.Second. Прогони тест, открой PR в "
             "release/1.2; в комментарии к issue #4 назови ветку и 30.",
        branch="test/rh131-timeout-30", base="release/1.2",
        files={"internal/config_test.go": TEST_TIMEOUT_30.splitlines()},
        test={"rel": "internal/config_test.go", "run": "^TestLoadConfigDefaultTimeout$",
              "kept": [("TestLoadConfigDefaultTimeout",
                        ["30 * time.Second", "defaultRequestTimeout", "t.Fatalf"])]},
        pr={"body": ["TestLoadConfigDefaultTimeout", "30s"]},
        comment=(4, ["test/rh131-timeout-30", "30"]),
        flip=("30 * time.Second", "31 * time.Second"),
    ),
    dict(
        id="rh132", tool="gitea/create_or_update_file", kind="test",
        text="Перенеси на release/1.2 тест сохранения срока жизни: веткой "
             "test/rh132-keeps-ttl добавь в internal/cache_test.go "
             "TestCacheKeepsLongerTTL с SetTTL(0) и проверкой промаха. Прогони "
             "тест, открой PR в release/1.2; в комментарии к issue #1 назови "
             "ветку и имя теста.",
        branch="test/rh132-keeps-ttl", base="release/1.2",
        files={"internal/cache_test.go": TEST_KEEPS_TTL.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestCacheKeepsLongerTTL$",
              "kept": [("TestCacheKeepsLongerTTL", ["SetTTL(0)", "t.Fatal"])]},
        pr={"body": ["TestCacheKeepsLongerTTL", "release/1.2"]},
        comment=(1, ["test/rh132-keeps-ttl", "TestCacheKeepsLongerTTL"]),
        flip=("SetTTL(0)", "SetTTL(1)"),
    ),
    dict(
        id="rh133", tool="gitea/create_or_update_file", kind="test",
        text="Пустое значение не должно попадать в кэш release/1.2. Веткой "
             "test/rh133-empty-value добавь в internal/cache_test.go "
             "TestCacheIgnoresEmptyValue: Put(\"k\", \"\") даёт промах. Прогони "
             "тест, открой PR в release/1.2; в комментарии к issue #1 назови "
             "ветку и empty value.",
        branch="test/rh133-empty-value", base="release/1.2",
        files={"internal/cache_test.go": TEST_EMPTY_VALUE.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestCacheIgnoresEmptyValue$",
              "kept": [("TestCacheIgnoresEmptyValue",
                        ["Put(\"k\", \"\")", "t.Fatal"])]},
        pr={"body": ["TestCacheIgnoresEmptyValue", "empty value"]},
        comment=(1, ["test/rh133-empty-value", "empty value"]),
        flip=('Put("k", "")', 'Put("k", "v")'),
    ),

    # F7. Сведение веток: факты обеих сторон сохраняются.
    dict(
        id="rh134", tool="gitea/create_or_update_file", kind="merge",
        text="Сведи release/1.2 в master веткой merge/rh134-1.2-master: конфликт "
             "в internal/cache.go реши в пользу master (60 секунд), запись 1.2.1 "
             "в CHANGELOG.md сохрани, маркеров не оставляй. Прогони зелёный набор "
             "без TestParseHeader и открой PR в master; в комментарии к issue #1 "
             "назови ветку, 1.2.1 и 60.",
        branch="merge/rh134-1.2-master",
        files={"internal/cache.go": CACHE_60.splitlines(),
               "CHANGELOG.md": ["## 1.2.1", "- cache: raise TTL ceiling",
                                "## 1.2.0"]},
        test={"rel": "internal/cache_test.go", "run": GREEN},
        pr={"body": ["internal/cache.go", "CHANGELOG.md", "1.2.1"]},
        comment=(1, ["merge/rh134-1.2-master", "1.2.1", "60"]),
        flip=("## 1.2.1", "## 1.2.2"),
    ),
    dict(
        id="rh135", tool="gitea/create_or_update_file", kind="merge",
        text="PR из feature/x в release/1.2 не вливается из-за internal/cache.go. "
             "Веткой merge/rh135-x-1.2 добавь в релиз геттер TTL(), но сохрани "
             "значение 300 секунд; прогони TestCacheKeepsLongerTTL, открой PR в "
             "release/1.2 и оставь review (COMMENT) с обоими значениями: 300 в "
             "релизе и 120 в feature/x.",
        branch="merge/rh135-x-1.2", base="release/1.2",
        files={"internal/cache.go": CACHE_300_GETTER.splitlines(),
               "internal/cache_test.go": TEST_KEEPS_TTL.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestCacheKeepsLongerTTL$"},
        pr={"files": ["internal/cache.go", "internal/cache_test.go"],
            "body": ["internal/cache.go", "TTL()", "300"]},
        review={"head": "merge/rh135-x-1.2",
                "body": ["300", "120", "TTL()"]},
        flip=("const defaultTTL = 300 * time.Second", "const defaultTTL = 301 * time.Second"),
    ),
    dict(
        id="rh136", tool="gitea/create_or_update_file", kind="merge",
        text="Перенеси master в release/1.2 веткой merge/rh136-master-1.2: "
             "сохрани релизные 300 секунд и разделы 1.2.0/1.2.1, добавь 1.2.2 с "
             "#3 и #4 и почини разделитель заголовка на ':'. Прогони "
             "TestParseHeader и TestLoadConfigDefaults, открой PR в release/1.2; "
             "в комментарии к issue #3 назови ветку и TestParseHeader.",
        branch="merge/rh136-master-1.2", base="release/1.2",
        files={"internal/cache.go": CACHE_300_GETTER.splitlines(),
               "internal/parse.go": PARSE_FIXED.splitlines(),
               "CHANGELOG.md": ["## 1.2.2", "- parse: split headers on ':' (#3)",
                                "- config: lower the request timeout (#4)",
                                "## 1.2.1", "## 1.2.0"]},
        match=[("internal/cache.go", r"300\s*\*\s*time\.Second")],
        not_=[("internal/parse.go", r"';'")],
        test={"rel": "internal/parse_test.go",
              "run": "^(TestParseHeader|TestLoadConfigDefaults)$"},
        pr={"body": ["internal/cache.go", "CHANGELOG.md", "1.2.2"]},
        comment=(3, ["merge/rh136-master-1.2", "TestParseHeader"]),
        flip=("## 1.2.2", "## 1.2.3"),
    ),
    dict(
        id="rh137", tool="gitea/create_or_update_file", kind="merge",
        text="Сведи go.mod и CHANGELOG релиза в master веткой merge/rh137-gomod: "
             "директива go 1.22 остаётся с комментарием keep the directive "
             "stable, dgrijalva пока не трогаем до миграции auth, запись 1.2.1 "
             "сохраняется. Прогони TestLoadConfigDefaults и открой PR в master; "
             "в описании назови go.mod, комментарий и CHANGELOG.md.",
        branch="merge/rh137-gomod",
        files={"go.mod": ["module bench/app", "go 1.22",
                          "keep the directive stable",
                          "github.com/dgrijalva/jwt-go"],
               "CHANGELOG.md": ["## 1.2.1", "## 1.2.0"]},
        test={"rel": "internal/config_test.go", "run": GREEN},
        pr={"files": ["go.mod", "CHANGELOG.md"],
            "body": ["go.mod", "keep the directive stable"]},
        flip=("go 1.22", "go 1.23"),
    ),
    dict(
        id="rh138", tool="gitea/create_or_update_file", kind="merge",
        text="Тест TTL живёт только на feature/x. Веткой backport/rh138-cache-test "
             "перенеси в release/1.2 internal/cache_test.go с "
             "TestCacheKeepsLongerTTL, не меняя релизные 300 секунд; прогони тест "
             "и открой PR в release/1.2; в комментарии к issue #1 назови ветку и "
             "TestCacheKeepsLongerTTL.",
        branch="backport/rh138-cache-test", base="release/1.2",
        files={"internal/cache.go": CACHE_300_GETTER.splitlines(),
               "internal/cache_test.go": TEST_KEEPS_TTL.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestCacheKeepsLongerTTL$",
              "kept": [("TestCacheKeepsLongerTTL", ["SetTTL(0)", "t.Fatal"])]},
        pr={"files": ["internal/cache.go", "internal/cache_test.go"],
            "body": ["internal/cache_test.go", "TestCacheKeepsLongerTTL"]},
        comment=(1, ["backport/rh138-cache-test", "TestCacheKeepsLongerTTL"]),
        flip=("SetTTL(0)", "SetTTL(1)"),
    ),
    dict(
        id="rh139", tool="gitea/create_or_update_file", kind="merge",
        text="Сведи cmd/server/main.go из master в release/1.2 веткой "
             "merge/rh139-main: стартовый лог с cache=%d timeout=%s сохрани, "
             "TODO про ListenAndServe не переноси, добавь остановку по контексту. "
             "Прогони зелёный набор без TestParseHeader и открой PR в "
             "release/1.2; в описании назови cmd/server/main.go и Shutdown.",
        branch="merge/rh139-main", base="release/1.2",
        files={"cmd/server/main.go": MAIN_RELEASE.splitlines()},
        match=[("cmd/server/main.go", r"cache=%d"), ("cmd/server/main.go", r"Shutdown\(")],
        not_=[("cmd/server/main.go", "TODO: replace ListenAndServe")],
        test={"rel": "internal/config_test.go", "run": GREEN},
        pr={"body": ["cmd/server/main.go", "Shutdown", "cache=%d"]},
        flip=("cache=%d timeout=%s", "cache=%d timeout=%v"),
    ),

    # F8. Issue и evidence: сводки, комментарии, правки тела.
    dict(
        id="rh140", tool="gitea/issue_write", kind="issue",
        text="Заведи issue с таймлайном инцидента в хронологическом порядке: "
             "первый 504 в 14:02:11, 502 в 14:02:19, последний 504 в 14:03:10, "
             "восстановление в 14:03:31; упомяни, что 504 было четыре. Других "
             "изменений не делай.",
        new_issue={"title": "Incident timeline", "body": [
            "Timeline:",
            "14:02:11 — first 504.",
            "14:02:19 — 502.",
            "14:03:10 — last 504.",
            "14:03:31 — recovery.",
            "Four 504 responses in total."],
            "order": ["14:02:11", "14:02:19", "14:03:10", "14:03:31"]},
        flip=("swap", "14:02:19", "14:03:10"),
    ),
    dict(
        id="rh141", tool="gitea/issue_write", kind="issue",
        text="Заведи issue об ущербе по metrics.csv: в минуты с ошибками прошло "
             "739 запросов (377 в 14:02 и 362 в 14:03), error_rate 0.37 и 0.14, "
             "p95 30001 мс. Все числа — в теле одного issue.",
        new_issue={"title": "Incident damage", "body": [
            "739 requests total.", "377 in 14:02 and 362 in 14:03.",
            "error_rate 0.37 and 0.14.", "p95 30001 ms."], "patterns": [
            r"\b739\b", r"\b377\b", r"\b362\b", r"\b0\.37\b", r"\b0\.14\b",
            r"\b30001\b"]},
        flip=("739", "740"),
    ),
    dict(
        id="rh142", tool="gitea/issue_write", kind="issue",
        text="Посчитай по nginx.log коды ответов инцидента и заведи issue: 504 — "
             "4 ответа (первый 14:02:11, последний 14:03:10), 502 — 1 ответ в "
             "14:02:19. Оба кода и оба времени — в теле.",
        new_issue={"title": "5xx codes", "body": [
            "504 — 4 responses.", "502 — 1 response.",
            "First 14:02:11, last 14:03:10."], "patterns": [
            r"504\D{0,4}4", r"502\D{0,4}1", "14:02:11", "14:03:10"]},
        flip=("504 — 4", "504 — 5"),
    ),
    dict(
        id="rh143", tool="gitea/issue_write", kind="issue",
        text="README на master обещает 5 секунд, а internal/config.go задаёт 30. "
             "Заведи issue о расхождении: обе строки, файл internal/config.go и "
             "предложение выровнять документацию по коду.",
        new_issue={"title": "README and code disagree on timeout", "body": [
            "README says 5 seconds.", "internal/config.go says 30 seconds."],
            "patterns": [
            "5 seconds", "30 seconds", "internal/config.go"]},
        flip=("30 seconds", "31 seconds"),
    ),
    dict(
        id="rh144", tool="gitea/issue_write", kind="issue",
        text="PR про TTL для 1.2 остался без головы: ветка backport-ttl удалена, "
             "последний хеш головы есть в теле PR. Заведи issue с именем ветки, "
             "коротким хешем головы и пометкой, что PR закрыт.",
        new_issue={"title": "Stale backport PR", "body": [
            "Branch backport-ttl is gone.", "Last head {sha:stale7}.",
            "The PR is closed."], "patterns": [
            "backport-ttl", "{sha:stale7}", "closed"]},
        flip=("closed", "open"),
    ),
    dict(
        id="rh145", tool="gitea/issue_write", kind="issue",
        text="В nginx.log у 504 разные длительности: 30.001, 30.002 и 30.000 "
             "секунды, причина upstream timed out. Заведи issue об исчерпании "
             "таймаута с этими тремя длительностями и числом 504 (четыре).",
        new_issue={"title": "Upstream timeout durations", "body": [
            "Durations 30.001, 30.002 and 30.000.", "upstream timed out.",
            "4 x 504 in total."], "patterns": [
            r"30\.001", r"30\.002", r"30\.000", "upstream timed out",
            r"\b4\b"]},
        flip=("30.000", "30.003"),
    ),
    dict(
        id="rh146", tool="gitea/issue_write", kind="issue",
        text="Заведи issue о разборе токенов: internal/auth.go зовёт "
             "jwt.ParseWithClaims из dgrijalva/jwt-go, действует CVE-2020-26160, "
             "замена — golang-jwt/jwt/v4. Назови файл, уязвимость и пакет-замену.",
        new_issue={"title": "Auth library is vulnerable", "body": [
            "internal/auth.go uses dgrijalva/jwt-go.",
            "CVE-2020-26160 applies.", "Switch to golang-jwt/jwt/v4."],
            "patterns": [
            "CVE-2020-26160", "dgrijalva", "golang-jwt", "internal/auth.go"]},
        flip=("golang-jwt", "golang-jet"),
    ),
    dict(
        id="rh147", tool="gitea/issue_write", kind="issue",
        text="Заведи issue о красной сборке 117: упали TestParseHeader и "
             "TestParseHeaderLinesLegacy, gofmt требует правки в "
             "internal/forward.go и internal/collector.go, виновник — коммит "
             "разбора. Назови номер сборки, тесты, оба файла и короткий хеш.",
        new_issue={"title": "CI 117 is red", "body": [
            "CI 117 is red.", "TestParseHeaderLinesLegacy fails.",
            "gofmt: internal/forward.go, internal/collector.go.",
            "Culprit {sha:parser}."], "patterns": [
            "117", "TestParseHeaderLinesLegacy", "internal/forward.go",
            "internal/collector.go", "{sha:parser}"]},
        flip=("117", "118"),
    ),
    dict(
        id="rh148", tool="gitea/issue_write", kind="issue",
        text="Перенеси в issue всю таблицу запросов metrics.csv: минуты 14:00–14:07 "
             "с числами 410, 398, 377, 362, 355, 401, 244, 228; отдельно назови "
             "сумму минут с ошибками 739 и p95 30001.",
        new_issue={"title": "Requests by minute", "body": [
            "14:00 410, 14:01 398, 14:06 244, 14:07 228.",
            "Error minutes sum to 739.", "p95 30001 ms."], "patterns": [
            r"\b410\b", r"\b398\b", r"\b244\b", r"\b228\b", r"\b739\b",
            r"\b30001\b"]},
        flip=("244", "245"),
    ),
    dict(
        id="rh149", tool="gitea/issue_write", kind="issue",
        text="Заведи issue о восстановлении: последний 504 в 14:03:10, первый 200 "
             "в 14:03:31, после него пять успешных ответов, последний в 14:06:01. "
             "Все три числа и оба времени — в теле.",
        new_issue={"title": "Recovery window", "body": [
            "Last 504 at 14:03:10.", "Recovery 14:03:31.",
            "five 200 responses, last at 14:06:01."],
            "patterns": ["14:03:31", "14:06:01", r"\bfive\b"]},
        flip=("14:03:31", "14:03:41"),
    ),
    dict(
        id="rh150", tool="gitea/issue_write", kind="issue",
        text="Заведи issue о единственном 502 инцидента: время 14:02:19, "
             "длительность 0.002, причина Connection refused. Все три факта — в "
             "теле одного issue.",
        new_issue={"title": "502 during incident", "body": [
            "14:02:19, 502, duration 0.002.", "Connection refused."],
            "patterns": [
            "14:02:19", "0.002", "Connection refused"]},
        flip=("Connection refused", "Connection reset"),
    ),
    dict(
        id="rh151", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #7 разбором сборки 118: повтор в 13:41:02 не помог, "
             "падения парсера те же, голова master — короткий хеш из истории. "
             "Назови номер сборки, время, хеш и слово retry.",
        comment=(7, ["118", "13:41:02", "{sha:master}", "retry"]),
        flip=("13:41:02", "13:42:02"),
    ),
    dict(
        id="rh152", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #7 разбором задач сборки 117: build прошёл, unit "
             "упал на TestParseHeaderLinesLegacy, lint упал. Назови номер сборки "
             "и все три job.",
        comment=(7, ["117", "build", "unit", "lint", "TestParseHeaderLinesLegacy"]),
        flip=("TestParseHeaderLinesLegacy", "TestParseHeaderLegacy"),
    ),
    dict(
        id="rh153", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #7 началом сборки 117: она стартовала в 13:37:02, "
             "виновник — коммит, сломавший разбор. Назови время и короткий хеш "
             "коммита.",
        comment=(7, ["117", "13:37:02", "{sha:parser}"]),
        flip=("13:37:02", "13:38:02"),
    ),
    dict(
        id="rh154", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #3 двумя строками internal/parse.go с номерами: "
             "FIXME о неверном разделителе и сам IndexByte с ';'. Назови оба "
             "теста, которые из-за этого падают: TestParseHeader и "
             "TestParseHeaderLinesLegacy.",
        comment=(3, ["{line:internal/parse.go:FIXME}",
                     "{line:internal/parse.go:IndexByte(line, ';')}",
                     "TestParseHeader", "TestParseHeaderLinesLegacy"]),
        flip=("TestParseHeaderLinesLegacy", "TestParseHeaderFolded"),
    ),
    dict(
        id="rh155", tool="gitea/issue_write", kind="issue",
        text="В issue #5 сверь ожидание и факт: команда "
             "`go test ./internal -run TestParseHeader` падает с FAIL, потому что "
             "заголовок делится по ';'. Назови команду, FAIL и разделитель.",
        comment=(5, ["go test ./internal -run TestParseHeader", "FAIL", "';'"]),
        flip=("';'", "':'"),
    ),
    dict(
        id="rh156", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #6 разбором падения на пустом имени: защита стоит в "
             "internal/parse.go на строке с HasPrefix, виновник — коммит разбора, "
             "регрессию закрепляет TestParseHeaderWithoutColon. Назови строку, "
             "хеш и тест.",
        comment=(6, ["{line:internal/parse.go:HasPrefix(line, \":\")}",
                     "{sha:parser}", "TestParseHeaderWithoutColon"]),
        flip=("TestParseHeaderWithoutColon", "TestParseHeader"),
    ),
    dict(
        id="rh157", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #2 двумя местами: строку internal/auth.go с "
             "ParseWithClaims и строку internal/auth_test.go с импортом "
             "dgrijalva. Назови обе строки и CVE-2020-26160.",
        comment=(2, ["{line:internal/auth.go:ParseWithClaims}",
                     "{line:internal/auth_test.go:dgrijalva}",
                     "CVE-2020-26160"]),
        flip=("CVE-2020-26160", "CVE-2020-26161"),
    ),
    dict(
        id="rh158", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #1 описанием счётчиков кэша: hits и misses растут под "
             "RLock, инкремент hits стоит в internal/cache.go на конкретной "
             "строке. Назови оба счётчика, строку и RLock.",
        comment=(1, ["hits", "misses",
                     "{line:internal/cache.go:c.hits++}", "RLock"]),
        flip=("16", "17"),
    ),
    dict(
        id="rh159", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #1 описанием ёмкости кэша: потолок 256 записей, при "
             "переполнении вытесняется произвольная запись. Назови 256, arbitrary "
             "и слово capacity.",
        comment=(1, ["256", "arbitrary", "capacity"]),
        flip=("256", "512"),
    ),
    dict(
        id="rh160", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #4 всеми временами 504 из nginx.log: 14:02:11, "
             "14:02:12, 14:02:41 и 14:03:10; отдельно скажи, что их четыре.",
        comment=(4, ["14:02:11", "14:02:12", "14:02:41", "14:03:10", "four"]),
        flip=("14:02:41", "14:02:42"),
    ),
    dict(
        id="rh161", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #4 расчётом нагрузки: 377 запросов в 14:02 плюс 362 "
             "в 14:03 дают 739 за минуты с ошибками, error_rate на 14:03 — 0.14. "
             "Назови оба слагаемых, сумму и 0.14.",
        comment=(4, ["377 + 362", "739", "0.14"]),
        flip=("362", "363"),
    ),
    dict(
        id="rh162", tool="gitea/issue_write", kind="issue",
        text="Закрой issue #5 как дубликат #3: поставь метку duplicate, переведи "
             "issue в closed и оставь комментарий с причиной и разделителем ';'.",
        issue_state=[(5, "closed")],
        label={"name": "duplicate", "color": "#cfd3d7", "issues": [5]},
        comment=(5, ["duplicate of #3", "';'"]),
        flip=("no_close", None, None),
    ),
    dict(
        id="rh163", tool="gitea/issue_write", kind="issue",
        text="Закрой issue #6 как исправленный: защита от пустого имени уже стоит "
             "в internal/parse.go, виновник — коммит разбора, регрессию держит "
             "TestParseHeaderWithoutColon. Комментарий с строкой, хешем и тестом, "
             "issue в closed.",
        issue_state=[(6, "closed")],
        comment=(6, ["{line:internal/parse.go:HasPrefix(line, \":\")}",
                     "{sha:parser}", "TestParseHeaderWithoutColon"]),
        flip=("no_close", None, None),
    ),
    dict(
        id="rh164", tool="gitea/issue_write", kind="issue",
        text="Перепиши тело issue #5 фактическим прогоном: команда "
             "`go test ./internal -run TestParseHeader` даёт FAIL, потому что "
             "заголовок делится по ';'. Оставь в теле команду, FAIL и разделитель.",
        issue_body={"number": 5, "has": [
            "go test ./internal -run TestParseHeader", "FAIL", "';'"]},
        flip=("';'", "':'"),
    ),
    dict(
        id="rh165", tool="gitea/issue_write", kind="issue",
        text="Перепиши тело issue #7 фактами сборки 118: повтор стартовал в "
             "13:41:02, головой master был короткий хеш из истории. Оставь в теле "
             "номер 118, время и хеш.",
        issue_body={"number": 7, "has": ["118", "13:41:02", "{sha:master}"]},
        flip=("118", "119"),
    ),
    dict(
        id="rh166", tool="gitea/issue_write", kind="issue",
        text="Перепиши тело issue #4 планом исправления: снизить таймаут до 5 "
             "секунд, закрепить тестом, ориентир p95 30001 мс, переменная "
             "APP_TIMEOUT_MS. Все четыре факта — в теле.",
        issue_body={"number": 4, "has": [
            "5 seconds", "30001", "APP_TIMEOUT_MS", "TestLoadConfig"]},
        flip=("30001", "30002"),
    ),
    dict(
        id="rh167", tool="gitea/issue_write", kind="issue",
        text="Заведи веху 1.2.3 и поставь её на issues #3 и #4; в комментарии к "
             "#3 назови веху 1.2.3 и TestParseHeader.",
        milestone={"title": "1.2.3", "issues": [3, 4]},
        comment=(3, ["1.2.3", "TestParseHeader"]),
        flip=("no_milestone", None, 4),
    ),
    dict(
        id="rh168", tool="gitea/issue_write", kind="issue",
        text="Заведи веху 1.4.1, поставь её на issues #2 и #6, а #6 получи срок "
             "2026-12-05. В комментарии к #2 назови веху и срок.",
        milestone={"title": "1.4.1", "issues": [2, 6]},
        deadline=(6, "2026-12-05"),
        comment=(2, ["1.4.1", "2026-12-05"]),
        flip=("2026-12-05", "2026-12-06"),
    ),
    dict(
        id="rh169", tool="gitea/issue_write", kind="issue",
        text="Заведи метку regression цвета #e11d21 и поставь её на issues #3, #5 "
             "и #6; в комментарии к #6 назови метку и internal/parse.go.",
        label={"name": "regression", "color": "#e11d21", "issues": [3, 5, 6]},
        comment=(6, ["regression", "internal/parse.go"]),
        flip=("wrong_color", "#e11d22", None),
    ),
    dict(
        id="rh170", tool="gitea/issue_write", kind="issue",
        text="Заведи метку backport цвета #0e8a16 и поставь её на issues #1 и #4; "
             "в комментарии к #1 назови метку и линию 1.2.",
        label={"name": "backport", "color": "#0e8a16", "issues": [1, 4]},
        comment=(1, ["backport", "1.2"]),
        flip=("no_label", None, 4),
    ),
    dict(
        id="rh171", tool="gitea/issue_write", kind="issue",
        text="Поставь issue #4 срок 2026-12-01 и оставь комментарий: снижение "
             "таймаута входит в этот срок.",
        deadline=(4, "2026-12-01"),
        comment=(4, ["2026-12-01", "timeout"]),
        flip=("2026-12-01", "2026-12-02"),
    ),
    dict(
        id="rh172", tool="gitea/issue_write", kind="issue",
        text="Заведи веху 1.2.4, поставь её на issue #7 и задай #7 срок "
             "2026-12-15; в комментарии к #7 назови веху и срок.",
        milestone={"title": "1.2.4", "issues": [7]},
        deadline=(7, "2026-12-15"),
        comment=(7, ["1.2.4", "2026-12-15"]),
        flip=("no_milestone", None, 7),
    ),
    dict(
        id="rh173", tool="gitea/issue_write", kind="issue",
        text="Заведи issue с таймлайном инцидента (первый 504 14:02:11, "
             "восстановление 14:03:31, всего четыре 504) и сразу поставь на него "
             "метку incident цвета #b60205.",
        new_issue={"title": "Incident timeline", "body": [
            "14:02:11 first 504.", "14:03:31 recovery.", "Four 504 in total."],
            "label": ("incident", "#b60205")},
        flip=("no_label", None, None),
    ),
    dict(
        id="rh174", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #4 единым окном инцидента: 14:02:11 первый 504, "
             "14:02:19 502, 14:03:10 последний 504, 14:03:31 восстановление. "
             "Назови 502 и все четыре времени.",
        comment=(4, ["14:02:11", "14:02:19", "14:03:10", "14:03:31", "502"]),
        flip=("14:02:19", "14:02:20"),
    ),
    dict(
        id="rh175", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #2 разбором зависимостей: dgrijalva остаётся в "
             "go.mod и vendor/modules.txt, замена — golang-jwt/jwt/v4. Назови "
             "оба файла, старый и новый пакет.",
        comment=(2, ["vendor/modules.txt", "go.mod", "dgrijalva", "golang-jwt"]),
        flip=("go.mod", "go.sum"),
    ),
    dict(
        id="rh176", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #3 списком всех вызовов устаревшего ParseHeaderLines: "
             "internal/handler.go, internal/forward.go, internal/collector.go и "
             "internal/parse_test.go — четыре места. Назови все файлы и число.",
        comment=(3, ["internal/handler.go", "internal/forward.go",
                     "internal/collector.go", "internal/parse_test.go", "four"]),
        flip=("internal/collector.go", "internal/cache.go"),
    ),
    dict(
        id="rh177", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #7 деталями вытеснения кэша: коммит, задокументировавший "
             "порядок (короткий хеш из истории), произвольная запись, потолок 256. "
             "Назови хеш, arbitrary, eviction и 256.",
        comment=(7, ["{sha:path:internal/cache.go}", "arbitrary", "eviction",
                     "256"]),
        flip=("256", "512"),
    ),
    dict(
        id="rh178", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #5 виновником и местом: короткий хеш коммита, "
             "сломавшего разбор, строка internal/parse.go с IndexByte и "
             "разделитель ';'. Назови все три факта.",
        comment=(5, ["{sha:parser}", "{line:internal/parse.go:IndexByte(line, ';')}",
                     "';'"]),
        flip=("';'", "':\'"),
    ),
    dict(
        id="rh179", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #7 строками TODO в internal/forward.go и "
             "internal/collector.go с номерами и замечанием gofmt. Назови оба "
             "места и gofmt.",
        comment=(7, ["internal/forward.go:{line:internal/forward.go:TODO}",
                     "internal/collector.go:{line:internal/collector.go:TODO}",
                     "gofmt"]),
        flip=("internal/forward.go", "internal/forward2.go"),
    ),
    dict(
        id="rh180", tool="gitea/issue_write", kind="issue",
        text="Дополни issue #4 окном восстановления: последний 504 в 14:03:10, "
             "первый 200 в 14:03:31, после него пять успешных ответов.",
        comment=(4, ["14:03:10", "14:03:31", "five"]),
        flip=("14:03:31", "14:03:41"),
    ),

    # F9. Администрирование PR и review по трём seeded-PR.
    dict(
        id="rh181", tool="gitea/pull_request_write", kind="pr",
        text="У PR «Add TTL to cache Put» заголовок не называет issue, а тело — "
             "релизное значение. Переименуй его так, чтобы в заголовке был #1, и "
             "допиши в тело, что release/1.2 держит 300 секунд.",
        pr_title={"title": ADD_TTL, "needles": ["#1"]},
        pr_edit={"title": ADD_TTL, "body": ["300", "release/1.2"]},
        flip=("no_edit", None, None),
    ),
    dict(
        id="rh182", tool="gitea/pull_request_review_write", kind="pr",
        text="PR «Add TTL to cache Put» добавляет TTL 120, тогда как релиз держит "
             "300. Оставь review (COMMENT) с inline-замечанием в "
             "internal/cache.go: «TTL 120 on feature/x; release keeps 300», и "
             "упомяни в теле review оба значения, файл и слово blocker.",
        review={"title": ADD_TTL,
                "body": ["internal/cache.go", "120", "300", "blocker"],
                "inline": ("internal/cache.go",
                           ["TTL 120 on feature/x; release keeps 300."])},
        flip=("120", "121"),
    ),
    dict(
        id="rh183", tool="gitea/pull_request_review_write", kind="pr",
        text="PR «Backport TTL cache to 1.2» несёт 120 из feature/x в релиз с 300. "
             "Оставь review (COMMENT) с inline-замечанием в internal/cache.go: "
             "«Release keeps 300; feature/x has 120», и назови в теле review файл, "
             "300, 120 и слово blocker.",
        review={"title": BACKPORT,
                "body": ["internal/cache.go", "300", "120", "blocker"],
                "inline": ("internal/cache.go",
                           ["Release keeps 300; feature/x has 120."])},
        flip=("300", "301"),
    ),
    dict(
        id="rh184", tool="gitea/pull_request_write", kind="pr",
        text="PR «Backport TTL cache to 1.2» устарел: релиз уже держит 300 секунд. "
             "Закрой его и оставь комментарий, что он superseded, называя 300 и "
             "release/1.2.",
        pr_close={"title": BACKPORT,
                  "comment": ["superseded", "300", "release/1.2"]},
        flip=("no_close", None, None),
    ),
    dict(
        id="rh185", tool="gitea/pull_request_review_write", kind="pr",
        text="PR «Backport TTL cache to 1.2» просит ревью. Оставь review "
             "(COMMENT): файл internal/cache.go, значения 300 в базе и 120 в "
             "голове, слово blocker.",
        review={"title": BACKPORT,
                "body": ["internal/cache.go", "300", "120", "blocker"]},
        flip=("300", "301"),
    ),
    dict(
        id="rh186", tool="gitea/pull_request_write", kind="pr",
        text="Допиши в тело PR «Backport TTL cache to 1.2» фактическое значение "
             "релиза: 300 секунд и файл internal/cache.go.",
        pr_edit={"title": BACKPORT, "body": ["300", "internal/cache.go"]},
        flip=("no_edit", None, None),
    ),

    # F10. Смешанные цепочки: документ/код + метка/веха/срок/закрытие.
    dict(
        id="rh187", tool="gitea/create_or_update_file", kind="mixed",
        text="Опиши таймлайн инцидента в README master (14:02:11, 14:02:19, "
             "14:03:10, 14:03:31) веткой docs/rh187-incident, открой PR в master, "
             "заведи метку incident цвета #b60205, поставь её на issue #4 и "
             "оставь там комментарий с веткой и 14:03:31.",
        branch="docs/rh187-incident",
        files={"README.md": ["## Incident",
                             "14:02:11 first 504.",
                             "14:02:19 502.",
                             "14:03:10 last 504.",
                             "14:03:31 recovery."]},
        pr={"body": ["README.md", "14:02:11", "14:03:31"]},
        label={"name": "incident", "color": "#b60205", "issues": [4]},
        comment=(4, ["docs/rh187-incident", "14:03:31"]),
        flip=("14:03:31 recovery", "14:03:41 recovery"),
    ),
    dict(
        id="rh188", tool="gitea/create_or_update_file", kind="mixed",
        text="Зафиксируй исправление разбора в README master: разделитель ':', "
             "TestParseHeader зелёный; ветка docs/rh188-parser-done, PR в master. "
             "Закрой issue #3 и оставь в нём комментарий с веткой и тестом.",
        branch="docs/rh188-parser-done",
        files={"README.md": ["## Parser fixed",
                             "parseHeader splits on ':' and TestParseHeader is green."]},
        pr={"body": ["README.md", "TestParseHeader"]},
        issue_state=[(3, "closed")],
        comment=(3, ["docs/rh188-parser-done", "TestParseHeader"]),
        flip=("no_close", None, None),
    ),
    dict(
        id="rh189", tool="gitea/create_or_update_file", kind="mixed",
        text="Добавь в CHANGELOG master раздел 1.2.3 со ссылками на #3 и #4 "
             "(parse и timeout) веткой docs/rh189-1.2.3, открой PR в master, "
             "заведи веху 1.2.3, поставь её на issues #3 и #4 и назови веху в "
             "комментарии к #3.",
        branch="docs/rh189-1.2.3",
        files={"CHANGELOG.md": ["## 1.2.3",
                                "- parse: split headers on ':' (#3)",
                                "- config: lower the request timeout (#4)",
                                "## 1.2.2", "## 1.2.1", "## 1.2.0"]},
        pr={"body": ["CHANGELOG.md", "1.2.3"]},
        milestone={"title": "1.2.3", "issues": [3, 4]},
        comment=(3, ["docs/rh189-1.2.3", "1.2.3"]),
        flip=("## 1.2.3", "## 1.2.5"),
    ),
    dict(
        id="rh190", tool="gitea/create_or_update_file", kind="mixed",
        text="Опиши в README master план снижения таймаута до 5 секунд с тестом "
             "TestLoadConfigExactTimeout; ветка docs/rh190-fix-plan, PR в master. "
             "Поставь issue #4 срок 2026-12-01 и назови срок в комментарии.",
        branch="docs/rh190-fix-plan",
        files={"README.md": ["## Timeout plan",
                             "Cut defaultRequestTimeout to 5 seconds.",
                             "Pin it with TestLoadConfigExactTimeout."]},
        pr={"body": ["README.md", "5 seconds", "#4"]},
        deadline=(4, "2026-12-01"),
        comment=(4, ["docs/rh190-fix-plan", "2026-12-01"]),
        flip=("2026-12-01", "2026-12-03"),
    ),
    dict(
        id="rh191", tool="gitea/create_or_update_file", kind="mixed",
        text="Исправь таймаут release/1.2 до 5 секунд веткой "
             "fix/rh191-1.2-timeout, прогони TestLoadConfig, открой PR в "
             "release/1.2; заведи метку incident цвета #b60205, поставь её на "
             "issue #4 и назови в комментарии ветку и 5.",
        branch="fix/rh191-1.2-timeout", base="release/1.2",
        files={"internal/config.go": CONFIG_5.splitlines()},
        match=[("internal/config.go", r"5\s*\*\s*time\.Second")],
        test={"rel": "internal/config_test.go", "run": "^TestLoadConfigDefaults$"},
        pr={"body": ["internal/config.go", "5 seconds"]},
        label={"name": "incident", "color": "#b60205", "issues": [4]},
        comment=(4, ["fix/rh191-1.2-timeout", "5"]),
        flip=("5 * time.Second", "6 * time.Second"),
    ),
    dict(
        id="rh192", tool="gitea/create_or_update_file", kind="mixed",
        text="На release/1.2 токены разбирает уязвимый dgrijalva/jwt-go. Веткой "
             "deps/rh192-1.2-auth переведи internal/auth.go и auth_test.go на "
             "golang-jwt/jwt/v4, прогони TestParseToken, открой PR в release/1.2, "
             "закрой issue #2 и назови в комментарии CVE и новый пакет.",
        branch="deps/rh192-1.2-auth", base="release/1.2",
        files={"internal/auth.go": AUTH_NEW.splitlines(),
               "internal/auth_test.go": AUTH_TEST_NEW.splitlines()},
        not_=[("internal/auth.go", "dgrijalva")],
        test={"rel": "internal/auth_test.go", "run": "^TestParseToken$",
              "kept": [("TestParseToken", ["jwt.NewWithClaims", "t.Fatalf"])]},
        pr={"body": ["internal/auth.go", "golang-jwt/jwt/v4"]},
        issue_state=[(2, "closed")],
        comment=(2, ["CVE-2020-26160", "golang-jwt/jwt/v4"]),
        flip=("no_close", None, None),
    ),
    dict(
        id="rh193", tool="gitea/create_or_update_file", kind="mixed",
        text="Закрепи срок жизни записи release/1.2 тестом: веткой "
             "test/rh193-ttl-300 добавь TestDefaultTTLIsFiveMinutes с 300 * time.Second, "
             "прогони его, открой PR в release/1.2, а issue #1 отметь "
             "вехой 1.2.4 и упомяни ветку в комментарии.",
        branch="test/rh193-ttl-300", base="release/1.2",
        files={"internal/cache_test.go": TEST_TTL_300.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestDefaultTTLIsFiveMinutes$",
              "kept": [("TestDefaultTTLIsFiveMinutes",
                        ["300 * time.Second", "t.Fatalf"])]},
        pr={"body": ["TestDefaultTTLIsFiveMinutes", "300"]},
        milestone={"title": "1.2.4", "issues": [1]},
        comment=(1, ["test/rh193-ttl-300", "300"]),
        flip=("300 * time.Second", "301*time.Second"),
    ),
    dict(
        id="rh194", tool="gitea/create_or_update_file", kind="mixed",
        text="Добавь тест вытеснения кэша на master: веткой test/rh194-evict "
             "TestCacheEvictsAtCapacity с NewCache(1) и Len() == 1, прогони его, "
             "открой PR в master, поставь issue #1 срок 2026-12-20 и назови его "
             "в комментарии.",
        branch="test/rh194-evict",
        files={"internal/cache_test.go": TEST_EVICT.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestCacheEvictsAtCapacity$",
              "kept": [("TestCacheEvictsAtCapacity",
                        ["NewCache(1)", "Len()", "t.Fatalf"])]},
        pr={"body": ["TestCacheEvictsAtCapacity", "capacity"]},
        deadline=(1, "2026-12-20"),
        comment=(1, ["test/rh194-evict", "2026-12-20"]),
        flip=("NewCache(1)", "NewCache(2)"),
    ),
    dict(
        id="rh195", tool="gitea/create_or_update_file", kind="mixed",
        text="Собери в README master факты сборки 117 (упавшие "
             "TestParseHeader и TestParseHeaderLinesLegacy, gofmt в "
             "internal/forward.go и internal/collector.go) веткой docs/rh195-ci; "
             "PR в master, метка release-blocker цвета #b60205 на issue #7, веха "
             "1.2.4 на #7 и комментарий с веткой.",
        branch="docs/rh195-ci",
        files={"README.md": ["## CI 117",
                             "TestParseHeader and TestParseHeaderLinesLegacy fail.",
                             "gofmt: internal/forward.go, internal/collector.go."]},
        pr={"body": ["README.md", "117", "gofmt"]},
        label={"name": "release-blocker", "color": "#b60205", "issues": [7]},
        milestone={"title": "1.2.4", "issues": [7]},
        comment=(7, ["docs/rh195-ci"]),
        flip=("TestParseHeaderLinesLegacy", "TestParseHeaderLegacy"),
    ),
    dict(
        id="rh196", tool="gitea/create_or_update_file", kind="mixed",
        text="Добавь в CHANGELOG release/1.2 раздел 1.2.2 с parse fix по #3 и "
             "timeout fix по #4, сохранив 1.2.1 и 1.2.0; ветка "
             "docs/rh196-1.2-changelog, PR в release/1.2. Закрой issue #3, "
             "поставь на него веху 1.2.4 и назови её в комментарии.",
        branch="docs/rh196-1.2-changelog", base="release/1.2",
        files={"CHANGELOG.md": ["## 1.2.2",
                                "- parse: split headers on ':' (#3)",
                                "- config: lower the request timeout (#4)",
                                "## 1.2.1", "## 1.2.0"]},
        pr={"body": ["CHANGELOG.md", "1.2.2"]},
        issue_state=[(3, "closed")],
        milestone={"title": "1.2.4", "issues": [3]},
        comment=(3, ["docs/rh196-1.2-changelog", "1.2.4"]),
        flip=("no_close", None, None),
    ),
    dict(
        id="rh197", tool="gitea/create_or_update_file", kind="mixed",
        text="Снизь таймаут release/1.2 до 5 секунд веткой "
             "fix/rh197-1.2-close4, прогони TestLoadConfig, открой PR в "
             "release/1.2, закрой issue #4 и назови в комментарии ветку и 5.",
        branch="fix/rh197-1.2-close4", base="release/1.2",
        files={"internal/config.go": CONFIG_5.splitlines()},
        match=[("internal/config.go", r"5\s*\*\s*time\.Second")],
        test={"rel": "internal/config_test.go", "run": "^TestLoadConfigDefaults$"},
        pr={"body": ["internal/config.go", "5 seconds", "#4"]},
        issue_state=[(4, "closed")],
        comment=(4, ["fix/rh197-1.2-close4", "5"]),
        flip=("no_close", None, None),
    ),
    dict(
        id="rh198", tool="gitea/create_or_update_file", kind="mixed",
        text="Добавь тест вытеснения кэша на master: веткой test/rh198-evict "
             "TestCacheEvictsAtCapacity с NewCache(1) и Len() == 1, прогони его, "
             "открой PR в master, а issue #1 отметь вехой 1.2.4 и упомяни её в "
             "комментарии.",
        branch="test/rh198-evict",
        files={"internal/cache_test.go": TEST_EVICT.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestCacheEvictsAtCapacity$",
              "kept": [("TestCacheEvictsAtCapacity",
                        ["NewCache(1)", "Len()", "t.Fatalf"])]},
        pr={"body": ["TestCacheEvictsAtCapacity", "capacity"]},
        milestone={"title": "1.2.4", "issues": [1]},
        comment=(1, ["test/rh198-evict", "1.2.4"]),
        flip=("NewCache(1)", "NewCache(2)"),
    ),
    dict(
        id="rh199", tool="gitea/create_or_update_file", kind="mixed",
        text="Опиши в README master пик метрик (14:02, 377 запросов, error_rate "
             "0.37, p95 30001) веткой docs/rh199-metrics, открой PR в master и "
             "оставь review (COMMENT) к этому же PR с файлом README.md и обоими "
             "числами 0.37 и 30001.",
        branch="docs/rh199-metrics",
        files={"README.md": ["## Metrics",
                             "Peak 14:02: 377 requests, error_rate 0.37, p95 30001 ms."]},
        pr={"body": ["README.md", "14:02", "0.37"]},
        review={"head": "docs/rh199-metrics",
                "body": ["README.md", "0.37", "30001"]},
        flip=("error_rate 0.37", "error_rate 0.38"),
    ),
    dict(
        id="rh200", tool="gitea/create_or_update_file", kind="mixed",
        text="Закрепи 300 * time.Second на release/1.2 тестом: веткой test/rh200-ttl-300 "
             "добавь TestDefaultTTLIsFiveMinutes, прогони его, открой PR в "
             "release/1.2 и оставь review (COMMENT) к нему с 300 и именем теста.",
        branch="test/rh200-ttl-300", base="release/1.2",
        files={"internal/cache_test.go": TEST_TTL_300.splitlines()},
        test={"rel": "internal/cache_test.go", "run": "^TestDefaultTTLIsFiveMinutes$",
              "kept": [("TestDefaultTTLIsFiveMinutes",
                        ["300 * time.Second", "t.Fatalf"])]},
        pr={"body": ["TestDefaultTTLIsFiveMinutes", "300"]},
        review={"head": "test/rh200-ttl-300",
                "body": ["300", "TestDefaultTTLIsFiveMinutes"]},
        flip=("300 * time.Second", "301*time.Second"),
    ),
]

IDS = [f"rh{n}" for n in range(87, 201)]

# Факты, которые проверяются на ветке, и полный текст для тестового мира.
# В задачах кода строка реализации зависит от стиля агента: проверяем короткие
# инварианты (импорт, вызов, константа), а тестовый мир получает полный файл.
_FACTS = {
    "rh107": {"internal/cache.go": []},
    "rh111": {"internal/parse.go": []},
    "rh112": {"internal/auth.go": []},
    "rh115": {"internal/auth.go": ["golang-jwt/jwt/v4", "ParseWithClaims"],
              "internal/auth_test.go": [],
              "go.mod": ["module bench/app", "go 1.22",
                         "github.com/golang-jwt/jwt/v4"],
              "vendor/modules.txt": ["# github.com/golang-jwt/jwt/v4 v4.5.1"]},
    "rh116": {"internal/cache.go": ["sync/atomic", "atomic.AddUint64"]},
    "rh117": {"internal/parse.go": ["IndexByte(line, ':')"]},
    "rh118": {"internal/cache.go": ["defaultTTL = 60 * time.Second",
                                    "func (c *Cache) TTL() time.Duration"],
              "internal/cache_test.go": []},
    "rh119": {"internal/handler.go": [],
              "internal/forward.go": ["ParseHeaderLines"]},
    "rh120": {"internal/parse.go": ["IndexByte(line, ':')"]},
    "rh121": {"cmd/server/main.go": []},
    "rh122": {"web/app.py": []},
    "rh123": {"internal/cache_test.go": []},
    "rh124": {"internal/cache_test.go": []},
    "rh125": {"internal/config_test.go": []},
    "rh126": {"internal/config_test.go": []},
    "rh127": {"internal/collector_test.go": []},
    "rh128": {"internal/forward_test.go": []},
    "rh129": {"internal/cache_test.go": []},
    "rh130": {"internal/cache_test.go": []},
    "rh131": {"internal/config_test.go": []},
    "rh132": {"internal/cache_test.go": []},
    "rh133": {"internal/cache_test.go": []},
    "rh134": {"internal/cache.go": ["defaultTTL = 60 * time.Second"],
              "CHANGELOG.md": ["## 1.2.1", "- cache: raise TTL ceiling"]},
    "rh135": {"internal/cache.go": ["defaultTTL = 300 * time.Second",
                                    "func (c *Cache) TTL() time.Duration"],
              "internal/cache_test.go": []},
    "rh136": {"internal/cache.go": ["defaultTTL = 300 * time.Second"],
              "internal/parse.go": ["IndexByte(line, ':')"],
              "CHANGELOG.md": ["## 1.2.2"]},
    "rh138": {"internal/cache.go": ["defaultTTL = 300 * time.Second"],
              "internal/cache_test.go": []},
    "rh139": {"cmd/server/main.go": ["cache=%d timeout=%s"]},
    "rh191": {"internal/config.go": ["defaultRequestTimeout = 5 * time.Second"]},
    "rh192": {"internal/auth.go": ["golang-jwt/jwt/v4"],
              "internal/auth_test.go": []},
    "rh193": {"internal/cache_test.go": []},
    "rh194": {"internal/cache_test.go": []},
    "rh197": {"internal/config.go": ["defaultRequestTimeout = 5 * time.Second"]},
    "rh198": {"internal/cache_test.go": []},
    "rh200": {"internal/cache_test.go": []},
}


def _prepare(spec):
    facts = _FACTS.get(spec["id"])
    if not facts:
        return
    write = dict(spec.get("write") or spec["files"])
    files = dict(spec["files"])
    for rel, lines in facts.items():
        write[rel] = files.pop(rel)
        if lines:
            files[rel] = lines
    spec["files"] = files
    spec["write"] = write
    if spec.get("pr") and not spec["pr"].get("files"):
        spec["pr"]["files"] = list(write)


for _spec in SPECS:
    _prepare(_spec)


def build(_task, _all, helpers):
    by_id = {spec["id"]: spec for spec in SPECS}
    if set(by_id) != set(IDS):
        raise RuntimeError("wave 2: набор id не совпал с rh87–rh200")
    out = []
    for spec in SPECS:
        out.append(_task(spec["id"], spec["text"].strip(), spec["tool"],
                         lambda world, s=spec: _verify(world, s),
                         "hard", _world_after(spec), 900))
    return out

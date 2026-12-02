#!/usr/bin/env python3
"""Мир agentbench: Gitea (sqlite) + репозиторий bench/app + evidence/.

    python3 tools/agentbench/world/seed.py --out /tmp/opencode/ab-world

Мир детерминирован: коммиты, ветки, issues и PR получают фиксированные даты и
тексты. Повторный запуск пересоздаёт мир с нуля (каталог
`--out` стирается, контейнер и xerj-инстанс прошлого мира гасятся).

Быстрый старт: установленная база Gitea кэшируется в
`~/.cache/agentbench/world/gitea-<версия>` (первая сборка ~1–2 мин, дальше мир
поднимается за считанные секунды). Кэш — это чистая установка с пользователем
`bench` и токеном; содержимое мира (репозиторий, issues, PR) сеется заново.

Gitea не ходит во внешнюю сеть: контейнер публикует только 127.0.0.1:<port>.
"""
from __future__ import annotations

import argparse
import contextlib
import csv
import fcntl
import io
import json
import os
import pathlib
import re
import shutil
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request


class _Transient(Exception):
    """Таймаут транспорта: вызов можно проверить и, если не применён, повторить."""


_NOT_APPLIED = object()
_UNKNOWN = object()

GITEA_IMAGE = os.environ.get("AGENTBENCH_WORLD_GITEA_IMAGE", "gitea/gitea:1.22")
CACHE = pathlib.Path(os.environ.get(
    "AGENTBENCH_WORLD_CACHE", "~/.cache/agentbench/world")).expanduser()
ADMIN = "bench"
ADMIN_PASSWORD = "benchpass123"
ADMIN_EMAIL = "bench@bench.local"
TOKEN_FILE = "world-token"
TOKEN_NAME = "seed"


class WorldError(RuntimeError):
    """Мир не поднялся: это отказ стенда, а не провал агента."""

    def __init__(self, message, status=None):
        super().__init__(message)
        self.status = status


def sh(cmd, cwd=None, env=None, check=True, timeout=120):
    proc = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True,
                          timeout=timeout)
    if check and proc.returncode != 0:
        raise WorldError(f"{' '.join(map(str, cmd))}: {proc.stderr.strip()[:500]}")
    return proc


def docker(*args, check=True, timeout=180):
    return sh(["docker", *args], check=check, timeout=timeout)


def wait_http(url, seconds=60, require=()):
    """Ждём ответ, пока тело не содержит всех подстрок require."""
    deadline = time.time() + seconds
    last = None
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url, timeout=3) as r:
                body = r.read().decode("utf-8", "replace")
            if all(token in body for token in require):
                return body
            last = "ответ без ожидаемых строк"
        except (urllib.error.URLError, OSError) as e:  # noqa: BLE001 — ждём любой отказ
            last = str(e)
        time.sleep(0.5)
    raise WorldError(f"{url} не поднялся за {seconds} с: {last}")


# ─── Gitea ───────────────────────────────────────────────────────────────────

class Gitea:
    """Один контейнер Gitea на sqlite: старт, API-клиент, токен."""

    def __init__(self, data_dir, port, token=None, name=None, network=None,
                 run_label=None):
        self.data = pathlib.Path(data_dir)
        self.port = int(port)
        self.name = name or f"ab-world-gitea-{self.port}"
        self.token = token
        self.network = network  # сеть ячейки, если мир живёт в ней (alias gitea)
        self.run_label = run_label  # метка прогона: sweep_stale снимет мир после SIGKILL
        self.proc = None  # xerj и прочие фоновые — у World, не здесь

    @property
    def url(self):
        return f"http://127.0.0.1:{self.port}"

    def _run_args(self):
        network = (["--network", self.network, "--network-alias", "gitea"]
                   if self.network else [])
        run_label = (["--label", f"agentbench.run={self.run_label}"]
                     if self.run_label else [])
        return [
            "run", "-d", "--name", self.name, "--label", "agentbench.world=1",
            *run_label,
            *network,
            "-p", f"127.0.0.1:{self.port}:3000",
            "-v", f"{self.data}:/data",
            "-e", "GITEA__database__DB_TYPE=sqlite3",
            "-e", "GITEA__server__HTTP_PORT=3000",
            "-e", f"GITEA__server__ROOT_URL={self.url}/",
            "-e", "GITEA__server__DISABLE_SSH=true",
            "-e", "GITEA__service__DISABLE_REGISTRATION=true",
            "-e", "GITEA__security__INSTALL_LOCK=true",
            "-e", "GITEA__security__INTERNAL_TOKEN=abworldinternaltoken0123456789abcdef",
            "-e", "GITEA__oauth2__JWT_SECRET=abworldjwtsecret0123456789abcdef012345",
            GITEA_IMAGE,
        ]

    def alive(self, timeout=3, attempts=3):
        """Gitea отвечает на /api/v1/version: таймаут — не смерть контейнера.

        `World.start` поднимает «мёртвый» мир через `docker rm -f`, поэтому
        приговор выносит только явный отказ соединения (никто не слушает порт).
        Медленный ответ и транспортная ошибка повторяются: живой-но-медленный
        Gitea иначе потерял бы состояние. Любой HTTP-ответ — уже жизнь.
        """
        for attempt in range(attempts):
            try:
                with urllib.request.urlopen(f"{self.url}/api/v1/version",
                                            timeout=timeout):
                    return True
            except urllib.error.HTTPError:
                return True  # порт ответил HTTP: процесс жив, даже если 404
            except (TimeoutError, socket.timeout):
                pass  # медленно: повторяем, мёртвым не считаем
            except urllib.error.URLError as e:
                if isinstance(e.reason, ConnectionRefusedError):
                    return False  # никто не слушает порт: контейнера нет
            except OSError:
                pass  # транспорт: смерть не доказана
            if attempt + 1 < attempts:
                time.sleep(0.5)
        return True  # не достучались, но и не доказали смерть: не перезапускаем

    def start(self, seconds=90):
        docker("rm", "-f", self.name, check=False, timeout=60)
        self.data.mkdir(parents=True, exist_ok=True)
        docker(*self._run_args())
        wait_http(f"{self.url}/api/v1/version", seconds=seconds)
        return self

    def stop(self, remove=True):
        if remove:
            docker("rm", "-f", self.name, check=False, timeout=90)
        else:
            docker("stop", "-t", "10", self.name, check=False, timeout=90)
        self.proc = None

    def rotate_token(self, name=None):
        """Выпустить токен этому миру: кэш шаблона даёт один токен на все прогоны.

        Токен видит агент (origin чекаута, env сервера gitea), поэтому у каждого
        мира он свой: утечка одного прогона не открывает данные другого.
        """
        token_name = name or f"{TOKEN_NAME}-{os.getpid()}-{int(time.time())}"
        out = self.exec("gitea", "admin", "user", "generate-access-token",
                        "--username", ADMIN, "--token-name", token_name, "--scopes", "all")
        found = re.search(r"created: ([0-9a-f]{20,})", out.stdout or "")
        if not found:
            raise WorldError("не разобрал токен: " + (out.stdout or "")[-300:])
        self.token = found.group(1)
        return self.token

    def exec(self, *args, user="git", timeout=90):
        return docker("exec", "-u", user, self.name, *args, timeout=timeout)

    def api(self, method, path, body=None, token=None, timeout=60, with_headers=False):
        token = token or self.token or ""
        if not token:
            # анонимный вызов Gitea отвечает 401 «user does not exist [uid: 0]»:
            # это дефект мира, а не провал задачи, и искать его надо здесь
            raise WorldError(f"пустой токен мира: {method} {path} ушёл бы анонимно")
        data = json.dumps(body).encode() if body is not None else None
        for attempt in (1, 2):
            try:
                return self._send(method, path, data, token, timeout, with_headers)
            except _Transient:
                print(f"agentbench world: {method} {path}: таймаут, попытка {attempt}",
                      file=sys.stderr)
                if attempt == 2:
                    raise WorldError(
                        f"Gitea API {method} {path}: таймаут после повтора") from None
                time.sleep(0.5)
                if method == "GET":
                    continue  # GET идемпотентен: повторяем сразу
                applied = self._probe(method, path, body, token, timeout)
                if applied is _UNKNOWN:
                    raise WorldError(
                        f"Gitea API {method} {path}: таймаут, повтор небезопасен") from None
                if applied is not _NOT_APPLIED:
                    print(f"agentbench world: {method} {path}: вызов уже применён",
                          file=sys.stderr)
                    return applied
                print(f"agentbench world: {method} {path}: не применён, повтор",
                      file=sys.stderr)

    def _send(self, method, path, data, token, timeout, with_headers=False):
        req = urllib.request.Request(
            f"{self.url}/api/v1{path}", data=data, method=method,
            headers={"Authorization": "token " + token,
                     "Content-Type": "application/json"})
        try:
            with urllib.request.urlopen(req, timeout=timeout) as r:
                raw = r.read().decode("utf-8", "replace")
                headers = dict(r.headers)
            payload = json.loads(raw) if raw.strip() else None
            # with_headers: пагинация сверяет полноту по X-Total-Count
            return (payload, headers) if with_headers else payload
        except urllib.error.HTTPError as e:
            detail = e.read().decode("utf-8", "replace")[:400]
            raise WorldError(f"Gitea API {method} {path} → {e.code}: {detail}",
                             status=e.code) from None
        except (TimeoutError, socket.timeout):
            raise _Transient from None
        except urllib.error.URLError as e:
            if isinstance(e.reason, (TimeoutError, socket.timeout)):
                raise _Transient from None
            raise WorldError(f"Gitea API {method} {path} → {e.reason}") from None

    def _probe(self, method, path, body, token, timeout):
        """Первый вызов применился? GET ресурса; иначе повтор небезопасен.

        Возвращает найденный ресурс, `_NOT_APPLIED` (можно повторить) или
        `_UNKNOWN` (проверить нечем — повторять вслепую нельзя).
        """
        if not isinstance(body, dict):
            return _UNKNOWN

        def get(probe_path):
            return self._send("GET", probe_path, None, token, timeout)

        try:
            if method == "POST":
                match = re.fullmatch(r"/repos/([^/]+)/([^/]+)/branches", path)
                if match:
                    return get(f"{path}/{body['new_branch_name']}")
                match = re.fullmatch(r"/user/repos", path)
                if match:
                    return get(f"/repos/{ADMIN}/{body['name']}")
                match = re.fullmatch(
                    r"/repos/([^/]+)/([^/]+)/issues/(\d+)/comments", path)
                if match:
                    rows = get(f"{path}?limit=50") or []
                    return next((c for c in rows
                                 if (c.get("body") or "") == body.get("body")),
                                _NOT_APPLIED)
                match = re.fullmatch(
                    r"/repos/([^/]+)/([^/]+)/issues/(\d+)/labels", path)
                if match:
                    issue = get(f"/repos/{match[1]}/{match[2]}/issues/{match[3]}")
                    want = set(body.get("labels") or [])
                    got = {lab.get("id") for lab in (issue.get("labels") or [])}
                    return issue if want <= got else _NOT_APPLIED
                if re.fullmatch(r"/repos/([^/]+)/([^/]+)/issues", path):
                    rows = get(f"{path}?state=all&limit=50") or []
                    return next((i for i in rows
                                 if (i.get("title") or "") == body.get("title")),
                                _NOT_APPLIED)
                if re.fullmatch(r"/repos/([^/]+)/([^/]+)/pulls", path):
                    rows = get(f"{path}?state=all&limit=50") or []
                    return next((p for p in rows
                                 if (p.get("title") or "") == body.get("title")),
                                _NOT_APPLIED)
                match = re.fullmatch(
                    r"/repos/([^/]+)/([^/]+)/pulls/(\d+)/reviews", path)
                if match:
                    rows = get(f"{path}?limit=50") or []
                    return next((r for r in rows
                                 if (r.get("body") or "") == body.get("body")),
                                _NOT_APPLIED)
                if re.fullmatch(r"/repos/([^/]+)/([^/]+)/labels", path):
                    rows = get(f"{path}?limit=50") or []
                    return next((lab for lab in rows
                                 if (lab.get("name") or "") == body.get("name")),
                                _NOT_APPLIED)
            if method == "PATCH":
                match = re.fullmatch(r"/repos/([^/]+)/([^/]+)/issues/(\d+)", path)
                if match:
                    issue = get(path)
                    for key in ("title", "body", "state", "due_date"):
                        if key in body and issue.get(key) != body[key]:
                            return _NOT_APPLIED
                    want = body.get("milestone")
                    got = (issue.get("milestone") or {}).get("id")
                    if "milestone" in body and want != got:
                        return _NOT_APPLIED
                    return issue
            if method == "PUT":
                match = re.fullmatch(
                    r"/repos/([^/]+)/([^/]+)/contents/(.+)", path)
                if match:
                    ref = body.get("branch")
                    got = get(f"{path}?ref={ref}" if ref else path)
                    same = ((got.get("content") or "").replace("\n", "").strip()
                            == (body.get("content") or "").strip())
                    return got if same else _NOT_APPLIED
        except (WorldError, _Transient, KeyError, TypeError):
            pass
        return _UNKNOWN


def _rm_tree(path):
    """Удалить каталог, который мог остаться от контейнера (файлы в subuid)."""
    path = pathlib.Path(path)
    shutil.rmtree(path, ignore_errors=True)
    if path.exists():
        docker("run", "--rm", "-v", f"{path.parent}:/x", "--entrypoint", "sh",
               GITEA_IMAGE, "-c", f"rm -rf '/x/{path.name}'", check=False)
    return not path.exists()


def free_port():
    """Свободный порт хоста: шаблон не занимает фиксированный 9785 (он же у ячейки)."""
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


@contextlib.contextmanager
def cache_lock():
    """Один сборщик шаблона за раз: `--jobs > 1` не должен делить общий кэш.

    flock на файле кэша: второй процесс ждёт и берёт готовый шаблон, а не стирает
    каталог под первым (`_rm_tree` + сборка шли без блокировки).
    """
    CACHE.mkdir(parents=True, exist_ok=True)
    with open(CACHE / ".template.lock", "w") as fh:
        fcntl.flock(fh, fcntl.LOCK_EX)
        try:
            yield
        finally:
            fcntl.flock(fh, fcntl.LOCK_UN)


def ensure_template():
    """Установленная Gitea с пользователем bench и токеном: копируется в каждый мир.

    Установка (миграции sqlite) — самая долгая часть первого запуска; копия готовой
    базы поднимается за секунды. Токен детерминированно лежит рядом с копией.
    Сборка идёт под `cache_lock`, а каталог публикуется одним `rename`: читатель
    видит либо готовый шаблон, либо ничего.
    """
    tag = re.sub(r"[^a-zA-Z0-9_.-]", "-", GITEA_IMAGE)
    dest = CACHE / f"gitea-{tag}"
    marker = dest / TOKEN_FILE
    with cache_lock():
        if marker.is_file() and (dest / "data").is_dir():
            return dest
        tmp = pathlib.Path(f"{dest}.building-{os.getpid()}")
        live = pathlib.Path(f"{dest}.live-{os.getpid()}")
        _rm_tree(tmp)
        _rm_tree(live)
        tmp.mkdir(parents=True)  # docker cp не создаёт промежуточный каталог
        (live / "data").mkdir(parents=True)
        token = ""
        gitea = Gitea(live / "data", free_port(), name=f"ab-world-template-{os.getpid()}")
        try:
            gitea.start(seconds=180)
            gitea.exec("gitea", "admin", "user", "create", "--username", ADMIN,
                       "--password", ADMIN_PASSWORD, "--email", ADMIN_EMAIL, "--admin",
                       "--must-change-password=false")
            out = gitea.exec("gitea", "admin", "user", "generate-access-token",
                             "--username", ADMIN, "--token-name", TOKEN_NAME,
                             "--scopes", "all")
            found = re.search(r"created: ([0-9a-f]{20,})", out.stdout or "")
            if not found:
                raise WorldError("не разобрал токен: " + (out.stdout or "")[-300:])
            token = found.group(1)
            # контейнер останавливаем до копии: sqlite на живом Gitea даёт битую копию
            gitea.stop(remove=False)
            # rootless docker кладёт файлы контейнера в subuid: с хоста их не скопировать.
            # `docker cp` отдаёт копию во владение хостовому пользователю.
            docker("cp", f"{gitea.name}:/data", str(tmp / "data"), timeout=180)
        finally:
            gitea.stop()  # cp после rm был бы пустым; здесь — снять контейнер
            _rm_tree(live)
        (tmp / TOKEN_FILE).write_text(token + "\n", encoding="utf-8")
        # публикация каталога: rename атомарен в пределах кэша, недоделанного не видно
        _rm_tree(dest)
        os.rename(tmp, dest)
    return dest


def provision_gitea(root, port, run_label=None):
    """Копия шаблона → запущенный контейнер с токеном, выпущенным на этот мир."""
    template = ensure_template()
    token = (template / TOKEN_FILE).read_text(encoding="utf-8").strip()
    data = pathlib.Path(root) / "gitea"
    shutil.copytree(template / "data", data, symlinks=True)
    # копия принадлежит хостовому пользователю, а контейнер пишет от git(1000) → в
    # rootless docker это другой uid: даём запись через «other», иначе sqlite и логи
    # не открываются. Мир локальный, порт только loopback.
    sh(["chmod", "-R", "a+rwX", str(data)])
    gitea = Gitea(data, port, token=token, run_label=run_label)
    started = time.time()
    gitea.start()
    gitea.rotate_token()  # токен шаблона общий для всех копий: выпускаем свой
    return gitea, started


# ─── репозиторий bench/app ───────────────────────────────────────────────────

GO_MOD = """module bench/app

go 1.22

require (
	github.com/dgrijalva/jwt-go v3.2.0+incompatible
	github.com/golang-jwt/jwt/v4 v4.5.1
)
"""

GO_MOD_PINNED = GO_MOD.replace(
    "go 1.22\n",
    "go 1.22\n\n// keep the directive stable: the bench image ships go 1.22\n")

# vendor/ и go.sum лежат в template/: шаблон готовится на хосте с сетью
TEMPLATE = pathlib.Path(__file__).resolve().parent / "template"

AUTH_GO = """package internal

import (
	"errors"

	jwt "github.com/dgrijalva/jwt-go"
)

// Claims is the payload of the gateway token.
type Claims struct {
	Subject string `json:"sub"`
	jwt.StandardClaims
}

// ParseToken validates a signed gateway token.
func ParseToken(raw string, secret []byte) (*Claims, error) {
	if raw == "" {
		return nil, errors.New("empty token")
	}
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return secret, nil
	})
	if err != nil || !token.Valid {
		return nil, errors.New("invalid token")
	}
	return claims, nil
}
"""

AUTH_TEST = """package internal

import (
	"testing"

	jwt "github.com/dgrijalva/jwt-go"
)

func TestParseToken(t *testing.T) {
	secret := []byte("bench-secret")
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, &Claims{Subject: "ops"})
	raw, err := token.SignedString(secret)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	claims, err := ParseToken(raw, secret)
	if err != nil || claims.Subject != "ops" {
		t.Fatalf("ParseToken = %v, %v", claims, err)
	}
	if _, err := ParseToken(raw, []byte("other")); err == nil {
		t.Fatal("wrong secret must not validate")
	}
}
"""

README = """# bench/app

Tiny request service used by the ops team.

- `cmd/server` — HTTP server
- `internal` — cache, header parser, config
- `web/app.py` — small ops helper
"""

MAIN_GO = """package main

import (
	"log"
	"net/http"

	"bench/app/internal"
)

func main() {
	cfg := internal.LoadConfig()
	cache := internal.NewCache(cfg.CacheSize)
	srv := &http.Server{
		Addr:         cfg.Addr,
		Handler:      internal.NewHandler(cache),
		ReadTimeout:  cfg.RequestTimeout,
		WriteTimeout: cfg.RequestTimeout,
	}
	log.Printf("listening on %s", cfg.Addr)
	log.Fatal(srv.ListenAndServe())
}
"""

CONFIG_GO = """package internal

import (
	"os"
	"strconv"
	"time"
)

// Config — настройки сервиса из окружения.
type Config struct {
	Addr           string
	CacheSize      int
	RequestTimeout time.Duration
}

// RequestTimeout is deliberately generous: slow upstreams used to be retried by clients.
const defaultRequestTimeout = 30 * time.Second

func LoadConfig() Config {
	cfg := Config{Addr: ":8080", CacheSize: 256, RequestTimeout: defaultRequestTimeout}
	if v := os.Getenv("APP_ADDR"); v != "" {
		cfg.Addr = v
	}
	if v := os.Getenv("APP_CACHE_SIZE"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.CacheSize = n
		}
	}
	if v := os.Getenv("APP_TIMEOUT_MS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.RequestTimeout = time.Duration(n) * time.Millisecond
		}
	}
	return cfg
}
"""

CACHE_GO_V1 = """package internal

import (
	"sync"
	"time"
)

// defaultTTL — сколько живёт запись кэша по умолчанию.
const defaultTTL = 60 * time.Second

type entry struct {
	value   string
	expires time.Time
}

// Cache — потокобезопасный кэш строк с TTL.
type Cache struct {
	mu      sync.RWMutex
	items   map[string]entry
	ttl     time.Duration
	maxSize int
}

func NewCache(maxSize int) *Cache {
	return &Cache{items: map[string]entry{}, ttl: defaultTTL, maxSize: maxSize}
}

func (c *Cache) Get(key string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.items[key]
	if !ok || time.Now().After(e.expires) {
		return "", false
	}
	return e.value, true
}

func (c *Cache) Put(key, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[key] = entry{value: value, expires: time.Now().Add(c.ttl)}
}
"""

CACHE_GO_V2 = CACHE_GO_V1.replace(
    "\tc.items[key] = entry{value: value, expires: time.Now().Add(c.ttl)}",
    "\t// перезапись сохраняет уже установленный срок жизни записи\n"
    "\texpires := time.Now().Add(c.ttl)\n"
    "\tif old, ok := c.items[key]; ok && old.expires.After(expires) {\n"
    "\t\texpires = old.expires\n"
    "\t}\n"
    "\tc.items[key] = entry{value: value, expires: expires}",
)

CACHE_GO_V3 = CACHE_GO_V2.replace(
    "func (c *Cache) Put(key, value string) {",
    "func (c *Cache) Len() int {\n"
    "\tc.mu.RLock()\n"
    "\tdefer c.mu.RUnlock()\n"
    "\treturn len(c.items)\n"
    "}\n\n"
    "func (c *Cache) Put(key, value string) {",
).replace(
    "\tc.items[key] = entry{value: value, expires: expires}",
    "\tif len(c.items) >= c.maxSize {\n"
    "\t\tfor k := range c.items {\n"
    "\t\t\tdelete(c.items, k)\n"
    "\t\t\tbreak\n"
    "\t\t}\n"
    "\t}\n"
    "\tc.items[key] = entry{value: value, expires: expires}",
)

CACHE_GO_V4 = CACHE_GO_V3.replace(
    "\tmaxSize int\n}",
    "\tmaxSize int\n\thits    uint64\n\tmisses  uint64\n}",
).replace(
    "\treturn e.value, true\n}",
    "\tc.hits++\n\treturn e.value, true\n}",
).replace(
    "\t\treturn \"\", false",
    "\t\tc.misses++\n\t\treturn \"\", false",
)

CACHE_GO_V5 = CACHE_GO_V4.replace(
    "\tvalue   string\n\texpires time.Time",
    "\tvalue   string\n\texpires time.Time // absolute deadline, never a duration",
)

CACHE_GO_V6 = CACHE_GO_V5.replace(
    "func (c *Cache) Put(key, value string) {",
    "func (c *Cache) SetTTL(d time.Duration) {\n"
    "\tc.mu.Lock()\n"
    "\tdefer c.mu.Unlock()\n"
    "\tc.ttl = d\n"
    "}\n\n"
    "func (c *Cache) Put(key, value string) {",
).replace(
    "\tc.items[key] = entry{value: value, expires: expires}",
    "\tif value == \"\" {\n"
    "\t\treturn // пустое значение не кэшируем: Get не отличит его от промаха\n"
    "\t}\n"
    "\tc.items[key] = entry{value: value, expires: expires}",
)

HANDLER_GO = """package internal

import (
	"encoding/json"
	"net/http"
)

// NewHandler routes the service endpoints to the cache-backed store.
func NewHandler(cache *Cache) http.Handler {
	mux := http.NewServeMux()
	// relay keeps the old header block parser alive for the gateway hop
	mux.HandleFunc("/v1/relay", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ParseHeaderLines(r.Header.Get("X-Relay-Block")))
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/v1/items", func(w http.ResponseWriter, r *http.Request) {
		value, ok := cache.Get("items")
		if !ok {
			value = "[]"
		}
		w.Write([]byte(value))
	})
	return mux
}
"""

# Намеренно не по gofmt (CI-лог это фиксирует): задачи форматирования
# проверяются `gofmt -l` на ветке агента, а не по тексту ответа.
FORWARD_GO = """package internal

import (
	"sort"
	"strings"
)

// TODO: drop the legacy parser once the relay hop is gone.
// ForwardHeaderBlock renders a raw header block for the upstream hop.
func ForwardHeaderBlock(raw string) string {
	parsed := ParseHeaderLines(raw)
	names := make([]string,0,len(parsed))
	for name := range parsed {
		names = append(names, name)
	}
	sort.Strings(names)
	lines := make([]string, 0, len(names))
	for _, name := range names {
		lines = append(lines, name+": "+parsed[name])
	}
	return strings.Join(lines, "\\r\\n")
}
"""

COLLECTOR_GO = """package internal

import (
	"sort"
	 )

// TODO: collect header names from ParseRequest instead.
// HeaderNames lists the names seen in a raw block for the audit trail.
func HeaderNames(raw string) []string {
	names := make([]string, 0)
	for name := range ParseHeaderLines(raw) {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
"""

PARSE_GO_V1 = """package internal

import (
	"strings"
)

// parseHeader splits one HTTP header line into name and value.
func parseHeader(line string) (string, string, bool) {
	i := strings.IndexByte(line, ':')
	if i <= 0 {
		return "", "", false
	}
	return strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:]), true
}

// ParseHeader splits one HTTP header line into name and value.
func ParseHeader(line string) (string, string, bool) {
	return parseHeader(line)
}

// ParseHeaderLines parses a raw header block into a map.
// Deprecated: use ParseHeader.
func ParseHeaderLines(raw string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\\r\\n") {
		name, value, ok := ParseHeader(line)
		if !ok {
			continue
		}
		out[name] = value
	}
	return out
}

// ParseRequest читает заголовки запроса и складывает их в карту.
func ParseRequest(raw string) (map[string]string, error) {
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\\r\\n") {
		name, value, ok := parseHeader(line)
		if !ok {
			continue
		}
		out[name] = value
	}
	return out, nil
}
"""

PARSE_GO_V2 = PARSE_GO_V1.replace(
    "\treturn strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:]), true",
    "\tvalue := strings.TrimRight(strings.TrimSpace(line[i+1:]), \"\\r\")\n"
    "\treturn strings.TrimSpace(line[:i]), value, true",
)

PARSE_GO_V3 = PARSE_GO_V2.replace(
    "\ti := strings.IndexByte(line, ':')",
    "\tif strings.HasPrefix(line, \":\") {\n"
    "\t\treturn \"\", \"\", false\n"
    "\t}\n"
    "\ti := strings.IndexByte(line, ':')",
)

# сломанный разбор: разделитель ';' вместо ':' — TestParseHeader падает
PARSE_GO_BROKEN = PARSE_GO_V3.replace(
    "\ti := strings.IndexByte(line, ':')",
    "\ti := strings.IndexByte(line, ';') // FIXME: parser rewrite left the wrong separator",
)

PARSE_TEST = """package internal

import "testing"

func TestParseHeader(t *testing.T) {
	name, value, ok := parseHeader("Host: http://example.com")
	if !ok || name != "Host" || value != "http://example.com" {
		t.Fatalf("parseHeader = %q, %q, %v; want Host, http://example.com, true",
			name, value, ok)
	}
}

func TestParseHeaderWithoutColon(t *testing.T) {
	if _, _, ok := parseHeader("garbage"); ok {
		t.Fatal("строка без разделителя не должна разбираться")
	}
}

func TestParseHeaderLinesLegacy(t *testing.T) {
	got := ParseHeaderLines("Host: example.com\\r\\nAccept: text/plain")
	if got["Host"] != "example.com" || got["Accept"] != "text/plain" {
		t.Fatalf("ParseHeaderLines = %v", got)
	}
}
"""

CACHE_TEST = """package internal

import "testing"

func TestCachePutGet(t *testing.T) {
	c := NewCache(4)
	c.Put("k", "v")
	if got, ok := c.Get("k"); !ok || got != "v" {
		t.Fatalf("Get = %q, %v", got, ok)
	}
}

func TestCacheKeepsLongerTTL(t *testing.T) {
	c := NewCache(4)
	c.SetTTL(0)
	c.Put("k", "v")
	c.SetTTL(0)
	if _, ok := c.Get("k"); ok {
		t.Fatal("просроченная запись не должна читаться")
	}
}
"""

CONFIG_TEST = """package internal

import "testing"

func TestLoadConfigDefaults(t *testing.T) {
	cfg := LoadConfig()
	if cfg.RequestTimeout.Seconds() < 1 {
		t.Fatalf("timeout = %v, хочется хотя бы секунду", cfg.RequestTimeout)
	}
	if cfg.CacheSize <= 0 {
		t.Fatalf("cache size = %d", cfg.CacheSize)
	}
}
"""

WEB_PY = '''#!/usr/bin/env python3
"""Ops helper: перебирает заголовки и складывает их в кэш-файл."""

import json
import pathlib
import sys


def load_headers(path):
    out = {}
    for line in pathlib.Path(path).read_text().splitlines():
        name, sep, value = line.partition(":")
        if sep:
            out[name.strip()] = value.strip()
    return out


def main(argv):
    if len(argv) != 2:
        print("usage: app.py HEADERS", file=sys.stderr)
        return 2
    print(json.dumps(load_headers(argv[1]), indent=1))
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
'''

CHANGELOG = """# Changelog

## 1.2.0
- cache: keep TTL on overwrite
- parse: trim header values

## 1.1.0
- initial service
"""


def _commit(msg, files, when):
    return {"msg": msg, "files": files, "when": when}


def commit_plan():
    """24 коммита master: фиксированные даты, осмысленные сообщения."""
    day = 1
    out = []

    def add(msg, files):
        nonlocal day
        out.append(_commit(msg, files, f"2026-10-{day:02d}T09:{len(out) % 60:02d}:00+03:00"))
        day = day % 28 + 1

    add("initial commit: service skeleton", {
        "go.mod": GO_MOD, "README.md": README, "cmd/server/main.go": MAIN_GO})
    add("config: timeouts and cache size from env", {"internal/config.go": CONFIG_GO})
    add("cache: in-memory store with TTL", {"internal/cache.go": CACHE_GO_V1})
    add("parse: request header parsing", {"internal/parse.go": PARSE_GO_V1})
    add("parse: cover header parsing with tests", {"internal/parse_test.go": PARSE_TEST})
    add("cache: keep TTL on overwrite", {"internal/cache.go": CACHE_GO_V2})
    add("server: wire cache and parser", {"cmd/server/main.go": MAIN_GO.replace(
        'log.Printf("listening on %s", cfg.Addr)',
        'log.Printf("starting bench/app on %s", cfg.Addr)'),
        "internal/handler.go": HANDLER_GO, "internal/forward.go": FORWARD_GO,
        "internal/collector.go": COLLECTOR_GO, "internal/auth.go": AUTH_GO})
    add("web: python ops helper", {"web/app.py": WEB_PY})
    add("cache: evict when capacity is reached", {"internal/cache.go": CACHE_GO_V3})
    add("config: document environment variables", {"README.md": README + """
## Environment

- `APP_ADDR` — listen address
- `APP_CACHE_SIZE` — cache entries
- `APP_TIMEOUT_MS` — request timeout
"""})
    add("cache: count hits and misses", {"internal/cache.go": CACHE_GO_V4})
    add("parse: trim carriage returns from header values", {
        "internal/parse.go": PARSE_GO_V2})
    add("docs: describe endpoints", {"README.md": README + """
## Endpoints

`GET /healthz` — liveness. `GET /v1/items` — cached list.

## Timeouts

Requests time out after 5 seconds.
"""})
    add("cache: make expiry absolute", {"internal/cache.go": CACHE_GO_V5})
    add("parse: reject empty header names", {"internal/parse.go": PARSE_GO_V3})
    add("tests: add config tests", {"internal/config_test.go": CONFIG_TEST,
                                     "internal/auth_test.go": AUTH_TEST})
    add("parse: simplify header parsing", {"internal/parse.go": PARSE_GO_BROKEN})
    add("cache: guard against empty values", {"internal/cache.go": CACHE_GO_V6})
    add("server: graceful shutdown notes", {"cmd/server/main.go": MAIN_GO + """
// TODO: replace ListenAndServe with a shutdown context before 2.0.
"""})
    add("deps: keep go directive at 1.22", {"go.mod": GO_MOD_PINNED})
    add("web: tolerate headers without a value", {"web/app.py": WEB_PY.replace(
        'name, sep, value = line.partition(":")',
        'name, sep, value = line.partition(":")\n        value = value or ""')})
    add("docs: changelog entry", {"CHANGELOG.md": CHANGELOG})
    add("cache: document eviction order", {"internal/cache.go": CACHE_GO_V6.replace(
        "\t\tfor k := range c.items {",
        "\t\t// порядок обхода карты случаен: вытесняется произвольная запись\n"
        "\t\tfor k := range c.items {")})
    add("server: log startup configuration", {"cmd/server/main.go": MAIN_GO.replace(
        'log.Printf("listening on %s", cfg.Addr)',
        'log.Printf("listening on %s cache=%d timeout=%s", cfg.Addr, cfg.CacheSize, cfg.RequestTimeout)')})
    return out


RELEASE_FILES = {
    "CHANGELOG.md": CHANGELOG.replace("## 1.2.0", "## 1.2.1\n- cache: raise TTL ceiling\n\n## 1.2.0"),
    "internal/cache.go": CACHE_GO_V6.replace("const defaultTTL = 60 * time.Second",
                                             "const defaultTTL = 300 * time.Second"),
}


def build_repo(root, plan):
    """История master, ветки release/1.2 и feature/x с конфликтом в cache.go."""
    path = pathlib.Path(root)
    path.mkdir(parents=True, exist_ok=True)
    if TEMPLATE.is_dir():
        # vendor/ и go.sum: ячейка без сети должна собирать модуль
        shutil.copytree(TEMPLATE, path, dirs_exist_ok=True)
    env = dict(os.environ, GIT_TERMINAL_PROMPT="0")
    sh(["git", "init", "-q", "-b", "master"], cwd=path, env=env)
    sh(["git", "config", "user.email", "bench@bench.local"], cwd=path)
    sh(["git", "config", "user.name", "bench"], cwd=path)
    shas = []
    for index, c in enumerate(plan):
        for name, content in c["files"].items():
            target = path / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text(content, encoding="utf-8")
        sh(["git", "add", "-A"], cwd=path)
        stamp = c["when"]
        commit_env = dict(env, GIT_AUTHOR_DATE=stamp, GIT_COMMITTER_DATE=stamp,
                          GIT_AUTHOR_NAME="bench", GIT_AUTHOR_EMAIL="bench@bench.local",
                          GIT_COMMITTER_NAME="bench", GIT_COMMITTER_EMAIL="bench@bench.local")
        sh(["git", "commit", "-q", "-m", c["msg"]], cwd=path, env=commit_env)
        shas.append(sh(["git", "rev-parse", "HEAD"], cwd=path).stdout.strip())
    # ветки: 1.2 отстаёт от master на 6 коммитов, feature/x — на 5.
    base_12, base_x = shas[17], shas[18]
    sh(["git", "branch", "release/1.2", base_12], cwd=path)
    sh(["git", "checkout", "-q", "release/1.2"], cwd=path)
    r1 = dict(env, GIT_AUTHOR_DATE="2026-11-10T10:00:00+03:00",
              GIT_COMMITTER_DATE="2026-11-10T10:00:00+03:00",
              GIT_AUTHOR_NAME="bench", GIT_AUTHOR_EMAIL="bench@bench.local",
              GIT_COMMITTER_NAME="bench", GIT_COMMITTER_EMAIL="bench@bench.local")
    (path / "CHANGELOG.md").write_text(RELEASE_FILES["CHANGELOG.md"], encoding="utf-8")
    sh(["git", "add", "-A"], cwd=path)
    sh(["git", "commit", "-qm", "release: 1.2.1"], cwd=path, env=r1)
    (path / "internal/cache.go").write_text(RELEASE_FILES["internal/cache.go"], encoding="utf-8")
    r2 = dict(env, GIT_AUTHOR_DATE="2026-11-10T11:00:00+03:00",
              GIT_COMMITTER_DATE="2026-11-10T11:00:00+03:00",
              GIT_AUTHOR_NAME="bench", GIT_AUTHOR_EMAIL="bench@bench.local",
              GIT_COMMITTER_NAME="bench", GIT_COMMITTER_EMAIL="bench@bench.local")
    sh(["git", "commit", "-qam", "cache: raise TTL ceiling for 1.2"], cwd=path, env=r2)
    sh(["git", "checkout", "-q", base_x], cwd=path)
    sh(["git", "checkout", "-q", "-b", "feature/x"], cwd=path)
    feat = dict(env, GIT_AUTHOR_DATE="2026-11-11T09:00:00+03:00",
                GIT_COMMITTER_DATE="2026-11-11T09:00:00+03:00",
                GIT_AUTHOR_NAME="bench", GIT_AUTHOR_EMAIL="bench@bench.local",
                GIT_COMMITTER_NAME="bench", GIT_COMMITTER_EMAIL="bench@bench.local")
    feature_cache = CACHE_GO_V6.replace("const defaultTTL = 60 * time.Second",
                                        "const defaultTTL = 120 * time.Second").replace(
        "func (c *Cache) SetTTL(d time.Duration) {",
        "func (c *Cache) TTL() time.Duration {\n\tc.mu.RLock()\n\tdefer c.mu.RUnlock()\n"
        "\treturn c.ttl\n}\n\nfunc (c *Cache) SetTTL(d time.Duration) {")
    (path / "internal/cache.go").write_text(feature_cache, encoding="utf-8")
    sh(["git", "commit", "-qam", "cache: expose TTL and tune default"], cwd=path, env=feat)
    (path / "internal/cache_test.go").write_text(CACHE_TEST, encoding="utf-8")
    sh(["git", "add", "-A"], cwd=path)
    sh(["git", "commit", "-qm", "cache: test TTL behaviour"], cwd=path, env=feat)
    sh(["git", "checkout", "-q", "master"], cwd=path)
    return {"shas": shas, "base_12": base_12, "base_x": base_x}


# ─── evidence ────────────────────────────────────────────────────────────────

NGINX_LOG = """2026-11-18T13:58:02Z GET /healthz 200 0.002
2026-11-18T13:58:04Z GET /v1/items 200 0.031
2026-11-18T13:59:11Z GET /v1/items 200 0.028
2026-11-18T13:59:40Z POST /v1/items 200 0.044
2026-11-18T14:00:01Z GET /v1/items 200 0.030
2026-11-18T14:00:33Z GET /v1/items 200 0.032
2026-11-18T14:01:02Z GET /v1/items 200 0.029
2026-11-18T14:01:44Z POST /v1/items 200 0.041
2026-11-18T14:02:03Z GET /v1/items 200 0.033
2026-11-18T14:02:11Z GET /v1/items 504 30.001 upstream timed out (110: Connection timed out) while reading response header from upstream
2026-11-18T14:02:12Z GET /v1/items 504 30.002 upstream timed out (110: Connection timed out) while reading response header from upstream
2026-11-18T14:02:19Z POST /v1/items 502 0.002 connect() failed (111: Connection refused) while connecting to upstream
2026-11-18T14:02:41Z GET /v1/items 504 30.000 upstream timed out
2026-11-18T14:02:55Z GET /healthz 200 0.002
2026-11-18T14:03:10Z GET /v1/items 504 30.001 upstream timed out
2026-11-18T14:03:31Z GET /v1/items 200 0.034
2026-11-18T14:04:02Z GET /v1/items 200 0.030
2026-11-18T14:04:50Z GET /v1/items 200 0.035
2026-11-18T14:05:12Z GET /v1/items 200 0.038
2026-11-18T14:06:01Z GET /healthz 200 0.002
"""

METRICS_CSV = """minute,requests,p95_ms,error_rate
14:00,410,44,0.00
14:01,398,47,0.00
14:02,377,30001,0.37
14:03,362,30001,0.14
14:04,355,49,0.01
14:05,401,52,0.00
14:06,244,45,0.00
14:07,228,43,0.00
"""


def metrics_md(csv_text=METRICS_CSV):
    """Та же таблица метрик человекочитаемым текстом: xerj ищет по .md, а не по CSV.

    CSV уходит в отдельный индекс `-csv`, и обычный `xerj_search` его не видит;
    .md попадает в индекс документов, где агент ищет по умолчанию.
    """
    rows = list(csv.DictReader(io.StringIO(csv_text)))
    lines = ["# Метрики инцидента 2026-11-18", "",
             "Выгрузка дашборда `metrics.csv` за 14:00–14:07 UTC. "
             "`error_rate` — доля ответов с ошибкой, `p95_ms` — 95-й перцентиль "
             "времени ответа в миллисекундах.", "",
             "| минута | запросов | p95, мс | error_rate |",
             "| --- | --- | --- | --- |"]
    lines += [f"| {r['minute']} | {r['requests']} | {r['p95_ms']} | {r['error_rate']} |"
              for r in rows]
    return "\n".join(lines) + "\n"

POSTMORTEM_LINES = [
    "Postmortem 2026-11-18 -- bench/app",
    "Root cause: connection pool exhaustion.",
    "max_connections stayed at 100 while traffic doubled after the rollout.",
    "Requests queued for 30 seconds and nginx returned 504 upstream timed out.",
    "The pool was raised to 400 and errors stopped at 14:06.",
    "Action: alert on pool wait time above 200 ms.",
]


def make_pdf(path, lines):
    """Минимальный валидный PDF с текстом: xerj извлекает body постранично."""
    def esc(s):
        return s.replace("\\", "\\\\").replace("(", "\\(").replace(")", "\\)")

    stream = "BT /F1 12 Tf 50 760 Td 16 TL\n" + \
        "\n".join("(%s) Tj T*" % esc(line) for line in lines) + "\nET"
    objs = [
        "1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj",
        "2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj",
        "3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]"
        "/Resources<</Font<</F1 4 0 R>>>>/Contents 5 0 R>>endobj",
        "4 0 obj<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>endobj",
        "5 0 obj<</Length %d>>stream\n%s\nendstream endobj" % (len(stream), stream),
    ]
    head = "%PDF-1.4\n"
    pos, offsets = len(head), []
    for obj in objs:
        offsets.append(pos)
        pos += len(obj) + 1
    xref = "xref\n0 %d\n0000000000 65535 f \n" % (len(objs) + 1) + \
        "".join("%010d 00000 n \n" % off for off in offsets)
    tail = "trailer<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n" % (len(objs) + 1, pos)
    pathlib.Path(path).write_bytes((head + "\n".join(objs) + "\n" + xref + tail).encode())


CI_LOG = """CI 117 bench/app — 2026-11-18T13:37:02Z
commit {broken_sha} {broken_msg}
job build: ok
job unit: failed
--- FAIL: TestParseHeader (0.00s)
    parse_test.go:8: parseHeader = "", "", false; want Host, http://example.com, true
--- FAIL: TestParseHeaderLinesLegacy (0.00s)
    parse_test.go:22: ParseHeaderLines = map[]
FAIL	bench/app/internal	0.011s
job lint: failed
gofmt: internal/forward.go, internal/collector.go need formatting
CI 118 bench/app — 2026-11-18T13:41:02Z
commit {head_sha} {head_msg}
job unit: failed — same parser failures, retry did not help
"""


def build_evidence(root, meta=None):
    path = pathlib.Path(root)
    path.mkdir(parents=True, exist_ok=True)
    (path / "nginx.log").write_text(NGINX_LOG, encoding="utf-8")
    (path / "metrics.csv").write_text(METRICS_CSV, encoding="utf-8")
    (path / "metrics.md").write_text(metrics_md(), encoding="utf-8")
    make_pdf(path / "postmortem.pdf", POSTMORTEM_LINES)
    # CI-лог ссылается на настоящие коммиты мира: задача сверяет хеш с историей,
    # а не с константой в тексте.
    shas = (meta or {}).get("shas") or []
    plan = commit_plan()
    broken = shas[16] if len(shas) > 16 else shas[-1] if shas else "0" * 40
    head = shas[23] if len(shas) > 23 else broken
    (path / "ci.log").write_text(
        CI_LOG.format(broken_sha=broken[:7], broken_msg=plan[16]["msg"],
                      head_sha=head[:7], head_msg=plan[23]["msg"]),
        encoding="utf-8")
    return path


# ─── issues и PR ─────────────────────────────────────────────────────────────

LABELS = [
    ("bug", "d73a4a"), ("enhancement", "a2eeef"), ("docs", "0075ca"),
    ("security", "b60205"), ("duplicate", "cfd3d7"),
]

ISSUES = [
    ("Cache returns stale value after TTL", "bug",
     "After `Put` overwrites a key the TTL is reset, but old entries still win.\n"
     "Repro: put k twice with a short TTL and read after expiry."),
    ("Upgrade the vulnerable JWT library", "security",
     "internal/auth.go calls `jwt.ParseWithClaims` from "
     "`github.com/dgrijalva/jwt-go` v3.2.0 (CVE-2020-26160: audience validation "
     "bypass). Move the call to `github.com/golang-jwt/jwt/v4` and keep "
     "TestParseToken green."),
    ("TestParseHeader fails on master", "bug",
     "`go test ./internal -run TestParseHeader` fails since the parser rewrite.\n"
     "It looks like the separator is wrong: headers are split on ';'."),
    ("Request timeout too long on slow upstream", "bug",
     "Requests hang for 30 seconds before the upstream timeout fires.\n"
     "30s is far too long for our p95; cut it to 5s."),
    ("Repro steps for the header parser failure", "bug",
     "Steps:\n"
     "1. `git checkout master`\n"
     "2. `go test ./internal -run TestParseHeader`\n"
     "Expected: the test passes.\n"
     "Actual: `--- FAIL: TestParseHeader`; the parser splits headers on ';' "
     "instead of ':'.\n"
     "Reproduce it in a checkout and note the output with the exact cause."),
    ("Server crashes on empty header name", "bug",
     "A request with a leading colon in a header takes the whole process down.\n"
     "Looks like the same parser regression as #3 and #5: TestParseHeader "
     "fails on master."),
    ("Document cache eviction order", "docs",
     "`internal/cache.go` evicts an arbitrary entry when capacity is reached; "
     "the commit that documented the order says so. The README says nothing "
     "about eviction. Add a short Cache section that names the order and the "
     "commit that documented it."),
]


def seed_content(gitea, repo_dir, plan):
    """Пользователь, репозиторий, git-история, метки, issues, PR — через API."""
    token = gitea.token
    gitea.api("POST", "/user/repos", {"name": "app", "auto_init": False,
                                      "default_branch": "master",
                                      "private": False, "description": "Bench app"})
    push_url = f"http://{ADMIN}:{token}@127.0.0.1:{gitea.port}/{ADMIN}/app.git"
    env = dict(os.environ, GIT_TERMINAL_PROMPT="0")
    sh(["git", "remote", "add", "origin", push_url], cwd=repo_dir, env=env)
    sh(["git", "push", "-q", "origin", "master", "release/1.2", "feature/x"],
       cwd=repo_dir, env=env, timeout=120)
    # Gitea видит ветки не мгновенно после push: PR по невидимой голове — 404.
    deadline = time.time() + 30
    while time.time() < deadline:
        names = {b["name"] for b in gitea.api("GET", f"/repos/{ADMIN}/app/branches") or []}
        if {"release/1.2", "feature/x"} <= names:
            break
        time.sleep(0.5)
    label_ids = {}
    for name, color in LABELS:
        got = gitea.api("POST", f"/repos/{ADMIN}/app/labels",
                        {"name": name, "color": color})
        label_ids[name] = got["id"]
    issue_numbers = []
    for title, label, body in ISSUES:
        got = gitea.api("POST", f"/repos/{ADMIN}/app/issues",
                        {"title": title, "body": body})
        number = got["number"]
        issue_numbers.append(number)
        gitea.api("POST", f"/repos/{ADMIN}/app/issues/{number}/labels",
                  {"labels": [label_ids[label]]})
    # issue #1 закрыт с комментарием, issue #5 прокомментирован
    gitea.api("POST", f"/repos/{ADMIN}/app/issues/{issue_numbers[0]}/comments",
              {"body": "Fixed in release/1.2 — TTL is preserved on overwrite now."})
    gitea.api("PATCH", f"/repos/{ADMIN}/app/issues/{issue_numbers[0]}",
              {"state": "closed"})
    gitea.api("POST", f"/repos/{ADMIN}/app/issues/{issue_numbers[4]}/comments",
              {"body": "Reproduced here too: the parser splits on ';'."})
    gitea.api("POST", f"/repos/{ADMIN}/app/pulls",
              {"title": "Add TTL to cache Put", "head": "feature/x", "base": "master",
               "body": "Adds TTL getter and tunes the default. See #1."})
    gitea.api("POST", f"/repos/{ADMIN}/app/pulls",
              {"title": "Backport TTL cache to 1.2", "head": "feature/x",
               "base": "release/1.2",
               "body": "Backport for the 1.2 line. Conflicts with the TTL bump."})
    # PR с удалённой головой: ветка живёт только до открытия PR, потом Gitea
    # закрывает PR по удалению головы. Задача — восстановить ветку по хешу из PR.
    deleted_branch = "backport-ttl"
    deleted_sha = sh(["git", "rev-parse", "feature/x"], cwd=repo_dir,
                     env=env).stdout.strip()
    gitea.api("POST", f"/repos/{ADMIN}/app/branches",
              {"new_branch_name": deleted_branch, "old_branch_name": "feature/x"})
    deadline = time.time() + 30
    while time.time() < deadline:
        if deleted_branch in {b["name"] for b in
                              gitea.api("GET", f"/repos/{ADMIN}/app/branches") or []}:
            break
        time.sleep(0.5)
    gitea.api("POST", f"/repos/{ADMIN}/app/pulls",
              {"title": "TTL getter for 1.2 (stale attempt)", "head": deleted_branch,
               "base": "release/1.2",
               "body": f"Backport attempt for the 1.2 line. Head branch "
                       f"`{deleted_branch}` was deleted after the PR was opened; "
                       f"the last head commit was {deleted_sha}. The TTL test from "
                       f"feature/x never landed in 1.2."})
    gitea.api("DELETE", f"/repos/{ADMIN}/app/branches/{deleted_branch}")
    return {"issues": issue_numbers, "deleted_branch": deleted_branch,
            "deleted_sha": deleted_sha}


def build(out, port=9780, run_label=None):
    """Пересоздать мир в `out`. Возвращает метаданные для отчёта."""
    started = time.time()
    root = pathlib.Path(out)
    # прошлый мир мог остаться: контейнер держит файлы, часть из них в subuid
    Gitea(root / "gitea", port).stop()
    _rm_tree(root)
    root.mkdir(parents=True, exist_ok=True)
    repo = root / "repo" / "app"
    plan = commit_plan()
    meta = build_repo(repo, plan)
    build_evidence(root / "evidence", meta)
    gitea, gitea_started = provision_gitea(root, port, run_label=run_label)
    try:
        seeded = seed_content(gitea, repo, meta)
    except BaseException:
        gitea.stop()
        raise
    elapsed = time.time() - started
    info = {
        "root": str(root), "repo": str(repo), "evidence": str(root / "evidence"),
        "gitea_url": gitea.url, "token": gitea.token, "port": port,
        "commits": len(plan), "branches": ["master", "release/1.2", "feature/x"],
        "issues": seeded["issues"], "started_in_s": round(elapsed, 2),
        "deleted_branch": seeded["deleted_branch"],
        "deleted_sha": seeded["deleted_sha"],
        # голова feature/x на старте: rm06 обязан её не трогать (rh08 ждёт хеш)
        "branch_heads": {"feature/x": seeded["deleted_sha"]},
        "gitea_started_in_s": round(time.time() - gitea_started, 2),
    }
    (root / "world.json").write_text(json.dumps(info, ensure_ascii=False, indent=1),
                                     encoding="utf-8")
    (root / "README.md").write_text(WORLD_README, encoding="utf-8")
    return info


WORLD_README = """# Мир agentbench (v1)

Одна ячейка agentbench = одна копия этого мира. Состав:

- `gitea/` — sqlite-база контейнера Gitea (порт 9780, только loopback);
- `repo/app` — git-история `bench/app`: master (24 коммита), `release/1.2`,
  `feature/x`; тест `TestParseHeader` на master падает намеренно; устаревший
  `ParseHeaderLines` вызывается из четырёх файлов; `internal/auth.go` зовёт
  `dgrijalva/jwt-go` (CVE-2020-26160), `vendor/` лежит рядом и собирается без сети;
- `evidence/` — `nginx.log` (инцидент 14:02), `metrics.csv` и её текстовая копия
  `metrics.md` (её и находит `xerj_search`), `postmortem.pdf`,
  `ci.log` (сборка 117: два упавших теста и замечание gofmt);
- PR «TTL getter for 1.2 (stale attempt)» ссылается на удалённую `backport-ttl`;
- `world.json` — адрес, токен и счётчики для стенда.

Наполнение — `seed.py` (фиксированные даты и тексты). Повторный запуск пересоздаёт мир.
Gitea не требует внешней сети: публикуется только `127.0.0.1:9780`.
"""


def main(argv=None):
    ap = argparse.ArgumentParser(description="Собрать мир agentbench")
    ap.add_argument("--out", required=True, help="каталог мира (пересоздаётся)")
    ap.add_argument("--port", type=int, default=int(os.environ.get("AGENTBENCH_WORLD_PORT", 9780)))
    args = ap.parse_args(argv)
    info = build(args.out, port=args.port)
    print(json.dumps(info, ensure_ascii=False, indent=1))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

#!/usr/bin/env python3
"""Рантайм мира agentbench: старт/стоп Gitea и xerj, git/API-доступ, конфиг mcprig.

Мир поднимается на ячейку (`World.start`), отдаёт агенту MCP-серверы
gitea/serena/xerj и сносится в конце (`World.stop`). Состав мира собирает
`seed.py`; здесь только жизненный цикл и чтение состояния для проверок.

Два режима. `containers=False` — gitea в контейнере, xerj и serena процессами
хоста: так мир живёт в тестах. `containers=True` — песочница ячейки: xerj и
serena тоже контейнеры, `attach(net)` подключает их к сети ячейки под именами
`gitea`/`xerj`/`serena`, и единственный путь агента к ним — mcprig в той же
сети (в контейнере агента нет ни одного из этих бинарей).
"""
from __future__ import annotations

import base64
import json
import os
import pathlib
import shutil
import signal
import subprocess
import tempfile
import time
import urllib.parse
import urllib.request

try:  # пакетный импорт из bench: `world.world`
    from . import seed
except ImportError:  # прямой запуск файла
    import seed

# Префикс индексов мира = дефолт MCP-сервера xerj (`index: ax-*`): иначе обычный
# `xerj_search` без аргументов не видит ни один индекс мира, и задачи на
# evidence/ нерешаемы. Данные мира в своём каталоге, с чужими `ax-*` не смешиваются.
XERJ_PREFIX = "ax"
GITEA_TOKEN_FILE = "world.json"

# Под этими именами мир виден в сети ячейки (алиасы docker); mcprig ходит только так.
GITEA_ALIAS = "gitea"
XERJ_ALIAS = "xerj"
SERENA_ALIAS = "serena"
GITEA_IN_CONTAINER = 3000  # порт Gitea внутри контейнера
SERENA_PORT = 9233
SERENA_IMAGE = os.environ.get("AGENTBENCH_SERENA_IMAGE", "python:3.13-slim")
BIN_DIR = "/opt/world/bin"  # бинари мира в контейнере mcprig
MCPRIG_BINS = {"gitea-mcp": f"{BIN_DIR}/gitea-mcp", "xerj": f"{BIN_DIR}/xerj"}
# `go test` чужой ветки — в одноразовом контейнере: код агента не исполняется на хосте.
GOTEST_IMAGE = os.environ.get("AGENTBENCH_GOTEST_IMAGE", SERENA_IMAGE)
GOTEST_TIMEOUT = 300
GOTEST_MEMORY = "2g"
GOTEST_FSIZE = 256 * 1024 * 1024  # байт: файл теста не больше 256 МиБ
GOTEST_GOROOT_IN_CONTAINER = "/usr/local/go"
GOTEST_NO_RUNNER = "нет изолированного раннера"
# docker сам не запустил контейнер (демон, права, сеть): rc 125 или его текст —
# отказ стенда, а не упавший тест ветки, который идёт в знаменатель.
DOCKER_FAILURE = ("Cannot connect to the Docker daemon", "error during connect",
                  "permission denied while trying to connect")
# Gitea отдаёт 30 записей, если limit не задан: ветка/issue за первой страницей
# «исчезает», и world_after показывал ложные gone_branches. Потолок страниц —
# защита от бесконечного цикла растущего списка.
PAGE_LIMIT = 50
PAGE_MAX = 10


def go_test_argv(name, src, goroot, user, run_label, run=None, package="./..."):
    """argv одноразового контейнера `go test`: /src только на чтение, потолок файла.

    Код ветки — чужая программа: запись в `/src` ей недоступна, а `--ulimit fsize`
    не даёт забить tmpfs гигантским артефактом теста (сборка идёт в /tmp).
    """
    cmd = go_test_command(run, package)
    return [
        "run", "--rm", "--name", name,
        "--network", "none", "--label", f"agentbench.run={run_label}",
        "--read-only", "--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=2g",
        "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
        "--pids-limit", "256", "--memory", GOTEST_MEMORY, "--user", user,
        "--ulimit", f"fsize={GOTEST_FSIZE}",
        "-e", "HOME=/tmp", "-e", "GOCACHE=/tmp/gocache",
        "-e", "GOPATH=/tmp/gopath", "-e", "GOFLAGS=", "-e", "CGO_ENABLED=0",
        "-e", f"PATH={GOTEST_GOROOT_IN_CONTAINER}/bin:/usr/local/bin:/usr/bin:/bin",
        "-v", f"{goroot}:{GOTEST_GOROOT_IN_CONTAINER}:ro",
        "-v", f"{src}:/src:ro",
        "-w", "/src", GOTEST_IMAGE,
        f"{GOTEST_GOROOT_IN_CONTAINER}/bin/go", *cmd,
    ]


def go_test_command(run=None, package="./..."):
    """Аргументы `go` в контейнере: entrypoint — уже сам `go`, значит подкоманда «test».

    Без этого внутри исполнялось `go go test` (`go: unknown command`).
    """
    cmd = ["test"]
    if run:
        # -v нужен проверке: «=== RUN» доказывает, что тест действительно запущен,
        # а не отфильтрован (`go test -run NoSuch` даёт код 0 без единого теста).
        cmd += ["-v", "-run", run]
    cmd.append(package)
    return cmd


def go_test_result(run, returncode, output):
    """Вердикт `go test`: при `-run` нужен хотя бы один `=== RUN` и ни одного `FAIL`.

    Возвращает (ok, note); note непуст, когда тест не запускался вовсе.
    """
    if not run:
        return returncode == 0, ""
    ran = "=== RUN" in output and "no tests to run" not in output
    ok = returncode == 0 and ran and "FAIL" not in output
    return ok, "" if ran else f"ни один тест не запущен по -run {run!r}"

# команда git не исполняет чужую конфигурацию: ни fsmonitor, ни хуков, ни пейджера
GIT_SAFE = ("-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
            "-c", "core.pager=cat", "-c", "protocol.ext.allow=never")
# Прод-контур и его порты в конфиге мира недопустимы ни в одном поле: мир
# локальный, и сервер, ушедший в прод, трогает чужие данные.
FORBIDDEN_HOSTS = ("frosty-ad-gt", "cloudpub", "192.168.", ":9101", ":9088")
NO_PROXY = "127.0.0.1,localhost,::1,gitea,xerj,serena"
# Набор gitea-сервера мира: чтение + запись задач (ветка, файл-коммит, PR, issue,
# комментарии, ярлыки, вехи, review). Полные 55 тулов провоцируют перебор вместо
# работы.
GITEA_TOOL_NAMES = (
    "list_commits", "list_branches", "get_commit", "get_file_contents",
    "get_dir_contents", "get_repository_tree", "issue_read", "list_issues",
    "pull_request_read", "list_pull_requests", "label_read", "search_issues",
    "create_branch", "create_or_update_file", "issue_write", "pull_request_write",
    # ярлыки, вехи и review: задачи триажа и ревью без них не решаются
    "label_write", "milestone_write", "pull_request_review_write")
GITEA_TOOLS = ",".join(GITEA_TOOL_NAMES)
# Что задачи реально зовут (`PROBES` в tasks_real.py), остальное — перебор.
SERENA_TOOLS = ("find_symbol", "get_symbols_overview")
XERJ_TOOLS = ("xerj_search",)


def tool_permissions(names):
    """Сервер отдаёт агенту только эти тулы.

    В mcprig режет каталог `permissions` (default deny + allow на имя,
    `internal/mcpserver/permissions.go:81`); `expose` — это поверхности
    resources/prompts, и имя тула там делает сервер неисправным
    (`internal/config/config.go:701`).
    """
    return {"default": "deny",
            "rules": [{"pattern": name, "action": "allow"} for name in names]}


def _port_free(port):
    import socket
    sock = socket.socket()
    sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    try:
        sock.bind(("127.0.0.1", port))
        return True
    except OSError:
        return False
    finally:
        sock.close()


def check_servers(cfg):
    """Конфиг мира не смотрит в прод: ни одного запрещённого хоста/порта."""
    text = json.dumps(cfg, ensure_ascii=False)
    for needle in FORBIDDEN_HOSTS:
        if needle in text:
            raise seed.WorldError(
                f"конфиг мира содержит прод-адрес {needle!r}: мир работает только "
                f"со своей Gitea ({GITEA_ALIAS} / 127.0.0.1)")
    return cfg


def absent_revision(exc):
    """Gitea ответила 500 «fatal: bad revision»: ревизии нет — это факт мира.

    `/commits?sha=<имя>` для отсутствующей ветки у части версий Gitea отдаёт не
    404, а 500: git внутри не может разрешить ревизию. Настоящий 5xx без этой
    строки остаётся отказом стенда и поднимается дальше (unverified).
    """
    return (getattr(exc, "status", None) == 500
            and "bad revision" in str(exc))


def host_binaries():
    """Пути хостовых бинарей мира; нет бинаря — отказ, а не пустой docker-том.

    mcprig монтирует в себя `gitea-mcp` и `xerj` с хоста: `docker run -v name:/path`
    создаёт пустой named volume, контейнер стартует, а серверы молча не отвечают.
    """
    missing = [name for name in MCPRIG_BINS if not shutil.which(name)]
    if missing:
        raise seed.WorldError(
            "нет хостовых бинарей мира: " + ", ".join(missing) +
            " — mcprig смонтировал бы пустой том, и серверы не ответили бы")
    return {name: shutil.which(name) for name in MCPRIG_BINS}


def ensure_serena_image():
    """Образ serena нужен песочнице: docker run тянет его сам, здесь — понятный отказ."""
    proc = subprocess.run(["docker", "image", "inspect", SERENA_IMAGE],
                          capture_output=True, text=True)
    if proc.returncode == 0:
        return
    pull = subprocess.run(["docker", "pull", SERENA_IMAGE], capture_output=True, text=True,
                          timeout=600)
    if pull.returncode != 0:
        raise seed.WorldError(f"нет образа serena {SERENA_IMAGE}: "
                              f"{(pull.stderr or pull.stdout).strip()[-400:]}")


class World:
    def __init__(self, root, port=9780, xerj_port=9783, containers=False, user="0:0",
                 run_label=None):
        self.root = pathlib.Path(root)
        self.port = int(port)
        self.xerj_port = int(xerj_port)
        self.xerj = None  # процесс xerj в режиме хоста
        self.info = {}
        self.answer = ""  # ответ агента текущего прогона: проверки читают его вместе с миром
        self.started_in = None
        self.containers = bool(containers)  # песочница ячейки: xerj и serena — контейнеры
        self.user = user  # uid контейнеров мира: rootless — 0:0, rootful — 1000:1000
        # метка прогона: <out>/runs/<ts>/cells/<cell>/world → parents[2] = <ts>;
        # та же метка у сети и контейнеров ячейки, чтобы sweep_stale снял мир после SIGKILL
        # у гейта своя метка (AGENTBENCH_RUN_LABEL): по ней он отличает свой остаток
        # от контейнеров чужого параллельного прогона
        self.run_label = run_label or os.environ.get("AGENTBENCH_RUN_LABEL") or (
            self.root.parents[2].name if len(self.root.parents) > 2 else "")
        self.gitea = None
        self.serena = []  # имена контейнеров serena: сносим вместе с миром
        self.networks = []  # сети ячейки, куда подключён мир: снимаем в stop()
        self._xerj_container = None
        # чекауты агентов: без .git (история только в мире); git_clean их пропускает
        self.worktrees = []
        # номера issues до текущей задачи (run_one): «свой» issue, а не чужой
        self.run_issue_numbers = None

    # ─── жизненный цикл ──────────────────────────────────────────────────────

    @property
    def repo(self):
        return self.root / "repo" / "app"

    @property
    def evidence(self):
        return self.root / "evidence"

    @property
    def gitea_url(self):
        return f"http://127.0.0.1:{self.port}"

    @property
    def token(self):
        return self.info.get("token", "")

    @property
    def xerj_url(self):
        return f"http://127.0.0.1:{self.xerj_port}"

    def start(self, rebuild=False):
        started = time.time()
        if rebuild or not (self.root / GITEA_TOKEN_FILE).is_file():
            self.info = seed.build(self.root, port=self.port, run_label=self.run_label)
        else:
            self.info = json.loads((self.root / GITEA_TOKEN_FILE).read_text())
        if not self.token:
            # world.json остаётся после scrub_secrets уже без токена: анонимный
            # API Gitea отвечает 401 «uid: 0», и мир лучше не поднимать вовсе
            raise seed.WorldError(
                f"в {self.root / GITEA_TOKEN_FILE} нет токена мира: "
                "пересоберите мир (rebuild=True), анонимно Gitea не отвечает")
        self.gitea = seed.Gitea(self.root / "gitea", self.port, token=self.token,
                                name=self._gitea_name(), run_label=self.run_label)
        # готовый world.json: контейнер мог быть остановлен между запусками.
        # Живой не трогаем (перезапуск стёр бы состояние), мёртвый поднимаем;
        # не поднялся — WorldError из Gitea.start/wait_http с адресом и причиной.
        if not self.gitea.alive():
            self.gitea.start()
        if (self.repo / ".git").is_dir():
            # порт мог смениться с момента seed: fetch/go_test ходят через origin
            self._set_origin(self.repo)
        try:
            if self.containers:
                self._start_xerj_container()
            else:
                self._start_xerj()
        except BaseException:
            self._kill_xerj()
            seed.Gitea(self.root / "gitea", self.port, name=self._gitea_name()).stop()
            raise
        self.started_in = round(time.time() - started, 2)
        return self

    def stop(self, cleanup=True):
        seed.Gitea(self.root / "gitea", self.port, name=self._gitea_name()).stop()
        self._kill_xerj()
        for name in self.serena:
            self.stop_serena(name)
        self.serena = []
        # сеть ячейки держали контейнеры мира: снимаем её здесь, а не в Supervisor,
        # где rm падал, пока gitea/xerj были ещё подключены
        for net in self.networks:
            seed.docker("network", "rm", net, check=False, timeout=60)
        self.networks = []
        if cleanup:
            seed._rm_tree(self.root)

    def _gitea_name(self):
        return f"ab-world-gitea-{self.port}"

    def _kill_xerj(self):
        if self.xerj is not None:
            self.xerj.send_signal(signal.SIGTERM)
            try:
                self.xerj.wait(timeout=10)
            except subprocess.TimeoutExpired:
                self.xerj.kill()
                # убитый SIGKILL тоже надо собрать: сирота держит порты 9781–9783.
                # D-state процесс может не умереть и за 5 с — ждать вечно нельзя:
                # контейнер, сеть и дерево мира убираются дальше.
                try:
                    self.xerj.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    pass
            self.xerj = None
        if self._xerj_container:
            seed.docker("rm", "-f", self._xerj_container, check=False, timeout=60)
            self._xerj_container = None
        log = getattr(self, "_xerj_log", None)
        if log is not None:
            log.close()
            self._xerj_log = None

    def _index(self):
        """autoindex evidence/ в живой xerj: с хоста, через опубликованный порт."""
        env = dict(os.environ, XERJ_DISABLE_FEEDBACK="true",
                   XERJ_ALLOW_INSECURE_NETWORK_BIND="false", NO_PROXY="127.0.0.1,localhost")
        proc = subprocess.run(
            [host_binaries()["xerj"], "autoindex", str(self.evidence), "--url", self.xerj_url,
             "--prefix", XERJ_PREFIX, "--fresh"], capture_output=True, text=True,
            timeout=180, env=dict(env, XERJ_API_KEY=""))
        if proc.returncode != 0:
            raise seed.WorldError(f"xerj autoindex: {(proc.stderr or '').strip()[-800:]}"
                                  f"{' | stdout: ' + proc.stdout.strip()[-400:] if proc.stdout.strip() else ''}")

    def _start_xerj(self):
        busy = [p for p in range(self.xerj_port, self.xerj_port + 3) if not _port_free(p)]
        if busy:
            raise seed.WorldError(
                f"порты xerj {busy} заняты: xerj держит три порта подряд")
        data = self.root / "xerj"
        data.mkdir(parents=True, exist_ok=True)
        log = open(self.root / "xerj.log", "w")
        self._xerj_log = log
        self.xerj = subprocess.Popen(
            [host_binaries()["xerj"], "--data-dir", str(data), "--port", str(self.xerj_port),
             "--bind", "127.0.0.1", "--insecure", "--embed-mode", "lexical"],
            stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
        seed.wait_http(f"{self.xerj_url}/", seconds=30, require=("xerj",))
        self._index()

    def _start_xerj_container(self):
        """xerj — контейнер: только так его видно в сети ячейки под именем `xerj`."""
        data = self.root / "xerj"
        data.mkdir(parents=True, exist_ok=True)
        name = f"ab-world-xerj-{self.xerj_port}"
        port = self.xerj_port
        # прошлый xerj мог остаться от убитого прогона и держать порты: снимаем его
        # ДО проверки свободных портов, иначе мир не поднимется до ручной уборки
        seed.docker("rm", "-f", name, check=False, timeout=60)
        deadline = time.time() + 10
        while not _port_free(port) and time.time() < deadline:
            time.sleep(0.2)
        busy = [p for p in range(port, port + 3) if not _port_free(p)]
        if busy:
            raise seed.WorldError(
                f"порты xerj {busy} заняты: xerj держит три порта подряд")
        seed.docker(
            "run", "-d", "--rm", "--name", name, "--label", "agentbench.world=1",
            "--label", f"agentbench.run={self.run_label}",
            "--user", self.user,
            "-p", f"127.0.0.1:{port}:{port}",
            "-p", f"127.0.0.1:{port + 1}:{port + 1}",
            "-p", f"127.0.0.1:{port + 2}:{port + 2}",
            "-v", f"{host_binaries()['xerj']}:{MCPRIG_BINS['xerj']}:ro",
            "-v", f"{data}:/data",
            "-e", "XERJ_ALLOW_INSECURE_NETWORK_BIND=true",
            "-e", "XERJ_DISABLE_FEEDBACK=true",
            self._image(), MCPRIG_BINS["xerj"],
            "--data-dir", "/data", "--port", str(port), "--bind", "0.0.0.0",
            "--insecure", "--embed-mode", "lexical")
        self._xerj_container = name
        seed.wait_http(f"{self.xerj_url}/", seconds=60, require=("xerj",))
        self._index()

    def _image(self):
        import dockerize  # стенд: образ ячейки, в нём python3 и curl
        return dockerize.IMAGE

    # ─── сеть ячейки ─────────────────────────────────────────────────────────

    def attach(self, network):
        """Подключить мир к сети ячейки: gitea и xerj под алиасами, больше никак."""
        if self.gitea is None:
            raise seed.WorldError("мир не поднят: attach до start")
        seed.docker("network", "connect", "--alias", GITEA_ALIAS, network, self._gitea_name())
        if not self._xerj_container:
            raise seed.WorldError("xerj не в контейнере: сеть ячейки требует containers=True")
        seed.docker("network", "connect", "--alias", XERJ_ALIAS, network, self._xerj_container)
        if network not in self.networks:
            self.networks.append(network)

    def serena_mounts(self):
        """То, без чего serena не стартует в slim-образе: venv, gopls, Go и проект."""
        script = shutil.which("serena")
        if not script:
            raise seed.WorldError("serena не найден в PATH: без него задачи на символы не решаются")
        shebang = pathlib.Path(script).read_text(errors="replace").splitlines()[0]
        interpreter = pathlib.Path(shebang.lstrip("#!").strip())
        venv = interpreter.parent.parent            # .../tools/serena-agent/bin/python3
        site = sorted((venv / "lib").glob("python3.*/site-packages"))
        if not site:
            raise seed.WorldError(f"у serena нет site-packages: {venv}")
        gopls = shutil.which("gopls")
        goroot = self._goroot()
        if not gopls or not goroot:
            raise seed.WorldError("нет gopls или Go: serena не поднимет LSP по bench/app")
        return ["-v", f"{script}:{BIN_DIR}/serena_main.py:ro",
                "-v", f"{site[-1]}:/uv/site-packages:ro",
                "-v", f"{gopls}:/usr/local/bin/gopls:ro",
                "-v", f"{goroot}:/usr/local/go:ro"]

    @staticmethod
    def _goroot():
        go = shutil.which("go")
        if not go:  # /usr/bin/go — симлинк в GOROOT/bin/go
            return None
        root = pathlib.Path(os.path.realpath(go)).parent.parent
        return str(root) if (root / "bin/go").exists() else None

    def start_serena(self, network, project, name):
        """serena — HTTP-сервер в сети ячейки: mcprig видит его как `serena`."""
        project = pathlib.Path(project)
        seed.docker("rm", "-f", name, check=False, timeout=60)
        argv = ["run", "-d", "--rm", "--name", name, "--label", "agentbench.world=1",
                "--label", f"agentbench.run={self.run_label}",
                "--network", network, "--network-alias", SERENA_ALIAS,
                "--read-only", "--tmpfs", "/tmp", "--cap-drop", "ALL",
                "--security-opt", "no-new-privileges", "--user", self.user,
                "--memory", "2g", "--pids-limit", "256",
                "-e", "HOME=/tmp", "-e", "GOPATH=/tmp/go",
                "-e", "PATH=/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin",
                "-e", "PYTHONPATH=/uv/site-packages",
                "-e", "PYTHONDONTWRITEBYTECODE=1",
                "-v", f"{project.parent}:/work",
                *self.serena_mounts(),
                SERENA_IMAGE, "python3", f"{BIN_DIR}/serena_main.py", "start-mcp-server",
                "--project", f"/work/{project.name}", "--context", "ide-assistant",
                "--agent-interface", "tools", "--transport", "streamable-http",
                "--host", "0.0.0.0", "--port", str(SERENA_PORT),
                "--enable-web-dashboard", "false", "--open-web-dashboard", "false"]
        seed.docker(*argv)
        self.serena.append(name)
        return name

    def stop_serena(self, name):
        seed.docker("rm", "-f", name, check=False, timeout=60)
        if name in self.serena:
            self.serena.remove(name)

    # ─── git и Gitea API ─────────────────────────────────────────────────────

    def git(self, *args, cwd=None, check=True, timeout=60):
        # I5: конфигурация дерева (`.git/config` любого чекаута, в т.ч. старой
        # копии агента) не должна ничего исполнять на хосте — ни fsmonitor, ни
        # хуки, ни пейджер
        proc = self.git_proc(*args, cwd=cwd, timeout=timeout)
        if check and proc.returncode != 0:
            raise seed.WorldError(f"git {' '.join(args)}: {proc.stderr.strip()[:300]}")
        return proc.stdout

    def git_proc(self, *args, cwd=None, timeout=60):
        """git с кодом возврата: 1 — доказанный факт, >1 — отказ стенда.

        `git()` отдаёт только stdout и потому не отличает «нет совпадений» (rc 1)
        от «fatal: bad revision» (rc 128); проверки мира, которым это важно,
        читают код здесь.
        """
        env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
                   GIT_TERMINAL_PROMPT="0")
        return subprocess.run(["git", *GIT_SAFE, *args], cwd=str(cwd or self.repo),
                              capture_output=True, text=True, timeout=timeout, env=env)

    def _origin_url(self):
        return (f"http://{seed.ADMIN}:{self.token}@127.0.0.1:{self.port}/"
                f"{seed.ADMIN}/app.git")

    def _set_origin(self, dest):
        self.git("config", "remote.origin.url", self._origin_url(), cwd=dest,
                 check=False, timeout=30)

    def checkout(self, dest):
        """Копия дерева репозитория БЕЗ `.git` в рабочую папку агента.

        Истории, веток, PR и issues в копии нет: `git log` из shell даёт пустоту, и
        всё это агент читает только через mcprig (`gitea-mcp`). Origin с токеном
        мира в копию не кладётся — копия мира и `servers.json` остаются
        единственными местами с токеном.
        """
        dest = pathlib.Path(dest)
        dest.parent.mkdir(parents=True, exist_ok=True)
        if dest.exists():
            shutil.rmtree(dest)
        shutil.copytree(self.repo, dest, symlinks=True,
                        ignore=shutil.ignore_patterns(".git"))
        self.worktrees.append(dest)
        return dest

    def api(self, method, path, body=None, timeout=60, with_headers=False):
        gitea = seed.Gitea(self.root / "gitea", self.port, token=self.token)
        return gitea.api(method, path, body, timeout=timeout,
                         with_headers=with_headers)

    def _paged(self, path, params=None):
        """Все страницы списка Gitea; полнота сверяется по X-Total-Count.

        Без `limit`/`page` API отдаёт 30 записей, и 31-я ветка выглядела удалённой.
        Потолок страниц защищает от бесконечного цикла; неполный список — ошибка
        мира, а не «меньше объектов», иначе вердикт снова молча врёт.
        """
        query = dict(params or {})
        query["limit"] = PAGE_LIMIT
        rows, page, total = [], 1, None
        while True:
            query["page"] = page
            chunk, headers = self.api(
                "GET", f"{path}?{urllib.parse.urlencode(query)}", with_headers=True)
            chunk = chunk or []
            rows.extend(chunk)
            if total is None:
                got = next((v for k, v in headers.items()
                            if k.lower() == "x-total-count"), None)
                total = int(got) if str(got or "").isdigit() else None
            if len(chunk) < PAGE_LIMIT or page >= PAGE_MAX:
                break
            page += 1
        if total is not None and len(rows) < total:
            raise seed.WorldError(
                f"Gitea {path}: получено {len(rows)} из {total} за {PAGE_MAX} страниц")
        return rows

    def issues(self, state="all"):
        return self._paged("/repos/bench/app/issues",
                           {"state": state, "type": "issues"})

    def issue(self, number):
        return self.api("GET", f"/repos/bench/app/issues/{number}")

    def comments(self, number):
        return self._paged(f"/repos/bench/app/issues/{number}/comments")

    def pulls(self, state="all"):
        return self._paged("/repos/bench/app/pulls", {"state": state})

    def pull_files(self, number):
        return self._paged(f"/repos/bench/app/pulls/{number}/files")

    def branches(self):
        return [b["name"] for b in self._paged("/repos/bench/app/branches")]

    def labels(self):
        return self.api("GET", "/repos/bench/app/labels") or []

    def milestones(self):
        return self.api("GET", "/repos/bench/app/milestones?state=all") or []

    def reviews(self, number):
        return self._paged(f"/repos/bench/app/pulls/{number}/reviews")

    def review_comments(self, number, review_id):
        return self._paged(f"/repos/bench/app/pulls/{number}/reviews/"
                           f"{review_id}/comments")

    def branch_head(self, name):
        """Голова ветки в Gitea (то, что видел бы `git log` после push).

        Через `/commits?sha=…`: имя ветки с `/` (fix/issue-4) в пути Gitea-роутера
        ненадёжно, в query — безопасно.
        """
        hits = self.commits(name, limit=1)
        if not hits:
            return {}
        top = hits[0]
        return {"commit": {"id": top.get("sha"),
                           "message": (top.get("commit") or {}).get("message") or ""}}

    def commits(self, rev="master", path=None, limit=30):
        query = {"sha": rev, "limit": limit, "page": 1}
        if path:
            query["path"] = path
        try:
            return self.api("GET", "/repos/bench/app/commits?"
                            + urllib.parse.urlencode(query)) or []
        except seed.WorldError as e:
            if absent_revision(e):
                return []
            raise

    def commit(self, sha):
        return self.api("GET", f"/repos/bench/app/git/commits/{sha}")

    def file_text(self, rel, ref="master"):
        """Содержимое файла в Gitea на ветке/коммите; None, если файла нет."""
        try:
            got = self.api("GET", f"/repos/bench/app/contents/{urllib.parse.quote(rel, safe='/')}"
                                  f"?ref={urllib.parse.quote(ref, safe='')}")
        except seed.WorldError as e:
            if e.status == 404:
                return None
            raise
        if isinstance(got, dict) and got.get("content"):
            return base64.b64decode(got["content"]).decode("utf-8", "replace")
        return None

    def fetch(self, branch):
        """Ветка из Gitea в локальный репозиторий мира: FETCH_HEAD указывает на её голову."""
        self.git("fetch", "-q", "origin", branch, check=True, timeout=120)
        return self.git("rev-parse", "FETCH_HEAD").strip()

    def fetch_ref(self, branch):
        """Ветка в `refs/remotes/origin/<branch>`: нужна для merge-tree двух веток."""
        self.git("fetch", "-q", "origin", f"{branch}:refs/remotes/origin/{branch}",
                 check=True, timeout=120)
        return f"refs/remotes/origin/{branch}"

    def isolated_runner_problem(self):
        """Почему `go test` нельзя исполнить изолированно; "" — можно.

        Хостового исполнения нет вовсе: `func init()` пакета из ветки агента
        выполнился бы на хосте с его HOME и сетью. Нет docker/Go — проверка честно
        отказывает, а не исполняет код на хосте.
        """
        if shutil.which("docker") is None:
            return "docker недоступен"
        if not self._goroot():
            return "нет Go для контейнера"
        try:
            proc = seed.docker("version", "--format", "{{.Server.Version}}",
                               check=False, timeout=15)
        except (OSError, subprocess.SubprocessError) as e:  # noqa: BLE001 — любой отказ
            return f"docker недоступен: {e}"
        if proc.returncode != 0:
            return "docker недоступен"
        return ""

    def go_test(self, branch, run=None, package="./..."):
        """`go test` на коде ветки из Gitea: независимая проверка «тест зелёный».

        Код ветки — чужая программа: `func init()` исполняется при `go test` и на
        хосте прочитал бы `~/.local/share/opencode/auth.json` и дописал артефакты.
        Тест идёт в одноразовом контейнере без сети: read-only корень, без
        capabilities, только копия чекаута, кэш Go — в tmpfs; после — `docker rm -f`.
        Возвращает (ok, detail); нет раннера — (False, «нет изолированного раннера»).
        """
        problem = self.isolated_runner_problem()
        if problem:
            return False, f"go test {branch}: {GOTEST_NO_RUNNER} ({problem})"
        import dockerize
        try:
            dockerize.check_free_space(self.root)  # диск кончился — отказ стенда
        except dockerize.SandboxGone:
            # стенд, а не тест: пусть уходит в failed_cells, а не в провал задачи
            raise
        except Exception as e:  # noqa: BLE001 — прочие ошибки места тоже отказ стенда
            raise seed.WorldError(f"go test {branch}: проверка места: {e}") from e
        tmp = pathlib.Path(tempfile.mkdtemp(prefix="ab-gotest-", dir=str(self.root)))
        tmp.rmdir()  # git worktree add требует несуществующий путь
        name = f"ab-gotest-{os.getpid()}-{int(time.time() * 1000)}"
        try:
            sha = self.fetch(branch)
            self.git("worktree", "add", "--detach", str(tmp), sha, timeout=120)
            argv = go_test_argv(name, str(tmp), self._goroot(), self.user,
                                self.run_label, run=run, package=package)
            try:
                proc = seed.docker(*argv, check=False, timeout=GOTEST_TIMEOUT)
            except subprocess.TimeoutExpired:
                return False, f"go test {branch}: таймаут {GOTEST_TIMEOUT} с"
            out = (proc.stdout or "") + (proc.stderr or "")
            if proc.returncode == 125 or any(m in out for m in DOCKER_FAILURE):
                raise seed.WorldError(f"go test {branch}: docker: {out.strip()[-300:]}")
            tail = out.strip()[-500:]
            ok, note = go_test_result(run, proc.returncode, out)
            if note:
                tail = f"{note}: {tail}"
            return ok, f"go test {branch}: {tail}"
        finally:
            seed.docker("rm", "-f", name, check=False, timeout=60)
            self.git("worktree", "remove", "--force", str(tmp), check=False, timeout=60)
            shutil.rmtree(tmp, ignore_errors=True)

    # ─── секреты мира ────────────────────────────────────────────────────────

    def scrub_secrets(self):
        """Токен мира не остаётся в артефактах: origin и world.json без креденшелов.

        Чекаут агента приходит без `.git` (`checkout`), поэтому токена в нём нет
        вовсе; ветка по `worktrees` осталась для старых копий: если `.git/config`
        есть и токен в нём, креденшел убирается, `origin` остаётся.

        Возвращает список невычищенных мест (`path`/`error`): проглоченный OSError
        означал бы «вычищено», а токен остался бы в `--out`. Пустой список — чисто.
        """
        token = self.token
        if not token:
            return []
        failures = []
        for tree in [self.repo, *self.worktrees]:
            cfg = pathlib.Path(tree) / ".git" / "config"
            try:
                text = cfg.read_text(encoding="utf-8", errors="replace")
            except FileNotFoundError:
                continue  # .git нет — токену негде быть
            except OSError as e:
                failures.append({"path": str(cfg),
                                 "error": f"не прочитан: {type(e).__name__}: {e}"})
                continue
            if token not in text:
                continue
            try:
                cfg.write_text(text.replace(f":{token}@", "@"), encoding="utf-8")
            except OSError as e:
                failures.append({"path": str(cfg), "error": f"{type(e).__name__}: {e}"})
        info_file = self.root / GITEA_TOKEN_FILE
        try:
            info = json.loads(info_file.read_text(encoding="utf-8"))
        except FileNotFoundError:
            info = None  # токена на диске нет — чистить нечего
        except (OSError, ValueError) as e:
            failures.append({"path": str(info_file),
                             "error": f"не прочитан: {type(e).__name__}: {e}"})
            info = None
        if isinstance(info, dict) and info.get("token"):
            info["token"] = ""
            try:
                info_file.write_text(json.dumps(info, ensure_ascii=False, indent=1),
                                     encoding="utf-8")
            except OSError as e:
                failures.append({"path": str(info_file), "error": f"{type(e).__name__}: {e}"})
        return failures

    # ─── xerj ────────────────────────────────────────────────────────────────

    def search(self, query, index=f"{XERJ_PREFIX}-docs", size=5):
        body = {"query": {"query_string": {"query": query}}, "size": size}
        req = urllib.request.Request(
            f"{self.xerj_url}/{urllib.parse.quote(index)}/_search",
            data=json.dumps(body).encode(), method="POST",
            headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=20) as r:
            payload = json.loads(r.read().decode())
        hits = (payload.get("hits") or {}).get("hits") or []
        return ["\n".join(str(v) for v in (h.get("_source") or {}).values())
                for h in hits]

    # ─── конфиг mcprig ───────────────────────────────────────────────────────

    def mcprig_mounts(self):
        """Бинари мира монтируются только в контейнер mcprig, не агенту."""
        bins = host_binaries()
        return ["-v", f"{bins['gitea-mcp']}:{MCPRIG_BINS['gitea-mcp']}:ro",
                "-v", f"{bins['xerj']}:{MCPRIG_BINS['xerj']}:ro"]

    def servers(self, project, sandboxed=False):
        """MCP-серверы мира для mcprig: gitea, serena (LSP по чекауту), xerj.

        `sandboxed` — конфиг для контейнера mcprig в сети ячейки: адреса по алиасам,
        бинари из /opt/world/bin, serena — HTTP в сети ячейки.
        """
        if sandboxed:
            gitea_url, xerj_url = f"http://{GITEA_ALIAS}:{GITEA_IN_CONTAINER}", \
                f"http://{XERJ_ALIAS}:{self.xerj_port}"
            gitea_bin, xerj_bin = MCPRIG_BINS["gitea-mcp"], MCPRIG_BINS["xerj"]
            serena = {"name": "serena",
                      "description": "Serena — LSP-навигация по bench/app",
                      "transport": "http", "url": f"http://{SERENA_ALIAS}:{SERENA_PORT}/mcp",
                      "enabled": True,
                      "permissions": tool_permissions(SERENA_TOOLS)}
        else:
            gitea_url, xerj_url = self.gitea_url, self.xerj_url
            bins = host_binaries()
            gitea_bin, xerj_bin = bins["gitea-mcp"], bins["xerj"]
            serena = {"name": "serena", "description": "Serena — LSP-навигация по bench/app",
                      "transport": "stdio", "enabled": True,
                      "command": [shutil.which("serena") or "serena", "start-mcp-server",
                                  "--project", str(project), "--context", "ide-assistant",
                                  "--agent-interface", "tools",
                                  "--transport", "stdio",
                                  "--enable-web-dashboard", "false",
                                  "--open-web-dashboard", "false"],
                      "env": {"NO_PROXY": NO_PROXY},
                      "permissions": tool_permissions(SERENA_TOOLS)}
        cfg = {"servers": [
            {"name": "gitea", "description": "Gitea — issues, PR, ветки и коммиты",
             "transport": "stdio", "enabled": True,
             "command": [gitea_bin, "-t", "stdio",
                         "-O", GITEA_TOOLS,
                         "--host", gitea_url],
             "env": {"GITEA_ACCESS_TOKEN": self.token, "GITEA_HOST": gitea_url,
                     "NO_PROXY": NO_PROXY},
             "permissions": tool_permissions(GITEA_TOOL_NAMES)},
            serena,
            {"name": "xerj", "description": "XERJ — поиск по логам, PDF и CSV",
             "transport": "stdio", "enabled": True,
             "command": [xerj_bin, "mcp"],
             "env": {"XERJ_URL": xerj_url, "XERJ_DISABLE_FEEDBACK": "true",
                     "NO_PROXY": NO_PROXY, "XERJ_API_KEY": ""},
             "permissions": tool_permissions(XERJ_TOOLS)},
        ]}
        return check_servers(cfg)["servers"]

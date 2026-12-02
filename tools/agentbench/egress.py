#!/usr/bin/env python3
"""Egress-прокси ячейки: разрешён только `CONNECT` к хостам из allowlist.

Живёт в контейнере `agentbench-egress-<id>`, подключённом и к внутренней сети
ячейки, и к обычному bridge: у агента нет маршрута наружу, единственный выход —
этот прокси. Разрешающий список, а не чёрный: `AGENTBENCH_EGRESS_ALLOW` через
запятую, по умолчанию `opencode.ai` (провайдер модели).

`AGENTBENCH_EGRESS_PLAIN` — пары `host:port` через запятую, которым разрешён
прямой HTTP в absolute-form (без CONNECT): это LAN-эндпоинты вроде эмбеддингов
mcprig. Приватный адрес открывается только для перечисленных пар; пусто —
absolute-form отбивается, как раньше.

`AGENTBENCH_EGRESS_CHAIN` — `host:port` вышестоящего HTTP-прокси: разрешённые
CONNECT-тоннели идут через него (`CONNECT host:port`), когда провайдер блокирует
прямой адрес стенда. Allowlist и проверка приватности остаются до цепочки, а
absolute-form LAN-пары цепочку не используют.

    python3 egress.py --port 3128
"""
from __future__ import annotations

import argparse
import ipaddress
import os
import socket
import sys
import threading

DEFAULT_ALLOW = ("opencode.ai",)
ALLOW_ENV = "AGENTBENCH_EGRESS_ALLOW"
DEFAULT_PORTS = (443,)
PORTS_ENV = "AGENTBENCH_EGRESS_PORTS"
PLAIN_ENV = "AGENTBENCH_EGRESS_PLAIN"
PLAIN_FROM_ENV = "AGENTBENCH_EGRESS_PLAIN_FROM"
PLAIN_PATH_ENV = "AGENTBENCH_EGRESS_PLAIN_PATH"
DEFAULT_PLAIN_PATH = "/v1/embeddings"
CHAIN_ENV = "AGENTBENCH_EGRESS_CHAIN"
MAX_HEAD = 8192
HEADER_TIMEOUT = 2.0
# Простой апстрима в тоннеле: легитимная пауза модели — десятки секунд, хвост до
# двух минут. Меньше — снова рвёт ответ (ECONNRESET), поэтому 180 с и закрытие.
IDLE_TIMEOUT = 180.0
# На один адрес из ответа DNS: мёртвый SYN не должен повесить тоннель, когда
# рабочий второй. 2 × 8 с укладываются в `curl -m 20` пробы egress (dockerize).
CONNECT_TIMEOUT = 8.0
NUMERIC_CHARS = set("0123456789abcdefx.")
HEAD_STATUS = b"HTTP/1.1 403 Forbidden\r\n"
BAD_STATUS = b"HTTP/1.1 400 Bad Request\r\n"
PLAIN_DENIED = "agentbench: прямой HTTP разрешён только конвейеру"


class DnsFailure(Exception):
    """DNS-сбой резолва: причина отказа, отличная от приватного адреса."""


def allowlist():
    """Разрешённые хосты egress: `AGENTBENCH_EGRESS_ALLOW` через запятую."""
    raw = os.environ.get(ALLOW_ENV)
    names = DEFAULT_ALLOW if raw is None or not raw.strip() else raw.split(",")
    out = []
    for name in names:
        host = normalize_host(name.strip())
        if host and host not in out:
            out.append(host)
    return tuple(out)


def allow_problems():
    """Неразбираемые элементы `ALLOW`: запуск стенда отказывает, а не молчит.

    Иначе кривое имя (`bad name`) просто выбрасывалось, allowlist оказывался пуст,
    и агент видел «egress только к » без единого намёка на причину.
    """
    raw = os.environ.get(ALLOW_ENV)
    if raw is None or not raw.strip():
        return []
    bad = []
    for part in raw.split(","):
        text = part.strip()
        if text and not normalize_host(text):
            bad.append(text)
    # запятые без единого хоста дают тот же пустой allowlist, что и кривое имя
    return bad or ([] if allowlist() else [raw.strip()])


def allow_ports():
    """Разрешённые порты: `AGENTBENCH_EGRESS_PORTS` через запятую, по умолчанию 443.

    Порт из allowlist хоста не открывает: `CONNECT opencode.ai:22` виснет на connect
    к чужому сервису, поэтому список портов такой же явный, как список хостов.
    """
    raw = os.environ.get(PORTS_ENV)
    parts = (DEFAULT_PORTS if raw is None or not raw.strip()
             else tuple(p.strip() for p in raw.split(",")))
    out = []
    for part in parts:
        text = str(part).strip()
        if text.isdigit() and 1 <= int(text) <= 65535 and int(text) not in out:
            out.append(int(text))
    return tuple(out)


def ports_problems():
    """Неразбираемые элементы `PORTS`: запуск стенда отказывает, а не молчит.

    Иначе кривой порт (`22x`, `0`, `70000`) выбрасывался, allow_ports оказывался
    пуст или уже задуманного, и агент видел «egress только на порты » без причины.
    """
    raw = os.environ.get(PORTS_ENV)
    if raw is None or not raw.strip():
        return []
    bad = []
    for part in raw.split(","):
        text = part.strip()
        if not text:
            # «443,» — опечатка, а не второй порт: пустой элемент не пропускаем
            bad.append("<пустой>")
            continue
        if not (text.isdigit() and 1 <= int(text) <= 65535):
            bad.append(text)
    # запятые без единого порта дают тот же пустой список, что и кривой порт
    return bad or ([] if allow_ports() else [raw.strip()])


def normalize_host(raw):
    """Имя хоста → канонический вид; None — форма недопустима (fail closed).

    `lower()`, без хвостовой точки, IDNA для имён; числовые формы (`0`,
    `0177.0.0.1`, `0x7f.1`) считаются адресами, а не именами; пробел внутри —
    не имя.
    """
    host = (raw or "").strip().lower().rstrip(".")
    if not host or "@" in host or any(ch.isspace() for ch in host):
        return None
    if numeric := numeric_address(host):
        return numeric
    if ":" in host:  # IPv6 без скобок
        try:
            ipaddress.IPv6Address(host)
        except ValueError:
            return None
        return host
    try:
        host = host.encode("idna").decode("ascii").lower().rstrip(".")
    except UnicodeError:
        return None
    return host or None


def numeric_address(host):
    """Числовая форма IPv4 (`0`, `0177.0.0.1`, `0x7f.1`) → str(ip), иначе None."""
    if not host or not set(host) <= NUMERIC_CHARS:
        return None
    parts = host.split(".")
    if len(parts) > 4 or any(not part for part in parts):
        return None
    values = []
    for part in parts:
        try:
            if part.startswith("0x"):
                values.append(int(part, 16))
            elif len(part) > 1 and part.startswith("0"):
                values.append(int(part, 8))
            else:
                values.append(int(part))
        except ValueError:
            return None
    if any(value > 255 for value in values[:-1]):
        return None
    try:
        if len(values) == 1:  # inet_aton: целое число — весь адрес
            return str(ipaddress.ip_address(values[0]))
        if len(values) == 4:
            octets = values
        else:
            # последняя часть занимает все оставшиеся байты: 127.1 → 127.0.0.1
            width = 4 - len(values) + 1
            last = values[-1]
            if last >= 256 ** width:
                return None
            octets = values[:-1] + [(last >> (8 * (width - 1 - i))) & 255
                                    for i in range(width)]
        return str(ipaddress.IPv4Address(".".join(str(v) for v in octets)))
    except ValueError:
        return None


def split_target(raw):
    """`host:port` (IPv6 в скобках и без) → (host, port); None — не разобрать."""
    text = raw.strip()
    if text.startswith("["):
        end = text.find("]")
        if end < 0:
            return None
        host, rest = text[1:end], text[end + 1:]
        if not rest.startswith(":"):
            return None
        port = rest[1:]
    else:
        host, sep, port = text.rpartition(":")
        if not sep:
            return None
    if not host or not port.isdigit():
        return None
    number = int(port)
    return (host, number) if 1 <= number <= 65535 else None


def plain_targets():
    """Пары `host:port` с прямым HTTP: `AGENTBENCH_EGRESS_PLAIN` через запятую."""
    raw = os.environ.get(PLAIN_ENV) or ""
    out = []
    for part in raw.split(","):
        parsed = split_target(part)
        if parsed is None:
            continue
        name = normalize_host(parsed[0])
        if name and (name, parsed[1]) not in out:
            out.append((name, parsed[1]))
    return tuple(out)


def plain_problems():
    """Неразбираемые элементы `PLAIN` и кривой `PLAIN_PATH`: запуск стенда отказывает."""
    raw = os.environ.get(PLAIN_ENV) or ""
    bad = []
    for part in raw.split(","):
        text = part.strip()
        if not text:
            continue
        parsed = split_target(text)  # IPv6 в скобках разбирается, как и в CONNECT
        if parsed is None or any(ch.isspace() for ch in text) \
                or not normalize_host(parsed[0]):
            bad.append(text)
    path = (os.environ.get(PLAIN_PATH_ENV) or "").strip()
    # "/" открыл бы весь хост: путь конвейера должен называть эндпоинт, не корень
    if path and (not path.startswith("/") or not path.strip("/")):
        bad.append("%s=%s" % (PLAIN_PATH_ENV, path))
    return bad


def plain_from():
    """Адрес конвейера, которому открыт absolute-form, или None (fail closed)."""
    return normalize_host(os.environ.get(PLAIN_FROM_ENV) or "")


def plain_path():
    """Путь эндпоинта конвейера: `AGENTBENCH_EGRESS_PLAIN_PATH` или `/v1/embeddings`."""
    path = (os.environ.get(PLAIN_PATH_ENV) or "").strip()
    return path if path.startswith("/") else DEFAULT_PLAIN_PATH


def plain_path_ok(path):
    """Путь конвейера: ровно эндпоинт или его подпуть, без `..` и пустых сегментов."""
    expected = plain_path().rstrip("/") or "/"
    path = path.split("?", 1)[0]
    if "//" in path or ".." in path.split("/"):
        return False
    return path == expected or path.rstrip("/").startswith(
        expected.rstrip("/") + "/")


def url_host(host):
    """Хост для URL проверки: IPv6 — в скобках."""
    return f"[{host}]" if ":" in host else host


def chain_target():
    """Вышестоящий HTTP-прокси `AGENTBENCH_EGRESS_CHAIN=host:port` или None.

    Через цепочку идут только одобренные CONNECT-тоннели: allowlist, порты и
    проверка приватности уже позади, и цепочка — единственный выход, если
    провайдер блокирует адрес стенда. Absolute-form LAN-пары идут напрямую.
    """
    parsed = split_target(os.environ.get(CHAIN_ENV) or "")
    if parsed is None:
        return None
    name = normalize_host(parsed[0])
    return (name, parsed[1]) if name else None


def tunnel_authority(head):
    """`host:port` из строки CONNECT — то, что уходит вышестоящему прокси."""
    line = head.lstrip(b"\r\n").split(b"\r\n", 1)[0]
    return line.split()[1].decode("latin-1")


def chain_refusal(authority, status):
    """Причина отказа вышестоящего прокси: его строка статуса, а не молчание."""
    line = status.split(b"\r\n", 1)[0].decode("latin-1").strip() or "без ответа"
    return "agentbench: вышестоящий прокси отказал %s на CONNECT %s" % (line, authority)


def plain_addresses(host, port):
    """Адрес пары из списка: приватный здесь разрешён, кроме списка его не пускает никто.

    IPv4 вперёд, как у CONNECT: в песочнице нет IPv6-маршрута, и первый AAAA
    подвесил бы прямой запрос на таймаут.
    """
    try:
        infos = socket.getaddrinfo(host, port, proto=socket.IPPROTO_TCP)
    except OSError:
        return None
    addresses = []
    for info in infos:
        try:
            addr = str(ipaddress.ip_address(info[4][0]))
        except ValueError:
            return None
        if addr not in addresses:
            addresses.append(addr)
    return preferred(addresses) if addresses else None


def public_addresses(host, port=443):
    """Публичные адреса имени (список) или None: любой приватный — отказ целиком.

    DNS-сбой — исключение `DnsFailure`, а не `None`: у отказа «имя не
    разрешается» должна быть своя причина, а не «резолвится в приватный адрес».
    Это единственный резолв: адрес, проверенный здесь, идёт в connect, а не имя,
    иначе проверялся бы один адрес, а соединялись с другим (DNS rebinding).
    """
    try:
        infos = socket.getaddrinfo(host, port, proto=socket.IPPROTO_TCP)
    except OSError as e:
        raise DnsFailure(str(e)) from e
    addresses = []
    for info in infos:
        try:
            addr = ipaddress.ip_address(info[4][0])
        except ValueError:
            return None
        if not addr.is_global:
            return None
        if str(addr) not in addresses:
            addresses.append(str(addr))
    return addresses or None


def preferred(addresses):
    """IPv4 вперёд: в песочнице нет IPv6-маршрута, CONNECT на 2a06:… висит до таймаута."""
    for addr in addresses:
        if ipaddress.ip_address(addr).version == 4:
            return addr
    return addresses[0]


def resolves_public(host, port=443):
    """Обёртка для совместимости: все адреса публичные (DNS-сбой — исключение)."""
    return public_addresses(host, port) is not None


def check_request(head):
    """(причина отказа | None, (ip, port) | None). Разрешён только CONNECT к allowlist."""
    if b"\r\n" not in head:
        return "заголовок не завершён за %d байт" % MAX_HEAD, None
    line = head.lstrip(b"\r\n").split(b"\r\n", 1)[0]
    if not line.strip():
        return "пустая строка запроса", None
    parts = line.split()
    if not parts or parts[0] != b"CONNECT":
        return "разрешён только CONNECT", None
    if len(parts) != 3 or not parts[2].startswith(b"HTTP/"):
        return "CONNECT только в форме CONNECT host:port HTTP/1.x", None
    target = parts[1]
    if b"@" in target:
        return "userinfo в CONNECT не поддерживается", None
    parsed = split_target(target.decode("latin-1"))
    if parsed is None:
        return "нужен явный host:port", None
    host, port = parsed
    name = normalize_host(host)
    if name is None:
        return "недопустимое имя хоста", None
    allowed = allowlist()
    if name not in allowed:
        return "agentbench: egress только к %s" % ", ".join(allowed), None
    ports = allow_ports()
    if port not in ports:
        return "agentbench: egress только на порты %s" % ", ".join(map(str, ports)), None
    try:
        addresses = public_addresses(name, port)
    except DnsFailure as e:
        return "agentbench: %s не разрешается (%s)" % (name, e), None
    if not addresses:
        return "agentbench: %s резолвится в приватный адрес" % name, None
    # все адреса ответа, IPv4 вперёд: мёртвый первый IP не отменяет рабочий второй
    addresses = sorted(addresses,
                       key=lambda addr: ipaddress.ip_address(addr).version != 4)
    return None, (addresses, port)


HOP_HEADERS = (b"proxy-connection:", b"connection:", b"proxy-authorization:",
               b"keep-alive:", b"te:", b"trailer:", b"upgrade:")


def forward_head(method, target, version, rest, authority):
    """Заголовок для апстрима: строка в origin-form, соединение закрывается.

    `Connection: close` — чтобы апстрим закрыл поток после ответа и pump не ждал
    простоя. Заголовки прокси-соединения клиента апстриму не нужны; `Host`
    переписывается на authority из абсолютной формы (проверенную пару), иначе
    клиент выбирал бы виртуальный хост на том же адресе. `Transfer-Encoding`
    не вырезаем: ею задана разметка тела.
    """
    block, _, body = rest.partition(b"\r\n\r\n")
    headers = [line for line in block.split(b"\r\n")
               if line and not line.lower().startswith(HOP_HEADERS + (b"host:",))]
    headers.append(b"Host: " + authority.encode("latin-1"))
    headers.append(b"Connection: close")
    return b"%s %s %s\r\n%s\r\n\r\n%s" % (method, target, version,
                                          b"\r\n".join(headers), body)


def route(head, peer=None):
    """(причина | None, (ip, port) | None, заголовок апстрима | None).

    Третий элемент None — тоннель CONNECT; иначе запрос отдаётся апстриму как есть,
    уже переписанным из absolute-form. Прямой HTTP открыт одной паре из
    `AGENTBENCH_EGRESS_PLAIN`, и только конвейеру: POST, путь эндпоинта, адрес
    источника `AGENTBENCH_EGRESS_PLAIN_FROM`. Это единственное место, где
    приватный адрес пускают.
    """
    if b"\r\n" not in head:
        return "заголовок не завершён за %d байт" % MAX_HEAD, None, None
    line, _, rest = head.lstrip(b"\r\n").partition(b"\r\n")
    parts = line.split()
    if not parts:
        return "пустая строка запроса", None, None
    if parts[0] == b"CONNECT":
        reason, address = check_request(head)
        return reason, address, None
    if b"\r\n\r\n" not in head:  # без пустой строки тело склеилось бы с заголовком
        return "заголовок не завершён за %d байт" % MAX_HEAD, None, None
    if len(parts) != 3 or not parts[2].startswith(b"HTTP/"):
        return "разрешён только CONNECT или absolute-form http://", None, None
    method, target, version = parts
    text = target.decode("latin-1")
    if text[:7].lower() != "http://":
        return "разрешён только CONNECT или absolute-form http://", None, None
    authority, _, path = text[7:].partition("/")
    parsed = split_target(authority)
    if parsed is None:
        return "absolute-form требует явный host:port", None, None
    name = normalize_host(parsed[0])
    if name is None:
        return "недопустимое имя хоста", None, None
    targets = plain_targets()
    allowed_from = plain_from()
    if ((name, parsed[1]) not in targets or not allowed_from or peer != allowed_from
            or method != b"POST" or not plain_path_ok("/" + path)):
        return PLAIN_DENIED, None, None
    address = plain_addresses(name, parsed[1])
    if address is None:
        return PLAIN_DENIED, None, None
    head_out = forward_head(method, b"/" + path.encode("latin-1"), version, rest, authority)
    return None, (address, parsed[1]), head_out


def egress_denied(head):
    """Причина отказа прокси или None. Разрешён только CONNECT к allowlist-хосту."""
    return check_request(head)[0]


def forbidden(head):
    """True — запрос отбить. Обёртка над `egress_denied` для таблицы тестов."""
    return egress_denied(head) is not None


def refusal(reason, status=HEAD_STATUS):
    """403 (или 400) с телом-причиной: агент видит, куда ему можно, а не пустой сброс."""
    body = reason.encode("utf-8")
    return (status + b"Content-Type: text/plain; charset=utf-8\r\n"
            b"Content-Length: %d\r\n\r\n" % len(body)) + body


def bad_status(head):
    """400 на незавершённый absolute-form; осознанный отказ — 403."""
    line = head.lstrip(b"\r\n").split(b"\r\n", 1)[0].split()
    if line and line[0] != b"CONNECT" and b"\r\n\r\n" not in head:
        return BAD_STATUS
    return HEAD_STATUS


def read_head(conn):
    """Заголовок до `\\r\\n\\r\\n`; больше `MAX_HEAD` или таймаут — что успели."""
    conn.settimeout(HEADER_TIMEOUT)
    data = b""
    while b"\r\n\r\n" not in data and len(data) < MAX_HEAD:
        chunk = conn.recv(MAX_HEAD - len(data))
        if not chunk:
            break
        data += chunk
    return data


def pump(src, dst):
    try:
        while data := src.recv(65536):
            dst.sendall(data)
    except socket.timeout:
        print("egress: тоннель закрыт по простою", file=sys.stderr, flush=True)
    except OSError:
        pass
    finally:
        try:
            dst.shutdown(socket.SHUT_WR)
        except OSError:
            pass


def handle(conn, client):
    try:
        try:
            head = read_head(conn)
        except socket.timeout:  # заголовок не доехал: 400, а не молчание
            conn.sendall(refusal("заголовок не завершён за %d байт" % MAX_HEAD,
                                 BAD_STATUS))
            return
        reason, address, head_out = route(head, peer=client[0] if client else None)
        if reason:
            conn.sendall(refusal(reason, bad_status(head)))
            return
        # 2 с из read_head на клиентском сокете не должны течь в тоннель: тишина
        # модели рвала ответ апстрима (ECONNRESET). На апстриме — только idle-предел.
        conn.settimeout(None)
        chain = chain_target() if head_out is None else None
        if chain is not None:
            targets = [chain]
        elif head_out is None:  # CONNECT: весь ответ DNS, IPv4 вперёд
            targets = [(addr, address[1]) for addr in address[0]]
        else:  # absolute-form: ровно проверенная пара
            targets = [address]
        upstream, target, error = None, targets[-1], None
        for target in targets:
            try:
                upstream = socket.create_connection(target, timeout=CONNECT_TIMEOUT)
                break
            except OSError as e:
                error = e
        if upstream is None:
            conn.sendall(refusal("agentbench: %s:%d недоступен (%s)"
                                 % (target[0], target[1], error)))
            return
        upstream.settimeout(IDLE_TIMEOUT)
        if chain is not None:
            authority = tunnel_authority(head)
            encoded = authority.encode("latin-1")
            upstream.sendall(b"CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n"
                             % (encoded, encoded))
            try:
                status = read_head(upstream)
            except (socket.timeout, ConnectionResetError) as e:
                # вышестоящий прокси молчит или обрывает ответ на CONNECT: клиент
                # должен увидеть причину, а не пустой сброс от проглоченного OSError
                kind = "оборвал ответ" if isinstance(e, ConnectionResetError) else "не ответил"
                conn.sendall(refusal(f"вышестоящий прокси {kind}"))
                upstream.close()
                return
            if not (status.startswith(b"HTTP/1.1 200")
                    or status.startswith(b"HTTP/1.0 200")):
                conn.sendall(refusal(chain_refusal(authority, status)))
                upstream.close()
                return
            upstream.settimeout(IDLE_TIMEOUT)  # read_head ставит 2 с
            conn.sendall(b"HTTP/1.1 200 Connection Established\r\n\r\n")
        elif head_out is None:
            conn.sendall(b"HTTP/1.1 200 Connection Established\r\n\r\n")
        else:
            upstream.sendall(head_out)
        back = threading.Thread(target=pump, args=(upstream, conn), daemon=True)
        back.start()
        pump(conn, upstream)
        back.join(timeout=30)
        upstream.close()
    except OSError:
        pass
    finally:
        try:
            conn.close()
        except OSError:
            pass


def serve(port=3128, host="0.0.0.0"):
    server = socket.create_server((host, port))
    chain = chain_target()
    print(f"agentbench egress {host}:{port} allow={','.join(allowlist())} "
          f"plain={','.join('%s:%d' % pair for pair in plain_targets()) or '-'} "
          f"chain={('%s:%d' % chain) if chain else '-'}",
          file=sys.stderr, flush=True)
    while True:
        conn, _ = server.accept()
        threading.Thread(target=handle, args=(conn, conn.getpeername()),
                         daemon=True).start()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=3128)
    parser.add_argument("--host", default="0.0.0.0")
    args = parser.parse_args()
    serve(args.port, args.host)


if __name__ == "__main__":
    main()

"""Egress-прокси: заголовок апстриму и выбор адреса. Без Docker и без сети хоста."""

import io
import os
import socket
import sys
import unittest
from unittest import mock

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

import egress


class UpstreamResetTest(unittest.TestCase):
    """P1-17: сброс при чтении ответа вышестоящего прокси — отказ, не пустая тишина."""

    def test_reset_on_connect_reply_is_refused(self):
        sent = []

        class Sock:
            def __init__(self, incoming=b""):
                self.incoming = incoming

            def recv(self, size):
                data, self.incoming = self.incoming, b""
                if not data:
                    raise AssertionError("recv после заголовка")
                return data

            def sendall(self, data):
                sent.append(bytes(data))

            def settimeout(self, value):
                pass

            def shutdown(self, how):
                pass

            def close(self):
                pass

        class Upstream(Sock):
            def recv(self, size):
                raise ConnectionResetError("reset by upstream proxy")

        conn = Sock(b"CONNECT example.com:443 HTTP/1.1\r\n"
                    b"Host: example.com:443\r\n\r\n")
        with mock.patch.object(egress, "route",
                               return_value=(None, ("example.com", 443), None)), \
                mock.patch.object(egress, "chain_target",
                                  return_value=("upstream", 3128)), \
                mock.patch.object(egress.socket, "create_connection",
                                  return_value=Upstream()):
            egress.handle(conn, ("192.0.2.1", 1234))
        text = b"".join(sent)
        self.assertIn(b"403", text)
        self.assertIn("оборвал ответ".encode(), text)


class AddressFallbackTest(unittest.TestCase):
    """Мёртвый первый IP не отменяет рабочий второй: перебираются все адреса DNS."""

    class Conn:
        def __init__(self):
            self.sent = []
            self.incoming = b"CONNECT opencode.ai:443 HTTP/1.1\r\n\r\n"

        def recv(self, size):
            data, self.incoming = self.incoming, b""
            return data

        def sendall(self, data):
            self.sent.append(bytes(data))

        def settimeout(self, value):
            pass

        def shutdown(self, how):
            pass

        def close(self):
            pass

    def handle(self, addresses, create):
        conn = self.Conn()
        with mock.patch.object(egress, "route",
                               return_value=(None, (addresses, 443), None)), \
                mock.patch.object(egress, "chain_target", return_value=None), \
                mock.patch.object(egress.socket, "create_connection",
                                  side_effect=create) as connect:
            egress.handle(conn, ("10.0.0.5", 1234))
        return conn, connect

    def test_dead_first_address_does_not_fail_the_tunnel(self):
        upstream = mock.Mock()
        upstream.recv.return_value = b""
        conn, connect = self.handle(["192.0.2.1", "93.184.216.34"],
                                    [OSError("timed out"), upstream])
        self.assertEqual([c.args[0] for c in connect.call_args_list],
                         [("192.0.2.1", 443), ("93.184.216.34", 443)])
        self.assertEqual({c.kwargs["timeout"] for c in connect.call_args_list},
                         {egress.CONNECT_TIMEOUT})
        self.assertIn(b"HTTP/1.1 200 Connection Established", b"".join(conn.sent))

    def test_all_dead_addresses_refuse(self):
        conn, connect = self.handle(["192.0.2.1", "192.0.2.2"],
                                    OSError("timed out"))
        self.assertEqual(connect.call_count, 2)
        text = b"".join(conn.sent)
        self.assertIn(b"403", text)
        self.assertIn("недоступен".encode(), text)


class ResolveFailureTest(unittest.TestCase):
    """DNS-сбой — своя причина отказа, а не «приватный адрес»; отказ fail closed."""

    def check(self, head=b"CONNECT opencode.ai:443 HTTP/1.1\r\n\r\n"):
        env = {egress.ALLOW_ENV: "opencode.ai", egress.PORTS_ENV: "443"}
        with mock.patch.dict(os.environ, env, clear=False):
            return egress.check_request(head)

    def test_dns_failure_has_its_own_reason(self):
        with mock.patch.object(egress.socket, "getaddrinfo",
                               side_effect=socket.gaierror(-2, "Name or service not known")):
            reason, address = self.check()
        self.assertIsNone(address)
        self.assertIn("не разрешается", reason)
        self.assertNotIn("приватный адрес", reason)

    def test_private_address_keeps_its_reason(self):
        with mock.patch.object(egress, "public_addresses", return_value=None):
            reason, address = self.check()
        self.assertIsNone(address)
        self.assertIn("приватный адрес", reason)


class ForwardHeadTest(unittest.TestCase):
    def test_host_is_rewritten_to_the_checked_authority(self):
        rest = (b"Host: evil.example\r\nX-Test: 1\r\n"
                b"Proxy-Authorization: Basic c2VjcmV0\r\n\r\nbody")
        head = egress.forward_head(b"POST", b"/v1/embeddings", b"HTTP/1.1", rest,
                                   "127.0.0.1:8787")
        self.assertIn(b"Host: 127.0.0.1:8787\r\n", head)
        self.assertNotIn(b"evil.example", head)
        self.assertNotIn(b"Proxy-Authorization", head)
        self.assertIn(b"X-Test: 1", head)
        self.assertIn(b"Connection: close", head)
        self.assertTrue(head.endswith(b"\r\n\r\nbody"))

    def test_transfer_encoding_survives(self):
        rest = b"Host: x\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n"
        head = egress.forward_head(b"POST", b"/v1/embeddings", b"HTTP/1.1", rest,
                                   "127.0.0.1:8787")
        self.assertIn(b"Transfer-Encoding: chunked", head)


class PlainAddressTest(unittest.TestCase):
    def test_ipv4_goes_first_even_when_aaaa_is_returned_first(self):
        infos = [(10, 1, 6, "", ("2a06:98c1:3120::1", 443, 0, 0)),
                 (2, 1, 6, "", ("104.18.0.1", 443))]
        with mock.patch.object(egress.socket, "getaddrinfo", return_value=infos):
            self.assertEqual(egress.plain_addresses("opencode.ai", 443), "104.18.0.1")


class PlainProblemsTest(unittest.TestCase):
    def problems(self, value):
        with mock.patch.dict(os.environ, {"AGENTBENCH_EGRESS_PLAIN": value}):
            return egress.plain_problems()

    def test_ipv6_pair_is_accepted(self):
        self.assertEqual(self.problems("[::1]:8787"), [])

    def test_unbracketed_ipv6_with_port_is_accepted_too(self):
        self.assertEqual(self.problems("::1:8787"), [])

    def test_missing_port_is_rejected(self):
        self.assertEqual(self.problems("127.0.0.1"), ["127.0.0.1"])

    def test_space_is_rejected(self):
        self.assertEqual(self.problems("127.0.0.1:8787 "), [])

    def test_root_path_is_rejected(self):
        """plain_path="/" открыл бы весь хост: путь обязан называть эндпоинт."""
        with mock.patch.dict(os.environ, {"AGENTBENCH_EGRESS_PLAIN_PATH": "/"}):
            self.assertTrue(egress.plain_problems())
        with mock.patch.dict(os.environ, {"AGENTBENCH_EGRESS_PLAIN_PATH": "/v1/embeddings"}):
            self.assertEqual(egress.plain_problems(), [])


class AllowProblemsTest(unittest.TestCase):
    def problems(self, value):
        with mock.patch.dict(os.environ, {"AGENTBENCH_EGRESS_ALLOW": value}):
            return egress.allow_problems()

    def test_name_with_space_is_rejected(self):
        self.assertEqual(self.problems("bad name"), ["bad name"])

    def test_host_and_ip_are_accepted(self):
        self.assertEqual(self.problems("opencode.ai"), [])
        self.assertEqual(self.problems("127.0.0.1"), [])

    def test_empty_falls_back_to_default(self):
        self.assertEqual(self.problems(""), [])

    def test_commas_without_a_host_are_rejected(self):
        # пустой allowlist в контейнере стал бы дефолтом opencode.ai — это отказ
        self.assertEqual(self.problems(","), [","])
        self.assertEqual(self.problems(" , "), [","])

    def test_bad_allowlist_stops_bench_before_cells(self):
        """bench.main отказывает кодом 2 до ячеек, а не собирает пустой env."""
        import bench  # noqa: PLC0415 — только для проверки гейта запуска
        import types  # noqa: PLC0415
        for value in ("bad name", ","):
            with mock.patch.dict(os.environ, {"AGENTBENCH_EGRESS_ALLOW": value}), \
                    mock.patch.object(bench.sandbox, "plain_problems", return_value=[]), \
                    mock.patch("sys.stderr", new=io.StringIO()), \
                    mock.patch.object(bench, "build_args",
                                      return_value=types.SimpleNamespace(dry_run=False)):
                self.assertEqual(bench.main([]), 2, value)


class PortsProblemsTest(unittest.TestCase):
    """`AGENTBENCH_EGRESS_PORTS`: неразбираемый порт — отказ, а не тихий выброс."""

    def problems(self, value):
        with mock.patch.dict(os.environ, {"AGENTBENCH_EGRESS_PORTS": value}):
            return egress.ports_problems()

    def test_valid_ports_are_accepted(self):
        self.assertEqual(self.problems("443,8443"), [])

    def test_zero_and_out_of_range_are_rejected(self):
        self.assertEqual(self.problems("0"), ["0"])
        self.assertEqual(self.problems("70000"), ["70000"])
        self.assertEqual(self.problems("443,22x"), ["22x"])

    def test_commas_without_a_port_are_rejected(self):
        self.assertEqual(self.problems(","), ["<пустой>", "<пустой>"])
        # один пустой элемент — уже ошибка: «443,» читалось как «только 443»
        self.assertEqual(self.problems("443,"), ["<пустой>"])
        self.assertEqual(self.problems(",443"), ["<пустой>"])
        self.assertEqual(self.problems("443,,8443"), ["<пустой>"])

    def test_bad_ports_stop_bench_before_cells(self):
        import bench  # noqa: PLC0415
        import types  # noqa: PLC0415
        with mock.patch.dict(os.environ, {"AGENTBENCH_EGRESS_PORTS": "22x"}), \
                mock.patch.object(bench.sandbox, "plain_problems", return_value=[]), \
                mock.patch.object(bench.sandbox, "allow_problems", return_value=[]), \
                mock.patch("sys.stderr", new=io.StringIO()), \
                mock.patch.object(bench, "build_args",
                                  return_value=types.SimpleNamespace(dry_run=False)):
            self.assertEqual(bench.main([]), 2)


class PlainRouteTest(unittest.TestCase):
    """Прямой HTTP открыт только объявленной паре и только POST на путь эндпоинта."""

    def route(self, head, peer="10.0.0.5"):
        env = {"AGENTBENCH_EGRESS_PLAIN": "127.0.0.1:8787",
               "AGENTBENCH_EGRESS_PLAIN_FROM": "10.0.0.5"}
        with mock.patch.dict(os.environ, env), \
                mock.patch.object(egress, "plain_addresses", return_value="127.0.0.1"):
            return egress.route(head, peer=peer)

    def test_post_to_endpoint_is_forwarded_with_checked_host(self):
        head = (b"POST http://127.0.0.1:8787/v1/embeddings HTTP/1.1\r\n"
                b"Host: other.example\r\nContent-Length: 2\r\n\r\n{}")
        reason, address, out = self.route(head)
        self.assertIsNone(reason)
        self.assertEqual(address, ("127.0.0.1", 8787))
        self.assertIn(b"Host: 127.0.0.1:8787\r\n", out)
        self.assertNotIn(b"other.example", out)

    def test_wrong_peer_and_other_path_are_denied(self):
        head = (b"POST http://127.0.0.1:8787/v1/embeddings HTTP/1.1\r\n"
                b"Host: x\r\n\r\n")
        self.assertEqual(self.route(head, peer="10.0.0.6")[0], egress.PLAIN_DENIED)
        other = head.replace(b"/v1/embeddings", b"/admin")
        self.assertEqual(self.route(other)[0], egress.PLAIN_DENIED)


if __name__ == "__main__":
    unittest.main()

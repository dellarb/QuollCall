# SPDX-License-Identifier: MIT
import json
import logging
import os
import socket
import threading
import time
from pathlib import Path

import pytest

from quollcall import (BusyError, CancelledError, Client, Config, ConfigError, DeliveryUncertainError, DifficultyError,
                       Feedback, PayloadError, ResponseError, identity)
from conftest import wait_for


def qdir(tmp_path, product="sample"):
    return tmp_path / "quollcall" / product


def test_config_validation(tmp_path):
    base = dict(product="p", version="1", origin="https://c.example.com", data_dir=tmp_path)
    Client(Config(**base))
    Client(Config(**{**base, "origin": "https://c.example.com/"}))
    bad = [
        {"origin": ""}, {"origin": "http://c.example.com"}, {"origin": "http://127.0.0.1:1"},  # http needs opt-in
        {"origin": "http://c.example.com", "allow_local_http": True}, {"origin": "https://u:p@c.example.com"},
        {"origin": "https://c.example.com/x"}, {"origin": "https://c.example.com?x=1"}, {"origin": "https://c.example.com#f"},
        {"origin": "ftp://c.example.com"}, {"product": "Bad"}, {"version": ""}, {"environment": "A B"},
        {"deployment": "A B"}, {"data_dir": ""}, {"interval": 0.5}, {"interval": 31 * 86400}, {"interval": True},
        {"difficulty": 27}, {"difficulty": -1}, {"difficulty": 24, "max_difficulty": 23}, {"max_difficulty": 27},
        {"proof_timeout": 0}, {"proof_timeout": 121}, {"max_proof_hashes": (1 << 29) + 1},
    ]
    for override in bad:
        with pytest.raises(ConfigError):
            Client(Config(**{**base, **override}))
    Client(Config(**{**base, "origin": "http://127.0.0.1:9", "allow_local_http": True}))
    Client(Config(**{**base, "origin": "http://localhost:9", "allow_local_http": True}))


def test_no_activity_before_consent(make_client, collector, tmp_path):
    calls = []
    c = make_client(interval=1)
    c.set_metrics_provider(lambda: calls.append(1) or {"a": 1})
    c.start()
    time.sleep(0.3)
    c.set_consent(0, 0)
    c.set_consent(-1, 1)  # invalid -> disabled
    c.set_consent(True, 1)
    time.sleep(0.1)
    assert not collector.requests and not calls and not (tmp_path / "quollcall").exists()
    assert c.preview_telemetry(1, 1, {"a": 1})["metrics"] == {"a": 1}
    assert not (tmp_path / "quollcall").exists() and not calls


def test_opt_in_reports_once_with_provider_data(make_client, collector, tmp_path):
    c = make_client(deployment="docker", exclude_platform=False, exclude_uptime=False)
    c.set_metrics_provider(lambda: {"requests_total": 3, "flag": True})
    c.set_errors_provider(lambda: {"timeout": 2})
    c.set_consent(level=2, policy_version=5)
    c.start()
    assert wait_for(lambda: collector.requests)
    time.sleep(0.2)
    assert len(collector.requests) == 1
    r = collector.requests[0]
    data = r["env"]["data"]
    assert r["path"] == "/v1/telemetry" and r["env"]["product"] == "sample" and r["env"]["version"] == "1.0"
    assert data["consent_level"] == 2 and data["consent_version"] == 5 and data["deployment"] == "docker"
    assert data["metrics"] == {"requests_total": 3, "flag": True} and data["errors"] == {"timeout": 2}
    assert data["environment"] == "self-hosted" and "/" in data["platform"] and data["uptime_seconds"] >= 0
    assert len(data["session_id"]) == 32 and data["session_id"] != "0" * 32
    for banned in ("host", "hostname", "ip"):
        assert banned not in data
    # state files exist with private modes
    assert oct(os.stat(qdir(tmp_path) / "identity").st_mode & 0o777) == "0o600"
    sched = json.loads((qdir(tmp_path) / "schedule.json").read_text())
    assert sched["version"] == "1.0" and "not_before" not in sched


def test_exclusions(make_client, collector):
    c = make_client()
    c.set_consent(1, 1)
    c.start()
    assert wait_for(lambda: collector.requests)
    data = collector.requests[0]["env"]["data"]
    assert "platform" not in data and "uptime_seconds" not in data


def test_do_not_track_overrides_consent(make_client, collector, tmp_path, monkeypatch):
    for value in ("1", "true", "TRUE", " 1 "):
        monkeypatch.setenv("DO_NOT_TRACK", value)
        c = make_client()
        c.set_consent(1, 1)
        c.start()
        time.sleep(0.2)
        c.stop()
        assert not collector.requests and not (tmp_path / "quollcall").exists()
    monkeypatch.setenv("DO_NOT_TRACK", "0")
    c = make_client()
    c.set_consent(1, 1)
    c.start()
    assert wait_for(lambda: collector.requests)


def test_withdrawal_aborts_in_flight_request(make_client, collector):
    collector.delay = 3
    c = make_client()
    c.set_consent(1, 1)
    c.start()
    assert collector.arrived.wait(5)
    began = time.monotonic()
    c.set_consent(0, 0)
    c.stop(timeout=3)
    assert time.monotonic() - began < 1.5
    time.sleep(0.2)
    assert len(collector.requests) == 1  # no retry after withdrawal


def test_withdrawal_during_provider_discards_result(make_client, collector):
    release, entered = threading.Event(), threading.Event()

    def provider():
        entered.set()
        release.wait(5)
        return {"a": 1}

    c = make_client()
    c.set_metrics_provider(provider)
    c.set_consent(1, 1)
    c.start()
    assert entered.wait(5)
    c.set_consent(0, 0)
    release.set()
    c.stop(timeout=3)
    assert not collector.requests


def test_automatic_delivery_logs_only_the_outcome(make_client, caplog):
    """A failed or accepted report is reported to the log, without payload detail."""
    from quollcall.client import _Worker

    caplog.set_level(logging.INFO, logger="quollcall")
    cases = [
        (None, logging.INFO, "telemetry report accepted by QuollCall"),
        (ResponseError(403, "ingestion_disabled"), logging.WARNING,
         "telemetry delivery not confirmed: ResponseError (HTTP 403, ingestion_disabled)"),
        (ResponseError(503, ""), logging.WARNING,
         "telemetry delivery not confirmed: ResponseError (HTTP 503, no collector code)"),
        (DeliveryUncertainError("private request details"), logging.WARNING,
         "telemetry delivery not confirmed: DeliveryUncertainError"),
        (CancelledError("consent changed"), None, None),
        (RuntimeError("secret detail"), logging.WARNING, "telemetry report failed: RuntimeError"),
    ]
    for error, level, expected in cases:
        c = make_client()
        c.set_consent(2, 1)
        worker = _Worker()

        def report(*args, _error=error):
            worker.stop.set()
            if _error is not None:
                raise _error

        caplog.clear()
        c._report = report
        c._loop(worker)
        records = [r for r in caplog.records if r.name == "quollcall"]
        if level is None:
            assert records == [], records  # cancellation is not a delivery failure
        else:
            assert [(r.levelno, r.getMessage()) for r in records] == [(level, expected)]
        # Never leak provider values or the installation identifier.
        assert "secret detail" not in caplog.text
        assert "private request details" not in caplog.text


def test_provider_exception_skips_report_and_worker_survives(make_client, collector):
    n = []

    def provider():
        n.append(1)
        if len(n) == 1:
            raise RuntimeError("secret detail")
        return {"a": 1}

    c = make_client(interval=1)
    c.set_metrics_provider(provider)
    c.set_consent(1, 1)
    c.start()
    assert wait_for(lambda: len(n) >= 1)
    assert not collector.requests
    c.set_consent(2, 1)  # re-consent forces an immediate attempt
    assert wait_for(lambda: collector.requests)


def test_start_stop_idempotent_and_context_manager(make_client):
    c = make_client()
    c.stop()
    c.start()
    c.start()
    c.stop()
    c.stop()
    c.start()
    c.stop()
    with make_client() as c2:
        assert c2._worker is not None
    assert c2._worker is None


def test_restart_guard_and_version_change(make_client, collector):
    c = make_client(interval=3600)
    c.set_consent(1, 1)
    c.start()
    assert wait_for(lambda: collector.requests)
    c.stop()
    # same version restarts within the guard window: coalesced
    c2 = make_client(interval=3600)
    c2.set_consent(1, 1)
    c2.start()
    time.sleep(0.4)
    c2.stop()
    assert len(collector.requests) == 1
    # a new version reports immediately
    c3 = make_client(interval=3600, version="2.0")
    c3.set_consent(1, 1)
    c3.start()
    # version change does not bypass the guard in Go either unless attempted version differs
    assert wait_for(lambda: len(collector.requests) == 2)
    assert collector.requests[1]["env"]["version"] == "2.0"


def test_periodic_reports_with_same_identity_and_session(make_client, collector):
    c = make_client(interval=1)
    c.set_consent(1, 1)
    c.start()
    assert wait_for(lambda: len(collector.requests) >= 2, 8)
    a, b = collector.requests[:2]
    assert a["env"]["public_key"] == b["env"]["public_key"]
    assert a["env"]["data"]["session_id"] == b["env"]["data"]["session_id"]
    assert a["env"]["submission_id"] != b["env"]["submission_id"]


def test_retry_keeps_identical_signed_bytes(make_client, collector):
    collector.script = [(503, {}, '{"code":"unavailable"}'), (201, {}, '{"status":"accepted"}')]
    c = make_client()
    c.send_feedback(Feedback(message="hello", type="bug", subject="s"))
    assert len(collector.requests) == 2
    assert collector.requests[0]["body"] == collector.requests[1]["body"]
    assert collector.requests[0]["sig"] == collector.requests[1]["sig"]
    assert collector.requests[0]["env"]["data"] == {"type": "bug", "subject": "s", "message": "hello"}


def test_retry_gives_up_after_three_attempts(make_client, collector):
    collector.script = [(503, {}, '{"code":"unavailable"}')] * 3
    c = make_client()
    # The collector answered, but an earlier attempt may have been stored, so the
    # final outcome is uncertain rather than a definite failure.
    with pytest.raises(DeliveryUncertainError) as e:
        c.send_feedback(Feedback(message="hello"))
    assert isinstance(e.value.__cause__, ResponseError)
    assert e.value.__cause__.status == 503 and e.value.__cause__.code == "unavailable"
    assert len(collector.requests) == 3
    assert len({r["body"] for r in collector.requests}) == 1  # identical signed bytes


def test_definitive_errors_do_not_retry(make_client, collector):
    for status, code in ((400, "invalid_payload"), (401, "invalid_signature"), (403, "blocked"), (409, "submission_conflict")):
        collector.requests.clear()
        collector.script = [(status, {}, json.dumps({"code": code}))]
        with pytest.raises(ResponseError) as e:
            make_client().send_feedback(Feedback(message="hello"))
        assert e.value.status == status and e.value.code == code and len(collector.requests) == 1


def test_malformed_success_is_uncertain(make_client, collector):
    collector.script = [(201, {}, "nope")] * 3
    with pytest.raises(DeliveryUncertainError):
        make_client().send_feedback(Feedback(message="hello"))


def test_unreachable_collector_is_uncertain(make_client, collector):
    c = make_client(origin="http://127.0.0.1:1")
    with pytest.raises(DeliveryUncertainError):
        c.send_feedback(Feedback(message="hello"), timeout=5)


def test_insufficient_proof_adjusts_once(make_client, collector, tmp_path):
    collector.required = 6
    c = make_client(max_difficulty=10)
    c.send_feedback(Feedback(message="hello"))
    assert len(collector.requests) == 2 and collector.requests[1]["bits"] >= 6
    assert collector.requests[0]["env"]["submission_id"] != collector.requests[1]["env"]["submission_id"]
    saved = json.loads((qdir(tmp_path) / "proof.json").read_text())
    assert saved["nonce"] == int(collector.requests[1]["env"]["proof"])


def test_insufficient_proof_above_local_ceiling(make_client, collector):
    collector.script = [(422, {}, '{"code":"insufficient_proof","required_difficulty":255}')]
    with pytest.raises(DifficultyError):
        make_client().send_feedback(Feedback(message="hello"))
    collector.script = [(422, {}, '{"code":"insufficient_proof"}')]
    with pytest.raises(DifficultyError):
        make_client().send_feedback(Feedback(message="hello"))
    assert len(collector.requests) == 2


def test_redirect_not_followed(make_client, collector):
    hits = []
    target = Collector_target(hits)
    collector.script = [(307, {"Location": target.origin + "/x"}, "")]
    with pytest.raises(ResponseError) as e:
        make_client().send_feedback(Feedback(message="hello"))
    assert e.value.status == 307 and not hits
    target.close()


def Collector_target(hits):
    from conftest import Collector
    c = Collector()
    c.script = []
    orig = c.server.RequestHandlerClass.do_POST
    c.server.RequestHandlerClass.do_POST = lambda self: (hits.append(1), orig(self))
    return c


def test_retry_after_persists_and_defers_next_report(make_client, collector, tmp_path):
    collector.script = [(429, {"Retry-After": "120"}, '{"code":"rate_limited"}')]
    c = make_client(interval=1)
    c.set_consent(1, 1)
    start = time.time()
    c.start()
    assert wait_for(lambda: (qdir(tmp_path) / "schedule.json").exists() and "not_before" in (qdir(tmp_path) / "schedule.json").read_text())
    sched = json.loads((qdir(tmp_path) / "schedule.json").read_text())
    assert identity.parse_time(sched["not_before"]) >= start + 110
    time.sleep(1.5)
    assert len(collector.requests) == 1


def test_feedback_works_without_consent_and_does_not_enable_telemetry(make_client, collector, tmp_path):
    calls = []
    c = make_client()
    c.set_metrics_provider(lambda: calls.append(1) or {})
    c.start()
    c.send_feedback(Feedback(message="Manual"))
    time.sleep(0.2)
    assert [r["path"] for r in collector.requests] == ["/v1/feedback"] and not calls
    assert (qdir(tmp_path) / "identity").exists()
    assert "consent_level" not in collector.requests[0]["env"]["data"]


def test_feedback_busy(make_client, collector):
    collector.delay = 1.5
    c = make_client()
    errors, threads = [], []

    def go():
        try:
            c.send_feedback(Feedback(message="m"))
        except BusyError:
            errors.append(1)

    for _ in range(6):
        t = threading.Thread(target=go)
        t.start()
        threads.append(t)
        time.sleep(0.05)
    [t.join() for t in threads]
    assert len(errors) == 2


def test_feedback_timeout_and_validation(make_client, collector):
    c = make_client()
    with pytest.raises(PayloadError):
        c.send_feedback(Feedback(message=" "))
    assert not collector.requests and not (Path(c._directory)).exists()
    collector.delay = 3
    # The collector received the request before the deadline, so the message
    # may have been stored: that is uncertain, not a plain cancellation.
    with pytest.raises(DeliveryUncertainError):
        c.send_feedback(Feedback(message="hi"), timeout=0.5)


def test_preview_validation(make_client):
    c = make_client(deployment="docker")
    p = c.preview_telemetry(level=2, policy_version=1, metrics={"repositories_total": 12})
    assert p["session_id"] == "0" * 32 and p["deployment"] == "docker" and p["metrics"] == {"repositories_total": 12}
    with pytest.raises(PayloadError):
        c.preview_telemetry(0, 0)
    with pytest.raises(PayloadError):
        c.preview_telemetry(1, 1, {"Bad": 1})
    assert c.preview_telemetry(0, 0, validate=False)["consent_level"] == 0


def test_interop_with_unmodified_envelope_shape(make_client, collector):
    c = make_client()
    c.send_feedback(Feedback(message="x"))
    r = collector.requests[0]
    assert "User-Agent" not in r["headers"] and r["headers"]["Content-Type"] == "application/json"
    assert r["env"]["proof"].isdigit() and r["env"]["timestamp"].endswith("Z")


def test_fork_child_restarts_worker(make_client, collector):
    c = make_client()
    c.start()
    pid = os.fork()
    if pid == 0:
        try:
            c.set_consent(1, 1)
            c.start()
            ok = c._worker is not None and c._worker.pid == os.getpid()
            c.stop()
        finally:
            os._exit(0 if ok else 1)
    _, status = os.waitpid(pid, 0)
    assert status == 0


# -- shutdown race ---------------------------------------------------------


def test_stop_race_does_not_leave_a_worker(make_client, collector):
    """stop() racing a fresh worker never leaks the worker or loses its stop flag.

    The hook parks the worker right after it registers a new attempt token, so
    ``stop()`` always interleaves between the old token and the new one -- the
    window the race was about. Repeated runs make it deterministic.
    """
    for _ in range(20):
        c = make_client()
        entered, release = threading.Event(), threading.Event()

        def hook():
            entered.set()
            release.wait(5)

        c._before_attempt = hook
        c.set_consent(1, 1)
        c.start()
        assert entered.wait(5), "worker never reached its first attempt"
        c._before_attempt = None
        done = threading.Thread(target=c.stop, kwargs={"timeout": 5})
        done.start()
        release.set()  # the worker now continues holding a token stop() cannot see
        done.join(10)
        assert not done.is_alive()
        assert c._worker is None, "stopped client kept a worker handle"
        assert not collector.requests, "stopped worker still submitted"
        # The client is usable again afterwards and still refuses to start work
        # without consent.
        c.start()
        assert c._worker is not None
        assert not c._worker.stop.is_set(), "new worker inherited the stop flag"
        c.stop()
        assert c._worker is None
    assert not collector.requests


def test_stop_cancels_the_active_attempt_even_when_it_registered_last(make_client, collector):
    collector.delay = 3
    c = make_client()
    c.set_consent(1, 1)
    c.start()
    assert collector.arrived.wait(5)
    began = time.monotonic()
    c.stop(timeout=5)
    assert time.monotonic() - began < 2 and c._worker is None


def test_stop_timeout_keeps_a_live_worker_and_start_does_not_duplicate_it(make_client, collector):
    """A join that expires must not orphan the worker it could not stop.

    The provider blocks until released, so ``stop(timeout=0.05)`` returns while
    the worker is still running. Its handle must stay, and a ``start()`` in that
    window must resume that same worker rather than create a second one. Once
    the old worker has exited, ``start()`` begins afresh.
    """
    c = make_client()
    entered, release = threading.Event(), threading.Event()

    def provider():
        entered.set()
        release.wait(10)
        return {}

    c.set_metrics_provider(provider)
    c.set_consent(1, 1)
    c.start()
    assert entered.wait(5), "worker never reached its provider"
    first = c._worker
    threads_before = threading.active_count()
    began = time.monotonic()
    c.stop(timeout=0.05)
    assert time.monotonic() - began < 2, "stop() waited for a blocked provider"
    assert c._worker is first, "stop() dropped a worker that is still alive"
    assert first.thread.is_alive()
    c.start()
    assert c._worker is first, "start() created a second worker"
    assert threading.active_count() <= threads_before
    assert not first.stop.is_set(), "the resumed worker kept the stop flag"
    # A second stop() after the provider is released joins the same worker,
    # which retires its own handle on exit -- a new worker is only reported
    # once that one is gone.
    release.set()
    c.stop(timeout=5)
    assert not first.thread.is_alive()
    assert c._worker is None, "the stopped worker did not retire its handle"
    assert not collector.requests
    c.start()
    assert c._worker is not None and c._worker is not first
    c.stop()
    assert c._worker is None


# -- response body cancellation -------------------------------------------


class SlowBody:
    """Tiny raw-TCP collector: headers at once, then a trickled body.

    A real socket (not BaseHTTPRequestHandler) is used so the body can be
    delayed while the response headers have already arrived -- exactly the
    case where http.client detaches conn.sock and a naive cancellation loses
    track of the connection.
    """

    def __init__(self, body=b'{"status":"accepted"}', chunk=b" ", pace=0.25, slices=8,
                 close=False, length=None):
        self.raw = body
        # Bytes actually written: the body plus one filler chunk per extra slice.
        self.wire = body + chunk * (slices - 1)
        self.length = len(self.wire) if length is None else length
        self.chunk, self.pace, self.slices, self.close_conn = chunk, pace, slices, close
        self.sent_header = threading.Event()
        self.received = b""
        self._stop = threading.Event()
        self.listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.listener.bind(("127.0.0.1", 0))
        self.listener.listen(4)
        self.port = self.listener.getsockname()[1]
        self.origin = f"http://127.0.0.1:{self.port}"
        threading.Thread(target=self._serve, daemon=True).start()

    def _serve(self):
        try:
            conn, _ = self.listener.accept()
        except OSError:
            return
        try:
            conn.settimeout(10)
            head = b""
            while b"\r\n\r\n" not in head:
                data = conn.recv(65536)
                if not data:
                    return
                head += data
            header, _, rest = head.partition(b"\r\n\r\n")
            want = 0
            for line in header.split(b"\r\n")[1:]:
                k, _, v = line.partition(b":")
                if k.strip().lower() == b"content-length":
                    want = int(v.strip())
            self.received = rest
            while len(self.received) < want:
                data = conn.recv(65536)
                if not data:
                    return
                self.received += data
            extra = b"Connection: close\r\n" if self.close_conn else b""
            conn.sendall(b"HTTP/1.1 201 Created\r\nContent-Type: application/json\r\n"
                         + extra + b"Content-Length: " + str(self.length).encode() + b"\r\n\r\n")
            self.sent_header.set()
            conn.sendall(self.raw)
            for _ in range(self.slices - 1):
                if self._stop.wait(self.pace):
                    return
                conn.sendall(self.chunk)
        except OSError:
            pass
        finally:
            try:
                conn.close()
            except OSError:
                pass

    def close(self):
        self._stop.set()
        try:
            self.listener.close()
        except OSError:
            pass


@pytest.fixture
def slow_body(make_client):
    servers = []

    def make(**kw):
        server = SlowBody(**kw)
        servers.append(server)
        return make_client(origin=server.origin), server

    yield make
    for server in servers:
        server.close()


class SilentHeader:
    """Raw-TCP collector that swallows the request and never answers.

    The request is read in full, so its bytes have certainly been transmitted,
    yet no response header is ever sent: a deadline here is a possible
    delivery, not a cancellation that proves nothing was stored.
    """

    def __init__(self, delay: float = 2.0):
        self.delay = delay
        self.received = threading.Event()
        self.body = b""
        self._stop = threading.Event()
        self.listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.listener.bind(("127.0.0.1", 0))
        self.listener.listen(4)
        self.origin = f"http://127.0.0.1:{self.listener.getsockname()[1]}"
        threading.Thread(target=self._serve, daemon=True).start()

    def _serve(self):
        try:
            conn, _ = self.listener.accept()
        except OSError:
            return
        try:
            conn.settimeout(10)
            head = b""
            while b"\r\n\r\n" not in head:
                data = conn.recv(65536)
                if not data:
                    return
                head += data
            header, _, rest = head.partition(b"\r\n\r\n")
            want = 0
            for line in header.split(b"\r\n")[1:]:
                name, _, value = line.partition(b":")
                if name.strip().lower() == b"content-length":
                    want = int(value.strip())
            body = rest
            while len(body) < want:
                data = conn.recv(65536)
                if not data:
                    return
                body += data
            self.body = body
            self.received.set()
            self._stop.wait(self.delay)  # hold the response back, then hang up
        except OSError:
            pass
        finally:
            try:
                conn.close()
            except OSError:
                pass

    def close(self):
        self._stop.set()
        try:
            self.listener.close()
        except OSError:
            pass


def test_timeout_after_transmission_before_headers_is_uncertain(make_client):
    # The collector read the whole request but delays its response headers past
    # the deadline. Bytes left the process, so delivery is uncertain -- it must
    # not be reported as CancelledError just because no header arrived.
    server = SilentHeader(delay=2.0)
    try:
        c = make_client(origin=server.origin)
        began = time.monotonic()
        with pytest.raises(DeliveryUncertainError):
            c.send_feedback(Feedback(message="hi"), timeout=0.6)
        elapsed = time.monotonic() - began
        assert elapsed < 2.5, f"deadline did not interrupt the wait ({elapsed:.2f}s)"
        assert server.received.is_set(), "the request never reached the collector"
        assert b'"message":"hi"' in server.body
    finally:
        server.close()


def test_feedback_timeout_interrupts_slow_body_read(slow_body):
    # Headers arrive at once; the body trickles for ~2 s against a 0.8 s deadline.
    c, server = slow_body()
    began = time.monotonic()
    with pytest.raises(DeliveryUncertainError):
        c.send_feedback(Feedback(message="hi"), timeout=0.8)
    elapsed = time.monotonic() - began
    assert elapsed < 2.0, f"deadline did not interrupt the body read ({elapsed:.2f}s)"
    assert server.sent_header.is_set()


def test_feedback_timeout_interrupts_slow_connection_close_body(slow_body):
    # With Connection: close http.client detaches conn.sock, so cancellation has
    # to track the socket itself rather than going through the connection.
    c, server = slow_body(close=True)
    detached = []
    orig = c._transport._connection

    def wrap():
        conn = orig()
        real = conn.connect

        def connect():
            real()
            detached.append(conn.sock)  # present before getresponse()

        conn.connect = connect
        return conn

    c._transport._connection = wrap
    began = time.monotonic()
    with pytest.raises(DeliveryUncertainError):
        c.send_feedback(Feedback(message="hi"), timeout=0.8)
    elapsed = time.monotonic() - began
    assert elapsed < 2.0, f"deadline did not interrupt the body read ({elapsed:.2f}s)"
    assert detached and detached[0] is not None


def test_withdrawal_interrupts_slow_body_read(slow_body):
    c, server = slow_body(close=True)
    c.set_consent(1, 1)
    c.start()
    assert server.sent_header.wait(5)
    began = time.monotonic()
    c.set_consent(0, 0)
    c.stop(timeout=5)
    assert time.monotonic() - began < 2.0, "withdrawal did not interrupt the body read"


def test_complete_body_with_delayed_tail_is_accepted(slow_body):
    # A well-formed body delivered in two slices is accepted normally.
    c, server = slow_body(chunk=b" ", slices=2, pace=0.05)
    c.send_feedback(Feedback(message="hi"), timeout=5)
    assert server.sent_header.is_set()


def test_truncated_body_marks_delivery_uncertain(make_client, collector):
    def drain(handler, status, extra, text):
        handler.send_response(status)
        handler.send_header("Content-Type", "application/json")
        handler.send_header("Content-Length", "100")
        handler.end_headers()
        handler.wfile.write(b'{"status":"acc')
        handler.wfile.flush()
        handler.close_connection = True  # short body, then the connection dies

    collector.drain = drain
    with pytest.raises(DeliveryUncertainError):
        make_client().send_feedback(Feedback(message="hi"), timeout=10)


# -- retry and timeout semantics ------------------------------------------


def test_timeout_during_retry_backoff_is_uncertain_not_failed(make_client, collector):
    collector.script = [(503, {"Retry-After": "5"}, '{"code":"unavailable"}')]
    began = time.monotonic()
    with pytest.raises(DeliveryUncertainError):
        make_client().send_feedback(Feedback(message="hi"), timeout=1)
    assert time.monotonic() - began < 3
    assert len(collector.requests) == 1


def test_timeout_before_any_request_is_cancelled(make_client, collector):
    c = make_client()
    with pytest.raises(CancelledError):
        c.send_feedback(Feedback(message="hi"), timeout=0.0001)
    assert not collector.requests


def test_retry_after_dropped_connection_is_uncertain_and_keeps_bytes(make_client, collector):
    # First attempt: a retryable 503. Later attempts reach the collector but the
    # connection dies before any response, so the outcome is uncertain -- and all
    # attempts carried identical signed bytes.
    collector.script = [(503, {}, '{"code":"unavailable"}')]

    def drop(handler, status, extra, text):
        handler.close_connection = True

    collector.drain = drop
    with pytest.raises(DeliveryUncertainError):
        make_client().send_feedback(Feedback(message="hi"))
    assert len(collector.requests) == 3
    a, b, c = collector.requests
    assert a["body"] == b["body"] == c["body"]
    assert a["sig"] == b["sig"] == c["sig"]


def test_definitive_response_after_retry_stays_definitive(make_client, collector):
    collector.script = [(503, {}, '{"code":"unavailable"}'), (400, {}, '{"code":"invalid_payload"}')]
    with pytest.raises(ResponseError) as e:
        make_client().send_feedback(Feedback(message="hi"))
    assert e.value.status == 400 and not isinstance(e.value, DeliveryUncertainError)

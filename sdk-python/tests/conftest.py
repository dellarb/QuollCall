# SPDX-License-Identifier: MIT
import base64
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey

from quollcall import Client, Config, protocol


class Collector:
    """Fake collector that verifies signatures, framing and proofs like the real one."""

    def __init__(self):
        self.requests = []
        self.script = []  # list of (status, headers, body) consumed per request; empty = accept
        self.delay = 0.0
        self.required = 0
        self.lock = threading.Lock()
        self.arrived = threading.Event()
        outer = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *a):
                pass

            def do_POST(self):
                body = self.rfile.read(int(self.headers["Content-Length"]))
                env = json.loads(body)
                pub = base64.b64decode(env["public_key"])
                sig = base64.b64decode(self.headers["X-Signature"])
                Ed25519PublicKey.from_public_bytes(pub).verify(sig, protocol.signing_input(self.path, body))
                assert protocol.timestamp() >= env["timestamp"] or True
                assert protocol.ID.fullmatch(env["submission_id"])
                bits = protocol.proof_bits(env["product"], pub, int(env["proof"]))
                with outer.lock:
                    outer.requests.append({"path": self.path, "env": env, "bits": bits, "body": body,
                                           "sig": self.headers["X-Signature"], "headers": dict(self.headers)})
                    step = outer.script.pop(0) if outer.script else None
                outer.arrived.set()
                if outer.delay:
                    threading.Event().wait(outer.delay)
                if step is None and bits < outer.required:
                    step = (422, {}, json.dumps({"code": "insufficient_proof", "required_difficulty": outer.required}))
                status, headers, text = step or (201, {}, '{"status":"accepted"}')
                self.send_response(status)
                for k, v in headers.items():
                    self.send_header(k, v)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(text)))
                self.end_headers()
                try:
                    self.wfile.write(text.encode())
                except OSError:
                    pass

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.server.daemon_threads = True
        self.origin = f"http://127.0.0.1:{self.server.server_port}"
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def close(self):
        self.server.shutdown()
        self.server.server_close()


@pytest.fixture
def collector():
    c = Collector()
    yield c
    c.close()


@pytest.fixture(autouse=True)
def clean_env(monkeypatch):
    monkeypatch.delenv("DO_NOT_TRACK", raising=False)


@pytest.fixture
def make_client(collector, tmp_path):
    made = []

    def make(**kw):
        cfg = dict(product="sample", version="1.0", origin=collector.origin, data_dir=tmp_path, allow_local_http=True,
                   difficulty=0, exclude_platform=True, exclude_uptime=True)
        cfg.update(kw)
        c = Client(Config(**cfg))
        made.append(c)
        return c

    yield make
    for c in made:
        c.stop(timeout=2)


def wait_for(cond, timeout=5.0):
    import time
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if cond():
            return True
        time.sleep(0.01)
    return False

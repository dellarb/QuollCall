# SPDX-License-Identifier: MIT
"""Minimal cancellable HTTPS POST using only http.client.

No redirects are followed and proxy environment variables are ignored.
Cancelling a token closes the socket of its in-flight request. A request the
collector has already received cannot be recalled.
"""

from __future__ import annotations

import http.client
import json
import socket
import ssl
import threading
import time
from email.utils import parsedate_to_datetime
from typing import Optional

from .errors import CancelledError, DeliveryUncertainError, ResponseError, DifficultyError

CONNECT_TIMEOUT = 5.0
REQUEST_TIMEOUT = 8.0
MAX_RESPONSE = 8192
KNOWN_CODES = frozenset({
    "invalid_request", "invalid_payload", "timestamp_out_of_range", "invalid_signature", "unknown_product",
    "blocked", "ingestion_disabled", "submission_conflict", "payload_too_large", "unsupported_media_type",
    "insufficient_proof", "rate_limited", "unavailable",
})


class Token:
    """Cancellation flag with an optional deadline and one abortable socket."""

    def __init__(self, timeout: Optional[float] = None) -> None:
        self._event = threading.Event()
        self._lock = threading.Lock()
        self._conn: Optional[http.client.HTTPConnection] = None
        self.deadline = None if timeout is None else time.monotonic() + timeout

    def cancel(self) -> None:
        self._event.set()
        self._abort()

    def cancelled(self) -> bool:
        return self._event.is_set() or (self.deadline is not None and time.monotonic() >= self.deadline)

    def check(self) -> None:
        if self.cancelled():
            raise CancelledError("QuollCall operation cancelled")

    def wait(self, delay: float) -> bool:
        """Sleep up to ``delay`` seconds; return True if cancelled meanwhile."""
        if self.deadline is not None:
            delay = min(delay, max(0.0, self.deadline - time.monotonic()))
        self._event.wait(delay)
        return self.cancelled()

    def attach(self, conn: Optional[http.client.HTTPConnection]) -> None:
        with self._lock:
            self._conn = conn
        if conn is not None and self.cancelled():
            self._abort()

    def _abort(self) -> None:
        with self._lock:
            conn = self._conn
        sock = getattr(conn, "sock", None)
        if sock is not None:
            try:
                sock.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
            try:
                sock.close()
            except OSError:
                pass


def retry_after(raw: Optional[str]) -> float:
    if not raw:
        return 0.0
    raw = raw.strip()
    if raw.isascii() and raw.isdigit() and int(raw) < 1 << 32:
        return float(min(int(raw), 86400))
    try:
        at = parsedate_to_datetime(raw)
        return max(0.0, min(at.timestamp() - time.time(), 86400.0))
    except (TypeError, ValueError, IndexError, OverflowError):
        return 0.0


class Transport:
    def __init__(self, scheme: str, host: str, port: Optional[int]) -> None:
        self.scheme, self.host, self.port = scheme, host, port
        self._context = ssl.create_default_context() if scheme == "https" else None

    def post(self, path: str, body: bytes, signature: str, token: Token) -> Optional[int]:
        """POST once. Returns None on acceptance or a required-difficulty hint.

        Raises ResponseError, DifficultyError, DeliveryUncertainError or CancelledError.
        """
        token.check()
        if self.scheme == "https":
            conn: http.client.HTTPConnection = http.client.HTTPSConnection(
                self.host, self.port, timeout=CONNECT_TIMEOUT, context=self._context)
        else:
            conn = http.client.HTTPConnection(self.host, self.port, timeout=CONNECT_TIMEOUT)
        limit = REQUEST_TIMEOUT + CONNECT_TIMEOUT
        if token.deadline is not None:
            limit = min(limit, max(0.0, token.deadline - time.monotonic()))
        timer = threading.Timer(limit, token._abort)
        timer.daemon = True
        token.attach(conn)
        try:
            timer.start()
            conn.connect()
            token.attach(conn)  # aborts at once if cancelled during connect
            if conn.sock is not None:
                conn.sock.settimeout(REQUEST_TIMEOUT)
            token.check()
            conn.request("POST", path, body=body, headers={"Content-Type": "application/json", "X-Signature": signature})
            res = conn.getresponse()
            raw = res.read(MAX_RESPONSE + 1)
            status, header = res.status, res.getheader("Retry-After")
        except (OSError, http.client.HTTPException, ValueError):
            token.check()
            raise DeliveryUncertainError("QuollCall delivery could not be confirmed") from None
        finally:
            timer.cancel()
            token.attach(None)
            conn.close()
        if status in (200, 201):
            try:
                ok = json.loads(raw) if len(raw) <= MAX_RESPONSE else None
            except ValueError:
                ok = None
            if not isinstance(ok, dict) or ok.get("status") != "accepted":
                raise DeliveryUncertainError("QuollCall delivery could not be confirmed")
            return None
        failure: dict = {}
        if len(raw) <= MAX_RESPONSE:
            try:
                value = json.loads(raw)
                failure = value if isinstance(value, dict) else {}
            except ValueError:
                pass
        code = failure.get("code")
        code = code if isinstance(code, str) and code in KNOWN_CODES else ""
        error = ResponseError(status, code, retry_after(header) if status in (429, 503) else 0.0)
        if status == 422 and failure.get("code") == "insufficient_proof":
            hint = failure.get("required_difficulty")
            if isinstance(hint, bool) or not isinstance(hint, int):
                raise DifficultyError("QuollCall server proof requirement exceeds local policy")
            error.required_difficulty = hint
        raise error

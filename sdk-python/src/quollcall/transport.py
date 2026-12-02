# SPDX-License-Identifier: MIT
"""Minimal cancellable HTTPS POST using only http.client.

No redirects are followed and proxy environment variables are ignored.
Cancelling a token closes the socket of its in-flight request. A request the
collector has already received cannot be recalled.

``http.client`` drops its reference to the connection socket once it has read
the response headers (``Connection: close`` responses especially), so the
transport keeps its own reference and aborts that socket directly. The body is
read in bounded chunks with a short socket timeout so a cancellation or a
request deadline is noticed even while the collector is trickling bytes.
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
# Short socket timeout for body reads: bounds how long a stuck read can hide a
# cancellation or a deadline. Also how long a truncated body may take to surface.
READ_SLICE = 0.25
CHUNK = 1024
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
        self._sock: Optional[socket.socket] = None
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

    def attach(self, sock: Optional[socket.socket]) -> None:
        """Register (or clear) the socket cancellation should abort."""
        with self._lock:
            self._sock = sock
        if sock is not None and self.cancelled():
            self._abort()

    def remaining(self) -> Optional[float]:
        return None if self.deadline is None else max(0.0, self.deadline - time.monotonic())

    def _abort(self) -> None:
        with self._lock:
            sock = self._sock
        if sock is not None:
            _shutdown(sock)


def _shutdown(sock: socket.socket) -> None:
    # shutdown() wakes a thread blocked in recv() even if close() cannot free
    # the descriptor yet; both are best effort and safe to repeat.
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

    def _connection(self) -> http.client.HTTPConnection:
        if self.scheme == "https":
            return http.client.HTTPSConnection(self.host, self.port, timeout=CONNECT_TIMEOUT, context=self._context)
        return http.client.HTTPConnection(self.host, self.port, timeout=CONNECT_TIMEOUT)

    def post(self, path: str, body: bytes, signature: str, token: Token) -> Optional[int]:
        """POST once. Returns None on acceptance or a required-difficulty hint.

        Raises ResponseError, DifficultyError, DeliveryUncertainError or CancelledError.
        """
        token.check()
        conn = self._connection()
        limit = REQUEST_TIMEOUT + CONNECT_TIMEOUT
        remaining = token.remaining()
        if remaining is not None:
            limit = min(limit, remaining)
        # Backstop only: every phase below also checks the token itself.
        timer = threading.Timer(limit, token._abort)
        timer.daemon = True
        sock: Optional[socket.socket] = None
        status = 0
        header: Optional[str] = None
        raw = b""
        answered = False
        try:
            timer.start()
            try:
                conn.connect()
            finally:
                # Keep our own reference: getresponse() may detach conn.sock.
                sock = conn.sock
                if sock is not None:
                    token.attach(sock)
            token.check()
            if sock is not None:
                sock.settimeout(REQUEST_TIMEOUT)
            conn.request("POST", path, body=body, headers={"Content-Type": "application/json", "X-Signature": signature})
            res = conn.getresponse()
            answered = True  # the collector received it and started answering
            status, header = res.status, res.getheader("Retry-After")
            try:
                raw = self._read_body(res, token)
            except (OSError, http.client.HTTPException, ValueError):
                # A failed body read confirms nothing: the request reached the
                # collector, but no verdict was read back.
                raise DeliveryUncertainError("QuollCall delivery could not be confirmed") from None
        except (OSError, http.client.HTTPException, ValueError):
            if not answered:
                # Nothing was answered yet: a deadline or withdrawal is a
                # cancellation, anything else an unconfirmed delivery.
                token.check()
            raise DeliveryUncertainError("QuollCall delivery could not be confirmed") from None
        finally:
            timer.cancel()
            if sock is not None:
                token.attach(None)
                _shutdown(sock)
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

    def _connection(self) -> http.client.HTTPConnection:
        if self.scheme == "https":
            return http.client.HTTPSConnection(self.host, self.port, timeout=CONNECT_TIMEOUT, context=self._context)
        return http.client.HTTPConnection(self.host, self.port, timeout=CONNECT_TIMEOUT)

    def post(self, path: str, body: bytes, signature: str, token: Token) -> Optional[int]:
        """POST once. Returns None on acceptance or a required-difficulty hint.

        Raises ResponseError, DifficultyError, DeliveryUncertainError or CancelledError.
        """
        token.check()
        conn = self._connection()
        limit = REQUEST_TIMEOUT + CONNECT_TIMEOUT
        remaining = token.remaining()
        if remaining is not None:
            limit = min(limit, remaining)
        # Backstop only: every phase below also checks the token itself.
        timer = threading.Timer(limit, token._abort)
        timer.daemon = True
        sock: Optional[socket.socket] = None
        status = 0
        header: Optional[str] = None
        raw = b""
        answered = False
        try:
            timer.start()
            try:
                conn.connect()
            finally:
                # Keep our own reference: getresponse() may detach conn.sock.
                sock = conn.sock
                if sock is not None:
                    token.attach(sock)
            token.check()
            if sock is not None:
                sock.settimeout(REQUEST_TIMEOUT)
            conn.request("POST", path, body=body, headers={"Content-Type": "application/json", "X-Signature": signature})
            res = conn.getresponse()
            answered = True  # the collector received it and started answering
            status, header = res.status, res.getheader("Retry-After")
            try:
                raw = self._read_body(res, token)
            except (OSError, http.client.HTTPException, ValueError):
                # A failed body read confirms nothing: the request reached the
                # collector, but no verdict was read back.
                raise DeliveryUncertainError("QuollCall delivery could not be confirmed") from None
        except (OSError, http.client.HTTPException, ValueError):
            if not answered:
                # Nothing was answered yet: a deadline or withdrawal is a
                # cancellation, anything else an unconfirmed delivery.
                token.check()
            raise DeliveryUncertainError("QuollCall delivery could not be confirmed") from None
        finally:
            timer.cancel()
            if sock is not None:
                token.attach(None)
                _shutdown(sock)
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

    def _read_body(self, res: http.client.HTTPResponse, token: Token) -> bytes:
        """Read the whole response body, bounded by MAX_RESPONSE.

        The collector has already answered, so an interruption here means
        "delivery not confirmed", never "nothing was sent": this raises
        DeliveryUncertainError rather than CancelledError. http.client raises
        on a socket-level timeout (it never returns a short read), and a
        Content-Length body that ends early is rejected too.
        """
        sock = getattr(res.fp.raw, "_sock", None)
        if sock is not None:
            remaining = token.remaining()
            try:
                sock.settimeout(REQUEST_TIMEOUT if remaining is None
                                else min(REQUEST_TIMEOUT, max(remaining, 0.05)))
            except OSError:
                pass
        try:
            token.check()
            raw = res.read(MAX_RESPONSE + 1)
            token.check()
        except CancelledError:
            raise DeliveryUncertainError("QuollCall delivery could not be confirmed") from None
        if res.length:
            # A Content-Length body that ended early cannot be trusted.
            raise DeliveryUncertainError("QuollCall delivery could not be confirmed")
        return raw

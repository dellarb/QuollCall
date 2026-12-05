# SPDX-License-Identifier: MIT
"""Consent-aware QuollCall client."""

from __future__ import annotations

import logging
import os
import random
import threading
import time
from dataclasses import dataclass, field
from typing import Any, Callable, Mapping, Optional

from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

from . import identity, protocol
from .config import Config, validate
from .errors import (BusyError, CancelledError, ConfigError, DeliveryUncertainError, DifficultyError,
                     IdentityError, PayloadError, ProofError, QuollCallError, ResponseError)
from .transport import Token, Transport

log = logging.getLogger("quollcall")
log.addHandler(logging.NullHandler())

_PROCESS_STARTED = time.monotonic()
_session: dict[int, str] = {}
_session_lock = threading.Lock()

MetricsProvider = Callable[[], Mapping[str, Any]]
ErrorsProvider = Callable[[], Mapping[str, int]]


def _session_id() -> str:
    """Random per-process session ID (a forked child gets its own)."""
    with _session_lock:
        pid = os.getpid()
        if pid not in _session:
            _session.clear()
            _session[pid] = protocol.random_id()
        return _session[pid]


def _do_not_track() -> bool:
    value = os.environ.get("DO_NOT_TRACK", "").strip()
    return value == "1" or value.lower() == "true"


def _jitter(maximum: float) -> float:
    return random.uniform(0, maximum) if maximum > 0 else 0.0


def _uncertain(cause: QuollCallError) -> DeliveryUncertainError:
    error = DeliveryUncertainError("QuollCall delivery could not be confirmed")
    error.__cause__ = cause
    if isinstance(cause, ResponseError):
        # Keep the collector's back-off hint reachable for the scheduler.
        error.status, error.retry_after = cause.status, cause.retry_after
    return error


def _exhausted(cause: QuollCallError) -> QuollCallError:
    """Retries ran out after a possibly successful delivery."""
    return cause if isinstance(cause, DeliveryUncertainError) else _uncertain(cause)


@dataclass
class Feedback:
    """An explicit user-initiated message. ``type`` defaults to ``general`` on the collector."""

    message: str
    type: str = ""
    subject: str = ""
    reply_email: str = ""
    metadata: Optional[Mapping[str, str]] = None

    def to_data(self) -> dict[str, Any]:
        data: dict[str, Any] = {}
        if self.type:
            data["type"] = self.type
        if self.subject:
            data["subject"] = self.subject
        data["message"] = self.message
        if self.reply_email:
            data["reply_email"] = self.reply_email
        if self.metadata:
            data["metadata"] = dict(self.metadata)
        return data


@dataclass
class _Worker:
    thread: Optional[threading.Thread] = None
    stop: threading.Event = field(default_factory=threading.Event)
    wake: threading.Event = field(default_factory=threading.Event)
    pid: int = 0


class Client:
    """Consent-aware telemetry and feedback client.

    Automatic telemetry is off until ``set_consent`` supplies a positive level.
    Creating or starting a client performs no network, identity, proof or
    provider work. All methods are thread-safe.

    Provider contract: ``set_metrics_provider`` / ``set_errors_provider``
    callbacks run on the SDK's worker thread, only while consent is positive.
    They must return a small, fresh snapshot (at most 50 entries) and finish
    promptly. A running callback cannot be interrupted: after withdrawal its
    result is discarded and never sent, but ``stop()`` may wait for it up to
    its timeout. Do not call ``stop()`` from inside a provider. An exception
    from a provider skips that report.
    """

    def __init__(self, config: Config) -> None:
        scheme, host, port, difficulty = validate(config)
        self.config = config
        self._difficulty = difficulty
        self._transport = Transport(scheme, host, port)
        self._directory = os.path.join(os.path.abspath(os.fspath(config.data_dir)), "quollcall", config.product)
        self._init_locks()
        self._level = self._version = 0
        self._revision = self._attempt_revision = 0
        self._force = self._enabled_before = False
        self._metrics: Optional[MetricsProvider] = None
        self._errors: Optional[ErrorsProvider] = None
        self._before_attempt: Optional[Callable[[], None]] = None  # test hook

    def _init_locks(self) -> None:
        self._pid = os.getpid()
        self._mu = threading.Lock()
        self._identity_lock = threading.Lock()
        self._feedback_slots = threading.BoundedSemaphore(4)
        self._attempt: Optional[Token] = None
        self._worker: Optional[_Worker] = None

    def _check_fork(self) -> None:
        # Threads and held locks do not survive fork(): start over in the child.
        if self._pid != os.getpid():
            self._init_locks()

    # -- configuration ----------------------------------------------------

    def set_consent(self, level: int, policy_version: int) -> None:
        """Apply the application's consent decision. ``level=0`` withdraws consent.

        Invalid values disable automatic telemetry. A change cancels pending
        automatic work and closes the in-flight request's connection; a request
        the collector already received may still be stored.
        """
        self._check_fork()
        if (not protocol.is_int(level) or not protocol.is_int(policy_version) or level < 1
                or level > protocol.MAX_INT32 or policy_version < 0 or policy_version > protocol.MAX_INT32):
            level = policy_version = 0
        with self._mu:
            if self._level == level and self._version == policy_version:
                return
            if level > 0:
                self._force = self._enabled_before
                self._enabled_before = True
            self._level, self._version = level, policy_version
            self._revision += 1
            attempt, worker = self._attempt, self._worker
        if attempt is not None:
            attempt.cancel()
        if worker is not None:
            worker.wake.set()

    def set_metrics_provider(self, provider: Optional[MetricsProvider]) -> None:
        self._check_fork()
        with self._mu:
            self._metrics = provider

    def set_errors_provider(self, provider: Optional[ErrorsProvider]) -> None:
        self._check_fork()
        with self._mu:
            self._errors = provider

    # -- lifecycle --------------------------------------------------------

    def start(self) -> None:
        """Start the background worker (idempotent). Safe while telemetry is off.

        A worker that is still alive after a ``stop()`` whose join timed out is
        resumed rather than duplicated; a fresh worker is created only once the
        previous one has exited.
        """
        self._check_fork()
        with self._mu:
            worker = self._worker
            if worker is not None:
                if worker.stop.is_set():
                    worker.stop.clear()
                    worker.wake.set()
                return
            worker = _Worker(pid=os.getpid())
            worker.thread = threading.Thread(target=self._schedule, args=(worker,), name="quollcall", daemon=True)
            self._worker = worker
            worker.thread.start()

    def stop(self, timeout: Optional[float] = 5.0) -> None:
        """Cancel automatic work and wait up to ``timeout`` seconds (idempotent).

        The worker handle, the stop flag and the active attempt's cancellation
        are taken under one lock, so a worker cannot begin a new attempt (and
        register a new token) after ``stop()`` has cancelled the old one. A
        worker told to stop retires its own handle when it exits, so the handle
        stays in place while a join that timed out leaves the worker alive: a
        later ``start()`` then attaches to the stopping worker instead of
        creating a second one. Once it has exited, ``start()`` begins afresh.
        """
        self._check_fork()
        with self._mu:
            worker, attempt = self._worker, self._attempt
            if worker is None:
                return
            worker.stop.set()
            worker.wake.set()
        if attempt is not None:
            attempt.cancel()
        thread = worker.thread
        if thread is not None and thread is not threading.current_thread():
            thread.join(timeout)

    def __enter__(self) -> "Client":
        self.start()
        return self

    def __exit__(self, *exc: object) -> None:
        self.stop()

    # -- preview ----------------------------------------------------------

    def preview_telemetry(self, level: int, policy_version: int, metrics: Optional[Mapping[str, Any]] = None,
                          errors: Optional[Mapping[str, int]] = None, validate: bool = True) -> dict[str, Any]:
        """Return the telemetry data object that would be sent.

        Calls no provider, creates no identity and does no I/O. The session ID
        is a zero placeholder. With ``validate`` (default) invalid input raises
        ``PayloadError``.
        """
        data: dict[str, Any] = {"consent_level": level, "consent_version": policy_version, "session_id": protocol.ZERO_SESSION}
        if self.config.environment:
            data["environment"] = self.config.environment
        if not self.config.exclude_platform:
            label = protocol.platform_label()
            if label:
                data["platform"] = label
        if self.config.deployment:
            data["deployment"] = self.config.deployment
        if not self.config.exclude_uptime:
            data["uptime_seconds"] = int(time.monotonic() - _PROCESS_STARTED)
        if metrics:
            data["metrics"] = dict(metrics)
        if errors:
            data["errors"] = dict(errors)
        if validate:
            protocol.validate_telemetry(data)
        return data

    # -- feedback ---------------------------------------------------------

    def send_feedback(self, feedback: Feedback, timeout: float = 90.0) -> None:
        """Send explicit user feedback, independent of automatic consent.

        Returns None once the collector accepted it. Raises ``BusyError``,
        ``PayloadError``, ``ResponseError``, ``CancelledError`` or
        ``DeliveryUncertainError``. ``CancelledError`` means nothing was
        confirmed; if the request itself had been sent, the timeout surfaces as
        ``DeliveryUncertainError`` instead, because the message may still have
        been stored: tell the user before they resend. The same uncertainty is
        reported when retries or the proof deadline run out after a delivery
        failure or a 5xx response. Does not change consent or call providers;
        ``stop()`` does not cancel it.
        """
        self._check_fork()
        if not self._feedback_slots.acquire(blocking=False):
            raise BusyError("too many QuollCall feedback requests")
        try:
            self._submit(Token(timeout), protocol.FEEDBACK_PATH, feedback.to_data(), None)
        finally:
            self._feedback_slots.release()

    # -- scheduling -------------------------------------------------------

    def _state_path(self) -> str:
        return os.path.join(self._directory, "schedule.json")

    def _read_schedule(self) -> tuple[Optional[float], str, Optional[float]]:
        raw = identity.read_state(self._state_path())
        attempted = identity.parse_time(raw.get("attempted"))
        version = raw.get("version") if isinstance(raw.get("version"), str) else ""
        return attempted, version, identity.parse_time(raw.get("not_before"))

    def _schedule(self, worker: _Worker) -> None:
        try:
            self._loop(worker)
        except Exception:  # never let reporting take the application down
            log.debug("quollcall worker stopped unexpectedly", exc_info=True)
        finally:
            with self._mu:
                if self._worker is worker:
                    self._worker = None

    def _loop(self, worker: _Worker) -> None:
        cfg = self.config
        guard = min(cfg.interval, 3600.0)
        attempted: Optional[float] = None
        not_before: Optional[float] = None
        loaded = False
        next_at = 0.0

        def pause(delay: Optional[float]) -> None:
            worker.wake.wait(delay)
            worker.wake.clear()

        while not worker.stop.is_set():
            with self._mu:
                if self._level == 0 or _do_not_track():
                    idle = True
                else:
                    idle = False
                    level, version, revision = self._level, self._version, self._revision
                    force = self._force and self._attempt_revision != revision
                    metrics, errors = self._metrics, self._errors
            if idle:
                pause(None)
                continue
            if not loaded:
                # The restart guard is read only after telemetry is permitted.
                attempted, seen_version, not_before = self._read_schedule()
                loaded = True
                if attempted is not None and seen_version == cfg.version:
                    next_at = attempted + guard
            due = 0.0 if force else next_at
            if not_before is not None:
                due = max(due, not_before)
            delay = due - time.time()
            if delay > 0:
                pause(delay)
                continue

            # Best-effort cross-process guard: a sibling that reported recently wins.
            seen, seen_version, seen_not_before = self._read_schedule()
            if seen_not_before is not None and (not_before is None or seen_not_before > not_before):
                not_before = seen_not_before
                if not_before > time.time():
                    continue
            if seen is not None and seen != attempted and seen_version == cfg.version and seen + guard > time.time():
                attempted = seen
                next_at = seen + cfg.interval + _jitter(min(cfg.interval / 10, 3600.0))
                continue

            with self._mu:
                if self._revision != revision or worker.stop.is_set() or _do_not_track():
                    continue
                token = Token()
                self._attempt, self._attempt_revision = token, revision
            # Test hook: runs after a token is registered, before any work.
            if self._before_attempt is not None:
                self._before_attempt()
            began = time.time()
            error: Optional[BaseException] = None
            box: dict[str, float] = {}
            try:
                self._report(token, revision, level, version, metrics, errors, box)
            except CancelledError:
                # Consent changed or stop() was called: not a delivery failure.
                pass
            except QuollCallError as exc:
                error = exc
                # A failed report is silent otherwise; say which failure it was.
                response = exc if isinstance(exc, ResponseError) else exc.__cause__
                if isinstance(response, ResponseError):
                    log.warning("telemetry delivery not confirmed: %s (HTTP %d, %s)",
                                type(exc).__name__, response.status,
                                response.code or "no collector code")
                else:
                    log.warning("telemetry delivery not confirmed: %s", type(exc).__name__)
            except Exception as exc:
                # Unexpected local failure (a provider, say). Report content and
                # installation identifiers are never logged.
                log.warning("telemetry report failed: %s", type(exc).__name__)
            else:
                log.info("telemetry report accepted by QuollCall")
            if "attempted" in box:
                attempted, not_before = box["attempted"], None
            with self._mu:
                self._attempt = None
            next_at = began + cfg.interval + _jitter(min(cfg.interval / 10, 3600.0))
            if isinstance(error, ResponseError) and error.retry_after > 0:
                not_before = time.time() + error.retry_after
                next_at = not_before
                self._save_schedule(attempted, not_before)
            elif isinstance(error, DeliveryUncertainError) and error.retry_after > 0:
                # Same hint, wrapped because an earlier attempt may have landed.
                not_before = time.time() + error.retry_after
                next_at = not_before
                self._save_schedule(attempted, not_before)

    def _save_schedule(self, attempted: Optional[float], not_before: Optional[float]) -> None:
        state: dict[str, Any] = {"attempted": identity.format_time(attempted or time.time()), "version": self.config.version}
        if not_before is not None:
            state["not_before"] = identity.format_time(not_before)
        try:
            identity.write_state(self._directory, "schedule.json", state)
        except IdentityError:
            pass

    def _report(self, token: Token, revision: int, level: int, version: int,
                metrics: Optional[MetricsProvider], errors: Optional[ErrorsProvider],
                box: dict[str, float]) -> None:
        token.check()
        m: Mapping[str, Any] = {}
        e: Mapping[str, int] = {}
        try:
            if metrics is not None:
                m = metrics() or {}
            token.check()
            if errors is not None:
                e = errors() or {}
        except QuollCallError:
            raise
        except Exception as exc:
            log.debug("quollcall provider failed: %s", type(exc).__name__)
            raise PayloadError("provider failed") from None
        token.check()
        data = self.preview_telemetry(level, version, m, e)
        data["session_id"] = _session_id()

        def before() -> None:
            with self._mu:
                current = self._revision == revision
            if not current or _do_not_track():
                raise CancelledError("consent changed")
            now = time.time()
            box["attempted"] = now
            self._save_schedule(now, None)

        self._submit(token, protocol.TELEMETRY_PATH, data, before)

    # -- submission -------------------------------------------------------

    def _prepare(self, token: Token, difficulty: int, proof_deadline: float) -> tuple[Ed25519PrivateKey, int]:
        while not self._identity_lock.acquire(timeout=0.1):
            token.check()
            if time.monotonic() >= proof_deadline:
                raise ProofError("QuollCall proof timed out")
        try:
            token.check()
            seed = identity.load_or_create_seed(self._directory)
            key = Ed25519PrivateKey.from_private_bytes(seed)
            public = key.public_key().public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw)
            fp = protocol.fingerprint(public)
            prior = identity.read_state(os.path.join(self._directory, "proof.json"))
            nonce_prior = prior.get("nonce")
            if (prior.get("fingerprint") == fp and protocol.is_int(nonce_prior) and 0 <= nonce_prior < 1 << 64
                    and protocol.proof_bits(self.config.product, public, nonce_prior) >= difficulty):
                return key, nonce_prior
            start = int.from_bytes(os.urandom(8), "big")
            budget = min(self.config.max_proof_hashes, 8 << difficulty)

            def stop() -> bool:
                return token.cancelled() or time.monotonic() >= proof_deadline

            try:
                nonce = protocol.grind(self.config.product, public, difficulty, start, budget, stop)
            except InterruptedError:
                token.check()
                raise ProofError("QuollCall proof timed out") from None
            if nonce is None:
                raise ProofError("QuollCall proof budget exhausted")
            identity.write_state(self._directory, "proof.json", {"fingerprint": fp, "nonce": nonce})
            return key, nonce
        finally:
            self._identity_lock.release()

    def _submit(self, token: Token, path: str, data: dict[str, Any], before: Optional[Callable[[], None]]) -> None:
        if path == protocol.TELEMETRY_PATH:
            protocol.validate_telemetry(data)
            limit = protocol.TELEMETRY_MAX
        else:
            protocol.validate_feedback(data)
            limit = protocol.FEEDBACK_MAX
        data_json = protocol.encode_json(data)
        difficulty = self._difficulty
        proof_deadline = time.monotonic() + self.config.proof_timeout
        key, nonce = self._prepare(token, difficulty, proof_deadline)
        token.check()
        if before is not None:
            before()
        public = key.public_key().public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw)

        def make(n: int) -> tuple[bytes, str]:
            body = protocol.build_body(self.config.product, self.config.version, public, n, data_json, limit)
            return body, protocol.sign(key, path, body)

        body, sig = make(nonce)
        deadline = time.monotonic() + 30
        adjusted = False
        attempt = 0
        while True:
            try:
                self._transport.post(path, body, sig, token)
                return
            except ResponseError as exc:
                # A retryable 429/5xx means an earlier attempt may already have
                # been stored, so running out of retries or time is uncertain.
                error: QuollCallError = exc
                hint = exc.required_difficulty
                delivered = exc.status == 429 or 500 <= exc.status <= 599
                if hint is None and not delivered:
                    raise
            except DeliveryUncertainError as exc:
                error, hint, delivered = exc, None, True
            if token.cancelled():
                # A deadline or withdrawal after the collector may have stored
                # the request does not make delivery a definite failure.
                if delivered:
                    raise _exhausted(error)
                token.check()
            if attempt == 2:
                raise _exhausted(error) if delivered else error
            attempt += 1
            if hint is not None:
                if adjusted or hint <= difficulty or hint > self.config.max_difficulty:
                    raise DifficultyError("QuollCall server proof requirement exceeds local policy")
                adjusted = True
                _, nonce = self._prepare(token, hint, proof_deadline)
                # New proof and submission ID, so a fresh signed body.
                body, sig = make(nonce)
                deadline = time.monotonic() + 30
                continue
            backoff = 0.25 * (2 ** (attempt - 1))
            wait = backoff + _jitter(backoff / 2)
            if isinstance(error, ResponseError):
                wait = max(wait, error.retry_after)
            if time.monotonic() + wait >= deadline:
                raise _exhausted(error)
            if token.wait(wait):
                # Cancelled (timeout or withdrawal) during back-off, after an
                # earlier attempt may have reached the collector.
                raise _exhausted(error)

# SPDX-License-Identifier: MIT
"""QuollCall v1 wire format: signing, proof of work, validation, envelopes."""

from __future__ import annotations

import base64
import datetime as _dt
import hashlib
import json
import math
import os
import re
import unicodedata
from typing import Any, Callable, Mapping, Optional

from .errors import PayloadError

TELEMETRY_PATH = "/v1/telemetry"
FEEDBACK_PATH = "/v1/feedback"
TELEMETRY_MAX = 16 << 10
FEEDBACK_MAX = 32 << 10
DEFAULT_PROOF = 22
MAX_PROOF = 26
MAX_COUNT = (1 << 53) - 1
MAX_NUMBER = 1e12
MAX_INT32 = (1 << 31) - 1

SLUG = re.compile(r"[a-z0-9]([a-z0-9-]{0,46}[a-z0-9])?")
LABEL = re.compile(r"[a-z0-9][a-z0-9_-]{0,31}")
NAME = re.compile(r"[a-z][a-z0-9_]{0,63}")
VERSION = re.compile(r"[A-Za-z0-9][A-Za-z0-9.+_-]{0,63}")
PLATFORM = re.compile(r"[a-z0-9]{1,15}/[a-z0-9]{1,15}")
ID = re.compile(r"[a-f0-9]{32}")
ZERO_SESSION = "0" * 32


def is_int(value: Any) -> bool:
    return isinstance(value, int) and not isinstance(value, bool)


def signing_input(path: str, body: bytes) -> bytes:
    return b"quollcall/v1\nPOST\n" + path.encode("ascii") + b"\n" + body


def sign(private_key: Any, path: str, body: bytes) -> str:
    """Return the base64 Ed25519 signature for the exact transmitted body."""
    return base64.b64encode(private_key.sign(signing_input(path, body))).decode("ascii")


def fingerprint(public: bytes) -> str:
    return hashlib.sha256(public).hexdigest()


def random_id() -> str:
    return os.urandom(16).hex()


def _proof_prefix(product: str, public: bytes) -> "hashlib._Hash":
    h = hashlib.sha256()
    h.update(b"quollcall/v1/pow\x00" + bytes([len(product)]) + product.encode("ascii") + public)
    return h


def _bits(digest: bytes) -> int:
    n = int.from_bytes(digest, "big")
    return 256 - n.bit_length()


def proof_bits(product: str, public: bytes, nonce: int) -> int:
    h = _proof_prefix(product, public)
    h.update(nonce.to_bytes(8, "big"))
    return _bits(h.digest())


def grind(
    product: str,
    public: bytes,
    difficulty: int,
    start: int,
    budget: int,
    stop: Callable[[], bool],
) -> Optional[int]:
    """Search at most ``budget`` nonces. Return None if the budget runs out.

    ``stop`` is polled every 1024 hashes; when it returns True, raises
    ``InterruptedError``.
    """
    if not (0 <= difficulty <= MAX_PROOF) or not SLUG.fullmatch(product) or len(public) != 32:
        raise PayloadError("invalid proof parameters")
    base = _proof_prefix(product, public)
    shift = 32 - difficulty if difficulty <= 32 else 0
    limit = 1 << shift
    mask = (1 << 64) - 1
    for i in range(budget):
        if i % 1024 == 0 and stop():
            raise InterruptedError
        nonce = (start + i) & mask
        h = base.copy()
        h.update(nonce.to_bytes(8, "big"))
        if int.from_bytes(h.digest()[:4], "big") < limit:
            return nonce
    return None


def timestamp(now: Optional[_dt.datetime] = None) -> str:
    """Canonical UTC RFC 3339: literal Z, fraction without trailing zeroes."""
    now = now or _dt.datetime.now(_dt.timezone.utc)
    now = now.astimezone(_dt.timezone.utc)
    text = now.strftime("%Y-%m-%dT%H:%M:%S")
    fraction = f"{now.microsecond:06d}".rstrip("0")
    return text + ("." + fraction if fraction else "") + "Z"


def clean_text(s: str, maximum: int, multiline: bool) -> bool:
    try:
        s.encode("utf-8")
    except UnicodeEncodeError:
        return False
    if len(s) > maximum:
        return False
    for ch in s:
        if unicodedata.category(ch) == "Cc" and not (multiline and ch in "\n\r\t"):
            return False
    return True


def _address(s: str) -> bool:
    if len(s.encode("utf-8")) > 254 or not clean_text(s, 254, False):
        return False
    local, sep, domain = s.rpartition("@")
    return bool(sep and local and domain and not re.search(r"[\s<>(),;:\\\"\[\]]", s) and s.count("@") == 1)


def platform_label() -> str:
    """Return ``os/arch`` in Go's naming, or '' if it does not fit the protocol."""
    import platform
    import sys

    system = {"linux": "linux", "darwin": "darwin", "win32": "windows"}.get(sys.platform, sys.platform.rstrip("0123456789"))
    machine = platform.machine().lower()
    arch = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64", "i386": "386",
            "i686": "386", "armv7l": "arm", "armv6l": "arm"}.get(machine, machine)
    label = f"{system}/{arch}"
    return label if PLATFORM.fullmatch(label) else ""


def validate_telemetry(data: Mapping[str, Any]) -> None:
    """Raise PayloadError unless ``data`` is a valid telemetry object."""

    def bad() -> PayloadError:
        return PayloadError("invalid QuollCall telemetry payload")

    level, version = data.get("consent_level"), data.get("consent_version")
    if not is_int(level) or not 1 <= level <= MAX_INT32 or not is_int(version) or not 0 <= version <= MAX_INT32:
        raise bad()
    session = data.get("session_id")
    if not isinstance(session, str) or not ID.fullmatch(session):
        raise bad()
    for key, pattern in (("environment", LABEL), ("deployment", LABEL), ("platform", PLATFORM)):
        if key in data and (not isinstance(data[key], str) or not pattern.fullmatch(data[key])):
            raise bad()
    if "uptime_seconds" in data and (not is_int(data["uptime_seconds"]) or not 0 <= data["uptime_seconds"] <= MAX_COUNT):
        raise bad()
    metrics, errors = data.get("metrics", {}), data.get("errors", {})
    if not isinstance(metrics, dict) or not isinstance(errors, dict) or len(metrics) > 50 or len(errors) > 50:
        raise bad()
    for name, value in metrics.items():
        if not isinstance(name, str) or not NAME.fullmatch(name):
            raise bad()
        if isinstance(value, bool):
            continue
        if isinstance(value, (int, float)):
            if isinstance(value, float) and not math.isfinite(value) or abs(value) > MAX_NUMBER:
                raise bad()
        elif not isinstance(value, str) or not LABEL.fullmatch(value):
            raise bad()
    for name, count in errors.items():
        if not isinstance(name, str) or not NAME.fullmatch(name) or not is_int(count) or not 0 <= count <= MAX_COUNT:
            raise bad()


def validate_feedback(data: Mapping[str, Any]) -> None:
    """Raise PayloadError unless ``data`` is a valid feedback object."""

    def bad() -> PayloadError:
        return PayloadError("invalid QuollCall feedback payload")

    message = data.get("message")
    if not isinstance(message, str) or not message.strip() or not clean_text(message, 5000, True):
        raise bad()
    subject = data.get("subject", "")
    if not isinstance(subject, str) or not clean_text(subject, 200, False):
        raise bad()
    if "reply_email" in data and (not isinstance(data["reply_email"], str) or not _address(data["reply_email"])):
        raise bad()
    if "type" in data and (not isinstance(data["type"], str) or not LABEL.fullmatch(data["type"])):
        raise bad()
    meta = data.get("metadata", {})
    if not isinstance(meta, dict):
        raise bad()
    for key, pattern in (("environment", LABEL), ("deployment", LABEL), ("platform", PLATFORM)):
        if key in meta and (not isinstance(meta[key], str) or not pattern.fullmatch(meta[key])):
            raise bad()
    for key, value in meta.items():
        if not isinstance(key, str) or not isinstance(value, str) or not clean_text(value, 256, False):
            raise bad()


def encode_json(value: Any) -> str:
    try:
        return json.dumps(value, separators=(",", ":"), ensure_ascii=False, allow_nan=False)
    except (TypeError, ValueError) as exc:
        raise PayloadError("payload is not JSON serialisable") from exc


def build_body(product: str, version: str, public: bytes, nonce: int, data_json: str, limit: int) -> bytes:
    """Serialise the envelope with the same field order as the Go SDK."""
    parts = [
        ("product", product), ("version", version), ("timestamp", timestamp()),
        ("public_key", base64.b64encode(public).decode("ascii")), ("proof", str(nonce)),
        ("submission_id", random_id()),
    ]
    body = "{" + ",".join(f"{encode_json(k)}:{encode_json(v)}" for k, v in parts) + ',"data":' + data_json + "}"
    try:
        raw = body.encode("utf-8")
    except UnicodeEncodeError as exc:
        raise PayloadError("payload is not valid UTF-8") from exc
    if len(raw) > limit:
        raise PayloadError("payload exceeds the body limit")
    return raw

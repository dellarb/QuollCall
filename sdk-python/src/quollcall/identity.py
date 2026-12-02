# SPDX-License-Identifier: MIT
"""Local identity and state files, byte-compatible with the Go SDK.

Layout under ``<data_dir>/quollcall/<product>/``: ``identity`` (raw 32-byte
Ed25519 seed, mode 0600), ``proof.json`` and ``schedule.json``.
"""

from __future__ import annotations

import json
import os
import re
import stat
from datetime import datetime, timedelta, timezone
from typing import Any, Optional

from .errors import IdentityError

SEED_SIZE = 32
_EPOCH = datetime(1970, 1, 1, tzinfo=timezone.utc)
_TIME = re.compile(r"(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d):(\d\d)(?:\.(\d{1,9}))?(Z|[+-]\d\d:\d\d)")


def atomic_file(directory: str, name: str, raw: bytes, init_only: bool) -> None:
    """Publish complete bytes. With ``init_only`` an existing file is never replaced."""
    try:
        os.makedirs(directory, mode=0o700, exist_ok=True)
        tmp = os.path.join(directory, ".quollcall-" + os.urandom(8).hex())
        fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    except OSError as exc:
        raise IdentityError("QuollCall identity or local state unavailable") from exc
    try:
        try:
            with os.fdopen(fd, "wb") as f:
                f.write(raw)
                f.flush()
                os.fsync(f.fileno())
            target = os.path.join(directory, name)
            if init_only:
                try:
                    os.link(tmp, target)
                except FileExistsError:
                    pass
            else:
                os.replace(tmp, target)
        except OSError as exc:
            raise IdentityError("QuollCall identity or local state unavailable") from exc
    finally:
        try:
            os.unlink(tmp)
        except OSError:
            pass


def read_state(path: str) -> dict[str, Any]:
    """Best-effort read of a small JSON state file; returns {} on any problem."""
    try:
        with open(path, "rb") as f:
            raw = f.read(4097)
        if len(raw) > 4096:
            return {}
        value = json.loads(raw)
        return value if isinstance(value, dict) else {}
    except (OSError, ValueError):
        return {}


def write_state(directory: str, name: str, value: dict[str, Any]) -> None:
    atomic_file(directory, name, json.dumps(value, separators=(",", ":")).encode(), False)


def load_seed(path: str) -> bytes:
    """Return the stored seed. Raises FileNotFoundError if absent, IdentityError if unsafe."""
    try:
        fd = os.open(path, os.O_RDONLY)
    except FileNotFoundError:
        raise
    except OSError as exc:
        raise IdentityError("QuollCall identity unreadable") from exc
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or (os.name != "nt" and info.st_mode & 0o077):
            raise IdentityError("QuollCall identity is not a private regular file")
        seed = os.read(fd, SEED_SIZE + 1)
    except OSError as exc:
        raise IdentityError("QuollCall identity unreadable") from exc
    finally:
        os.close(fd)
    if len(seed) != SEED_SIZE:
        raise IdentityError("QuollCall identity is corrupt")
    return seed


def load_or_create_seed(directory: str) -> bytes:
    path = os.path.join(directory, "identity")
    try:
        return load_seed(path)
    except FileNotFoundError:
        pass
    atomic_file(directory, "identity", os.urandom(SEED_SIZE), True)
    try:
        return load_seed(path)
    except OSError as exc:
        raise IdentityError("QuollCall identity unavailable") from exc


def parse_time(value: Any) -> Optional[float]:
    """Parse a Go RFC 3339 time to epoch seconds. Zero or invalid times give None."""
    if not isinstance(value, str):
        return None
    m = _TIME.fullmatch(value)
    if not m:
        return None
    y, mo, d, h, mi, s, frac, zone = m.groups()
    try:
        dt = datetime(int(y), int(mo), int(d), int(h), int(mi), int(s), int((frac or "0").ljust(9, "0")[:6]), tzinfo=timezone.utc)
    except ValueError:
        return None
    if zone != "Z":
        sign = 1 if zone[0] == "+" else -1
        dt -= sign * timedelta(hours=int(zone[1:3]), minutes=int(zone[4:6]))
    if dt.year <= 1:
        return None
    return (dt - _EPOCH).total_seconds()


def format_time(epoch: float) -> str:
    dt = _EPOCH + timedelta(seconds=epoch)
    text = dt.strftime("%Y-%m-%dT%H:%M:%S")
    fraction = f"{dt.microsecond:06d}".rstrip("0")
    return text + ("." + fraction if fraction else "") + "Z"

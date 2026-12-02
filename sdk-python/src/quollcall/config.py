# SPDX-License-Identifier: MIT
"""SDK configuration."""

from __future__ import annotations

import ipaddress
import os
from dataclasses import dataclass
from typing import Optional, Union
from urllib.parse import urlsplit

from . import protocol
from .errors import ConfigError


@dataclass(frozen=True)
class Config:
    """Client configuration. ``origin``, ``product``, ``version`` and ``data_dir`` are required.

    origin: collector origin, for example ``https://collector.example.com``.
        There is no default: the application must supply it.
    interval: seconds between automatic reports (1 s to 30 days, default 24 h).
    difficulty: ``None`` selects the protocol default; ``0`` explicitly means zero.
    """

    product: str
    version: str
    origin: str
    data_dir: Union[str, "os.PathLike[str]"]
    environment: str = "self-hosted"
    deployment: str = ""
    interval: float = 24 * 3600.0
    exclude_platform: bool = False
    exclude_uptime: bool = False
    allow_local_http: bool = False
    difficulty: Optional[int] = None
    max_difficulty: int = protocol.MAX_PROOF
    proof_timeout: float = 45.0
    max_proof_hashes: int = 1 << 29


def _num(value: object) -> bool:
    return isinstance(value, (int, float)) and not isinstance(value, bool)


def validate(c: Config) -> tuple[str, str, Optional[int], int]:
    """Validate ``c``. Returns (scheme, host, port, difficulty)."""
    bad = ConfigError("invalid QuollCall configuration")
    strings = (c.product, c.version, c.origin, c.environment, c.deployment)
    if not all(isinstance(s, str) for s in strings) or not c.origin or not c.data_dir:
        raise bad
    try:
        os.fspath(c.data_dir)
        if "?" in c.origin or "#" in c.origin:
            raise bad
        u = urlsplit(c.origin)
        host, port = u.hostname, u.port
    except (ValueError, TypeError):
        raise bad from None
    local = False
    if host:
        try:
            local = host == "localhost" or ipaddress.ip_address(host).is_loopback
        except ValueError:
            pass
    ok_url = (u.scheme == "https" or (c.allow_local_http and u.scheme == "http" and local)) and bool(host)
    if (not ok_url or u.username is not None or u.password is not None or u.path not in ("", "/")
            or not protocol.SLUG.fullmatch(c.product) or not protocol.VERSION.fullmatch(c.version)
            or not protocol.LABEL.fullmatch(c.environment)
            or (c.deployment and not protocol.LABEL.fullmatch(c.deployment))):
        raise bad
    for value in (c.interval, c.proof_timeout):
        if not _num(value):
            raise bad
    for value in (c.max_difficulty, c.max_proof_hashes):
        if not protocol.is_int(value):
            raise bad
    if c.difficulty is not None and not protocol.is_int(c.difficulty):
        raise bad
    difficulty = min(protocol.DEFAULT_PROOF, c.max_difficulty) if c.difficulty is None else c.difficulty
    if (not 1 <= c.interval <= 30 * 24 * 3600 or not 0 <= c.max_difficulty <= protocol.MAX_PROOF
            or not 0 <= difficulty <= c.max_difficulty or not 0.001 <= c.proof_timeout <= 120
            or not 1 <= c.max_proof_hashes <= 1 << 29):
        raise bad
    return u.scheme, host or "", port, difficulty

# SPDX-License-Identifier: MIT
"""Exceptions raised by the QuollCall SDK."""

from __future__ import annotations


class QuollCallError(Exception):
    """Base class for every error raised by this package."""


class ConfigError(QuollCallError):
    """The configuration is invalid."""


class PayloadError(QuollCallError):
    """A payload failed local validation and was not sent."""


class IdentityError(QuollCallError):
    """Identity or local state is unavailable, corrupt or insecure.

    The SDK never replaces an existing identity on its own.
    """


class BusyError(QuollCallError):
    """Too many feedback requests are already in flight."""


class CancelledError(QuollCallError):
    """The operation was cancelled (consent change, stop) or timed out."""


class ProofError(QuollCallError):
    """The proof of work exceeded its local time or hash budget."""


class DifficultyError(QuollCallError):
    """The server requires more proof of work than local policy allows."""


class DeliveryUncertainError(QuollCallError):
    """Delivery could not be confirmed. The collector may still have accepted it.

    ``status`` and ``retry_after`` copy the last retryable response when one was
    received; ``__cause__`` holds it. Both are ``None``/``0.0`` otherwise.
    """

    def __init__(self, message: str = "") -> None:
        super().__init__(message)
        self.status: int | None = None
        self.retry_after: float = 0.0


class ResponseError(QuollCallError):
    """The collector rejected the submission."""

    def __init__(self, status: int, code: str = "", retry_after: float = 0.0) -> None:
        super().__init__(f"QuollCall rejected the submission (HTTP {status})")
        self.status = status
        self.code = code
        self.retry_after = retry_after
        self.required_difficulty: int | None = None

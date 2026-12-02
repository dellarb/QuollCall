# SPDX-License-Identifier: MIT
import datetime as dt
import pytest
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

from quollcall import PayloadError, protocol

SEED = bytes(range(32))
KEY = Ed25519PrivateKey.from_private_bytes(SEED)
PUB = KEY.public_key().public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw)
SIG = "jZ51ypPoEcPg2xGpl4anGYu54XSXvAqVTJP7rngKvk6a2jgPfZIP7hNndhBpbS8tJ5GdvJW4XvfB/FE+cuGuBw=="


def test_known_answers():
    assert PUB.hex() == "03a107bff3ce10be1d70dd18e74bc09967e4d6309ba50d5f1ddc8664125531b8"
    assert protocol.fingerprint(PUB) == "56475aa75463474c0285df5dbf2bcab73da651358839e9b77481b2eab107708c"
    assert protocol.sign(KEY, protocol.TELEMETRY_PATH, b"{}") == SIG
    assert protocol.sign(KEY, protocol.FEEDBACK_PATH, b"{}") != SIG
    assert protocol.grind("demo-product", PUB, 12, 0, 20_000, lambda: False) == 15721
    assert protocol.proof_bits("demo-product", PUB, 15721) == 12


def test_grind_budget_and_cancel():
    assert protocol.grind("demo-product", PUB, 26, 0, 100, lambda: False) is None
    with pytest.raises(InterruptedError):
        protocol.grind("demo-product", PUB, 12, 0, 20_000, lambda: True)


def test_grind_wraps_nonce_and_zero_difficulty():
    assert protocol.grind("demo-product", PUB, 0, (1 << 64) - 1, 1, lambda: False) == (1 << 64) - 1


def test_timestamp_canonical():
    t = dt.datetime(2026, 11, 30, 12, 0, 0, tzinfo=dt.timezone.utc)
    assert protocol.timestamp(t) == "2026-11-30T12:00:00Z"
    assert protocol.timestamp(t.replace(microsecond=120000)) == "2026-11-30T12:00:00.12Z"
    assert protocol.timestamp(t.replace(microsecond=1)) == "2026-11-30T12:00:00.000001Z"
    other = dt.timezone(dt.timedelta(hours=5))
    assert protocol.timestamp(t.astimezone(other)) == "2026-11-30T12:00:00Z"


def good():
    return {"consent_level": 1, "consent_version": 1, "session_id": "0" * 32, "environment": "self-hosted",
            "platform": "linux/arm64", "deployment": "docker", "uptime_seconds": 5,
            "metrics": {"requests_total": 120, "ratio": 0.5, "enabled": False, "mode": "fast"}, "errors": {"timeout": 2}}


def test_telemetry_validation():
    protocol.validate_telemetry(good())
    mutations = [
        lambda d: d.update(consent_level=0), lambda d: d.update(consent_level=True),
        lambda d: d.update(consent_version=-1), lambda d: d.update(session_id="ABC"),
        lambda d: d.update(environment="Bad Env"), lambda d: d.update(platform="linux"),
        lambda d: d.update(uptime_seconds=-1), lambda d: d.update(uptime_seconds=True),
        lambda d: d["metrics"].update(Bad=1), lambda d: d["metrics"].update(x=float("nan")),
        lambda d: d["metrics"].update(x=float("inf")), lambda d: d["metrics"].update(x=1e12 + 1),
        lambda d: d["metrics"].update(x="Has Space"), lambda d: d["metrics"].update(x=None),
        lambda d: d["metrics"].update(x=[1]), lambda d: d["errors"].update(e=-1),
        lambda d: d["errors"].update(e=1.5), lambda d: d["errors"].update(e=True),
        lambda d: d["errors"].update(e=1 << 53),
        lambda d: d.update(metrics={f"m{i}": 1 for i in range(51)}),
    ]
    for mutate in mutations:
        d = good()
        mutate(d)
        with pytest.raises(PayloadError):
            protocol.validate_telemetry(d)


def test_feedback_validation():
    protocol.validate_feedback({"message": "hi", "type": "bug", "subject": "s", "reply_email": "a@b.example",
                                "metadata": {"platform": "linux/amd64"}})
    for bad in [{"message": "  "}, {"message": "x" * 5001}, {"message": "a\x00b"}, {"message": "a", "subject": "x" * 201},
                {"message": "a", "subject": "a\nb"}, {"message": "a", "type": "Bug"}, {"message": "a", "reply_email": "Name <a@b.c>"},
                {"message": "a", "metadata": {"platform": "bad"}}, {"message": "a\ud800"}, {}]:
        with pytest.raises(PayloadError):
            protocol.validate_feedback(bad)
    protocol.validate_feedback({"message": "line1\nline2\ttab", "metadata": {"unknown": "ignored"}})


def test_body_framing_and_limit():
    body = protocol.build_body("demo", "1.0", PUB, 7, '{"x":"é"}', 1000)
    import json
    env = json.loads(body)
    assert list(env) == ["product", "version", "timestamp", "public_key", "proof", "submission_id", "data"]
    assert env["proof"] == "7" and env["data"] == {"x": "é"}
    with pytest.raises(PayloadError):
        protocol.build_body("demo", "1.0", PUB, 7, '{"x":"' + "a" * 2000 + '"}', 1000)


def test_platform_label_matches_protocol():
    label = protocol.platform_label()
    assert label == "" or protocol.PLATFORM.fullmatch(label)

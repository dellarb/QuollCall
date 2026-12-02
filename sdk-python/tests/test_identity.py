# SPDX-License-Identifier: MIT
import multiprocessing
import os
import stat
import threading

import pytest

from quollcall import IdentityError, identity


def test_create_reload_and_modes(tmp_path):
    d = str(tmp_path / "p")
    seed = identity.load_or_create_seed(d)
    assert len(seed) == 32 and identity.load_or_create_seed(d) == seed
    assert stat.S_IMODE(os.stat(d + "/identity").st_mode) == 0o600
    assert stat.S_IMODE(os.stat(d).st_mode) == 0o700
    assert os.listdir(d) == ["identity"]  # no temp files left


def test_corrupt_or_unsafe_identity_is_never_replaced(tmp_path):
    d = tmp_path
    path = d / "identity"
    path.write_bytes(b"short")
    os.chmod(path, 0o600)
    with pytest.raises(IdentityError):
        identity.load_or_create_seed(str(d))
    assert path.read_bytes() == b"short"
    path.write_bytes(bytes(32))
    os.chmod(path, 0o640)
    with pytest.raises(IdentityError):
        identity.load_or_create_seed(str(d))
    assert path.read_bytes() == bytes(32)
    os.unlink(path)
    os.mkdir(path)
    with pytest.raises(IdentityError):
        identity.load_or_create_seed(str(d))


def test_threads_agree(tmp_path):
    results = []
    barrier = threading.Barrier(8)

    def run():
        barrier.wait()
        results.append(identity.load_or_create_seed(str(tmp_path)))

    ts = [threading.Thread(target=run) for _ in range(8)]
    [t.start() for t in ts]
    [t.join() for t in ts]
    assert len(set(results)) == 1


def _create(args):
    path, queue = args
    queue.put(identity.load_or_create_seed(path))


def test_processes_agree(tmp_path):
    ctx = multiprocessing.get_context("spawn")
    q = ctx.Queue()
    ps = [ctx.Process(target=_create, args=((str(tmp_path), q),)) for _ in range(6)]
    [p.start() for p in ps]
    seeds = {q.get(timeout=30) for _ in ps}
    [p.join() for p in ps]
    assert len(seeds) == 1


def test_go_state_times():
    assert identity.parse_time("0001-01-01T00:00:00Z") is None
    assert identity.parse_time("2026-12-01T10:00:00.123456789Z") == pytest.approx(1796119200.123456, abs=1e-5)
    assert identity.parse_time("2026-12-01T12:00:00+02:00") == identity.parse_time("2026-12-01T10:00:00Z")
    assert identity.parse_time("garbage") is None and identity.parse_time(None) is None
    assert identity.format_time(1796119200.5) == "2026-12-01T10:00:00.5Z"


def test_state_bounds(tmp_path):
    p = tmp_path / "s.json"
    p.write_text("x" * 5000)
    assert identity.read_state(str(p)) == {}
    p.write_text("[1]")
    assert identity.read_state(str(p)) == {}
    assert identity.read_state(str(tmp_path / "missing")) == {}

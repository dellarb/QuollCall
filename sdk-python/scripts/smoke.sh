#!/bin/sh
# Build a wheel from the source tree, install it into a throwaway environment and
# check the installed package imports and works. Nothing is taken from src/ via
# PYTHONPATH, so a broken package layout or missing module is caught here rather
# than only in the test run.
# Usage: scripts/smoke.sh [image]    (default image: python:3.13-alpine)
set -eu
image="${1:-python:3.13-alpine}"
root="$(cd "$(dirname "$0")/.." && pwd)"
exec docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e PYTHONDONTWRITEBYTECODE=1 \
  -v "$root":/w:ro -w /w "$image" sh -eu -c '
    work="$(mktemp -d)"; cd "$work"
    # Build backends and the wheel itself need writable copies and directories.
    cp -R /w/src /w/README.md /w/pyproject.toml /w/LICENSE .
    pip install -q --disable-pip-version-check build >/dev/null 2>&1
    python -m build --wheel --outdir dist >/dev/null 2>&1
    ls dist/*.whl >/dev/null
    python -m venv /tmp/venv
    /tmp/venv/bin/pip install -q --disable-pip-version-check dist/*.whl >/dev/null 2>&1
    # Import from the installed copy only: drop the source tree from sys.path.
    cd /tmp
    /tmp/venv/bin/python - <<'"'"'EOF'"'"'
import quollcall, os
from quollcall import Client, Config, Feedback, protocol

origin = quollcall.__file__
assert "/tmp/venv" in origin, origin              # the installed package, not ./src
assert hasattr(quollcall, "py.typed") or os.path.exists(os.path.join(os.path.dirname(origin), "py.typed"))

data_dir = os.path.join("/tmp", "smoke-data")
cfg = Config(product="smoke", version="1.0.0", origin="https://collector.example.invalid", data_dir=data_dir)
client = Client(cfg)
preview = client.preview_telemetry(2, 1, metrics={"repositories_total": 3})
assert preview["consent_level"] == 2 and preview["metrics"] == {"repositories_total": 3}
assert protocol.TELEMETRY_PATH == "/v1/telemetry"
client.start()
client.stop()
print("SMOKE OK", origin)
EOF
  '

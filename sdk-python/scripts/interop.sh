#!/bin/sh
# End-to-end check: the Python SDK against the real, unmodified Go collector handler.
# Needs docker; uses golang:1.26-bookworm (build cache under ../../.build-cache) and python:3.13-alpine.
set -eu
root="$(cd "$(dirname "$0")/../.." && pwd)"
cache="$(cd "$root/.." && pwd)/.build-cache"; mkdir -p "$cache"
work="$(mktemp -d "$cache/interop.XXXXXX")"; mkdir -p "$work/data"
port="${PORT:-18751}"; name="qc-interop-$$"
cleanup() { docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf "$work"; }
trap cleanup EXIT
docker run -d --name "$name" --network host --user "$(id -u):$(id -g)" \
  -e GOCACHE=/cache/build -e GOPATH=/cache/gopath -e QUOLLCALL_PY_INTEROP_ADDR="127.0.0.1:$port" -e QUOLLCALL_PY_INTEROP_DIR=/interop \
  -v "$cache":/cache -v "$work":/interop -v "$root":/src -w /src golang:1.26-bookworm \
  go test ./internal/server -run TestPythonSDKInterop -count=1 -v >/dev/null
i=0; until python3 -c "import socket,sys; socket.create_connection(('127.0.0.1',$port),0.5)" 2>/dev/null; do
  i=$((i+1)); [ $i -gt 600 ] && { docker logs "$name"; echo "collector never started" >&2; exit 1; }; sleep 0.5; done
docker run --rm --network host --user "$(id -u):$(id -g)" -e HOME=/tmp -e PYTHONDONTWRITEBYTECODE=1 \
  -v "$root/sdk-python":/w:ro -v "$work":/interop -w /w python:3.13-alpine sh -c \
  'pip install -q --disable-pip-version-check --target /tmp/deps cryptography >/dev/null 2>&1 && PYTHONPATH=/tmp/deps:/w/src python tests/interop_run.py http://127.0.0.1:'"$port"' /interop/data'
touch "$work/done"
docker wait "$name" >/dev/null
docker logs "$name" 2>&1 | tail -8
[ "$(docker inspect -f '{{.State.ExitCode}}' "$name")" = 0 ] && echo "INTEROP OK"

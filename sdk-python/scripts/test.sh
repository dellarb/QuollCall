#!/bin/sh
# Run the test suite in a throwaway container. Usage: scripts/test.sh [image] [pytest args]
# Default image: python:3.13-alpine
set -eu
image="${1:-python:3.13-alpine}"; [ $# -gt 0 ] && shift
root="$(cd "$(dirname "$0")/.." && pwd)"
exec docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -e PYTHONDONTWRITEBYTECODE=1 \
  -v "$root":/w:ro -w /w "$image" sh -c \
  'pip install -q --disable-pip-version-check --target /tmp/deps cryptography pytest >/dev/null 2>&1 && PYTHONPATH=/tmp/deps:/w/src python -m pytest -q -p no:cacheprovider "$@"' sh "$@"

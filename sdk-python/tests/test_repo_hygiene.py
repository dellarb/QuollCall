# SPDX-License-Identifier: MIT
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def test_no_hardcoded_collector_url_and_spdx_headers():
    pattern = re.compile(r"hgolabs|hgo-telemetry|phonehome", re.I)
    for path in ROOT.rglob("*"):
        if path.is_file() and path.suffix in {".py", ".md", ".toml", ".sh"} and "test_repo_hygiene" not in path.name:
            assert not pattern.search(path.read_text()), path
    for path in (ROOT / "src").rglob("*.py"):
        assert path.read_text().startswith("# SPDX-License-Identifier: MIT"), path

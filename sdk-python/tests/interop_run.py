# SPDX-License-Identifier: MIT
"""Driven by scripts/interop.sh against the real Go collector. Not a pytest module."""
import sys

from quollcall import Client, Config, Feedback

origin, data_dir = sys.argv[1], sys.argv[2]
# Difficulty 0 locally: the collector requires 12 bits, so this also exercises the 422 adjustment path.
client = Client(Config(product="pyinterop", version="1.0", origin=origin, data_dir=data_dir, allow_local_http=True,
                       difficulty=0, deployment="interop"))
client.set_metrics_provider(lambda: {"requests_total": 17, "fallback_enabled": True})
client.set_errors_provider(lambda: {"provider_timeout": 1})
client.set_consent(level=1, policy_version=1)
client.start()
import time
deadline = time.time() + 30
import os
while time.time() < deadline and not os.path.exists(os.path.join(data_dir, "quollcall", "pyinterop", "schedule.json")):
    time.sleep(0.05)
time.sleep(1.0)  # let the submission finish
client.set_consent(level=0, policy_version=0)
client.stop()
client.send_feedback(Feedback(type="general", subject="Python interop", message="Feedback from the Python SDK"))
print("python client done")

# SPDX-License-Identifier: MIT
"""Minimal consumer: python consumer.py --server https://collector.example.com --opt-in"""
import argparse
import time

from quollcall import Client, Config, Feedback

ap = argparse.ArgumentParser()
ap.add_argument("--server", required=True, help="collector origin (required)")
ap.add_argument("--product", default="example")
ap.add_argument("--data", default="./data")
ap.add_argument("--opt-in", action="store_true", help="enable automatic telemetry for this run")
ap.add_argument("--local-http", action="store_true", help="allow loopback HTTP for development")
ap.add_argument("--for", dest="seconds", type=float, default=2.0)
ap.add_argument("--feedback", default="")
args = ap.parse_args()

client = Client(Config(product=args.product, version="1.0.0", origin=args.server, data_dir=args.data,
                       allow_local_http=args.local_http, deployment="example"))
client.set_metrics_provider(lambda: {"requests_total": 17, "fallback_enabled": True})
client.set_errors_provider(lambda: {"provider_timeout": 1})
if args.opt_in:
    client.set_consent(level=1, policy_version=1)
client.start()
if args.opt_in:
    time.sleep(args.seconds)
client.set_consent(level=0, policy_version=0)
client.stop()
if args.feedback:
    client.send_feedback(Feedback(type="general", subject="Consumer example", message=args.feedback))

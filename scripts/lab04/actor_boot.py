#!/usr/bin/env python3
"""Prompt 03A bootstrap inside the public python:3.12-slim Task image.

Fetches pinned kubernetes-mcp-server v0.1.3, writes MCP TOML, materializes
actor_report.py from LAB04_ACTOR_SCRIPT_B64, then execs it. No host-precomputed
CLUSTER_REPORT is accepted.
"""
from __future__ import annotations

import base64
import hashlib
import os
import pathlib
import ssl
import sys
import urllib.request


def main() -> None:
    url = os.environ["LAB04_MCP_URL"]
    want = os.environ["LAB04_MCP_SHA256"].lower()
    dest = pathlib.Path(os.environ.get("LAB04_K8S_MCP_BIN", "/tmp/kubernetes-mcp-server"))
    print(f"actor_boot: fetching {url}", flush=True)
    bundle = os.environ.get("SSL_CERT_FILE", "")
    if bundle and pathlib.Path(bundle).is_file():
        ctx = ssl.create_default_context(cafile=bundle)
    else:
        ctx = ssl.create_default_context()
    with urllib.request.urlopen(url, context=ctx, timeout=180) as resp:
        data = resp.read()
    got = hashlib.sha256(data).hexdigest()
    if got != want:
        raise SystemExit(f"mcp sha256 mismatch got={got} want={want}")
    dest.write_bytes(data)
    dest.chmod(0o755)
    print(f"actor_boot: wrote {dest} sha256={got}", flush=True)

    toml = pathlib.Path(os.environ.get("LAB04_K8S_MCP_CONFIG", "/tmp/lab04-k8s-mcp.toml"))
    toml.write_text(
        'port = ""\n'
        'log_file = "stderr"\n'
        'kubeconfig = "/tmp/lab04-actor.kubeconfig"\n'
        'cluster_provider_strategy = "kubeconfig"\n'
        "read_only = true\n"
        'toolsets = ["core"]\n'
        'enabled_tools = ["namespaces_list", "pods_list_in_namespace", "events_list"]\n'
        "\n[[denied_resources]]\n"
        'group = ""\n'
        'version = "v1"\n'
        'kind = "Secret"\n',
        encoding="utf-8",
    )

    script_b64 = os.environ.get("LAB04_ACTOR_SCRIPT_B64", "")
    if not script_b64:
        raise SystemExit("LAB04_ACTOR_SCRIPT_B64 is required")
    report = pathlib.Path("/tmp/actor_report.py")
    report.write_bytes(base64.b64decode(script_b64))
    report.chmod(0o755)
    os.execv(sys.executable, [sys.executable, "-u", str(report)])


if __name__ == "__main__":
    main()

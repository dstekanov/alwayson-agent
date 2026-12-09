#!/usr/bin/env python3
"""Lab 04 private MCP smoke and scoped provisioning; no raw payloads or secrets."""
import os
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "lab03"))
import create_remote_memory as base

TENANT = os.getenv("LAB04_XRAY_TENANT", "lab04-course")
base.PORT = 18150
base.TENANT = "lab04-course"
base.AGENT = "lab04-alwayson"
base.TOKEN_FILE = Path.home() / ".config" / "alwayson-lab04" / "agent-token"


def discover(port, path, token, expected):
    base.PORT = port
    client = base.MCP(path, token)
    result = client.initialize()
    tools = {t["name"]: t["inputSchema"] for t in result["tools"]}
    if not set(expected) <= set(tools):
        raise base.MCPError("Required tools absent")
    print("MCP", port, "discovery PASS:", ", ".join(expected))
    return client, tools


def call(client, tool, arguments):
    result = client.request("tools/call", {"name": tool, "arguments": arguments})
    if result.get("isError") or not (result.get("content") or result.get("structuredContent")):
        raise base.MCPError(tool + ": error or empty response")
    print(tool, "returned a non-error MCP response; inspect semantic content separately.")


def main():
    if len(sys.argv) != 2:
        raise base.MCPError("Usage: probe.py provision|seed|check")
    if sys.argv[1] == "provision":
        base.main()
        return
    if sys.argv[1] not in ("seed", "check"):
        raise base.MCPError("Unknown operation")
    token = os.environ["MCP_XRAY_TOKEN"]
    if not TENANT or not all(c.isascii() and (c.isalnum() or c in "_-") for c in TENANT):
        raise base.MCPError("Invalid tenant")
    endpoint = "/mcp/t/" + TENANT
    xray, _ = discover(18150, endpoint, token, ["remember", "recall"])
    base.expect_denied(base.MCP(endpoint), "Missing token")
    base.expect_denied(base.MCP("/mcp/admin", token), "Scoped token on admin endpoint")
    if sys.argv[1] == "seed":
        # Explicit operator action, one harmless note to register a fresh memory map.
        # Do not repeat if the tenant is already initialized.
        call(xray, "remember", {"text": "Lab 04 synthetic cluster experiment initialization", "title": "lab04-bootstrap"})
        return
    k8s, _ = discover(18097, "/mcp", None, ["namespaces_list", "pods_list_in_namespace"])
    call(k8s, "namespaces_list", {})
    gh, _ = discover(18096, "/mcp", os.environ["GITHUB_PERSONAL_ACCESS_TOKEN"], ["get_file_contents"])
    call(gh, "get_file_contents", {"owner": "google", "repo": "ax", "path": "README.md"})


if __name__ == "__main__":
    try:
        main()
    except (base.MCPError, OSError, ValueError, KeyError, TypeError) as exc:
        print("Lab 04 probe blocked:", type(exc).__name__, file=sys.stderr)
        sys.exit(1)

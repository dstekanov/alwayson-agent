#!/usr/bin/env python3
"""Lab 03: create one tenant and one non-admin agent via X-Ray MCP.

Run on the Mac through the verified loopback SSH tunnel. No model calls.
No tokens in stdout, command arguments, repo, or chat. No automatic rotation.
"""
import getpass
import http.client
import json
import os
from pathlib import Path
import sys

PORT = 18151
TENANT = "lab03-course"
AGENT = "lab03-alwayson"
TOKEN_FILE = Path.home() / ".config" / "alwayson-lab03" / "agent-token"


class MCPError(Exception):
    pass


class MCP:
    def __init__(self, path, token=None):
        self.path = path
        self.token = token
        self.session = None
        self.version = "2025-03-26"
        self.seq = 0

    def request(self, method, params=None, notification=False):
        self.seq += 1
        msg = {"jsonrpc": "2.0", "method": method}
        if not notification:
            msg["id"] = self.seq
        if params is not None:
            msg["params"] = params
        headers = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
                   "MCP-Protocol-Version": self.version}
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        if self.session:
            headers["Mcp-Session-Id"] = self.session
        conn = http.client.HTTPConnection("127.0.0.1", PORT, timeout=30)
        try:
            conn.request("POST", self.path, json.dumps(msg), headers)
            res = conn.getresponse()
            if res.status != 200 and not (notification and res.status in (202, 204)):
                raise MCPError(f"{self.path} {method}: HTTP {res.status}")
            if res.getheader("Mcp-Session-Id"):
                self.session = res.getheader("Mcp-Session-Id")
            if notification:
                return None
            if "text/event-stream" in res.getheader("Content-Type", ""):
                lines = []
                while True:
                    line = res.readline()
                    if not line:
                        raise MCPError("SSE ended without response")
                    if line.startswith(b"data:"):
                        lines.append(line[5:].strip())
                    elif not line.strip() and lines:
                        obj = json.loads(b"\n".join(lines))
                        if obj.get("id") == self.seq:
                            break
                        lines.clear()
            else:
                obj = json.loads(res.read())
            if obj.get("id") != self.seq or "error" in obj or "result" not in obj:
                raise MCPError(f"{method}: MCP error or unexpected response")
            return obj["result"]
        finally:
            conn.close()

    def initialize(self):
        result = self.request("initialize", {
            "protocolVersion": self.version, "capabilities": {},
            "clientInfo": {"name": "lab03-auth", "version": "1.0"}
        })
        self.version = result["protocolVersion"]
        self.request("notifications/initialized", notification=True)
        return self.request("tools/list")

    def call(self, name, arguments):
        result = self.request("tools/call", {"name": name, "arguments": arguments})
        if result.get("isError"):
            raise MCPError(f"{name}: tool returned an error")
        texts = [x["text"] for x in result["content"] if x.get("type") == "text"]
        if len(texts) != 1:
            raise MCPError(f"{name}: unexpected response shape")
        return json.loads(texts[0])


def expect_denied(client, label):
    try:
        client.initialize()
    except MCPError as exc:
        if str(exc).endswith(("HTTP 401", "HTTP 403")):
            print(label, "PASS: denied")
            return
        raise
    raise MCPError(label + ": unexpected access")


def main():
    os.umask(0o077)
    if not sys.stdin.isatty():
        raise MCPError("Run interactively in a Mac terminal.")
    if TOKEN_FILE.exists() or TOKEN_FILE.is_symlink():
        raise MCPError("Token file already exists; do not recreate or overwrite credentials.")
    TOKEN_FILE.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    if TOKEN_FILE.parent.is_symlink() or TOKEN_FILE.parent.stat().st_mode & 0o077:
        raise MCPError("Token directory must be private (0700).")
    admin = getpass.getpass("X-Ray admin token (hidden): ").strip()
    if not admin:
        raise MCPError("No token entered.")
    client = MCP("/mcp/admin", admin)
    discovery = client.initialize()
    tools = {t["name"]: t["inputSchema"] for t in discovery["tools"]}
    for name, fields in {"tenant_create": {"tenant", "name"},
                         "agent_create": {"agent", "tenants", "admin"},
                         "tenant_list": set(), "agent_list": set()}.items():
        if name not in tools or not fields <= set(tools[name].get("properties", {})):
            raise MCPError("Unexpected live admin tool schema: " + name)
    print("Admin MCP discovery PASS")
    agents = client.call("agent_list", {})["agents"] or []
    if any(a["name"] == AGENT for a in agents):
        raise MCPError("Agent already exists; inspect its status before any rotation.")
    tenants = client.call("tenant_list", {})["tenants"] or []
    if any(t.get("key", t.get("Key")) == TENANT for t in tenants):
        print("Tenant already exists; reusing it.")
    else:
        created = client.call("tenant_create", {"tenant": TENANT, "name": "Lab 03 Course"})
        if created.get("endpoint") != "/mcp/t/" + TENANT:
            raise MCPError("Unexpected tenant endpoint; inspect before retry.")
        print("tenant_create PASS:", TENANT)
    result = client.call("agent_create", {"agent": AGENT, "tenants": TENANT, "admin": False})
    token = result["token"]
    if result.get("agent") != AGENT or not isinstance(token, str) or not token:
        raise MCPError("Unexpected agent_create response; inspect agent list before retry.")
    # Save the one-time credential before subsequent checks; never overwrite.
    fd = os.open(TOKEN_FILE, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as out:
        out.write(token + "\n")
        out.flush()
        os.fsync(out.fileno())
    print("agent_create PASS:", AGENT, "expires:", result.get("expires", "unknown"))
    print("Agent token saved privately:", TOKEN_FILE)
    endpoint = "/mcp/t/" + TENANT
    names = [t["name"] for t in MCP(endpoint, token).initialize()["tools"]]
    if not {"remember", "recall"} <= set(names):
        raise MCPError("Tenant does not expose expected memory tools.")
    print("Tenant MCP discovery PASS:", ", ".join(names))
    expect_denied(MCP(endpoint), "Missing token")
    expect_denied(MCP(endpoint, "lab03-invalid-token"), "Invalid token")
    expect_denied(MCP("/mcp/admin", token), "Non-admin on admin endpoint")
    print("Scoped agent provisioning PASS; cross-tenant memory test remains next.")


if __name__ == "__main__":
    try:
        main()
    except MCPError as exc:
        print("LAB03 AUTH PARTIAL:", exc, file=sys.stderr)
        sys.exit(1)
    except (OSError, ValueError, KeyError, TypeError, http.client.HTTPException) as exc:
        print("LAB03 AUTH PARTIAL:", type(exc).__name__,
              "Inspect current tenant/agent state before retrying; no automatic rotation.", file=sys.stderr)
        sys.exit(1)

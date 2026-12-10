#!/usr/bin/env python3
"""Lab 04 Prompt 03A: collect a bounded cluster report INSIDE the AX actor.

Starts a pinned kubernetes-mcp-server child over stdio, calls allowlisted read-only
tools, and writes /workspace/cluster-report.json. The host must not precompute
or inject the report body.
"""
from __future__ import annotations

import json
import os
import select
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path

MCP_BIN = os.environ.get("LAB04_K8S_MCP_BIN", "/usr/local/bin/kubernetes-mcp-server")
MCP_CONFIG = os.environ.get("LAB04_K8S_MCP_CONFIG", "/etc/lab04/k8s-mcp.toml")
REPORT_PATH = Path(os.environ.get("LAB04_REPORT_PATH", "/workspace/cluster-report.json"))
PROTOCOL = "2025-03-26"


def die(msg: str, code: int = 1) -> None:
    print(f"actor_report: {msg}", file=sys.stderr)
    raise SystemExit(code)


def write_kubeconfig() -> str:
    token = os.environ.get("KUBE_TOKEN", "").strip()
    ca = os.environ.get("KUBE_CA_DATA", "").strip()
    if not token:
        die("KUBE_TOKEN is required (scoped ServiceAccount token)")
    if not ca:
        die("KUBE_CA_DATA is required")
    server = os.environ.get("KUBE_SERVER", "https://kubernetes.default.svc.cluster.local")
    cfg = Path(os.environ.get("TMPDIR", "/tmp")) / "lab04-actor.kubeconfig"
    cfg.write_text(
        f"""apiVersion: v1
kind: Config
clusters:
- name: cluster
  cluster:
    server: {server}
    certificate-authority-data: {ca}
users:
- name: lab04-actor
  user:
    token: {token}
contexts:
- name: lab04-actor
  context: {{cluster: cluster, user: lab04-actor}}
current-context: lab04-actor
""",
        encoding="utf-8",
    )
    cfg.chmod(0o600)
    # Drop secrets from the environment after writing the file.
    os.environ.pop("KUBE_TOKEN", None)
    os.environ.pop("KUBE_CA_DATA", None)
    os.environ["KUBECONFIG"] = str(cfg)
    return str(cfg)


class MCPClient:
    def __init__(self, proc: subprocess.Popen[bytes]) -> None:
        self.proc = proc
        self._id = 0
        self._buf = b""

    def _next_id(self) -> int:
        self._id += 1
        return self._id

    def _read_message(self, timeout: float = 30.0) -> dict:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if b"\n" in self._buf:
                line, self._buf = self._buf.split(b"\n", 1)
                line = line.strip()
                if not line:
                    continue
                return json.loads(line.decode())
            remaining = max(0.05, deadline - time.monotonic())
            r, _, _ = select.select([self.proc.stdout], [], [], remaining)
            if not r:
                continue
            chunk = self.proc.stdout.read1(65536)  # type: ignore[attr-defined]
            if not chunk:
                die("kubernetes-mcp-server closed stdout")
            self._buf += chunk
        die("timeout waiting for MCP response")

    def request(self, method: str, params: dict | None = None) -> dict:
        msg: dict = {"jsonrpc": "2.0", "id": self._next_id(), "method": method}
        if params is not None:
            msg["params"] = params
        raw = (json.dumps(msg) + "\n").encode()
        assert self.proc.stdin is not None
        self.proc.stdin.write(raw)
        self.proc.stdin.flush()
        while True:
            resp = self._read_message()
            if resp.get("id") == msg["id"]:
                if "error" in resp:
                    die(f"MCP {method} error: {resp['error']}")
                return resp.get("result") or {}
            # Ignore unrelated notifications/responses.

    def notify(self, method: str, params: dict | None = None) -> None:
        msg: dict = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            msg["params"] = params
        raw = (json.dumps(msg) + "\n").encode()
        assert self.proc.stdin is not None
        self.proc.stdin.write(raw)
        self.proc.stdin.flush()


def tool_text(result: dict) -> str:
    parts: list[str] = []
    for item in result.get("content") or []:
        if isinstance(item, dict) and item.get("type") == "text":
            parts.append(str(item.get("text") or ""))
    if result.get("structuredContent") is not None:
        parts.append(json.dumps(result["structuredContent"]))
    return "\n".join(parts)


def parse_jsonish(text: str):
    text = text.strip()
    if not text:
        return None
    try:
        return json.loads(text)
    except json.JSONDecodeError:
        # Some servers wrap JSON in markdown fences or prose; take first object/array.
        for start, end in (("{", "}"), ("[", "]")):
            i, j = text.find(start), text.rfind(end)
            if i >= 0 and j > i:
                try:
                    return json.loads(text[i : j + 1])
                except json.JSONDecodeError:
                    pass
    return {"raw": text[:4000]}


def summarize_namespaces(payload) -> dict:
    names: list[str] = []
    if isinstance(payload, dict):
        items = payload.get("items") or payload.get("namespaces") or payload.get("result") or []
        if isinstance(items, list):
            for it in items:
                if isinstance(it, str):
                    names.append(it)
                elif isinstance(it, dict):
                    n = it.get("name") or (it.get("metadata") or {}).get("name")
                    if n:
                        names.append(str(n))
    elif isinstance(payload, list):
        for it in payload:
            if isinstance(it, str):
                names.append(it)
            elif isinstance(it, dict):
                n = it.get("name") or (it.get("metadata") or {}).get("name")
                if n:
                    names.append(str(n))
    names = sorted(set(names))
    return {"count": len(names), "names": names}


def summarize_pods(payload) -> dict:
    phases: dict[str, int] = {}
    sample: list[dict] = []
    items = []
    if isinstance(payload, dict):
        items = payload.get("items") or payload.get("pods") or []
    elif isinstance(payload, list):
        items = payload
    if not isinstance(items, list):
        items = []
    for it in items:
        if not isinstance(it, dict):
            continue
        meta = it.get("metadata") or {}
        status = it.get("status") or {}
        phase = status.get("phase") or it.get("phase") or "Unknown"
        phases[phase] = phases.get(phase, 0) + 1
        if len(sample) < 25:
            sample.append(
                {
                    "namespace": meta.get("namespace") or it.get("namespace") or "",
                    "name": meta.get("name") or it.get("name") or "",
                    "phase": phase,
                }
            )
    return {"total": sum(phases.values()), "phases": phases, "sample": sample}


def summarize_events(payload) -> dict:
    reasons: dict[str, int] = {}
    markers: list[str] = []
    items = []
    if isinstance(payload, dict):
        items = payload.get("items") or payload.get("events") or []
    elif isinstance(payload, list):
        items = payload
    if not isinstance(items, list):
        items = []
    for it in items:
        if not isinstance(it, dict):
            continue
        reason = str(it.get("reason") or (it.get("metadata") or {}).get("reason") or "Unknown")
        reasons[reason] = reasons.get(reason, 0) + 1
        note = str(it.get("message") or it.get("note") or "")
        name = str((it.get("metadata") or {}).get("name") or it.get("name") or "")
        if "lab04-03a-fresh" in note or "lab04-03a-fresh" in name:
            markers.append(name or note[:120])
    return {"count": len(items), "reasons": reasons, "fresh_markers": markers[:10]}


def main() -> None:
    write_kubeconfig()
    if not Path(MCP_BIN).is_file():
        die(f"missing kubernetes-mcp-server at {MCP_BIN}")
    if not Path(MCP_CONFIG).is_file():
        die(f"missing MCP config at {MCP_CONFIG}")

    env = {
        "HOME": os.environ.get("HOME", "/tmp"),
        "PATH": os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin"),
        "KUBECONFIG": os.environ["KUBECONFIG"],
        "SSL_CERT_FILE": os.environ.get("SSL_CERT_FILE", ""),
    }
    # Do not pass unrelated parent secrets into the MCP child.
    env = {k: v for k, v in env.items() if v}

    proc = subprocess.Popen(
        [MCP_BIN, "--config", MCP_CONFIG],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
    )
    client = MCPClient(proc)
    try:
        init = client.request(
            "initialize",
            {
                "protocolVersion": PROTOCOL,
                "capabilities": {},
                "clientInfo": {"name": "lab04-actor-report", "version": "03a"},
            },
        )
        client.notify("notifications/initialized")
        tools = {t.get("name") for t in (client.request("tools/list", {}) or {}).get("tools") or []}
        required = {"namespaces_list", "pods_list_in_namespace", "events_list"}
        if not required <= tools:
            die(f"MCP tools missing; have={sorted(tools)}")

        observed_at = datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")
        ns_raw = parse_jsonish(tool_text(client.request("tools/call", {"name": "namespaces_list", "arguments": {}})))
        # Bounded: one namespace for pods/events to keep the report small.
        target_ns = os.environ.get("LAB04_REPORT_NAMESPACE", "lab04-alwayson")
        pods_raw = parse_jsonish(
            tool_text(
                client.request(
                    "tools/call",
                    {"name": "pods_list_in_namespace", "arguments": {"namespace": target_ns}},
                )
            )
        )
        events_raw = parse_jsonish(
            tool_text(
                client.request(
                    "tools/call",
                    {"name": "events_list", "arguments": {"namespace": target_ns}},
                )
            )
        )

        report = {
            "schema": "lab04-actor-cluster-report/v1",
            "source": "ax-actor-kubernetes-mcp",
            "mcp_server": "kubernetes-mcp-server",
            "mcp_protocol": init.get("protocolVersion") or PROTOCOL,
            "observed_at": observed_at,
            "namespace_focus": target_ns,
            "namespaces": summarize_namespaces(ns_raw),
            "pods": summarize_pods(pods_raw),
            "events": summarize_events(events_raw),
            "notes": [
                "Collected inside the AX Task actor via stdio MCP; not host-precomputed.",
                "Pod phase counts are not readiness. Secret resources remain denied by MCP config and RBAC.",
            ],
        }
        REPORT_PATH.parent.mkdir(parents=True, exist_ok=True)
        REPORT_PATH.write_text(json.dumps(report, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        print(f"wrote {REPORT_PATH}")
        print(json.dumps({"observed_at": observed_at, "pods_total": report["pods"]["total"], "ns_count": report["namespaces"]["count"]}))
    finally:
        try:
            if proc.stdin:
                proc.stdin.close()
        except Exception:
            pass
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()

    # Keep the sandbox alive for Studio / ax ssh inspection.
    sleep_for = int(os.environ.get("LAB04_ACTOR_SLEEP", "600"))
    time.sleep(max(0, sleep_for))


if __name__ == "__main__":
    main()

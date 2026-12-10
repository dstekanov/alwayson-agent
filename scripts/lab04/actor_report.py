#!/usr/bin/env python3
"""Lab 04 Prompt 03A: collect a bounded cluster report INSIDE the AX actor.

Starts a pinned kubernetes-mcp-server child over stdio (Content-Length framing),
calls allowlisted read-only tools, and writes /workspace/cluster-report.json.
The host must not precompute or inject the report body.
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
    """Stdio MCP client using Content-Length framing (MCP standard)."""

    def __init__(self, proc: subprocess.Popen[bytes]) -> None:
        self.proc = proc
        self._id = 0
        self._buf = b""

    def _next_id(self) -> int:
        self._id += 1
        return self._id

    def _send(self, obj: dict) -> None:
        raw = json.dumps(obj).encode()
        frame = f"Content-Length: {len(raw)}\r\n\r\n".encode() + raw
        assert self.proc.stdin is not None
        self.proc.stdin.write(frame)
        self.proc.stdin.flush()

    def _read_message(self, timeout: float = 60.0) -> dict:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if b"\r\n\r\n" in self._buf:
                header_blob, rest = self._buf.split(b"\r\n\r\n", 1)
                headers: dict[str, str] = {}
                for line in header_blob.split(b"\r\n"):
                    if b":" in line:
                        k, v = line.split(b":", 1)
                        headers[k.decode().strip().lower()] = v.decode().strip()
                n = int(headers.get("content-length", "0"))
                if len(rest) >= n:
                    body, self._buf = rest[:n], rest[n:]
                    return json.loads(body.decode())
                # Incomplete body; keep waiting.
            remaining = max(0.05, deadline - time.monotonic())
            r, _, _ = select.select([self.proc.stdout], [], [], remaining)
            if not r:
                continue
            chunk = self.proc.stdout.read1(65536)  # type: ignore[attr-defined]
            if not chunk:
                err = b""
                if self.proc.stderr:
                    err = self.proc.stderr.read() or b""
                die(f"kubernetes-mcp-server closed stdout: {err[:500]!r}")
            self._buf += chunk
        die("timeout waiting for MCP response")

    def request(self, method: str, params: dict | None = None) -> dict:
        msg: dict = {"jsonrpc": "2.0", "id": self._next_id(), "method": method}
        if params is not None:
            msg["params"] = params
        self._send(msg)
        while True:
            resp = self._read_message()
            if resp.get("id") == msg["id"]:
                if "error" in resp:
                    die(f"MCP {method} error: {resp['error']}")
                return resp.get("result") or {}

    def notify(self, method: str, params: dict | None = None) -> None:
        msg: dict = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            msg["params"] = params
        self._send(msg)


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
        if "raw" in payload and len(payload) == 1:
            return {"count": 0, "names": [], "parse_error": True, "preview": str(payload["raw"])[:400]}
        items = payload.get("items") or payload.get("namespaces") or payload.get("result") or []
        if isinstance(items, list):
            for it in items:
                if isinstance(it, str):
                    names.append(it)
                elif isinstance(it, dict):
                    n = it.get("name") or (it.get("metadata") or {}).get("name")
                    if n:
                        names.append(str(n))
        # Some servers return {"namespace_list":[...]} or flat map.
        for key in ("namespace_list", "NamespaceList"):
            alt = payload.get(key)
            if isinstance(alt, list):
                for it in alt:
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
        if "raw" in payload and len(payload) == 1:
            return {"total": 0, "phases": {}, "sample": [], "parse_error": True, "preview": str(payload["raw"])[:400]}
        items = payload.get("items") or payload.get("pods") or payload.get("result") or []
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
        if "raw" in payload and len(payload) == 1:
            raw = str(payload["raw"])
            markers = [m for m in ["lab04-03a-fresh"] if m in raw]
            return {
                "count": 0,
                "reasons": {},
                "fresh_markers": markers,
                "parse_error": True,
                "preview": raw[:400],
            }
        items = payload.get("items") or payload.get("events") or payload.get("result") or []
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
        calls: dict[str, dict] = {}
        for name, args in [
            ("namespaces_list", {}),
            ("pods_list_in_namespace", {"namespace": os.environ.get("LAB04_REPORT_NAMESPACE", "lab04-alwayson")}),
            ("events_list", {"namespace": os.environ.get("LAB04_REPORT_NAMESPACE", "lab04-alwayson")}),
        ]:
            result = client.request("tools/call", {"name": name, "arguments": args})
            if result.get("isError"):
                die(f"MCP tool {name} returned isError: {tool_text(result)[:500]}")
            text = tool_text(result)
            calls[name] = {
                "text_len": len(text),
                "preview": text[:500],
                "parsed": parse_jsonish(text),
            }

        target_ns = os.environ.get("LAB04_REPORT_NAMESPACE", "lab04-alwayson")
        report = {
            "schema": "lab04-actor-cluster-report/v1",
            "source": "ax-actor-kubernetes-mcp",
            "mcp_server": "kubernetes-mcp-server",
            "mcp_protocol": init.get("protocolVersion") or PROTOCOL,
            "observed_at": observed_at,
            "namespace_focus": target_ns,
            "namespaces": summarize_namespaces(calls["namespaces_list"]["parsed"]),
            "pods": summarize_pods(calls["pods_list_in_namespace"]["parsed"]),
            "events": summarize_events(calls["events_list"]["parsed"]),
            "tool_previews": {
                k: {"text_len": v["text_len"], "preview": v["preview"]} for k, v in calls.items()
            },
            "notes": [
                "Collected inside the AX Task actor via stdio MCP; not host-precomputed.",
                "Pod phase counts are not readiness. Secret resources remain denied by MCP config and RBAC.",
            ],
        }
        # Require a non-empty observation for acceptance.
        if report["namespaces"]["count"] == 0 and report["pods"]["total"] == 0:
            die(
                "empty observation; previews="
                + json.dumps(report["tool_previews"])[:1500]
            )
        REPORT_PATH.parent.mkdir(parents=True, exist_ok=True)
        REPORT_PATH.write_text(json.dumps(report, indent=2, sort_keys=True) + "\n", encoding="utf-8")
        print(f"wrote {REPORT_PATH}", flush=True)
        print(
            json.dumps(
                {
                    "observed_at": observed_at,
                    "pods_total": report["pods"]["total"],
                    "ns_count": report["namespaces"]["count"],
                    "events_count": report["events"]["count"],
                    "fresh_markers": report["events"]["fresh_markers"],
                }
            ),
            flush=True,
        )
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

    sleep_for = int(os.environ.get("LAB04_ACTOR_SLEEP", "600"))
    time.sleep(max(0, sleep_for))


if __name__ == "__main__":
    main()

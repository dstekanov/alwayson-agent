#!/usr/bin/env python3
"""Lab 04 Prompt 03A: collect a bounded cluster report INSIDE the AX actor.

Starts a pinned kubernetes-mcp-server child over stdio (newline-delimited JSON),
calls allowlisted read-only tools, and writes /workspace/cluster-report.json.
Tool texts are kubectl-style tables or YAML (not JSON). The host must not
precompute or inject the report body.
"""
from __future__ import annotations

import json
import os
import re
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
    os.environ.pop("KUBE_TOKEN", None)
    os.environ.pop("KUBE_CA_DATA", None)
    os.environ["KUBECONFIG"] = str(cfg)
    return str(cfg)


class MCPClient:
    """Stdio MCP client using newline-delimited JSON (kubernetes-mcp-server v0.1.3)."""

    def __init__(self, proc: subprocess.Popen[bytes]) -> None:
        self.proc = proc
        self._id = 0
        self._buf = b""

    def _next_id(self) -> int:
        self._id += 1
        return self._id

    def _send(self, obj: dict) -> None:
        raw = (json.dumps(obj) + "\n").encode()
        assert self.proc.stdin is not None
        self.proc.stdin.write(raw)
        self.proc.stdin.flush()

    def _read_message(self, timeout: float = 60.0) -> dict:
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
    return "\n".join(parts)


def _split_table(text: str) -> tuple[list[str], list[list[str]]]:
    lines = [ln.rstrip() for ln in text.splitlines() if ln.strip()]
    if not lines:
        return [], []
    header = re.split(r"\s{2,}", lines[0].strip())
    rows: list[list[str]] = []
    for ln in lines[1:]:
        rows.append(re.split(r"\s{2,}", ln.strip()))
    return header, rows


def summarize_namespaces(text: str) -> dict:
    header, rows = _split_table(text)
    names: list[str] = []
    name_idx = next((i for i, h in enumerate(header) if h.upper() == "NAME"), 2 if len(header) > 2 else 0)
    for row in rows:
        if len(row) > name_idx:
            names.append(row[name_idx])
    names = sorted(set(n for n in names if n and n != "<none>"))
    return {"count": len(names), "names": names}


def summarize_pods(text: str) -> dict:
    header, rows = _split_table(text)
    upper = [h.upper() for h in header]
    name_idx = next((i for i, h in enumerate(upper) if h == "NAME"), None)
    status_idx = next((i for i, h in enumerate(upper) if h == "STATUS"), None)
    ns_idx = next((i for i, h in enumerate(upper) if h == "NAMESPACE"), None)
    phases: dict[str, int] = {}
    sample: list[dict] = []
    for row in rows:
        if name_idx is None or name_idx >= len(row):
            continue
        name = row[name_idx]
        phase = row[status_idx] if status_idx is not None and status_idx < len(row) else "Unknown"
        ns = row[ns_idx] if ns_idx is not None and ns_idx < len(row) else ""
        phases[phase] = phases.get(phase, 0) + 1
        if len(sample) < 25:
            sample.append({"namespace": ns, "name": name, "phase": phase})
    return {"total": sum(phases.values()), "phases": phases, "sample": sample}


def summarize_events(text: str) -> dict:
    # kubernetes-mcp-server emits YAML-ish blocks after a comment header.
    reasons: dict[str, int] = {}
    markers: list[str] = []
    blocks = re.split(r"\n-\s+InvolvedObject:", text)
    count = 0
    for block in blocks[1:]:
        count += 1
        reason_m = re.search(r"^\s*Reason:\s*(.+)$", block, re.M)
        message_m = re.search(r"^\s*Message:\s*(.+)$", block, re.M)
        # Name may be under InvolvedObject after the split ate the key.
        name_m = re.search(r"^\s*Name:\s*(.+)$", block, re.M)
        reason = (reason_m.group(1).strip() if reason_m else "Unknown")
        reasons[reason] = reasons.get(reason, 0) + 1
        message = message_m.group(1).strip() if message_m else ""
        name = name_m.group(1).strip() if name_m else ""
        if "lab04-03a-fresh" in message or "lab04-03a-fresh" in name or "lab04-03a-fresh" in block:
            hit = next(
                (m for m in re.findall(r"lab04-03a-fresh-[0-9T:-]+", message + " " + name + " " + block)),
                message[:120] or name or "marker",
            )
            markers.append(hit)
    if "lab04-03a-fresh" in text:
        for m in re.findall(r"lab04-03a-fresh-[0-9T:-]+", text):
            markers.append(m)
    return {"count": count, "reasons": reasons, "fresh_markers": sorted(set(markers))[:10]}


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
        target_ns = os.environ.get("LAB04_REPORT_NAMESPACE", "lab04-alwayson")
        texts: dict[str, str] = {}
        for name, args in [
            ("namespaces_list", {}),
            ("pods_list_in_namespace", {"namespace": target_ns}),
            ("events_list", {"namespace": target_ns}),
        ]:
            result = client.request("tools/call", {"name": name, "arguments": args})
            if result.get("isError"):
                die(f"MCP tool {name} returned isError: {tool_text(result)[:500]}")
            texts[name] = tool_text(result)

        report = {
            "schema": "lab04-actor-cluster-report/v1",
            "source": "ax-actor-kubernetes-mcp",
            "mcp_server": "kubernetes-mcp-server",
            "mcp_protocol": init.get("protocolVersion") or PROTOCOL,
            "observed_at": observed_at,
            "namespace_focus": target_ns,
            "namespaces": summarize_namespaces(texts["namespaces_list"]),
            "pods": summarize_pods(texts["pods_list_in_namespace"]),
            "events": summarize_events(texts["events_list"]),
            "tool_previews": {k: v[:400] for k, v in texts.items()},
            "notes": [
                "Collected inside the AX Task actor via stdio MCP; not host-precomputed.",
                "Pod STATUS from MCP tables is not readiness. Secret resources remain denied.",
            ],
        }
        if report["namespaces"]["count"] == 0 or report["pods"]["total"] == 0:
            die("empty observation; previews=" + json.dumps(report["tool_previews"])[:1500])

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

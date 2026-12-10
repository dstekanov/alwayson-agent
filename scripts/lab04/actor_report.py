#!/usr/bin/env python3
"""Lab 04 Prompt 03A-C: bounded in-actor K8s MCP report + RESULT contract.

Uses gateway-injected kube credentials: KUBE_TOKEN is the Substrate placeholder
("replaced-by-egress"); the real SA token never belongs in the Task YAML.
TLS trust for MITM egress comes from SSL_CERT_FILE (not Task-embedded CA).
"""
from __future__ import annotations

import base64
import hashlib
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
RESULT_PATH = Path(os.environ.get("LAB04_RESULT_PATH", "/workspace/RESULT.json"))
PROTOCOL = "2025-03-26"
MAX_FRAME = int(os.environ.get("LAB04_MCP_MAX_FRAME", "65536"))
MAX_TOOL_CHARS = int(os.environ.get("LAB04_MCP_MAX_TOOL_CHARS", "48000"))
PLACEHOLDER_TOKENS = {"replaced-by-egress", "kagent-credential-injected"}


def die(msg: str, code: int = 1) -> None:
    print(f"actor_report: {msg}", file=sys.stderr)
    try:
        write_result("error", error=msg[:800])
    except Exception:
        pass
    raise SystemExit(code)


def write_result(status: str, **extra) -> None:
    body = {
        "schema": "lab04-actor-result/v1",
        "status": status,
        "observed_at": datetime.now(timezone.utc).isoformat().replace("+00:00", "Z"),
        "report_path": str(REPORT_PATH),
        **extra,
    }
    RESULT_PATH.parent.mkdir(parents=True, exist_ok=True)
    RESULT_PATH.write_text(json.dumps(body, indent=2, sort_keys=True) + "\n", encoding="utf-8")


def write_kubeconfig() -> str:
    token = os.environ.get("KUBE_TOKEN", "").strip()
    if not token:
        die("KUBE_TOKEN is required (placeholder replaced-by-egress for gateway injection)")
    if token not in PLACEHOLDER_TOKENS and token.startswith("eyJ"):
        # Soft warning path: still refuse to keep a real JWT in the guest env after write.
        print("actor_report: warning: KUBE_TOKEN looks like a JWT; expected replaced-by-egress", file=sys.stderr)

    bundle = os.environ.get("SSL_CERT_FILE", "").strip()
    if not bundle or not Path(bundle).is_file():
        die("SSL_CERT_FILE trust bundle is required for egress MITM (no Task-embedded KUBE_CA_DATA)")
    ca_pem = Path(bundle).read_text(encoding="utf-8")
    if "BEGIN CERTIFICATE" not in ca_pem:
        die("SSL_CERT_FILE does not look like a PEM trust bundle")
    ca_b64 = base64.b64encode(ca_pem.encode()).decode()

    server = os.environ.get("KUBE_SERVER", "https://kubernetes.default.svc.cluster.local")
    cfg = Path(os.environ.get("TMPDIR", "/tmp")) / "lab04-actor.kubeconfig"
    cfg.write_text(
        f"""apiVersion: v1
kind: Config
clusters:
- name: cluster
  cluster:
    server: {server}
    certificate-authority-data: {ca_b64}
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
    """Newline-delimited JSON MCP client with a hard frame budget (64KiB default)."""

    def __init__(self, proc: subprocess.Popen[bytes], max_frame: int = MAX_FRAME) -> None:
        self.proc = proc
        self._id = 0
        self._buf = b""
        self.max_frame = max_frame

    def _next_id(self) -> int:
        self._id += 1
        return self._id

    def _send(self, obj: dict) -> None:
        raw = (json.dumps(obj) + "\n").encode()
        if len(raw) > self.max_frame:
            die(f"outbound MCP frame {len(raw)} exceeds max {self.max_frame}")
        assert self.proc.stdin is not None
        self.proc.stdin.write(raw)
        self.proc.stdin.flush()

    def _read_message(self, timeout: float = 60.0) -> dict:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if len(self._buf) > self.max_frame:
                die(f"inbound MCP buffer exceeded max frame {self.max_frame}")
            if b"\n" in self._buf:
                line, self._buf = self._buf.split(b"\n", 1)
                line = line.strip()
                if not line:
                    continue
                if len(line) > self.max_frame:
                    die(f"inbound MCP line {len(line)} exceeds max frame {self.max_frame}")
                return json.loads(line.decode())
            remaining = max(0.05, deadline - time.monotonic())
            r, _, _ = select.select([self.proc.stdout], [], [], remaining)
            if not r:
                continue
            chunk = self.proc.stdout.read1(min(65536, self.max_frame))  # type: ignore[attr-defined]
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
    text = "\n".join(parts)
    if len(text) > MAX_TOOL_CHARS:
        text = text[:MAX_TOOL_CHARS] + "\n…[truncated]"
    return text


def _split_table(text: str) -> tuple[list[str], list[list[str]]]:
    lines = [ln.rstrip() for ln in text.splitlines() if ln.strip()]
    if not lines:
        return [], []
    header = re.split(r"\s{2,}", lines[0].strip())
    rows = [re.split(r"\s{2,}", ln.strip()) for ln in lines[1:]]
    return header, rows


def summarize_namespaces(text: str) -> dict:
    header, rows = _split_table(text)
    name_idx = next((i for i, h in enumerate(header) if h.upper() == "NAME"), 2 if len(header) > 2 else 0)
    names = sorted({row[name_idx] for row in rows if len(row) > name_idx and row[name_idx] != "<none>"})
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
    reasons: dict[str, int] = {}
    markers: list[str] = []
    blocks = re.split(r"\n-\s+InvolvedObject:", text)
    count = 0
    for block in blocks[1:]:
        count += 1
        reason_m = re.search(r"^\s*Reason:\s*(.+)$", block, re.M)
        message_m = re.search(r"^\s*Message:\s*(.+)$", block, re.M)
        name_m = re.search(r"^\s*Name:\s*(.+)$", block, re.M)
        reason = reason_m.group(1).strip() if reason_m else "Unknown"
        reasons[reason] = reasons.get(reason, 0) + 1
        message = message_m.group(1).strip() if message_m else ""
        name = name_m.group(1).strip() if name_m else ""
        blob = message + " " + name + " " + block
        if "lab04-03a-fresh" in blob:
            hit = next(
                (m for m in re.findall(r"lab04-03a-fresh-[0-9T:-]+", blob)),
                message[:120] or name or "marker",
            )
            markers.append(hit)
    if "lab04-03a-fresh" in text:
        markers.extend(re.findall(r"lab04-03a-fresh-[0-9T:-]+", text))
    return {"count": count, "reasons": reasons, "fresh_markers": sorted(set(markers))[:10]}


def main() -> int:
    try:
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
        client = MCPClient(proc, max_frame=MAX_FRAME)
        try:
            init = client.request(
                "initialize",
                {
                    "protocolVersion": PROTOCOL,
                    "capabilities": {},
                    "clientInfo": {"name": "lab04-actor-report", "version": "03a-c"},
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
                "credential_mode": "gateway-ate-secret",
                "mcp_server": "kubernetes-mcp-server",
                "mcp_protocol": init.get("protocolVersion") or PROTOCOL,
                "mcp_max_frame": MAX_FRAME,
                "observed_at": observed_at,
                "namespace_focus": target_ns,
                "namespaces": summarize_namespaces(texts["namespaces_list"]),
                "pods": summarize_pods(texts["pods_list_in_namespace"]),
                "events": summarize_events(texts["events_list"]),
                "tool_previews": {k: v[:400] for k, v in texts.items()},
                "notes": [
                    "Collected inside the AX Task actor via stdio MCP; not host-precomputed.",
                    "Kube Authorization injected by Gateway ate-secret; Task holds replaced-by-egress only.",
                    "Pod STATUS from MCP tables is not readiness. Secret resources remain denied.",
                ],
            }
            if report["namespaces"]["count"] == 0 or report["pods"]["total"] == 0:
                die("empty observation; previews=" + json.dumps(report["tool_previews"])[:1500])

            REPORT_PATH.parent.mkdir(parents=True, exist_ok=True)
            raw = json.dumps(report, indent=2, sort_keys=True) + "\n"
            REPORT_PATH.write_text(raw, encoding="utf-8")
            digest = hashlib.sha256(raw.encode()).hexdigest()
            write_result(
                "ok",
                report_sha256=digest,
                pods_total=report["pods"]["total"],
                ns_count=report["namespaces"]["count"],
                events_count=report["events"]["count"],
                fresh_markers=report["events"]["fresh_markers"],
                credential_mode="gateway-ate-secret",
            )
            print(f"wrote {REPORT_PATH} sha256={digest}", flush=True)
            print(
                json.dumps(
                    {
                        "status": "ok",
                        "observed_at": observed_at,
                        "report_sha256": digest,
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
    except SystemExit as e:
        code = int(e.code) if isinstance(e.code, int) else 1
        if code != 0 and not RESULT_PATH.exists():
            try:
                write_result("error", error=str(e))
            except Exception:
                pass
        if code != 0:
            return code
    except Exception as e:
        try:
            write_result("error", error=str(e)[:800])
        except Exception:
            pass
        print(f"actor_report: {e}", file=sys.stderr)
        return 1

    sleep_for = int(os.environ.get("LAB04_ACTOR_SLEEP", "600"))
    time.sleep(max(0, sleep_for))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

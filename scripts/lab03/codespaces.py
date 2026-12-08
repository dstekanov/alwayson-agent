#!/usr/bin/env python3
"""Deploy the instructor's pinned abox bundle in a dedicated GitHub Codespace.
No work is performed at import time. No credentials or deployment state in Git.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import socket
import subprocess
import sys
import tarfile
import tempfile
import time

PIN = "b29cb3beda905af1594107a5eadd5c197cf3ea29"
ABOX = "https://github.com/den-vasyliev/abox.git"
OCI = "ghcr.io/den-vasyliev/abox/releases-kagent-1.0"
CLUSTER = "abox-lab03"
CONTEXT = "kind-" + CLUSTER
PORT = 18150
GIB = 1024**3
ROOT = Path(__file__).resolve().parents[2]
STATE = ROOT / ".lab03"
BIN = STATE / "bin"
SRC = STATE / "abox"
KCFG = STATE / "kubeconfig"
DIGEST = re.compile(r"sha256:[0-9a-f]{64}\Z")
SEMVER = re.compile(r"[0-9]+\.[0-9]+\.[0-9]+\Z")
# SHA256 values from each pinned GitHub release's asset metadata.
TOOLS = (
    ("opentofu/opentofu", "v1.11.4", "tofu_1.11.4_linux_amd64.tar.gz", "0d744081951095c3e54fd4f0af5c48491ec03116ab02f1ad5ca4ed60d3b60efd", "tofu"),
    ("fluxcd/flux2", "v2.10.0", "flux_2.10.0_linux_amd64.tar.gz", "208dd7012c04fedeed5b2d0b6e63df3b15b1c34a381527811685c098bc9f8659", "flux"),
    ("oras-project/oras", "v1.3.0", "oras_1.3.0_linux_amd64.tar.gz", "6cdc692f929100feb08aa8de584d02f7bcc30ec7d88bc2adc2054d782db57c64", "oras"),
    ("kubernetes-sigs/kind", "v0.33.0", "kind-linux-amd64", "aee6151561422756b764a4ae28e7f44cda5af5a9eead3cc9985112b1de8d8e0d", "kind"),
    ("kagent-dev/substrate", "v1.0.1", "kubectl-ate-linux-amd64", "455a3c465e9473575083cb54d5646eac0ba6f299f8e1b7e42077a3997c17afaa", "kubectl-ate"),
    ("kubernetes-sigs/cloud-provider-kind", "v0.11.1", "cloud-provider-kind_0.11.1_linux_amd64.tar.gz", "5454ba985c65ee3ab560192b8e4db799417ee646ffd7222e23fb79515926cc6c", "cloud-provider-kind"),
)


class Blocked(RuntimeError):
    pass


def require(condition, message):
    if not condition:
        raise Blocked(message)


def child_env():
    # Use an explicit environment allowlist; do not propagate Codespace secrets,
    # provider keys, arbitrary TF_VARs, kubeconfig, or external Docker endpoints.
    keys = ("PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "TMPDIR",
            "TERM", "TZ", "XDG_RUNTIME_DIR", "SSL_CERT_FILE", "SSL_CERT_DIR")
    env = {key: os.environ[key] for key in keys if key in os.environ}
    env["PATH"] = str(BIN) + os.pathsep + env.get("PATH", os.defpath)
    env["KUBECONFIG"] = str(KCFG)
    env["DOCKER_HOST"] = "unix:///var/run/docker.sock"
    env["TF_IN_AUTOMATION"] = "1"
    env["GIT_TERMINAL_PROMPT"] = "0"
    return env


def run(args, *, cwd=None, env=None, capture=False, log=None, timeout=120):
    kwargs = dict(cwd=cwd, env=env if env is not None else child_env(),
                  check=True, timeout=timeout, text=True)
    if capture:
        return subprocess.run(args, stdout=subprocess.PIPE, **kwargs).stdout.strip()
    if log is not None:
        with log.open("a", encoding="utf-8") as output:
            subprocess.run(args, stdout=output, stderr=subprocess.STDOUT, **kwargs)
    else:
        subprocess.run(args, **kwargs)
    return ""


def check_disk_space(workspace, docker_root):
    require(docker_root.is_absolute() and docker_root.is_dir(),
            "Cannot inspect Docker storage directory locally.")
    workspace_free = shutil.disk_usage(workspace).free
    docker_free = shutil.disk_usage(docker_root).free
    free = min(workspace_free, docker_free)
    print(f"Disk preflight: workspace={workspace_free / GIB:.3f} GiB; "
          f"Docker={docker_free / GIB:.3f} GiB (observed, not a hard minimum)")
    return free


def check_host():
    require(os.environ.get("CODESPACES") == "true" and os.environ.get("CODESPACE_NAME"),
            "Run only inside the dedicated GitHub Codespace, not on your Mac.")
    require(platform.system() == "Linux" and platform.machine() == "x86_64",
            "This tool set is pinned for Linux amd64.")
    for tool in ("git", "docker", "curl", "jq", "openssl", "bash"):
        require(shutil.which(tool), f"Missing base-image dependency: {tool}")
    require(not os.environ.get("DOCKER_HOST") or
            os.environ["DOCKER_HOST"] == "unix:///var/run/docker.sock",
            "Refusing a non-default Docker endpoint.")
    require(Path("/var/run/docker.sock").is_socket(), "Docker socket unavailable.")
    info = json.loads(run(["docker", "info", "--format", "{{json .}}"], capture=True))
    free = check_disk_space(ROOT, Path(info["DockerRootDir"]))
    nodes = run(["docker", "ps", "-a", "--filter", "label=io.x-k8s.kind.cluster",
                 "--format", "{{.Names}}"], capture=True)
    require(not nodes, "Existing kind nodes detected; use a fresh dedicated Codespace.")
    print(f"Preflight OK: {info['NCPU']} CPUs, {info['MemTotal']/1024**3:.1f} GiB RAM, {free/1024**3:.1f} GiB free.")


def sha256(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def download(url, path):
    run(["curl", "--fail", "--location", "--silent", "--show-error",
         "--retry", "2", "--max-time", "180", "--proto", "=https", url,
         "--output", str(path)], timeout=210)


def install_tools():
    BIN.mkdir(mode=0o700)
    with tempfile.TemporaryDirectory(dir=STATE) as tmp:
        tmp = Path(tmp)
        for repo, version, asset, expected, name in TOOLS:
            path = tmp / asset
            download(f"https://github.com/{repo}/releases/download/{version}/{asset}", path)
            require(sha256(path) == expected, f"Checksum mismatch: {asset}")
            target = BIN / name
            if asset.endswith(".tar.gz"):
                with tarfile.open(path, "r:gz") as archive:
                    entries = [item for item in archive.getmembers()
                               if item.isfile() and Path(item.name).name == name]
                    require(len(entries) == 1, f"Unexpected archive layout: {asset}")
                    with archive.extractfile(entries[0]) as src, target.open("xb") as dst:
                        shutil.copyfileobj(src, dst)
            else:
                shutil.copyfile(path, target)
            target.chmod(0o700)
            print("Verified", name, version)
    # Pin kubectl to the instructor's node version; verify against the official
    # Kubernetes release checksum over HTTPS before executing it.
    with tempfile.TemporaryDirectory(dir=STATE) as tmp:
        tmp = Path(tmp)
        url = "https://dl.k8s.io/release/v1.37.0/bin/linux/amd64/kubectl"
        download(url, tmp / "kubectl")
        download(url + ".sha256", tmp / "kubectl.sha256")
        expected = (tmp / "kubectl.sha256").read_text().strip().split()[0]
        require(re.fullmatch(r"[0-9a-f]{64}", expected) and sha256(tmp / "kubectl") == expected,
                "kubectl release checksum mismatch.")
        shutil.copyfile(tmp / "kubectl", BIN / "kubectl")
        (BIN / "kubectl").chmod(0o700)
    print("Verified kubectl v1.37.0")


def tree_hashes(root):
    require(root.is_dir(), f"Missing release tree: {root}")
    files = {}
    for path in root.rglob("*"):
        require(not path.is_symlink(), "Unexpected symlink in release artifact.")
        if path.is_file():
            files[path.relative_to(root).as_posix()] = sha256(path)
    require(bool(files), "Empty release artifact.")
    return files


def candidates(tags, requested=None):
    tags = [tag for tag in tags.splitlines() if SEMVER.fullmatch(tag)]
    if requested:
        require(SEMVER.fullmatch(requested) and requested in tags, "Requested semver tag not found.")
        return [requested]
    return sorted(set(tags), key=lambda tag: tuple(map(int, tag.split("."))), reverse=True)


def choose_artifact(tag=None):
    # Match abox's ResourceSetInputProvider: the latest clean semver tag
    # in the instructor's branch-specific release stream, or an explicit tag.
    # The release can legitimately precede the bootstrap checkout's Git HEAD.
    tags = candidates(run(["oras", "repo", "tags", OCI], capture=True), tag)
    require(bool(tags), "No published semver release in instructor OCI stream.")
    candidate = tags[0]
    desc = json.loads(run(["oras", "manifest", "fetch", "--descriptor",
                           f"{OCI}:{candidate}"], capture=True))
    digest = desc.get("digest", "")
    require(DIGEST.fullmatch(digest), "Registry returned an invalid digest.")
    # Download once to verify that the resolved artifact is actually readable.
    # Record the release provenance; never demand equality with an unreleased HEAD.
    with tempfile.TemporaryDirectory(dir=STATE) as tmp:
        run(["flux", "pull", "artifact", f"oci://{OCI}@{digest}",
             "--output", tmp], timeout=180)
    print("Selected instructor release:", candidate, digest)
    return candidate, digest


def replace_once(text, old, new):
    require(text.count(old) == 1, "Instructor source no longer matches the reviewed patch.")
    return text.replace(old, new, 1)


EGO_REPAIR_DIGEST = "sha256:a9a8f9de27f03243115eaa09dc03ab1a7d1c37b2e0243aa23db5a3fd5c12cea4"


def ego_overlay():
    return {"target": {"group": "helm.toolkit.fluxcd.io", "version": "v2",
                          "kind": "HelmRelease", "name": "ego", "namespace": "ego"},
               "patch": json.dumps([
                   {"op": "test", "path": "/spec/chart/spec/version", "value": "0.8.3"},
                   {"op": "replace", "path": "/spec/chart/spec/version", "value": "0.10.3"}
               ])}


def configure_bootstrap(digest):
    require(DIGEST.fullmatch(digest), "Invalid OCI digest.")
    path = SRC / "bootstrap" / "flux.tf"
    content = replace_once(path.read_text(), 'tag: "<< inputs.tag >>"', f'digest: "{digest}"')
    if digest == EGO_REPAIR_DIGEST:
        # Same scoped overlay validated in the live cluster. Only this known
        # bundle needs the correction; leave other published bundles alone.
        anchor = "          path: ./\n          prune: true"
        content = replace_once(content, anchor,
                               "          path: ./\n          patches: " +
                               json.dumps([ego_overlay()]) + "\n          prune: true")
    path.write_text(content)
    # Terraform override merges the resource, preserving the instructor's
    # original node topology and provider configuration.
    override = SRC / "bootstrap" / "lab03_override.tf"
    with override.open("x", encoding="utf-8") as output:
        output.write('resource "kind_cluster" "this" {\n'
                     f'  kubeconfig_path = {json.dumps(str(KCFG))}\n'
                     '}\n')


def validate_plan(plan):
    cluster = []
    for item in plan.get("resource_changes", []):
        if item.get("mode") != "managed":
            continue
        change = item["change"]
        require(change["actions"] in (["create"], ["no-op"]),
                f"Plan contains unexpected modification: {item['address']}")
        if item["address"] == "kind_cluster.this":
            cluster.append(change)
    require(len(cluster) == 1 and cluster[0]["actions"] == ["create"],
            "Plan must create exactly one new lab cluster.")
    after = cluster[0].get("after", {})
    require(after.get("name") == CLUSTER and after.get("kubeconfig_path") == str(KCFG),
            "Plan does not use the expected cluster and private kubeconfig.")


def kube(*args, **kwargs):
    return run(["kubectl", "--kubeconfig", str(KCFG), "--context", CONTEXT, *args], **kwargs)


def check_context():
    require(KCFG.is_file(), "Private lab kubeconfig missing.")
    require(run(["kubectl", "--kubeconfig", str(KCFG), "config", "current-context"],
                capture=True) == CONTEXT, "Lab kubeconfig context mismatch.")


def readiness():
    check_context()
    kube("wait", "nodes", "--all", "--for=condition=Ready", "--timeout=180s", timeout=200)
    kube("-n", "flux-system", "wait", "fluxinstance/flux", "--for=condition=Ready",
         "--timeout=300s", timeout=320)
    for name in ("releases-crds", "releases"):
        # ResourceSet may still be creating the Kustomization: wait for existence first.
        kube("-n", "flux-system", "wait", f"kustomization/{name}", "--for=create",
             "--timeout=300s", timeout=320)
        kube("-n", "flux-system", "wait", f"kustomization/{name}", "--for=condition=Ready",
             "--timeout=900s", timeout=920)
    kube("get", "helmreleases", "-A")
    releases = json.loads(kube("get", "helmreleases", "-A", "-o", "json", capture=True))
    expected = {("agentgateway-system", "agentgateway"), ("xray", "xray"),
                ("ego", "ego"), ("kagent", "kagent"), ("ate-system", "substrate"),
                ("ate-system", "substrate-atelet"),
                ("podcertificate-controller-system", "substrate-podcert")}
    observed = {(x["metadata"]["namespace"], x["metadata"]["name"]) for x in releases["items"]}
    require(expected <= observed, "Expected Helm releases missing.")
    for item in releases["items"]:
        meta = item["metadata"]
        kube("-n", meta["namespace"], "wait", f"helmrelease/{meta['name']}",
             "--for=condition=Ready", "--timeout=300s", timeout=320)
    kube("wait", "crd/memorycells.xray.triageagent.dev", "--for=condition=Established",
         "--timeout=120s", timeout=140)
    kube("-n", "xray", "rollout", "status", "deploy/xray", "--timeout=180s", timeout=200)
    source = json.loads(kube("-n", "flux-system", "get", "ocirepository/releases",
                             "-o", "json", capture=True))
    pin = json.loads((STATE / "release.json").read_text())
    require(source["spec"]["ref"].get("digest") == pin["digest"] and
            pin["digest"] in source.get("status", {}).get("artifact", {}).get("revision", ""),
            "Flux has not reconciled the verified OCI digest.")
    xray = json.loads(kube("-n", "xray", "get", "deploy/xray", "-o", "json", capture=True))
    containers = xray["spec"]["template"]["spec"]["containers"]
    args = next((c.get("args", []) for c in containers if c["name"] == "xray"), [])
    require({"graph", "serve-snapshots", "-store=cells", "-require-token",
             "-embedding-dims=256"} <= set(args), "Unexpected X-Ray configuration.")
    kube("get", "gateway,httproute", "-A")
    kube("get", "pods", "-A")
    # Record image IDs, not pod environments or startup logs (admin token).
    kube("-n", "xray", "get", "pods", "-o",
         "custom-columns=NAME:.metadata.name,IMAGE:.status.containerStatuses[*].image,IMAGEID:.status.containerStatuses[*].imageID")
    print("Core readiness checks passed. Gateway/LB remains separately observable.")
    smoke()


def smoke():
    # Own the process and refuse to probe a port already bound by someone else.
    with socket.socket() as probe:
        try:
            probe.bind(("127.0.0.1", PORT))
        except OSError as exc:
            raise Blocked("X-Ray smoke port is already in use.") from exc
    with (STATE / "xray-forward.log").open("a") as output:
        proc = subprocess.Popen(["kubectl", "--kubeconfig", str(KCFG), "--context", CONTEXT,
                                 "-n", "xray", "port-forward", "--address", "127.0.0.1",
                                 "svc/xray", f"{PORT}:80"], env=child_env(),
                                stdout=output, stderr=subprocess.STDOUT)
        try:
            health = "http://127.0.0.1:" + str(PORT) + "/healthz"
            for _ in range(30):
                require(proc.poll() is None, "Owned port-forward exited.")
                result = subprocess.run(["curl", "--silent", "--max-time", "2",
                                         "--output", "/dev/null", "--write-out", "%{http_code}",
                                         health], env=child_env(), capture_output=True, text=True)
                if result.returncode == 0 and result.stdout == "200":
                    break
                time.sleep(1)
            else:
                raise Blocked("X-Ray health did not return HTTP 200.")
            require(proc.poll() is None, "Owned port-forward exited.")
            code = run(["curl", "--silent", "--show-error", "--max-time", "10",
                        "--output", "/dev/null", "--write-out", "%{http_code}",
                        "-H", "Content-Type: application/json",
                        "-H", "Accept: application/json, text/event-stream",
                        "--data", '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"lab03-smoke","version":"1"}}}',
                        f"http://127.0.0.1:{PORT}/mcp"], capture=True)
            require(code in ("401", "403"), f"Unauthenticated MCP was not denied as expected: HTTP {code}.")
            print("X-Ray health HTTP 200; unauthenticated MCP HTTP", code)
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()


def check_prebootstrap_resume():
    # Only resume a run that stopped before configure_bootstrap/tofu.
    require(STATE.is_dir() and not STATE.is_symlink() and
            SRC.is_dir() and not SRC.is_symlink() and BIN.is_dir() and not BIN.is_symlink(),
            "No reusable pre-bootstrap checkout.")
    forbidden = (KCFG, STATE / "release.json", STATE / "bootstrap.plan",
                 STATE / "tofu.log", STATE / "seed.log", STATE / "cloud-provider-kind.pid",
                 SRC / "bootstrap" / "lab03_override.tf",
                 SRC / "bootstrap" / ".terraform",
                 SRC / "bootstrap" / "terraform.tfstate",
                 SRC / "bootstrap" / "terraform.tfstate.backup")
    require(not any(path.exists() or path.is_symlink() for path in forbidden),
            "Bootstrap may have started; inspect state before resuming.")
    require(not run(["git", "status", "--porcelain", "--untracked-files=all"], cwd=SRC, capture=True),
            "Instructor checkout has local changes; inspect before resuming.")
    for name in [entry[4] for entry in TOOLS] + ["kubectl"]:
        path = BIN / name
        require(path.is_file() and not path.is_symlink() and os.access(path, os.X_OK),
                f"Previously verified tool unavailable: {name}")
    print("Resuming before bootstrap; reusing tools verified by the previous run.")


def deploy(tag, resume_prebootstrap=False):
    check_host()
    require(sys.version_info >= (3, 11), "Python 3.11+ required.")
    if resume_prebootstrap:
        check_prebootstrap_resume()
    else:
        require(not STATE.exists() and not STATE.is_symlink(),
                "State already exists. Do not overwrite a partial deployment.")
        STATE.mkdir(mode=0o700)
        install_tools()
        run(["git", "clone", "--branch", "kagent-1.0", "--single-branch", ABOX, str(SRC)], timeout=240)
        run(["git", "checkout", "--detach", PIN], cwd=SRC)
    require(run(["git", "rev-parse", "HEAD"], cwd=SRC, capture=True) == PIN, "Wrong instructor pin.")
    tag, digest = choose_artifact(tag)
    (STATE / "release.json").write_text(json.dumps({"bootstrap_commit": PIN, "tag": tag, "digest": digest}, indent=2))
    configure_bootstrap(digest)
    env = child_env()
    env.update(TF_VAR_cluster_name=CLUSTER, TF_VAR_releases_artifact="releases-kagent-1.0",
               TF_VAR_releases_version=tag, TF_VAR_releases_filter="^" + re.escape(tag) + "$")
    tf = ["tofu", "-chdir=" + str(SRC / "bootstrap")]
    log = STATE / "tofu.log"
    plan = STATE / "bootstrap.plan"
    run(tf + ["init", "-lockfile=readonly"], env=env, log=log, timeout=600)
    run(tf + ["validate"], env=env, log=log)
    run(tf + ["plan", "-input=false", "-out=" + str(plan)], env=env, log=log, timeout=600)
    validate_plan(json.loads(run(tf + ["show", "-json", str(plan)], env=env, capture=True)))
    print("Validated create-only plan; applying isolated cluster.")
    run(tf + ["apply", "-input=false", str(plan)], env=env, log=log, timeout=1800)
    check_context()
    # All model and external provider credentials are absent from child_env.
    run(["bash", str(SRC / "scripts" / "seed.sh")], cwd=SRC, log=STATE / "seed.log", timeout=600)
    # This Codespace was verified to contain no other kind clusters. Keep the
    # provider local to it; no firewall repair, host install or public forwarding.
    with (STATE / "cloud-provider-kind.log").open("a") as log_file:
        proc = subprocess.Popen([str(BIN / "cloud-provider-kind")], env=child_env(),
                                stdout=log_file, stderr=subprocess.STDOUT,
                                start_new_session=True)
    (STATE / "cloud-provider-kind.pid").write_text(str(proc.pid))
    readiness()


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    sub.add_parser("preflight")
    deploy_parser = sub.add_parser("deploy")
    deploy_parser.add_argument("--tag", help="Optional explicit published OCI tag")
    deploy_parser.add_argument("--resume-prebootstrap", action="store_true",
                               help="Reuse verified tools and pristine checkout after a pre-bootstrap failure")
    sub.add_parser("status")
    sub.add_parser("smoke")
    sub.add_parser("forward")
    args = parser.parse_args()
    try:
        if args.action == "preflight":
            check_host()
        elif args.action == "deploy":
            deploy(args.tag, args.resume_prebootstrap)
        else:
            require(os.environ.get("CODESPACES") == "true", "Codespace only.")
            check_context()
            if args.action == "status":
                readiness()
            elif args.action == "smoke":
                smoke()
            elif args.action == "forward":
                # Foreground only; interrupt this terminal to stop.
                kube("-n", "xray", "port-forward", "--address", "127.0.0.1",
                     "svc/xray", f"{PORT}:80", timeout=None)
    except (Blocked, subprocess.SubprocessError, OSError, ValueError, KeyError, IndexError) as exc:
        # Avoid echoing commands with possible sensitive arguments or raw logs.
        message = str(exc) if isinstance(exc, Blocked) else type(exc).__name__
        print(f"LAB03 BLOCKED/PARTIAL: {message}. Inspect private state/logs; no automatic cleanup.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

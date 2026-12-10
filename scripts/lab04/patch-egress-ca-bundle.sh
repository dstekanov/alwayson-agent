#!/usr/bin/env bash
# Prompt 03A-D: narrowly append the verified Kubernetes cluster CA to
# ate-system/egress-ca-bundle so atenet-egress can reach the API with TLS
# verification still enabled (HTTPS MITM + ate-secret injection).
#
# Owner-approved scope: ConfigMap egress-ca-bundle + atenet-egress restart.
# Does not set insecureSkipVerify or broaden RBAC.
set -euo pipefail
cd "$(dirname "$0")/../.."
ctx="${KUBE_CONTEXT:-kind-abox}"
backup_dir="${LAB04_EGRESS_CA_BACKUP_DIR:-/tmp/lab04-egress-ca-backup}"
mkdir -p "$backup_dir"

if [[ "$(kubectl config current-context)" != "$ctx" ]]; then
  echo "Refusing: select $ctx first." >&2
  exit 1
fi

ts=$(date -u +%Y%m%dT%H%M%SZ)
backup="$backup_dir/egress-ca-bundle-$ts.yaml"
kubectl --context "$ctx" -n ate-system get cm egress-ca-bundle -o yaml >"$backup"
echo "$backup" >"$backup_dir/LATEST_BACKUP"
echo "backup=$backup"

cluster_pem=$(kubectl --context "$ctx" get cm kube-root-ca.crt -o jsonpath='{.data.ca\.crt}')
if [[ -z "$cluster_pem" || "$cluster_pem" != *"BEGIN CERTIFICATE"* ]]; then
  echo 'failed to read verified kube-root-ca.crt' >&2
  exit 1
fi
# Normalize trailing newline.
cluster_pem=$(printf '%s\n' "$cluster_pem")
fp=$(printf '%s' "$cluster_pem" | openssl x509 -noout -fingerprint -sha256 | awk -F= '{print $2}')
subj=$(printf '%s' "$cluster_pem" | openssl x509 -noout -subject)
echo "cluster_ca_subject=$subj"
echo "cluster_ca_sha256=$fp"

current=$(kubectl --context "$ctx" -n ate-system get cm egress-ca-bundle -o jsonpath='{.data.ca-certificates\.crt}')
export LAB04_BUNDLE_CURRENT="$current"
export LAB04_CLUSTER_PEM="$cluster_pem"
export LAB04_CLUSTER_FP="$fp"

python3 - <<'PY'
import os, re, subprocess, sys, tempfile, pathlib

want = os.environ["LAB04_CLUSTER_FP"].replace(":", "").lower()
current = os.environ["LAB04_BUNDLE_CURRENT"]
cluster = os.environ["LAB04_CLUSTER_PEM"]
if not cluster.endswith("\n"):
    cluster += "\n"

def fingerprints(pem: str):
    blocks, cur = [], []
    for line in pem.splitlines():
        if "BEGIN CERTIFICATE" in line:
            cur = [line]
        elif cur:
            cur.append(line)
            if "END CERTIFICATE" in line:
                blocks.append("\n".join(cur) + "\n")
                cur = []
    fps = []
    for b in blocks:
        out = subprocess.check_output(
            ["openssl", "x509", "-noout", "-fingerprint", "-sha256"],
            input=b.encode(),
            text=True,
        )
        fps.append(out.split("=")[-1].strip().replace(":", "").lower())
    return fps

fps = fingerprints(current)
if want in fps:
    print(f"cluster CA already present (sha256={os.environ['LAB04_CLUSTER_FP']}); no patch")
    pathlib.Path("/tmp/lab04-egress-ca-patched").write_text("already\n", encoding="utf-8")
    sys.exit(0)

marker_b = f"# BEGIN lab04-kubernetes-ca sha256={os.environ['LAB04_CLUSTER_FP']}"
marker_e = "# END lab04-kubernetes-ca"
new_bundle = current.rstrip() + "\n\n" + marker_b + "\n" + cluster + marker_e + "\n"
path = pathlib.Path("/tmp/lab04-ca-certificates.crt")
path.write_text(new_bundle, encoding="utf-8")
# Confirm append
fps2 = fingerprints(new_bundle)
assert want in fps2, "append failed fingerprint check"
print(f"prepared patched bundle certs={len(fps2)} (was {len(fps)})")
pathlib.Path("/tmp/lab04-egress-ca-patched").write_text("patched\n", encoding="utf-8")
PY

if [[ "$(cat /tmp/lab04-egress-ca-patched)" == "already" ]]; then
  exit 0
fi

kubectl --context "$ctx" -n ate-system create configmap egress-ca-bundle \
  --from-file=ca-certificates.crt=/tmp/lab04-ca-certificates.crt \
  --dry-run=client -o yaml \
  | kubectl --context "$ctx" apply -f -

echo "patched ate-system/egress-ca-bundle with Kubernetes CA (sha256=$fp)"
echo "rollback: bash scripts/lab04/rollback-egress-ca-bundle.sh $backup"

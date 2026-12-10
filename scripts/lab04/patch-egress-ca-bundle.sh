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
work=/tmp/lab04-egress-ca-work
mkdir -p "$backup_dir" "$work"

if [[ "$(kubectl config current-context)" != "$ctx" ]]; then
  echo "Refusing: select $ctx first." >&2
  exit 1
fi

ts=$(date -u +%Y%m%dT%H%M%SZ)
backup="$backup_dir/egress-ca-bundle-$ts.yaml"
kubectl --context "$ctx" -n ate-system get cm egress-ca-bundle -o yaml >"$backup"
echo "$backup" >"$backup_dir/LATEST_BACKUP"
echo "backup=$backup"

kubectl --context "$ctx" get cm kube-root-ca.crt -o jsonpath='{.data.ca\.crt}' >"$work/cluster-ca.pem"
printf '\n' >>"$work/cluster-ca.pem"
if ! grep -q 'BEGIN CERTIFICATE' "$work/cluster-ca.pem"; then
  echo 'failed to read verified kube-root-ca.crt' >&2
  exit 1
fi
fp=$(openssl x509 -noout -fingerprint -sha256 -in "$work/cluster-ca.pem" | awk -F= '{print $2}')
subj=$(openssl x509 -noout -subject -in "$work/cluster-ca.pem")
echo "cluster_ca_subject=$subj"
echo "cluster_ca_sha256=$fp"

kubectl --context "$ctx" -n ate-system get cm egress-ca-bundle \
  -o jsonpath='{.data.ca-certificates\.crt}' >"$work/current-ca-certificates.crt"

python3 - "$work" "$fp" <<'PY'
import pathlib, subprocess, sys
work = pathlib.Path(sys.argv[1])
want = sys.argv[2].replace(":", "").lower()
current = (work / "current-ca-certificates.crt").read_text(encoding="utf-8")
cluster = (work / "cluster-ca.pem").read_text(encoding="utf-8")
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
status_path = work / "status"
if want in fps:
    print(f"cluster CA already present (sha256={sys.argv[2]}); no patch")
    status_path.write_text("already\n", encoding="utf-8")
    raise SystemExit(0)

marker_b = f"# BEGIN lab04-kubernetes-ca sha256={sys.argv[2]}"
marker_e = "# END lab04-kubernetes-ca"
new_bundle = current.rstrip() + "\n\n" + marker_b + "\n" + cluster + marker_e + "\n"
out = work / "ca-certificates.crt"
out.write_text(new_bundle, encoding="utf-8")
fps2 = fingerprints(new_bundle)
assert want in fps2, "append failed fingerprint check"
print(f"prepared patched bundle certs={len(fps2)} (was {len(fps)})")
status_path.write_text("patched\n", encoding="utf-8")
PY

if [[ "$(cat "$work/status")" == "already" ]]; then
  exit 0
fi

kubectl --context "$ctx" -n ate-system create configmap egress-ca-bundle \
  --from-file=ca-certificates.crt="$work/ca-certificates.crt" \
  --dry-run=client -o yaml \
  | kubectl --context "$ctx" apply -f -

echo "patched ate-system/egress-ca-bundle with Kubernetes CA (sha256=$fp)"
echo "rollback: bash scripts/lab04/rollback-egress-ca-bundle.sh $backup"

# Lab 04 — in-cluster Pod (Prompt 01)

Deploys **our** `lab04/ax` image into namespace `lab04-alwayson` on an
owner-authorized abox (`kind-abox`). This is not the instructor chart image.

## Prerequisites

1. Dedicated Lab 04 Linux/Codespace host (do not reuse Lab 03).
2. abox `feat/ax-studio` at `e5ee3968ec8513e5c064afd7fb1c461a049d31c3` with
   `TF_VAR_releases_artifact=releases-ax-studio` and a pinned published semver.
3. Offline Go tests green on the exact source commit that will be baked into the image.

## Build (after committing source)

Use a **clean git archive** of the exact commit as the Docker build context.
Do not pass the working tree: that would include `.git`, untracked files and
local secrets (for example `.env`). The helper scripts this:

```bash
SOURCE_COMMIT=$(git rev-parse HEAD)   # must match the commit baked into -ldflags
bash deploy/lab04/build-image.sh
# Equivalent:
# git archive --format=tar "$SOURCE_COMMIT" | docker build \
#   -f <(git show "$SOURCE_COMMIT:deploy/lab04/Dockerfile") \
#   --platform linux/amd64 \
#   --build-arg SOURCE_COMMIT="$SOURCE_COMMIT" \
#   --build-arg BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
#   -t "alwayson-lab04:${SOURCE_COMMIT}" -
kind load docker-image "alwayson-lab04:${SOURCE_COMMIT}" --name abox
```

Do not publish the image. Record `docker image inspect` Id and RepoDigests (local).

## Apply RBAC and config

```bash
kubectl --context kind-abox apply -f deploy/lab04/namespace-rbac.yaml

# Public CA bundle only (system roots + gateway CA). No private keys.
kubectl --context kind-abox -n ate-system get configmap egress-ca-bundle \
  -o jsonpath='{.data.ca-certificates\.crt}' > /tmp/lab04-ca-certificates.crt
kubectl --context kind-abox -n lab04-alwayson create configmap lab04-egress-ca \
  --from-file=ca-certificates.crt=/tmp/lab04-ca-certificates.crt \
  --dry-run=client -o yaml | kubectl --context kind-abox apply -f -
rm -f /tmp/lab04-ca-certificates.crt
```

## Secrets (stdin/file; never argv or chat)

Provision X-Ray tenant/agent `lab04-pod` via private admin port-forward using the
Lab 03 MCP pattern. Put the agent token in a Secret:

```bash
kubectl --context kind-abox -n lab04-alwayson create secret generic lab04-xray \
  --from-file=token=/path/to/private/agent-token
# Optional, owner-authorized only:
kubectl --context kind-abox -n lab04-alwayson create secret generic lab04-gemini \
  --from-file=api-key=/path/to/private/gemini
kubectl --context kind-abox -n lab04-alwayson create secret generic lab04-github \
  --from-file=token=/path/to/private/github-read
```

Initialize `mem.lab04-pod` once, seed chat/reflection prompts, import a synthetic
catalog with a matching embedder fingerprint, and set `--xray-map` to that catalog
name (replace `XRAY_CATALOG_MAP_PLACEHOLDER` in `deployment.yaml`).

The Deployment enables `--reflection` with `--reflection-model=gemini-3-flash-preview`.
Do not exercise provider calls until an owner-authorized `lab04-gemini` Secret exists.

## Deploy

```bash
SOURCE_COMMIT=$(git rev-parse HEAD)
sed "s|IMAGE_PLACEHOLDER|alwayson-lab04:${SOURCE_COMMIT}|; s|XRAY_CATALOG_MAP_PLACEHOLDER|<catalog-map>|" \
  deploy/lab04/deployment.yaml | kubectl --context kind-abox apply -f -
kubectl --context kind-abox -n lab04-alwayson rollout status deploy/alwayson
kubectl --context kind-abox -n lab04-alwayson get pod -o wide
kubectl --context kind-abox -n lab04-alwayson get pod -o jsonpath='{.items[0].status.containerStatuses[0].imageID}{"\n"}'
```

## Private UI

```bash
kubectl --context kind-abox -n lab04-alwayson port-forward deploy/alwayson 8090:8090
# Then call get_version on 127.0.0.1:8090 (MCP). No public Service/Ingress.
```

## RBAC checks

```bash
SA=system:serviceaccount:lab04-alwayson:lab04-alwayson
for r in pods namespaces nodes events; do
  kubectl --context kind-abox auth can-i get "$r" --as "$SA"
  kubectl --context kind-abox auth can-i list "$r" --as "$SA"
done
kubectl --context kind-abox auth can-i get secrets --as "$SA"   # expect no
kubectl --context kind-abox auth can-i create pods --as "$SA"  # expect no
kubectl --context kind-abox auth can-i create pods --as "$SA" --subresource=exec  # expect no
```

## Pins

| Item | Value |
|---|---|
| Source branch | `lab04/ax` |
| abox commit | `e5ee3968ec8513e5c064afd7fb1c461a049d31c3` |
| github-mcp-server | `v2.3.0` index `sha256:f8ee4dedc7d5c8cb32854ab91cc92a31c55a8a5510708cf8742e9f9427588ca6` |
| kubernetes-mcp-server | `v0.1.3` index `sha256:6347155616c49c78512114500688b50d275ddde7597b6a38cefe6f40a8c42c16` |
| X-Ray HTTPS | `https://agentgateway-external.agentgateway-system.svc.cluster.local:443/mcp/t/lab04-pod` |

`ALWAYSON_LAB04_AX` stays off. No MAX / Prompt 02 work here.

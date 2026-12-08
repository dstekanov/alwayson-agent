# Lab 03 — X-Ray in Codespaces

The lab uses a dedicated Codespace; existing Mac clusters and memory stores are untouched. This branch adds an explicit, guarded bootstrap rather than running the instructor's host-modifying setup script. It does not create a Codespace automatically.

## Run

1. From an authenticated local GitHub CLI, create a Codespace:
   ```bash
   gh codespace create -R dstekanov/alwayson-agent -b lab03/codespaces \
     --devcontainer-path .devcontainer/lab03/devcontainer.json \
     --display-name lab03-xray --idle-timeout 30m
   ```
   Choose the 4-core / 16 GB machine. Check remaining compute/storage quota. Do not grant optional secret access.
2. Enter the Codespace using its actual name from `gh codespace list`:
   ```bash
   gh codespace ssh -c <codespace-name>
   ```
3. In the checkout root inside Codespaces:
   ```bash
   python3 -m unittest discover -s scripts/lab03 -p 'test_*.py' -v
   python3 scripts/lab03/codespaces.py preflight
   python3 scripts/lab03/codespaces.py deploy
   ```
   Execute sequentially; stop on any failure. Deploy refuses non-Codespaces hosts, existing kind nodes, pre-existing state, invalid OCI descriptors and non-create plans. It verifies downloaded tool checksums, selects the instructor's latest published semver release (or explicit tag), independently records the bootstrap checkout commit b29cb3beda905af1594107a5eadd5c197cf3ea29, and pins the resolved OCI digest in a local copy of Flux configuration. The release may legitimately lag Git HEAD; resource measurements are advisory, not invented minimums. No upstream pushes. The universal devcontainer image and Flux controller manifests still resolve versions at runtime; record actual versions/digests. The original deployment and scoped EGO repair passed live readiness and X-Ray smoke on 2026-12-08. Fresh deployment with the integrated correction remains untested.
4. If deployment succeeds, in a Codespace terminal:
   ```bash
   python3 scripts/lab03/codespaces.py forward
   ```
   In a separate Mac terminal, keep this SSH session running:
   ```bash
   gh codespace ssh -c <codespace-name> -- -N -o ExitOnForwardFailure=yes \
     -L 127.0.0.1:18151:127.0.0.1:18150
   ```
   From another Mac terminal, `curl --fail http://127.0.0.1:18151/healthz`.
   Verified live 2026-12-08: SSH listener bound to Mac loopback 18151 and health HTTP 200. The earlier ports visibility command returned 404 before port registration; 18150 was occupied on Mac, and the GitHub CLI port-forward process exited after announcing forwarding to 18151 (reason unknown). Do not kill unrelated listeners. No public port is needed. Both the SSH and kubectl forwarding processes must remain running.
   Stage 2 creates scoped X-Ray tenant and agent credentials separately. Never paste tokens or startup logs into chat.

For a new Codespace shell, the installed tools and private cluster context are selected with:
```bash
export PATH="$PWD/.lab03/bin:$PATH"
export KUBECONFIG="$PWD/.lab03/kubeconfig"
flux get all -A
```


## EGO chart correction (bundle 1.0.1)

The original bundle references unavailable EGO chart 0.8.3, also deprecated upstream. The live repair via ResourceSet Kustomization patches changed only the EGO chart to 0.10.3. All ten HelmReleases, both releases Kustomizations, MemoryCell CRD and X-Ray rollout passed; gateway Programmed=True, X-Ray health HTTP 200 and unauthenticated MCP HTTP 401. The X-Ray image digest is sha256:4ce7cc0e2d2da18d1edbbe3fe6ae7eb7f843470e768754d9364fb1c5de4e7370.

For new deployments the same overlay is included automatically only for the exact observed OCI bundle digest sha256:a9a8f9de27f03243115eaa09dc03ab1a7d1c37b2e0243aa23db5a3fd5c12cea4. Existing healthy clusters need no changes. For an existing affected cluster, run `python3 scripts/lab03/repair_ego.py` for dry-run or add `--apply` to apply the repair. Keep the trial EGO UI private (auth disabled). No new rollout has been performed for the integrated bootstrap change.

## Evidence / failure handling

Report unit-test output, preflight summary, verified OCI tag and digest, core readiness, image IDs, health/auth status, and any blocked step. No raw startup logs, kubeconfig, state, or secrets. If deployment fails, preserve .lab03 and the Codespace. Use `python3 scripts/lab03/codespaces.py status` only when the private kubeconfig exists. If the previous run stopped before bootstrap, after all tools were verified and abox cloned, use `deploy --resume-prebootstrap --tag 1.0.1`. Otherwise do not rerun deploy, delete the cluster, run make down, or apply firewall changes without reviewing the failure. Stop the Codespace when finished to conserve compute; storage remains until deletion. Do not delete a populated Codespace before verified external backup.

## Migration contribution hypothesis

Support already-populated stores, not a new application-level recording scheme. Create test data with an unmodified released X-Ray, then export it after the fact. Start with read-only inventory and migration of existing Cells/SQLite, using upstream storage interfaces and ADR-071. Preserve logical IDs, full serialized notes, attrs/TTL, vectors, graph artifacts and tenant isolation; credentials handled separately. No bulk recall-based export (result caps are not complete enumeration). Validate same-version restore first, then Cells ↔ SQLite; include legacy snapshots as a distinct compatibility case. Test dry-run, corruption, conflicts, duplicate import, interruption, no silent overwrite, no credential leakage, semantic recall and agent reuse after restart. QA local SQLite → remote Nomad (storage/backend to be selected) is the motivating deployment path. The upstream export/import code is not implemented by this bootstrap. No employer data in this lab.

Source: [abox pin](https://github.com/den-vasyliev/abox/tree/b29cb3beda905af1594107a5eadd5c197cf3ea29), [X-Ray ADR-071](https://github.com/triageagent-dev/x-ray/blob/v2.12.0/docs/adr/071-one-store-two-backends.md), [GitHub CLI Codespaces](https://cli.github.com/manual/gh_codespace_create).

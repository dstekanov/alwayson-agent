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
   Execute sequentially; stop on any failure. Deploy refuses non-Codespaces hosts, existing kind nodes, pre-existing state, invalid OCI descriptors and non-create plans. It verifies downloaded tool checksums, selects the instructor's latest published semver release (or explicit tag), independently records the bootstrap checkout commit b29cb3beda905af1594107a5eadd5c197cf3ea29, and pins the resolved OCI digest in a local copy of Flux configuration. The release may legitimately lag Git HEAD; resource measurements are advisory, not invented minimums. No upstream pushes. The universal devcontainer image and Flux controller manifests still resolve versions at runtime; record actual versions/digests. This harness is not yet live validated.
4. If deployment succeeds, in a Codespace terminal:
   ```bash
   python3 scripts/lab03/codespaces.py forward
   ```
   In a separate Mac terminal:
   ```bash
   gh codespace ports visibility 18150:private -c <codespace-name>
   gh codespace ports forward 18150:18150 -c <codespace-name>
   ```
   From another Mac terminal, `curl --fail http://127.0.0.1:18150/healthz`. Do not expose a public port. Stage 2 creates scoped X-Ray tenant and agent credentials separately. Never paste tokens or startup logs into chat.

## Evidence / failure handling

Report unit-test output, preflight summary, verified OCI tag and digest, core readiness, image IDs, health/auth status, and any blocked step. No raw startup logs, kubeconfig, state, or secrets. If deployment fails, preserve .lab03 and the Codespace. Use `python3 scripts/lab03/codespaces.py status` only when the private kubeconfig exists. If the previous run stopped before bootstrap, after all tools were verified and abox cloned, use `deploy --resume-prebootstrap --tag 1.0.1`. Otherwise do not rerun deploy, delete the cluster, run make down, or apply firewall changes without reviewing the failure. Stop the Codespace when finished to conserve compute; storage remains until deletion. Do not delete a populated Codespace before verified external backup.

## Migration contribution hypothesis

Support already-populated stores, not a new application-level recording scheme. Create test data with an unmodified released X-Ray, then export it after the fact. Start with read-only inventory and migration of existing Cells/SQLite, using upstream storage interfaces and ADR-071. Preserve logical IDs, full serialized notes, attrs/TTL, vectors, graph artifacts and tenant isolation; credentials handled separately. No bulk recall-based export (result caps are not complete enumeration). Validate same-version restore first, then Cells ↔ SQLite; include legacy snapshots as a distinct compatibility case. Test dry-run, corruption, conflicts, duplicate import, interruption, no silent overwrite, no credential leakage, semantic recall and agent reuse after restart. QA local SQLite → remote Nomad (storage/backend to be selected) is the motivating deployment path. The upstream export/import code is not implemented by this bootstrap. No employer data in this lab.

Source: [abox pin](https://github.com/den-vasyliev/abox/tree/b29cb3beda905af1594107a5eadd5c197cf3ea29), [X-Ray ADR-071](https://github.com/triageagent-dev/x-ray/blob/v2.12.0/docs/adr/071-one-store-two-backends.md), [GitHub CLI Codespaces](https://cli.github.com/manual/gh_codespace_create).

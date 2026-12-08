#!/usr/bin/env python3
"""Repair the unavailable EGO chart in the existing isolated Lab 03 cluster.

Patch the ResourceSet that owns the Flux Kustomization, not the generated
HelmRelease. Preserve the instructor's other resources and Helm values.
"""
import argparse
import json
import os
import sys

import codespaces as lab

OLD = "0.8.3"
NEW = "0.10.3"
CHART = "ghcr.io/triageagent-dev/charts/ego:" + NEW
IMAGE = "ghcr.io/triageagent-dev/ego:" + NEW


def build_patch(resource_set):
    items = resource_set["spec"]["resources"]
    matches = [(i, item) for i, item in enumerate(items)
               if item.get("kind") == "Kustomization"
               and item.get("metadata", {}).get("name") == "releases"
               and item.get("metadata", {}).get("namespace") == "flux-system"]
    lab.require(len(matches) == 1, "Expected one ResourceSet-owned releases Kustomization.")
    i, item = matches[0]
    spec = item["spec"]
    lab.require(spec.get("sourceRef") == {"kind": "OCIRepository", "name": "releases"},
                "Unexpected releases source.")
    # JSON6902 test prevents this override silently applying to a changed
    # upstream version. Target only the named EGO HelmRelease.
    overlay = {"target": {"group": "helm.toolkit.fluxcd.io", "version": "v2",
                          "kind": "HelmRelease", "name": "ego", "namespace": "ego"},
               "patch": json.dumps([
                   {"op": "test", "path": "/spec/chart/spec/version", "value": OLD},
                   {"op": "replace", "path": "/spec/chart/spec/version", "value": NEW}
               ])}
    existing = spec.get("patches", [])
    if overlay in existing:
        return []
    lab.require(not existing, "Unexpected existing Kustomization patches; inspect before merging.")
    return [
        {"op": "test", "path": "/metadata/resourceVersion",
         "value": resource_set["metadata"]["resourceVersion"]},
        {"op": "add", "path": f"/spec/resources/{i}/spec/patches", "value": [overlay]}
    ]


def registry_check(ref):
    obj = json.loads(lab.run(["oras", "manifest", "fetch", "--descriptor", ref], capture=True))
    digest = obj.get("digest", "")
    lab.require(lab.DIGEST.fullmatch(digest), f"Invalid registry descriptor: {ref}")
    print("Available:", ref, digest)


def repair(apply):
    lab.require(os.environ.get("CODESPACES") == "true", "Codespace only.")
    lab.check_context()
    pin = json.loads((lab.STATE / "release.json").read_text())
    lab.require(pin["tag"] == "1.0.1", "This repair targets instructor bundle 1.0.1.")
    source = json.loads(lab.kube("-n", "flux-system", "get", "ocirepository/releases",
                                 "-o", "json", capture=True))
    lab.require(source["spec"]["ref"].get("digest") == pin["digest"],
                "Current cluster source does not match the recorded bundle.")
    hr = json.loads(lab.kube("-n", "ego", "get", "helmrelease/ego", "-o", "json", capture=True))
    spec = hr["spec"]
    chart = spec["chart"]["spec"]
    lab.require(chart.get("chart") == "ego" and chart.get("version") in (OLD, NEW)
                and chart.get("sourceRef") == {"kind": "HelmRepository", "name": "triageagent",
                                              "namespace": "flux-system"},
                "Unexpected EGO release configuration.")
    values = spec["values"]
    lab.require(values["auth"]["enabled"] is False and values["vertex"]["enabled"] is False
                and values["otlpAuth"]["enabled"] is True
                and values["otlpAuth"]["secret"] == "ego-otlp-token"
                and not values.get("httpRoute", {}).get("enabled", False),
                "Unexpected trial-install auth/OTLP values.")
    # Read only secret existence, never fetch its content.
    lab.kube("-n", "ego", "get", "secret/ego-otlp-token", "-o", "name")
    registry_check(CHART)
    registry_check(IMAGE)
    rs = json.loads(lab.kube("-n", "flux-system", "get",
                             "resourceset.fluxcd.controlplane.io/releases", "-o", "json", capture=True))
    patch = build_patch(rs)
    if not patch:
        print("EGO overlay already configured; inspect reconciliation status.")
        return
    lab.require(chart["version"] == OLD, "EGO is already changed outside this overlay.")
    args = ("-n", "flux-system", "patch", "resourceset.fluxcd.controlplane.io/releases",
            "--type=json", "-p", json.dumps(patch))
    lab.kube(*args, "--dry-run=server", "-o", "name")
    print("Server dry-run accepted. Only the EGO chart version is overridden.")
    if apply:
        lab.kube(*args, "-o", "name")
        print("ResourceSet updated. Flux will reconcile the overlay.")
    else:
        print("Dry-run only. Rerun with --apply to commit the scoped cluster change.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    try:
        repair(args.apply)
    except (lab.Blocked, lab.subprocess.SubprocessError, OSError, ValueError, KeyError) as exc:
        print("EGO repair blocked:", str(exc) if isinstance(exc, lab.Blocked) else type(exc).__name__,
              file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

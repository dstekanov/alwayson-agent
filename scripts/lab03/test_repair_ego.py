"""Offline tests for the scoped EGO overlay."""
import copy
import json
import unittest

import codespaces as lab
import repair_ego as repair


class EgoRepair(unittest.TestCase):
    def fixture(self):
        return {"metadata": {"resourceVersion": "123"},
                "spec": {"resources": [
                    {"kind": "OCIRepository", "metadata": {"name": "releases"}},
                    {"kind": "Kustomization",
                     "metadata": {"name": "releases-crds", "namespace": "flux-system"}},
                    {"kind": "Kustomization",
                     "metadata": {"name": "releases", "namespace": "flux-system"},
                     "spec": {"sourceRef": {"kind": "OCIRepository", "name": "releases"},
                              "wait": True, "prune": True}}
                ]}}

    def test_scoped_patch(self):
        rs = self.fixture()
        before = copy.deepcopy(rs)
        patch = repair.build_patch(rs)
        self.assertEqual(rs, before)
        self.assertEqual(patch[0], {"op": "test", "path": "/metadata/resourceVersion", "value": "123"})
        self.assertEqual(patch[1]["path"], "/spec/resources/2/spec/patches")
        overlay = patch[1]["value"][0]
        self.assertEqual(overlay["target"]["kind"], "HelmRelease")
        self.assertEqual(overlay["target"]["name"], "ego")
        self.assertEqual(overlay["target"]["namespace"], "ego")
        self.assertEqual(json.loads(overlay["patch"]), [
            {"op": "test", "path": "/spec/chart/spec/version", "value": repair.OLD},
            {"op": "replace", "path": "/spec/chart/spec/version", "value": repair.NEW}
        ])

    def test_idempotency_and_existing_patch(self):
        rs = self.fixture()
        patch = repair.build_patch(rs)
        rs["spec"]["resources"][2]["spec"]["patches"] = patch[1]["value"]
        self.assertEqual(repair.build_patch(rs), [])
        rs["spec"]["resources"][2]["spec"]["patches"].append({"patch": "unrelated"})
        # The exact existing overlay needs no write, even alongside other patches.
        self.assertEqual(repair.build_patch(rs), [])
        rs["spec"]["resources"][2]["spec"]["patches"].pop(0)
        with self.assertRaises(lab.Blocked):
            repair.build_patch(rs)

    def test_wrong_source_rejected(self):
        rs = self.fixture()
        rs["spec"]["resources"][2]["spec"]["sourceRef"]["name"] = "other"
        with self.assertRaises(lab.Blocked):
            repair.build_patch(rs)


if __name__ == "__main__":
    unittest.main()

"""Offline contract tests. No network, Docker, Tofu, or Kubernetes calls."""
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch, Mock

import codespaces as lab


class Contracts(unittest.TestCase):
    def test_disk_capacity_is_observational(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            with patch.object(lab.shutil, "disk_usage", side_effect=[
                Mock(free=25 * lab.GIB), Mock(free=17 * lab.GIB)
            ]):
                self.assertEqual(lab.check_disk_space(root, root), 17 * lab.GIB)

    def test_select_published_release_even_if_head_is_ahead(self):
        digest = "sha256:" + "a" * 64
        with tempfile.TemporaryDirectory() as tmp, patch.object(lab, "STATE", Path(tmp)):
            with patch.object(lab, "run", side_effect=[
                "1.0.0\n1.0.1", json.dumps({"digest": digest}), ""
            ]) as run:
                self.assertEqual(lab.choose_artifact(), ("1.0.1", digest))
                self.assertEqual(run.call_args_list[1].args[0][-1], lab.OCI + ":1.0.1")
                self.assertIn("oci://" + lab.OCI + "@" + digest, run.call_args_list[2].args[0])
 
    def test_disk_guard_rejects_uninspectable_docker_root(self):
        with tempfile.TemporaryDirectory() as tmp:
            with self.assertRaises(lab.Blocked):
                lab.check_disk_space(Path(tmp), Path(tmp) / "missing")

    def test_tag_selection(self):
        self.assertEqual(lab.candidates("latest\n1.2.9\n1.2.10\n2.0.0\n1.2.9"), ["2.0.0", "1.2.10", "1.2.9"])
        self.assertEqual(lab.candidates("1.2.0\n2.0.0", "1.2.0"), ["1.2.0"])
        with self.assertRaises(lab.Blocked):
            lab.candidates("1.2.0", "latest")

    def test_exact_digest_patch_guard(self):
        self.assertEqual(lab.replace_once("prefix TAG suffix", "TAG", "digest"), "prefix digest suffix")
        for bad in ("no match", "TAG TAG"):
            with self.assertRaises(lab.Blocked):
                lab.replace_once(bad, "TAG", "digest")

    def test_plan_accepts_only_new_owned_cluster(self):
        plan = {"resource_changes": [{"mode": "managed", "address": "kind_cluster.this",
            "change": {"actions": ["create"], "after": {
                "name": lab.CLUSTER, "kubeconfig_path": str(lab.KCFG)}}},
            {"mode": "managed", "address": "kubectl_manifest.rsip",
             "change": {"actions": ["create"]}}]}
        lab.validate_plan(plan)
        for actions in (["delete"], ["update"], ["delete", "create"]):
            bad = json.loads(json.dumps(plan))
            bad["resource_changes"][1]["change"]["actions"] = actions
            with self.assertRaises(lab.Blocked):
                lab.validate_plan(bad)
        for name, path in (("docker-desktop", str(lab.KCFG)), (lab.CLUSTER, "/tmp/foreign")):
            bad = json.loads(json.dumps(plan))
            bad["resource_changes"][0]["change"]["after"] = {"name": name, "kubeconfig_path": path}
            with self.assertRaises(lab.Blocked):
                lab.validate_plan(bad)
        with self.assertRaises(lab.Blocked):
            lab.validate_plan({"resource_changes": []})

    def test_secrets_not_in_child_env(self):
        with patch.dict(os.environ, {"GEMINI_API_KEY": "fixture-secret", "OPENAI_API_KEY": "fixture",
                                     "GH_TOKEN": "fixture", "MCP_XRAY_TOKEN": "fixture",
                                     "TF_VAR_cluster_name": "foreign",
                                     "KUBECONFIG": "/tmp/foreign", "DOCKER_HOST": "tcp://foreign:1234"}):
            env = lab.child_env()
        for key in ("GEMINI_API_KEY", "OPENAI_API_KEY", "GH_TOKEN", "MCP_XRAY_TOKEN", "TF_VAR_cluster_name"):
            self.assertNotIn(key, env)
        self.assertEqual(env["KUBECONFIG"], str(lab.KCFG))
        self.assertEqual(env["DOCKER_HOST"], "unix:///var/run/docker.sock")

    def test_reject_non_codespace_before_command(self):
        with patch.dict(os.environ, {"CODESPACES": "false"}), patch.object(lab, "run") as run:
            with self.assertRaises(lab.Blocked):
                lab.check_host()
            run.assert_not_called()

    def test_tree_hashes_preserve_paths_and_bytes(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "a").write_text("one")
            a = lab.tree_hashes(root)
            (root / "a").write_text("two")
            self.assertNotEqual(a, lab.tree_hashes(root))
            (root / "link").symlink_to(root / "a")
            with self.assertRaises(lab.Blocked):
                lab.tree_hashes(root)

    def test_known_bundle_includes_ego_overlay(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "bootstrap").mkdir()
            file = root / "bootstrap/flux.tf"
            file.write_text('ref:\n  tag: "<< inputs.tag >>"\n'
                            '          path: ./\n          prune: true\n')
            with patch.object(lab, "SRC", root):
                lab.configure_bootstrap(lab.EGO_REPAIR_DIGEST)
            line = next(x for x in file.read_text().splitlines() if "patches: " in x)
            self.assertEqual(json.loads(line.split("patches: ", 1)[1]), [lab.ego_overlay()])
            self.assertIn('          prune: true', file.read_text())

    def test_configure_bootstrap_only_pinned_reference(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "bootstrap").mkdir()
            file = root / "bootstrap/flux.tf"
            file.write_text('ref:\n  tag: "<< inputs.tag >>"\n')
            digest = "sha256:" + "a" * 64
            with patch.object(lab, "SRC", root):
                lab.configure_bootstrap(digest)
                self.assertIn('digest: "' + digest + '"', file.read_text())
                self.assertIn(str(lab.KCFG), (root / "bootstrap/lab03_override.tf").read_text())
                with self.assertRaises(lab.Blocked):
                    lab.configure_bootstrap(digest)


if __name__ == "__main__":
    unittest.main()

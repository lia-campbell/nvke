# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

import copy
import json
import pathlib
import subprocess
import sys
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch

import yaml
from jsonschema import Draft202012Validator

import assemble
import export_preview


class ManifestTests(unittest.TestCase):
    def test_published_roles(self):
        root = pathlib.Path(__file__).parent
        schema = yaml.safe_load((assemble.SCHEMA_DIR / "install-manifest.schema.yaml").read_bytes())
        Draft202012Validator.check_schema(schema)
        validator = Draft202012Validator(schema)
        published = (root.parent / "demo/testdata/published-install-manifest.yaml").read_bytes()
        self.assertFalse(any(isinstance(token, (yaml.AnchorToken, yaml.AliasToken))
                             for token in yaml.scan(published)))
        manifest = yaml.safe_load(published)
        validator.validate(manifest)
        seed = copy.deepcopy(manifest)
        del seed["managementPlane"]
        validator.validate(seed)
        for field in ("seed", "managementPlane"):
            invalid = copy.deepcopy(manifest)
            invalid[field]["components"] = {"postgres": {"chart": "./postgres.tgz"}}
            self.assertFalse(validator.is_valid(invalid))

    def test_recipe_role_requirements(self):
        common = {"cert-manager", "postgres", "spire", "spire-crds", "temporal", "nvke-controller",
                  "capi-core", "capi-bootstrap", "capi-control-plane"}
        for role, provider, infra in (("seed", "provisioned", "provisioned-provider"),
                                     ("seed", "nico", "capnico"), ("site", "provisioned", "capnico")):
            releases = common | {infra, "helper"}
            self.assertEqual(assemble.qualify_releases(role, provider, releases), infra)
            with self.assertRaisesRegex(ValueError, infra):
                assemble.qualify_releases(role, provider, releases - {infra})
            with self.assertRaisesRegex(ValueError, "nico-sim"):
                assemble.qualify_releases(role, provider, releases | {"nico-sim"})

    def test_release_export_variants(self):
        fixtures = export_preview.POC / "demo/testdata"
        outputs = json.loads((fixtures / "release-outputs.json").read_bytes())
        lab = export_preview.POC / "demo/exports/colima-full.yaml"
        self.assertEqual(export_preview.render(lab, outputs).encode(),
                         (fixtures / "published-install-manifest.yaml").read_bytes())
        for provider in ("provisioned", "nico"):
            for shape in ("seed", "full"):
                with self.subTest(provider=provider, shape=shape):
                    spec = export_preview.EXPORTS / f"{provider}-{shape}.yaml"
                    facts = outputs if shape == "full" else {"nvke-seed-bundle": outputs["nvke-seed-bundle"]}
                    first = export_preview.render(spec, facts)
                    self.assertEqual(first, export_preview.render(spec, facts))
                    manifest = yaml.safe_load(first)
                    self.assertEqual(manifest["siteNodeProvider"], provider)
                    self.assertEqual("managementPlane" in manifest, shape == "full")
                    for role, output in (("seed", "nvke-seed-bundle"), ("managementPlane", "nvke-site-bundle")):
                        if role not in manifest:
                            continue
                        bundle = manifest[role]
                        self.assertEqual((bundle["location"], bundle["digest"]),
                                         (facts[output]["ociURL"], facts[output]["digest"]))
                        self.assertNotIn("components", bundle)
                    with self.assertRaisesRegex(ValueError, "missing Release fact"):
                        export_preview.render(spec, {})

    def test_publisher_checks_packed_settings_against_export(self):
        fixtures = export_preview.POC / "demo/testdata"
        published = (fixtures / "published-install-manifest.yaml").read_bytes()
        local = yaml.safe_load(published)
        outputs = json.loads((fixtures / "release-outputs.json").read_bytes())
        registry = outputs["nvke-seed-bundle"]["ociURL"].removeprefix("oci://").removesuffix("/install-seed")
        with tempfile.TemporaryDirectory() as tmp:
            stage = pathlib.Path(tmp)
            for role, field in (("seed", "seed"), ("site", "managementPlane")):
                receipt = {"digest": outputs[f"nvke-{role}-bundle"]["digest"]}
                (stage / f"{role}.json").write_text(json.dumps(receipt))
                local[field]["location"] = f"file:./{role}.tar.gz"
            source = stage / "install-manifest.yaml"
            source.write_text(yaml.safe_dump(local))
            export_preview.publish(stage, registry, export_preview.POC / "demo/exports/colima-full.yaml")
            self.assertEqual(source.read_bytes(), published)
            self.assertNotIn("managementPlane", yaml.safe_load((stage / "seed-only.yaml").read_bytes()))
            local["managementPlane"]["installTimeSettings"] = []
            source.write_text(yaml.safe_dump(local))
            with self.assertRaisesRegex(ValueError, "managementPlane.installTimeSettings differs"):
                export_preview.publish(stage, registry, export_preview.POC / "demo/exports/colima-full.yaml")

    def test_export_rejects_unbound_pins_and_incomplete_release(self):
        fixtures = export_preview.POC / "demo/testdata"
        outputs = json.loads((fixtures / "release-outputs.json").read_bytes())
        spec = export_preview.EXPORTS / "provisioned-full.yaml"
        with self.assertRaisesRegex(ValueError, "missing Release fact"):
            export_preview.render(spec, {"nvke-seed-bundle": outputs["nvke-seed-bundle"]})
        with tempfile.TemporaryDirectory() as tmp:
            file = pathlib.Path(tmp) / spec.name
            for replacement, message in [
                ("sha256:" + "0" * 64, "unbound artifact literal"),
                ("{$from: /outputs/nvke-seed-bundle/chartDigest}", "unsupported Release fact"),
                ("{$from: /outputs/nvke-seed-bundle/digest, $from: duplicate}", "duplicate"),
            ]:
                with self.subTest(replacement=replacement):
                    file.write_text(spec.read_text().replace("{$from: /outputs/nvke-seed-bundle/digest}", replacement))
                    with self.assertRaisesRegex(ValueError, message):
                        export_preview.render(file, outputs)

    def test_manifest_literal_contract(self):
        root = pathlib.Path(__file__).parent
        manifest = yaml.safe_load((root.parent / "demo/testdata/published-install-manifest.yaml").read_bytes())
        schema = Draft202012Validator(yaml.safe_load((assemble.SCHEMA_DIR / "install-manifest.schema.yaml").read_bytes()))
        binding, = [item for item in manifest["managementPlane"]["installTimeSettings"]
                    if item["from"] == "constant"]
        self.assertEqual(binding.pop("default"), "250m")
        self.assertTrue(schema.is_valid(manifest))
        binding["value"] = "250m"
        self.assertFalse(schema.is_valid(manifest))
        del binding["value"]
        for value, valid in [(None, True), ("250m", True), (False, False),
                             ({"image": "other"}, False), (["250m"], False)]:
            with self.subTest(value=value):
                binding["default"] = value
                self.assertEqual(schema.is_valid(manifest), valid)
        binding["default"] = "250m"
        binding["to"]["path"] = "image.repository"
        self.assertFalse(schema.is_valid(manifest))

    def test_site_schema(self):
        root = pathlib.Path(__file__).parent
        schema = yaml.safe_load((assemble.SCHEMA_DIR / "site.schema.yaml").read_bytes())
        Draft202012Validator.check_schema(schema)
        validator = Draft202012Validator(schema, format_checker=Draft202012Validator.FORMAT_CHECKER)
        site = yaml.safe_load((root.parent / "demo/testdata/colima-site.yaml").read_bytes())
        validator.validate(site)
        ref = site["spec"]["install"]["manifestRef"]
        path, pinned = ref.removeprefix("file:./").split("@")
        self.assertEqual(assemble.digest((root.parent / "demo/testdata" / path).read_bytes()), pinned)

        # Generation and bootstrap use the same shape. The release resolves the open input.
        site["spec"]["install"]["settings"][0]["value"] = None
        validator.validate(site)
        # The CLI embeds the controller API's create type and adds its own count.
        api = yaml.safe_load((root.parents[1] / "controller/api/openapi.yaml").read_bytes())
        provider_fields = api["components"]["schemas"]["NicoControlPlaneProviderCreate"]["properties"]
        nico_schema = schema["$defs"]["infra"]["properties"]["nico"]
        self.assertEqual(set(nico_schema["properties"]["controlPlane"]["properties"]), set(provider_fields) | {"count"})

        nico = yaml.safe_load((root.parents[1] / "cli/examples/sitespec-nico.yaml").read_bytes())
        site["metadata"]["name"] = nico.pop("clusterName")
        site["spec"].update(nico)
        validator.validate(site)

        for path, value in [
            (("kind",), "NVKEInstallManifest"),
            (("spec", "clusterName"), "duplicate-name"),
            (("spec", "install", "manifestRef"), "oci://example.test/release:latest"),
            (("spec", "install", "settings", 0, "value"), {"cpu": "250m"}),
            (("spec", "cluster", "kubeletConfig", "reservedMemory"), "512Mi"),
            (("spec", "infra", "nico", "remote", "password"), "example"),
        ]:
            with self.subTest(path=path):
                invalid = copy.deepcopy(site)
                parent = invalid
                for key in path[:-1]:
                    parent = parent[key]
                parent[path[-1]] = value
                self.assertFalse(validator.is_valid(invalid))

    def test_prepare_preserves_aicr_vendored_chart_and_settings(self):
        with tempfile.TemporaryDirectory() as work:
            root = pathlib.Path(work) / "input"
            wrapper = root / "001-spire"
            (wrapper / "charts").mkdir(parents=True)
            (root / "helmfile.yaml").write_text("helmfiles: [{path: level-0.yaml}]")
            (root / "level-0.yaml").write_text(
                "helmDefaults: {wait: true, timeout: 600}\n"
                "releases: [{name: spire, namespace: spire-server, chart: ./001-spire, "
                "values: [./001-spire/values.yaml]}]")
            (wrapper / "Chart.yaml").write_text(yaml.safe_dump({
                "name": "spire-wrapper", "description": "Generated wrapper chart vendoring spire@1.2.3 for spire.",
                "annotations": {"aicr.run/generated-by": "1.0"}, "dependencies": [{"name": "spire", "repository": ""}]}))
            (wrapper / "values.yaml").write_text("spire: {global: {example: value}}")
            archive = b"byte-preserved upstream archive"
            (wrapper / "charts/spire-1.2.3.tgz").write_bytes(archive)
            target = pathlib.Path(work) / "prepared"
            subprocess.run([sys.executable, pathlib.Path(__file__).with_name("prepare-charts.py"), root, target], check=True)
            self.assertEqual((target / "charts/spire.tgz").read_bytes(), archive)
            self.assertEqual(yaml.safe_load((target / "001-spire/values.yaml").read_bytes()), {"global": {"example": "value"}})

    def test_verified_release_inventory(self):
        chart_digest = assemble.digest(b"vendored chart")
        chart = json.dumps({"layers": [{"mediaType": "application/vnd.cncf.helm.chart.content.v1.tar+gzip",
                                        "digest": chart_digest}]}).encode()
        index = json.dumps({"manifests": [{"platform": {"os": "linux", "architecture": arch}}
                                          for arch in ("amd64", "arm64")]}).encode()
        raw = {"chart": chart, "image": index, "nvkectl": b"executable"}
        outputs = [{"kind": kind, "components": [name], "digest": assemble.digest(raw[name]),
                    "reference": "registry.test/" + name + "@" + assemble.digest(raw[name])}
                   for name, kind in (("chart", "helm-oci"), ("image", "oci"), ("nvkectl", "executable"))]
        ref = "registry.test/release@" + assemble.digest(b"root")
        release = {"subject": ref, "scope": "artifact-publication", "lane": "pipeline-attested",
                   "schemaVersion": "nvkr.dev/release/v4", "artifacts": outputs}
        args = SimpleNamespace(reference=ref, identity="publisher", issuer="issuer",
                               cosign="/cosign", cosign_digest="hash", anonymous=False)
        with patch("assemble.subprocess.check_output", side_effect=[json.dumps(release), chart, index]) as run:
            charts, images = assemble.run_outputs(args)
            command = run.call_args_list[0].args[0]
            self.assertEqual(command[:3], ["nvkr", "release", "verify"])
            self.assertIn("--cosign-digest", command)
            self.assertEqual(charts, {chart_digest})
            self.assertEqual(images, {outputs[1]["reference"]})
        with patch("assemble.subprocess.check_output", side_effect=[json.dumps(release), b"other subject"]):
            with self.assertRaisesRegex(ValueError, "subject mismatch"):
                assemble.run_outputs(args)


if __name__ == "__main__":
    unittest.main()

#!/usr/bin/env python3
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
"""Materialize role-specific chart values and provider manifests for AICR."""
import argparse
import pathlib
import re
import shutil
import subprocess

import yaml


def merge(target, overlay):
    for key, value in overlay.items():
        if isinstance(value, dict) and isinstance(target.get(key), dict):
            merge(target[key], value)
        else:
            target[key] = value


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("catalog", type=pathlib.Path)
    parser.add_argument("--lab-storage", action="store_true")
    args = parser.parse_args()
    source = pathlib.Path(__file__).resolve().parent
    repo = source.parent.parent
    root = args.catalog
    shutil.copytree(source / "catalog", root)
    site = root / "overlays/site.yaml"
    recipe = yaml.safe_load(site.read_bytes())
    components = root / "components"
    refs = {r["name"]: r for r in recipe["spec"]["componentRefs"]}
    controller = yaml.safe_load((components / "nvke-controller/values.yaml").read_bytes())
    merge(controller, yaml.safe_load((repo / "deploy/nico/controller/overlay.yaml").read_bytes()))
    # Preserve the site recipe’s provider selection over the shared controller defaults.
    merge(controller, refs["nvke-controller"].get("overrides", {}))
    controller["secrets"].update(createDbSecret=False, dbSecretName="nvke-database",
                                 dbSecretKey="database-connection-string",
                                 dgxcTenantCredSecretName="dgxc-tenant-credentials")
    controller["serviceMonitor"] = {"enabled": False}
    controller["nvkeSystemNamespace"] = {"create": False}
    # Retain the artifact binding's values-file path. AICR applies this role's
    # overrides over the bound image repository and digest.
    controller.pop("image", None)
    controller.pop("profiles", None)
    refs["nvke-controller"]["overrides"] = controller
    tpm = components / "spire/tpm-pubhashes.yaml"
    shutil.copyfile(repo / "deploy/nico/spire-tpm-pubhashes/spire-tpm-pubhashes.yaml", tpm)
    refs["spire"]["manifestFiles"].append(str(tpm.relative_to(root)))
    refs["spire"]["overrides"] = {"spire-server": {
        "extraVolumes": [{"name": "tpm-pubhashes", "configMap": {"name": "tpm-pubhashes", "optional": True}}],
        "extraVolumeMounts": [{"name": "tpm-pubhashes", "mountPath": "/run/spire/data/tpm-direct/hashes", "readOnly": True}],
    }}
    for name in ("capi-core", "capi-bootstrap", "capi-control-plane"):
        projected = []
        for filename in refs[name]["manifestFiles"]:
            path = root / filename
            documents = re.split(r"(?m)^---[ \t]*$", path.read_text())
            for idx, doc in enumerate(documents):
                if re.search(r"(?m)^kind: Deployment$", doc):
                    deployment = yaml.safe_load(doc)["metadata"]["name"]
                    patch = repo / "controller/deploy/k8s/capi-spiffe-exec-auth" / (deployment + ".yaml")
                    if patch.is_file():
                        documents[idx] = subprocess.check_output(
                            ["kubectl", "patch", "--local", "--type=strategic", "-f", "-",
                             "--patch-file", patch, "-o", "yaml"], input=doc.encode()).decode()
            output = path.with_name("site-" + path.name)
            output.write_text("\n---\n".join(documents))
            projected.append(str(output.relative_to(root)))
        refs[name]["manifestFiles"] = projected
    if args.lab_storage:
        shutil.copytree(source.parent / "demo/lab-storage", components / "lab-storage")
        recipe["spec"]["componentRefs"].insert(0, {
            "name": "lab-storage", "type": "Helm", "manifestFiles": ["components/lab-storage/resources.yaml"],
        })
    site.write_text(yaml.safe_dump(recipe, sort_keys=False))
    # The provider manifests own their target namespaces. Keep Helm release
    # records in kube-system so Helm can install them on a blank cluster.
    registry = root / "registry.yaml"
    data = yaml.safe_load(registry.read_bytes())
    for component in data["components"]:
        if component["name"] in {"cert-manager", "capi-core", "capi-bootstrap", "capi-control-plane",
                                 "capnico", "provisioned-provider", "lab-storage"}:
            component["helm"]["defaultNamespace"] = "kube-system"
    registry.write_text(yaml.safe_dump(data, sort_keys=False))


if __name__ == "__main__":
    main()

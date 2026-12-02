#!/usr/bin/env python3
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

"""Assemble vendored Helmfile states from one verified NVKR publication."""
import argparse
import hashlib
import json
import pathlib
import re
import subprocess
import tarfile

import yaml
from jsonschema import Draft202012Validator


SCHEMA_DIR = pathlib.Path(__file__).resolve().parents[2] / "cli/schemas/v1alpha1"


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def local_file(root, relative):
    path = pathlib.PurePosixPath(relative)
    if path.is_absolute() or ".." in path.parts or not path.parts:
        raise ValueError(f"unsafe bundle path {relative}")
    target = root / path
    if not target.resolve().is_relative_to(root) or target.is_symlink() or not target.is_file():
        raise ValueError(f"missing local bundle file {relative}")
    return target


def image_refs(value):
    if isinstance(value, list):
        for item in value:
            yield from image_refs(item)
    if isinstance(value, dict):
        image = value.get("image")
        if isinstance(image, str):
            yield image
        if isinstance(image, dict) and isinstance(image.get("reference"), str):
            yield image["reference"]
        for child in value.values():
            yield from image_refs(child)


def run_outputs(args):
    if not re.fullmatch(r"[^@]+@sha256:[0-9a-f]{64}", args.reference):
        raise ValueError("expected a digest-addressed NVKR release")
    command = ["nvkr", "release", "verify", "--reference", args.reference,
               "--lane", "pipeline-attested", "--scope", "artifact-publication",
               "--issuer", args.issuer, "--identity", args.identity,
               "--cosign", args.cosign, "--cosign-digest", args.cosign_digest]
    if args.anonymous:
        command.append("--anonymous")
    release = json.loads(subprocess.check_output(command))
    if (release["schemaVersion"] != "nvkr.dev/release/v4"
            or release["subject"] != args.reference or release["lane"] != "pipeline-attested"
            or release["scope"] != "artifact-publication"):
        raise ValueError("unexpected NVKR verification result")
    if not any(a["kind"] == "executable" and "nvkectl" in a["components"] for a in release["artifacts"]):
        raise ValueError("Run does not include nvkectl")
    images = set()
    charts = set()
    for entry in release["artifacts"]:
        ref = entry.get("reference", "")
        if not ref or not ref.endswith("@" + entry["digest"]):
            raise ValueError("release contains an unpinned artifact")
        if entry["kind"] == "helm-oci":
            manifest = subprocess.check_output(["oras", "manifest", "fetch", ref])
            if digest(manifest) != entry["digest"]:
                raise ValueError(f"chart subject mismatch for {ref}")
            layers = [l for l in json.loads(manifest)["layers"]
                      if l["mediaType"] == "application/vnd.cncf.helm.chart.content.v1.tar+gzip"]
            if len(layers) != 1:
                raise ValueError(f"expected one chart layer for {ref}")
            charts.add(layers[0]["digest"])
        elif entry["kind"] == "oci":
            manifest = subprocess.check_output(["oras", "manifest", "fetch", ref])
            if digest(manifest) != entry["digest"]:
                raise ValueError(f"image subject mismatch for {ref}")
            platforms = [child.get("platform", {}) for child in json.loads(manifest).get("manifests", [])]
            if {"amd64", "arm64"} <= {p.get("architecture") for p in platforms if p.get("os") == "linux"}:
                images.add(ref)
    return charts, images


def assemble(root, role, output, charts, images, settings):
    entry = local_file(root, "helmfile.yaml")
    files = {entry}
    components = {}
    for child in yaml.safe_load(entry.read_bytes())["helmfiles"]:
        if not re.fullmatch(r"level-[0-9]+\.yaml", child["path"]):
            raise ValueError("unsupported Helmfile child")
        state = local_file(root, child["path"])
        files.add(state)
        for release in yaml.safe_load(state.read_bytes())["releases"]:
            name = release["name"]
            chart = local_file(root, release["chart"])
            chart_digest = digest(chart.read_bytes())
            if name in components or chart_digest not in charts:
                raise ValueError(f"{role}/{name} is duplicated or its chart is absent from the Run")
            components[name] = {"chart": release["chart"]}
            files.add(chart)
            args = ["helm", "template", name, str(chart), "-n", release["namespace"], "--include-crds"]
            for filename in release["values"]:
                values = local_file(root, filename)
                files.add(values)
                args.extend(["-f", str(values)])
            for resource in yaml.safe_load_all(subprocess.check_output(args)):
                for ref in image_refs(resource):
                    # Helm commonly emits repository:tag@digest. The OCI digest selects the content.
                    repository, _, image_digest = ref.partition("@")
                    last = repository.rsplit("/", 1)[-1]
                    if ":" in last:
                        repository = repository.rsplit(":", 1)[0]
                    if repository + "@" + image_digest not in images:
                        raise ValueError(f"{role}/{name}: {ref} is not a multi-platform Run output")
    if (root / "bundle-info.yaml").exists():
        files.add(local_file(root, "bundle-info.yaml"))
    archive = output / (role + ".tar.gz")
    with tarfile.open(archive, "w:gz") as tar:
        for file in sorted(files):
            tar.add(file, arcname=file.relative_to(root), recursive=False)
    descriptor = {"deploymentTool": "helmfile", "location": "./" + archive.name,
                  "digest": digest(archive.read_bytes()), "components": components,
                  "installTimeSettings": settings}
    if (root / "bundle-info.yaml").exists():
        descriptor["bundleInfo"] = "bundle-info.yaml"
    descriptor["location"] = "file:" + descriptor["location"]
    return descriptor


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for flag in ("--reference", "--issuer", "--identity", "--cosign", "--cosign-digest"):
        parser.add_argument(flag, required=True)
    parser.add_argument("--anonymous", action="store_true")
    parser.add_argument("--seed", required=True, type=pathlib.Path)
    parser.add_argument("--site", required=True, type=pathlib.Path)
    parser.add_argument("--output", required=True, type=pathlib.Path)
    parser.add_argument("--name", required=True)
    parser.add_argument("--provider", choices=["provisioned", "nico"], required=True)
    args = parser.parse_args()
    charts, images = run_outputs(args)
    args.output.mkdir(exist_ok=True, parents=True)
    manifest = {"apiVersion": "nvke.nvidia.com/v1alpha1", "kind": "NVKEInstallManifest",
                "metadata": {"name": args.name}, "siteNodeProvider": args.provider}
    spec = SCHEMA_DIR.parents[2] / "release/exports" / f"{args.provider}-full.yaml"
    template = yaml.safe_load(spec.read_bytes())["template"]
    for role, field in (("seed", "seed"), ("site", "managementPlane")):
        manifest[field] = assemble(getattr(args, role).resolve(), role, args.output, charts, images,
                                   template[field]["installTimeSettings"])
    schema = yaml.safe_load((SCHEMA_DIR / "install-manifest.schema.yaml").read_bytes())
    Draft202012Validator(schema).validate(manifest)
    (args.output / "install-manifest.yaml").write_text(yaml.safe_dump(manifest, sort_keys=False))


if __name__ == "__main__":
    main()

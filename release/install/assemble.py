#!/usr/bin/env python3
"""Assemble vendored Helmfile states against one complete NVKR release export."""
import argparse
import hashlib
import json
import pathlib
import re
import subprocess
import tarfile

import yaml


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


def run_outputs(release):
    outputs = release["outputs"]
    if (release["schemaVersion"] != "nvkr.dev/release-description/v1"
            or release["declaredQualification"] != "pipeline-attested"
            or release["inspectionDetails"]["outputSelection"] != "all"
            or release["totalOutputs"] != len(outputs)
            or not release["reference"].endswith("@" + release["rootDigest"])):
        raise ValueError("a complete pipeline-attested release export is required")
    images = set()
    charts = set()
    for entry in outputs:
        ref = entry.get("reference", "")
        if not ref or not ref.endswith("@" + entry["digest"]):
            continue
        if entry["kind"] == "helm-oci":
            manifest = subprocess.check_output(["oras", "manifest", "fetch", ref])
            if digest(manifest) != entry["digest"]:
                raise ValueError(f"chart subject mismatch for {ref}")
            layers = [l for l in json.loads(manifest)["layers"]
                      if l["mediaType"] == "application/vnd.cncf.helm.chart.content.v1.tar+gzip"]
            if len(layers) != 1:
                raise ValueError(f"expected one chart layer for {ref}")
            charts.add(layers[0]["digest"])
        index = entry.get("imageIndex") or {}
        platforms = {p["platform"] for p in index.get("children", [])}
        if {"linux/amd64", "linux/arm64"} <= platforms:
            images.add(ref)
    return charts, images


def assemble(root, role, output, charts, images):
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
            components[name] = {"chart": release["chart"], "digest": chart_digest}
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
                  "installTimeSettings": yaml.safe_load(local_file(root, "bindings.yaml").read_bytes())}
    if (root / "bundle-info.yaml").exists():
        descriptor["bundleInfo"] = "bundle-info.yaml"
    descriptor["location"] = "file:" + descriptor["location"]
    return descriptor


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--release", required=True, type=pathlib.Path)
    parser.add_argument("--seed", required=True, type=pathlib.Path)
    parser.add_argument("--site", required=True, type=pathlib.Path)
    parser.add_argument("--output", required=True, type=pathlib.Path)
    parser.add_argument("--name", required=True)
    parser.add_argument("--provider", choices=["provisioned", "nico"], required=True)
    args = parser.parse_args()
    charts, images = run_outputs(json.loads(args.release.read_bytes()))
    args.output.mkdir(exist_ok=True, parents=True)
    manifest = {"apiVersion": "nvke.nvidia.com/v1alpha1", "kind": "NVKEInstallManifest",
                "contractVersion": 1, "metadata": {"name": args.name}, "capiInfraProvider": args.provider}
    for role in ("seed", "site"):
        manifest[role + "Bundle"] = assemble(getattr(args, role).resolve(), role, args.output, charts, images)
    (args.output / "install-manifest.yaml").write_text(yaml.safe_dump(manifest, sort_keys=False))


if __name__ == "__main__":
    main()

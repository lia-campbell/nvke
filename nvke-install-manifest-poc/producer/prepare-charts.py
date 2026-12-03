#!/usr/bin/env python3
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
"""Prepare one AICR --vendor-charts Helmfile tree for publication as Run outputs."""
import argparse
import pathlib
import re
import shutil
import subprocess
import tempfile

import yaml


def source(root, name):
    path = (root / name).resolve(strict=True)
    if not re.fullmatch(r"\./[a-zA-Z0-9_./-]+", name) or not path.is_relative_to(root):
        raise ValueError(f"expected a vendored input under the recipe directory: {name}")
    return path


def prepare(root, stage):
    entry = yaml.safe_load((root / "helmfile.yaml").read_bytes())
    charts = stage / "charts"
    charts.mkdir()
    seen = set()
    for child in entry["helmfiles"]:
        path = child["path"]
        if not re.fullmatch(r"level-[0-9]+\.yaml", path):
            raise ValueError(f"unexpected Helmfile child {path}")
        state = yaml.safe_load((root / path).read_bytes())
        for release in state["releases"]:
            name = release["name"]
            if not re.fullmatch(r"[a-z0-9]+(?:-[a-z0-9]+)*", name) or name in seen:
                raise ValueError(f"invalid release name {name}")
            seen.add(name)
            chart = source(root, release["chart"])
            target = charts / (name + ".tgz")
            dep = None
            if chart.is_dir():
                metadata = yaml.safe_load((chart / "Chart.yaml").read_bytes())
                dependencies = metadata.get("dependencies") or []
                if (metadata.get("description", "").startswith("Generated wrapper chart vendoring ")
                        and "aicr.run/generated-by" in metadata.get("annotations", {})):
                    dependency, = dependencies
                    dep = dependency["name"]
                    if dependency.get("repository") or list((chart / "templates").glob("**/*")):
                        raise ValueError(f"vendored wrapper for {name} contains additional templates or sources")
                    archive, = (chart / "charts").glob("*.tgz")
                    shutil.copyfile(archive, target)
            if chart.is_dir() and dep is None:
                with tempfile.TemporaryDirectory() as tmp:
                    subprocess.run(["helm", "package", chart, "--destination", tmp], check=True)
                    archive, = pathlib.Path(tmp).glob("*.tgz")
                    shutil.copyfile(archive, target)
            elif not chart.is_dir():
                shutil.copyfile(chart, target)
            release["chart"] = "./charts/" + target.name
            release.pop("version", None)
            for filename in release.get("values", []):
                input_file = source(root, filename)
                if input_file != root / pathlib.Path(filename):
                    raise ValueError(f"non-canonical values path {filename}")
                dest = stage / filename
                dest.parent.mkdir(parents=True, exist_ok=True)
                if dep is None:
                    shutil.copyfile(input_file, dest)
                else:
                    values = yaml.safe_load(input_file.read_bytes()) or {}
                    if set(values) - {dep}:
                        raise ValueError(f"unexpected wrapper settings in {filename}")
                    dest.write_text(yaml.safe_dump(values.get(dep, {}), sort_keys=False))
        state.pop("repositories", None)
        (stage / path).write_text(yaml.safe_dump(state, sort_keys=False))
    (stage / "helmfile.yaml").write_text(yaml.safe_dump(entry, sort_keys=False))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("recipe", type=pathlib.Path)
    parser.add_argument("output", type=pathlib.Path)
    args = parser.parse_args()
    if args.output.exists():
        parser.error("use a new output directory")
    args.output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=args.output.parent) as tmp:
        stage = pathlib.Path(tmp) / "role"
        stage.mkdir()
        prepare(args.recipe.resolve(), stage)
        stage.rename(args.output)

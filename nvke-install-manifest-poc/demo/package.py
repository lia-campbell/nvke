# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

"""Package AICR Helmfile outputs using chart archives verified against the lab inventory."""
import argparse
import copy
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import yaml

demo = Path(__file__).resolve().parent
producer = demo.parent / "producer"
repo = demo.parent.parent
registry = "172.26.0.1:5123"
parser = argparse.ArgumentParser()
parser.add_argument("outputs", type=Path)
parser.add_argument("image_digests", type=Path)
args = parser.parse_args()
out = args.outputs.resolve()
pins = json.loads(args.image_digests.read_text())
inventory = yaml.safe_load((demo / "testdata/inventory.local.yaml").read_bytes())
metadata = {a["reference"].split("/")[-1]: a for a in inventory["artifacts"] if a["type"] == "chart"}

def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()

def write_yaml(path, data):
    path.write_text(yaml.safe_dump(data, sort_keys=False))

def fetch_chart(name):
    entry = metadata[name]
    cache = out / "chart-cache" / (entry["archiveDigest"].split(":")[1]+".tgz")
    if cache.exists():
        data = cache.read_bytes()
    else:
        chart = yaml.safe_load((repo / "deploy/nico" / name / "release.yaml").read_bytes())["chart"]
        with tempfile.TemporaryDirectory() as scratch:
            subprocess.run(["helm", "pull", chart["name"], "--repo", chart["repository"],
                            "--version", entry["version"], "--destination", scratch], check=True)
            data = (Path(scratch) / f"{chart['name']}-{entry['version']}.tgz").read_bytes()
    if digest(data) != entry["archiveDigest"]:
        raise ValueError(f"chart archive differs from the lab inventory: {name}")
    if not cache.exists():
        cache.parent.mkdir(exist_ok=True)
        cache.write_bytes(data)
    return data

# The controller and PostgreSQL charts come from this checkout.
archives = {name: fetch_chart(name) for name in ("temporal", "spire", "spire-crds")}
manifest = dict(apiVersion="nvke.nvidia.com/v1alpha1", kind="NVKEInstallManifest", metadata={"name": "colima"}, siteNodeProvider="provisioned")
settings = yaml.safe_load((producer / "config/settings.yaml").read_bytes())
for role, field in (("seed", "seed"), ("site", "managementPlane")):
    components = {}
    src = out / role
    with tempfile.TemporaryDirectory() as tmp:
        stage = Path(tmp)
        shutil.copy(src / "helmfile.yaml", stage)
        charts = stage / "charts"
        charts.mkdir()
        for name, data in archives.items():
            (charts / (name + ".tgz")).write_bytes(data)
        # Package the controller chart from the same fork revision as the image.
        subprocess.run(["helm","package",repo/"controller/deploy/charts/controller","--destination",charts,"--version","0.0.0-colima"],check=True,stdout=subprocess.DEVNULL)
        built, = charts.glob("*-0.0.0-colima.tgz")
        built.replace(charts/"nvke-controller.tgz")
        pg = stage / "postgres-chart"
        shutil.copytree(repo / "controller/deploy/charts/postgresql", pg)
        for level in sorted(src.glob("level-*.yaml")):
            state = yaml.safe_load(level.read_bytes())
            state.pop("repositories", None)
            for release in state["releases"]:
                name = release["name"]
                source = release["chart"]
                if source.startswith("./"):
                    chart = Path(source)
                    shutil.copytree(src / chart, stage / chart, dirs_exist_ok=True, ignore=shutil.ignore_patterns("*.sh", "*.env"))
                    if name == "provisioned-provider":
                        for f in (stage / chart / "templates").glob("*.yaml"):
                            f.write_text(f.read_text().replace("docker.io/library/cluster-api-provider-provisioned:latest", f"{registry}/nvke/provider@{pins['provider']}"))
                else:
                    chartname = source.split("/")[-1]
                    release["chart"] = "./postgres-chart" if name == "postgres" else "./charts/" + chartname + ".tgz"
                    release.pop("version", None)
                for file in release.get("values", []):
                    path = stage / file
                    path.parent.mkdir(exist_ok=True)
                    shutil.copyfile(src / file, path)
                valuespath = stage / release["values"][0]
                values = yaml.safe_load(valuespath.read_text()) or {}
                if name == "postgres":
                    values.setdefault("auth", {})["existingSecret"] = "postgres-postgresql"
                if name == "nvke-controller":
                    values["image"] = {"repository":registry+"/nvke/controller","digest":pins["controller"],"tag":"","pullPolicy":"IfNotPresent"}
                    values["profiles"] = {"path":"/profiles","image":{"enabled":True,"repository":registry+"/nvke/profiles","digest":pins["profiles"],"tag":""}}
                write_yaml(valuespath, values)
                chart_path = stage / release["chart"]
                if chart_path.is_dir():
                    with tempfile.TemporaryDirectory() as packed:
                        subprocess.run(["helm", "package", chart_path, "--destination", packed], check=True, stdout=subprocess.DEVNULL)
                        target = charts / (name + ".tgz")
                        archive, = Path(packed).glob("*.tgz")
                        shutil.copyfile(archive, target)
                    release["chart"] = "./charts/" + target.name
                components[name] = {"chart":release["chart"], "digest":digest((stage / release["chart"]).read_bytes())}
            write_yaml(stage / level.name, state)
        archive = out / (role + ".tar.gz")
        with tarfile.open(archive, "w:gz") as tar:
            for f in sorted(stage.rglob("*")):
                if f.is_file() and (f.parent == stage or f.parent == charts or f.name in ("values.yaml", "cluster-values.yaml")) and (f.suffix in (".yaml",".tgz")):
                    tar.add(f, arcname=f.relative_to(stage), recursive=False)
        manifest[field] = {
            "deploymentTool": "helmfile",
            "location": "file:./" + archive.name,
            "digest": digest(archive.read_bytes()),
            "components": components,
            "installTimeSettings": copy.deepcopy(settings["common"] + settings.get(role, [])),
        }
write_yaml(out / "install-manifest.yaml", manifest)

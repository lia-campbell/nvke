"""Package AICR Helmfile outputs using chart archives verified against the lab inventory."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile
from urllib.request import Request, urlopen
import yaml

root = Path(__file__).resolve().parents[1]
repo = root.parent.parent
registry = "172.26.0.1:5123"
parser = argparse.ArgumentParser()
parser.add_argument("outputs", type=Path)
parser.add_argument("image_digests", type=Path)
args = parser.parse_args()
out = args.outputs.resolve()
pins = json.loads(args.image_digests.read_text())
inventory = yaml.safe_load((root / "testdata/inventory.local.yaml").read_bytes())
metadata = {a["reference"].split("/")[-1]: a for a in inventory["artifacts"] if a["type"] == "chart"}

def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()

def write_yaml(path, data):
    path.write_text(yaml.safe_dump(data, sort_keys=False))

def fetch_chart(name):
    entry = metadata[name]
    cache = out / "chart-cache" / (entry["archiveDigest"].split(":")[1]+".tgz")
    if cache.exists():
        data=cache.read_bytes()
        if digest(data) != entry["archiveDigest"]:
            raise ValueError("cached chart digest mismatch: "+name)
        return data
    repository = entry["reference"].removeprefix("oci://localhost:5001/")
    url = "http://localhost:5001/v2/" + repository
    req = Request(url + "/manifests/" + entry["manifestDigest"], headers={"Accept": "application/vnd.oci.image.manifest.v1+json"})
    manifest = urlopen(req, timeout=30).read()
    assert digest(manifest) == entry["manifestDigest"], name
    descriptor, = json.loads(manifest)["layers"]
    assert descriptor["digest"] == entry["archiveDigest"], name
    data = urlopen(url + "/blobs/" + descriptor["digest"], timeout=30).read()
    assert len(data) == descriptor["size"] and digest(data) == entry["archiveDigest"], name
    cache.parent.mkdir(exist_ok=True)
    cache.write_bytes(data)
    return data

def merge(left, right):
    for k, v in right.items():
        if isinstance(v, dict) and isinstance(left.get(k), dict):
            merge(left[k], v)
        else:
            left[k] = v

archives = {name: fetch_chart(name) for name in metadata}
manifest = dict(apiVersion="nvke.nvidia.com/v1alpha1", kind="NVKEInstallManifest", metadata={"name":"colima"}, contractVersion=1, capiInfraProvider="provisioned")
for role in ("seed", "site"):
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
                    if role == "site" and name in ("capi-core","capi-bootstrap","capi-control-plane"):
                        for file in (stage / chart / "templates").glob("*.yaml"):
                            docs = re.split(r"(?m)^---[ \t]*$",file.read_text())
                            for i,doc in enumerate(docs):
                                if not re.search(r"(?m)^kind: Deployment$",doc):
                                    continue
                                obj = yaml.safe_load(doc)
                                patch = repo / "controller/deploy/k8s/capi-spiffe-exec-auth" / (obj["metadata"]["name"]+".yaml")
                                if patch.is_file():
                                    docs[i] = subprocess.check_output(["kubectl","patch","--local=true","--type=strategic","-f","-","--patch-file",patch,"-o","yaml"],input=doc.encode()).decode()
                            file.write_text("\n---\n".join(docs))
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
                    if role == "site":
                        merge(values, yaml.safe_load((repo / "deploy/nico/controller/overlay.yaml").read_bytes()))
                        values["secrets"].update(createDbSecret=False, dbSecretName="nvke-database", dbSecretKey="database-connection-string", dgxcTenantCredSecretName="dgxc-tenant-credentials")
                        values["serviceMonitor"] = {"enabled":False}
                    values["nvkeSystemNamespace"]={"create":False}
                    if role == "site":
                        values["spiffe"]["spire"]["serverAddress"]="172.26.0.10"
                    values["image"] = {"repository":registry+"/nvke/controller","digest":pins["controller"],"tag":"","pullPolicy":"IfNotPresent"}
                    values["profiles"] = {"path":"/profiles","image":{"enabled":True,"repository":registry+"/nvke/profiles","digest":pins["profiles"],"tag":""}}
                if role == "site" and name == "spire-post":
                    shutil.copyfile(repo/"deploy/nico/spire-tpm-pubhashes/spire-tpm-pubhashes.yaml",stage/release["chart"]/"templates/tpm-pubhashes.yaml")
                if name == "spire":
                    values["spire-server"]["nodeAttestor"] = {"tpmDirect":{"enabled":True}}
                    if role == "site":
                        values["spire-server"]["extraVolumes"] = [{"name":"tpm-pubhashes","configMap":{"name":"tpm-pubhashes","optional":True}}]
                        values["spire-server"]["extraVolumeMounts"] = [{"name":"tpm-pubhashes","mountPath":"/run/spire/data/tpm-direct/hashes","readOnly":True}]
                write_yaml(valuespath, values)
                if name in {"cert-manager","capi-core","capi-bootstrap","capi-control-plane","capnico","provisioned-provider","lab-storage"}:
                    release["namespace"] = "kube-system"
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
        manifest[role+"Bundle"]={"deploymentTool":"helmfile","location":"file:./"+archive.name,"digest":digest(archive.read_bytes()),"components":components,"installTimeSettings":[{"from":"spire.trustDomain","to":{"component":"spire","path":"global.spire.trustDomain"}},{"from":"spire.trustDomain","to":{"component":"nvke-controller","path":"spiffe.trustDomain"}},{"from":"clusterName","to":{"component":"spire","path":"global.spire.clusterName"}}]}
write_yaml(out / "install-manifest.yaml", manifest)

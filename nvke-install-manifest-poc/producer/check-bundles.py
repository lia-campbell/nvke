# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

"""Render and check the two packaged Helmfile graphs before signing them."""
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import yaml

from assemble import helmfile_states, local_file, qualify_releases, vendored_chart

CLUSTER_SCOPED = {"Namespace","ClusterRole","ClusterRoleBinding","CustomResourceDefinition",
                  "MutatingWebhookConfiguration","ValidatingWebhookConfiguration","StorageClass",
                  "APIService","PriorityClass","CSIDriver","ClusterIssuer","ClusterSPIFFEID"}

out = Path(sys.argv[1])
manifest = yaml.safe_load((out / "install-manifest.yaml").read_bytes())

for role in ("seed", "site"):
    with tempfile.TemporaryDirectory() as d:
        root=Path(d)
        with tarfile.open(Path(sys.argv[1])/(role+".tar.gz")) as tf:
            tf.extractall(root,filter="data")
        owners={}
        releases=set()
        nico_enabled = False
        for state in helmfile_states(root):
            for r in yaml.safe_load(state.read_bytes())["releases"]:
                if r["name"] in releases:
                    raise SystemExit(f"{role}: duplicate release {r['name']}")
                releases.add(r["name"])
                ns=r["namespace"]
                chart = vendored_chart(root, r["chart"])
                args=["helm","template",r["name"],str(chart),"--namespace",ns]
                for values in r["values"]:
                    args+=["--values",str(local_file(root, values))]
                for obj in yaml.safe_load_all(subprocess.check_output(args,cwd=root)):
                    if not obj: continue
                    meta=obj.get("metadata",{})
                    kind=obj["kind"]
                    name=meta.get("name")
                    if r["name"] == "nvke-controller" and kind == "ConfigMap" and name == "nvke-controller-config":
                        config = yaml.safe_load(obj["data"]["config.yaml"])
                        nico_enabled = (config.get("nicoControllersEnabled") is True
                                        and "nico" in config.get("supportedInfraProviders", []))
                    scope = "" if kind in CLUSTER_SCOPED else meta.get("namespace",ns)
                    key=(obj["apiVersion"].split("/")[0],kind,scope,name)
                    if name and key in owners and owners[key]!=r["name"]:
                        raise SystemExit(f"{role}: {key} owned by both {owners[key]} and {r['name']}")
                    owners[key]=r["name"]
        provider = qualify_releases(role, manifest["siteNodeProvider"], releases)
        if provider == "capnico" and not nico_enabled:
            raise SystemExit(f"{role}: CAPNICo requires active NVKE NICo controllers and the nico provider")
        if any("nico-sim" in name for name in releases):
            raise SystemExit(f"{role}: simulator must be installed separately")
        print(role,len(releases),"releases,",len(owners),"objects")

# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

"""Render and check the two packaged Helmfile graphs before signing them."""
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import yaml

CLUSTER_SCOPED = {"Namespace","ClusterRole","ClusterRoleBinding","CustomResourceDefinition",
                  "MutatingWebhookConfiguration","ValidatingWebhookConfiguration","StorageClass",
                  "APIService","PriorityClass","CSIDriver","ClusterIssuer","ClusterSPIFFEID"}

out = Path(sys.argv[1])
manifest = yaml.safe_load((out / "install-manifest.yaml").read_bytes())
seed_provider = {"provisioned": "provisioned-provider", "nico": "capnico"}[manifest["capiInfraProvider"]]

for role, provider in (("seed", seed_provider), ("site", "capnico")):
    with tempfile.TemporaryDirectory() as d:
        root=Path(d)
        with tarfile.open(Path(sys.argv[1])/(role+".tar.gz")) as tf:
            tf.extractall(root,filter="data")
        owners={}
        releases=set()
        nico_enabled = False
        for state in sorted(root.glob("level-*.yaml")):
            for r in yaml.safe_load(state.read_bytes())["releases"]:
                releases.add(r["name"])
                ns=r["namespace"]
                args=["helm","template",r["name"],r["chart"],"--namespace",ns]
                for values in r["values"]:
                    args+=["--values",values]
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
        if provider == "capnico" and not nico_enabled:
            raise SystemExit(f"{role}: CAPNICo requires active NVKE NICo controllers and the nico provider")
        required={"cert-manager","capi-core","capi-bootstrap","capi-control-plane",provider,"nvke-controller"}
        if not required<=releases or ({"provisioned-provider","capnico"}-{provider})&releases or any("nico-sim" in x for x in releases):
            raise SystemExit(f"{role}: invalid component set: {releases}")
        print(role,len(releases),"releases,",len(owners),"objects")

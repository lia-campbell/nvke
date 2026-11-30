"""Private Colima POC adapter embedded in nvkectl. Only the lab registry is supported."""
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
from urllib.parse import quote
import yaml

REGISTRY = "172.26.0.1:5123"
BINDING = {"from":"clusterName", "to":{"component":"spire","path":"global.spire.clusterName"}}

def read(path):
    return yaml.safe_load(Path(path).read_bytes())

def verify(stage, manifest, key):
    m = read(manifest)
    if (m.get("apiVersion"),m.get("kind"),m.get("contractVersion"),m.get("capiInfraProvider")) != ("nvke.nvidia.com/v1alpha1","NVKEInstallManifest",1,"provisioned"):
        raise ValueError("unsupported install manifest")
    for tool in ("helmfile", "helm", "cosign", "oras", "kubectl"):
        if not shutil.which(tool):
            raise ValueError("missing executable " + tool)
    for role in ("seed","site"):
        if role == "site" and "siteBundle" not in m:
            continue
        d=m[role+"Bundle"]
        ref=f"{REGISTRY}/nvke/install-{role}"
        if (d["location"], d["deploymentTool"], d["installTimeSettings"]) != ("oci://"+ref, "helmfile", [BINDING]) or not re.fullmatch("sha256:[0-9a-f]{64}",d["digest"]):
            raise ValueError(f"invalid {role} descriptor")
        subject=ref+"@"+d["digest"]
        subprocess.run(["cosign","verify","--key",key,"--insecure-ignore-tlog","--allow-insecure-registry",subject],check=True,stdout=subprocess.DEVNULL)
        cmd=["oras","manifest","fetch","--plain-http",subject]
        raw=subprocess.check_output(cmd)
        if "sha256:"+hashlib.sha256(raw).hexdigest()!=d["digest"]:
            raise ValueError("wrong OCI manifest digest")
        layer,=json.loads(raw)["layers"]
        archive=stage/(role+".tgz")
        subprocess.run(["oras","blob","fetch","--plain-http",ref+"@"+layer["digest"],"-o",archive],check=True)
        if archive.stat().st_size!=layer["size"] or "sha256:"+hashlib.sha256(archive.read_bytes()).hexdigest()!=layer["digest"]:
            raise ValueError("wrong archive digest")
        dest=stage/role
        dest.mkdir(mode=0o700)
        with tarfile.open(archive,"r:gz") as tf:
            size=0
            for member in tf:
                name=Path(member.name)
                size+=member.size
                if not member.isfile() or name.is_absolute() or ".." in name.parts or size>150*1024*1024 or name.suffix in (".sh",".gotmpl"):
                    raise ValueError("unsupported bundle member "+member.name)
                path=dest/name
                path.parent.mkdir(parents=True,exist_ok=True)
                with path.open("xb") as out:
                    shutil.copyfileobj(tf.extractfile(member),out)
        # The signed producer emits a static state graph with local chart paths.
        for ref in read(dest/"helmfile.yaml")["helmfiles"]:
            if not re.fullmatch(r"level-[0-9]+\.yaml",ref["path"]):
                raise ValueError("invalid helmfile child")
            state=read(dest/ref["path"])
            if set(state)-{"releases","helmDefaults"}:
                raise ValueError("unexpected helmfile state")
            for rel in state["releases"]:
                if set(rel)-{"name","namespace","chart","values","createNamespace","needs"}:
                    raise ValueError("unexpected helmfile release directive")
                for filename in [rel["chart"],*rel["values"]]:
                    if not filename.startswith("./") or ".." in Path(filename).parts or not (dest/filename).exists():
                        raise ValueError("release references unavailable chart or values")
        print("Verified",role,subject,file=sys.stderr)

def install(stage,role,kube,spec,domain):
    kube=str(Path(kube).resolve(strict=True))
    dest=stage/role
    spec=read(spec)
    if not os.environ.get("NVKECTL_DATABASE_PASSWORD"):
        raise ValueError("NVKECTL_DATABASE_PASSWORD missing")
    db=os.environ["NVKECTL_DATABASE_PASSWORD"]
    def apply(obj):
        subprocess.run(["kubectl","--kubeconfig",kube,"apply","--server-side","--field-manager=nvke-manifest-poc","-f","-"],input=json.dumps(obj).encode(),check=True,stdout=subprocess.DEVNULL)
    def secret(ns,name,fields):
        obj={"apiVersion":"v1","kind":"Secret","metadata":{"name":name,"namespace":ns},"type":"Opaque",
             "data":{k:base64.b64encode(v.encode()).decode() for k,v in fields.items()}}
        apply(obj)
    for ns in ("postgres","temporal","spire-server","nvke-controller","nvke-system"):
        apply({"apiVersion":"v1","kind":"Namespace","metadata":{"name":ns}})
    secret("postgres","postgres-postgresql",{"username":"postgres","password":db})
    secret("temporal","nvke-database",{"postgres-password":db})
    secret("nvke-controller","nvke-database",{"database-connection-string":"postgresql://postgres:"+quote(db,safe="")+"@postgres-postgresql.postgres.svc.cluster.local:5432/nvke-controller?sslmode=disable"})
    cert=Path(os.environ["NVKECTL_SPIRE_CA_CERT_FILE"]).read_text()
    secret("spire-server","spiffe-upstream-ca",{"tls.crt":cert,"tls.key":Path(os.environ["NVKECTL_SPIRE_CA_KEY_FILE"]).read_text(),"bundle.crt":cert})
    if role=="site":
        # CAPNICo owns the Namespace resource in the signed chart.
        apply({"apiVersion":"v1","kind":"Namespace","metadata":{"name":"capnico-system","labels":{"app.kubernetes.io/managed-by":"Helm"},"annotations":{"meta.helm.sh/release-name":"capnico","meta.helm.sh/release-namespace":"kube-system"}}})
        secret("capnico-system","nico-credentials",{"endpoint":"http://172.26.0.1:18080","orgID":"novxwn552ssc","apiName":"forge","token":os.environ["NVKECTL_NICO_TOKEN"]})
        secret("nvke-controller","dgxc-tenant-credentials",{"user":os.environ["NVKECTL_NODE_USER"],"password":os.environ["NVKECTL_NODE_PASSWORD"]})
    # Work on private copies; staged signed bytes remain available for diagnosis.
    working=stage/(role+"-work")
    shutil.copytree(dest,working)
    for lp in working.glob("level-*.yaml"):
        state=read(lp)
        for rel in state["releases"]:
            name=rel["name"]
            if name in ("cert-manager","capi-core","capi-bootstrap","capi-control-plane","capnico","provisioned-provider","lab-storage"):
                rel["namespace"]="kube-system"
            if name=="spire":
                path=working/rel["values"][-1]
                v=read(path)
                v["global"]["spire"].update(clusterName=spec["clusterName"],trustDomain=domain)
                server=v["spire-server"]
                server["adminIDs"]=["spiffe://"+domain+"/nvke-service/nvke-controller"]
                tpm={"enabled":True,"checksum":"b69d0153c8241383f24da138bc85429a620d9f962a2f10abb314aa0e39046d16"}
                if role=="seed":
                    tpm["hashes"]=[n["tpmEkThumbprint"] for n in spec["cluster"]["nodes"]]
                else:
                    server["extraVolumes"]=[{"name":"tpm-pubhashes","configMap":{"name":"tpm-pubhashes","optional":True}}]
                    server["extraVolumeMounts"]=[{"name":"tpm-pubhashes","mountPath":"/run/spire/data/tpm-direct/hashes","readOnly":True}]
                server["nodeAttestor"]={"tpmDirect":tpm}
                server["upstreamAuthority"]={"disk":{"enabled":True,"secret":{"create":False,"name":"spiffe-upstream-ca"}}}
                path.write_text(yaml.safe_dump(v))
            if name=="nvke-controller":
                path=working/rel["values"][-1]
                v=read(path)
                v["spiffe"]["trustDomain"]=domain
                path.write_text(yaml.safe_dump(v))
        lp.write_text(yaml.safe_dump(state,sort_keys=False))
    child_env={k:v for k,v in os.environ.items() if k in ("PATH","HOME","SSL_CERT_FILE","TMPDIR","LANG")}
    subprocess.run(["helmfile","--kubeconfig",kube,"--file","helmfile.yaml","sync"],cwd=working,env=child_env,check=True)

mode, stage, *args=sys.argv[1:]
try:
    {"verify":verify,"install":install}[mode](Path(stage),*args)
except (OSError,ValueError,KeyError,subprocess.CalledProcessError) as err:
    sys.exit(str(err))

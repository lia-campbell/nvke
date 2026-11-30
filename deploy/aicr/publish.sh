#!/usr/bin/env bash
# Publish both OCI subjects in the guest. The signing key stays in this lab.
set -euo pipefail
out=${1:?path to package.py output}
destination=${2:?directory for published install manifest}
mkdir -p "$destination"
export COSIGN_PASSWORD=""
cd "$out"
for role in seed site; do
  ref=172.26.0.1:5123/nvke/install-$role
  oras push --plain-http "$ref:lab" --artifact-type application/vnd.nvke.install.v1 "$role.tar.gz:application/vnd.nvke.helmfile.v1+gzip" >&2
  subject=$(oras resolve --plain-http "$ref:lab")
  cosign sign --yes --tlog-upload=false --allow-insecure-registry --key /root/nvke-poc-signer/cosign.key "$ref@$subject" >&2
  printf '%s\n' "$subject" > "$destination/$role.digest"
done
python3 - "$destination" <<'PY'
import pathlib, sys, yaml
out=pathlib.Path(sys.argv[1])
m=yaml.safe_load(pathlib.Path("install-manifest.yaml").read_bytes())
for role in ("seed","site"):
    m[role+"Bundle"].update(location="oci://172.26.0.1:5123/nvke/install-"+role, digest=(out/(role+".digest")).read_text().strip())
(out/"install-manifest.yaml").write_text(yaml.safe_dump(m,sort_keys=False))
PY

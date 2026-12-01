#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

# Publish complete OCI subjects and emit descriptors only after both signatures succeed.
set -euo pipefail
out=$(cd "${1:?bundle directory}" && pwd)
dest=${2:?manifest output directory}
registry=${NVKE_INSTALL_REGISTRY:?destination registry/repository prefix}
key=${COSIGN_KEY:?signing key path or KMS URI}
mkdir -p "$dest"
dest=$(cd "$dest" && pwd)
stage=$(mktemp -d "$dest/.publish.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
transport=()
signing=(--yes --key "$key")
if [[ ${NVKE_INSTALL_PLAIN_HTTP:-0} == 1 ]]; then
  transport+=(--plain-http)
  signing+=(--allow-insecure-registry)
fi
if [[ ${NVKE_INSTALL_OFFLINE_KEY:-0} == 1 ]]; then signing+=(--tlog-upload=false); fi
# Keep the validated bytes stable until ORAS has uploaded both layers.
cp "$out/seed.tar.gz" "$out/site.tar.gz" "$out/install-manifest.yaml" "$stage/"
cd "$stage"
python3 - <<'PYCHECK'
import hashlib, pathlib, yaml
manifest = yaml.safe_load(pathlib.Path("install-manifest.yaml").read_bytes())
for role, field in (("seed", "seed"), ("site", "managementPlane")):
    bundle = manifest[field]
    archive = pathlib.Path(role + ".tar.gz")
    if (bundle["location"] != "file:./" + archive.name
            or bundle["digest"] != "sha256:" + hashlib.sha256(archive.read_bytes()).hexdigest()):
        raise ValueError(f"{role} archive does not match its input descriptor")
PYCHECK
for role in seed site; do
  repository="$registry/install-$role"
  oras push "${transport[@]}" --format json "$repository:${NVKE_INSTALL_TAG:?publication tag}" \
    --artifact-type application/vnd.nvke.install.v1 "$role.tar.gz:application/vnd.nvke.helmfile.v1+gzip" > "$stage/$role.json"
  digest=$(jq -er '.digest | select(test("^sha256:[0-9a-f]{64}$"))' "$stage/$role.json")
  cosign sign "${signing[@]}" "$repository@$digest"
done
python3 - "$stage" "$registry" <<'PY'
import copy, json, pathlib, sys, yaml
stage = pathlib.Path(sys.argv[1])
manifest = yaml.safe_load(pathlib.Path("install-manifest.yaml").read_bytes())
for role, field in (("seed", "seed"), ("site", "managementPlane")):
    digest = json.loads((stage / (role + ".json")).read_bytes())["digest"]
    bundle = manifest[field]
    bundle.update(location=f"oci://{sys.argv[2]}/install-{role}", digest=digest)
    # Older inputs can share settings through YAML aliases. Publish each binding in full.
    if "installTimeSettings" in bundle:
        bundle["installTimeSettings"] = [copy.deepcopy(binding) for binding in bundle["installTimeSettings"]]
(stage / "install-manifest.yaml").write_text(yaml.safe_dump(manifest, sort_keys=False))
del manifest["managementPlane"]
(stage / "seed-only.yaml").write_text(yaml.safe_dump(manifest, sort_keys=False))
PY
for variant in install-manifest seed-only; do
  repository="$registry/$variant"
  oras push "${transport[@]}" --format json "$repository:$NVKE_INSTALL_TAG" \
    --artifact-type application/vnd.nvke.install.manifest.v1 \
    "$variant.yaml:application/vnd.nvke.install.manifest.v1+yaml" > "$variant.json"
  digest=$(jq -er '.digest | select(test("^sha256:[0-9a-f]{64}$"))' "$variant.json")
  cosign sign "${signing[@]}" "$repository@$digest"
  printf 'oci://%s@%s\n' "$repository" "$digest" > "$variant.ref"
done
mv "$stage/install-manifest.ref" "$stage/seed-only.ref" "$dest/"
mv "$stage/seed-only.yaml" "$dest/seed-only.yaml"
mv "$stage/install-manifest.yaml" "$dest/install-manifest.yaml"

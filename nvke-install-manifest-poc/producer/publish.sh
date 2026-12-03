#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

# Publish complete OCI subjects and emit descriptors only after both signatures succeed.
set -euo pipefail
producer=$(cd "$(dirname "$0")" && pwd)
out=$(cd "${1:?bundle directory}" && pwd)
dest=${2:?manifest output directory}
full_spec=${3:+$(realpath "$3")}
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
PYTHONPATH="$producer" python3 - "$stage" "$registry" "$full_spec" <<'PYEXPORT'
from pathlib import Path
import sys
from export_preview import publish
publish(Path(sys.argv[1]), sys.argv[2], Path(sys.argv[3]) if sys.argv[3] else None)
PYEXPORT
for variant in install-manifest seed-only; do
  blob_signing=(--yes --key "$key" --new-bundle-format)
  if [[ ${NVKE_INSTALL_OFFLINE_KEY:-0} == 1 ]]; then blob_signing+=(--tlog-upload=false); fi
  cosign sign-blob "${blob_signing[@]}" --bundle "$variant.sigstore.json" "$variant.yaml"
  if [[ ${NVKE_INSTALL_PUBLISH_MANIFEST_OCI:-0} == 1 ]]; then
    repository="$registry/$variant"
    oras push "${transport[@]}" --format json "$repository:$NVKE_INSTALL_TAG" \
      --artifact-type application/vnd.nvke.install.manifest.v1 \
      "$variant.yaml:application/vnd.nvke.install.manifest.v1+yaml" > "$variant.json"
    digest=$(jq -er '.digest | select(test("^sha256:[0-9a-f]{64}$"))' "$variant.json")
    cosign sign "${signing[@]}" "$repository@$digest"
    printf 'oci://%s@%s\n' "$repository" "$digest" > "$variant.ref"
  else
    digest=$(sha256sum "$variant.yaml" | cut -d' ' -f1)
    printf 'file:./%s.yaml@sha256:%s\n' "$variant" "$digest" > "$variant.ref"
  fi
done
mv "$stage"/{install-manifest,seed-only}.{yaml,ref,sigstore.json} "$stage/release-outputs.json" "$dest/"

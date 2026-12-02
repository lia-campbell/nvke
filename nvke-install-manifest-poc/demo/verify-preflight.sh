#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail
dir=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
export SITE_FILE="$scratch/site.yaml"
cp "${PUBLISHED_DIR:?}/"{install-manifest,seed-only}.yaml "$scratch/"
INSTALL_MANIFEST_REF="${SEED_ONLY_REF:?}" "$dir/generate-site.sh" > "$SITE_FILE"
"$dir/bootstrap-colima.sh" --dry-run > "$scratch/seed.log" 2>&1
"$dir/generate-site.sh" > "$SITE_FILE"
expect_failure() {
  local reason=$1
  shift
  if "$dir/bootstrap-colima.sh" --dry-run "$@" > "$scratch/failure.log" 2>&1; then
    echo "Unexpected bootstrap success ($reason)" >&2
    exit 1
  fi
  grep -Fq "$reason" "$scratch/failure.log"
  grep -q 'phase=preflight outcome=failed' "$scratch/failure.log"
  if grep -q 'phase=bootstrap_cluster' "$scratch/failure.log"; then exit 1; fi
}
"$dir/bootstrap-colima.sh" --dry-run > "$scratch/default.log" 2>&1
COSIGN_PASSWORD='' cosign generate-key-pair --output-key-prefix "$scratch/untrusted" > "$scratch/signer.log" 2>&1
if [[ ${INSTALL_MANIFEST_REF:?} == file:* ]]; then
  BUNDLE_KEY="$scratch/untrusted.pub" expect_failure 'verify seed signature'
else
  BUNDLE_KEY="$scratch/untrusted.pub" expect_failure 'verify install manifest signature'
fi
# Exercise site overrides and the local-manifest entry point.
python3 - "${PUBLISHED_DIR:?}" "$scratch" <<'PY'
import copy, pathlib, sys, yaml
published, scratch = map(pathlib.Path, sys.argv[1:])
site = yaml.safe_load((scratch / "site.yaml").read_bytes())
legacy = dict(clusterName=site["metadata"]["name"], **site["spec"])
del legacy["install"]
(scratch / "legacy.yaml").write_text(yaml.safe_dump(legacy))
setting, = [entry for entry in site["spec"]["install"]["settings"] if entry["name"] == "controllerCPURequest"]
assert setting["value"] == "250m", "generation must copy the demo default to the site"
setting["value"] = "500m"
(scratch / "override.yaml").write_text(yaml.safe_dump(site))
setting["value"] = None
(scratch / "null.yaml").write_text(yaml.safe_dump(site))
site["spec"]["install"]["settings"].remove(setting)
(scratch / "inherit.yaml").write_text(yaml.safe_dump(site))

manifest = yaml.safe_load((published / "install-manifest.yaml").read_bytes())
open_inputs = copy.deepcopy(manifest)
for b in open_inputs["managementPlane"]["installTimeSettings"]:
    if b.get("name") == "controllerCPURequest":
        del b["default"]
(scratch / "open.yaml").write_text(yaml.safe_dump(open_inputs))
for case in ("bad-site-path", "bad-site-subject"):
    fixture = copy.deepcopy(manifest)
    target = fixture["managementPlane"]
    if case == "bad-site-path":
        target["components"]["capnico"]["chart"] = "./charts/wrong.tgz"
    else:
        target["digest"] = "sha256:" + "0" * 64
    (scratch / case).write_text(yaml.safe_dump(fixture))
PY
for mode in override inherit; do
  SITE_FILE="$scratch/$mode.yaml" "$dir/bootstrap-colima.sh" --dry-run > "$scratch/$mode.log" 2>&1
done
SITE_FILE="$scratch/null.yaml" expect_failure 'controllerCPURequest" requires a value'
expect_failure 'choose one install source' --install-manifest "$scratch/bad-site-path"
SITE_FILE="$scratch/legacy.yaml" "$dir/bootstrap-colima.sh" --dry-run --install-manifest "$PUBLISHED_DIR/install-manifest.yaml" > "$scratch/local.log" 2>&1
SITE_FILE="$scratch/legacy.yaml" expect_failure 'controllerCPURequest" requires a value' --install-manifest "$scratch/open.yaml"
SITE_FILE="$scratch/legacy.yaml" expect_failure 'mismatched component site/capnico' --install-manifest "$scratch/bad-site-path"
SITE_FILE="$scratch/legacy.yaml" expect_failure 'site preflight' --install-manifest "$scratch/bad-site-subject"
echo "Signed full, seed-only and local defaulted manifests passed. Open literals, untrusted signatures, conflicting sources and corrupt descriptors failed before kind."

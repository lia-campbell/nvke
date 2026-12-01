#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail
dir=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
export SITE_FILE="$scratch/site.yaml"
INSTALL_MANIFEST_REF="${SEED_ONLY_REF:?}" "$dir/generate-site.sh" > "$SITE_FILE"
"$dir/bootstrap-colima.sh" --dry-run > "$scratch/seed.log" 2>&1
"$dir/generate-site.sh" > "$SITE_FILE"
expect_failure() {
  local reason=$1
  shift
  if "$dir/bootstrap-colima.sh" "$@" > "$scratch/failure.log" 2>&1; then
    echo "Unexpected bootstrap success ($reason)" >&2
    exit 1
  fi
  grep -Fq "$reason" "$scratch/failure.log"
  grep -q 'phase=preflight outcome=failed' "$scratch/failure.log"
  if grep -q 'phase=bootstrap_cluster' "$scratch/failure.log"; then exit 1; fi
}
expect_failure 'controllerCPURequest" requires a value'
COSIGN_PASSWORD='' cosign generate-key-pair --output-key-prefix "$scratch/untrusted" > "$scratch/signer.log" 2>&1
BUNDLE_KEY="$scratch/untrusted.pub" expect_failure 'verify install manifest signature'
# Exercise corrupt descriptors through the compatible local-manifest entry point.
python3 - "${PUBLISHED_DIR:?}" "$scratch" <<'PY'
import copy, pathlib, sys, yaml
published, scratch = map(pathlib.Path, sys.argv[1:])
site = yaml.safe_load((scratch / "site.yaml").read_bytes())
legacy = dict(clusterName=site["metadata"]["name"], **site["spec"])
del legacy["install"]
(scratch / "legacy.yaml").write_text(yaml.safe_dump(legacy))
manifest = yaml.safe_load((published / "install-manifest.yaml").read_bytes())
for b in manifest["managementPlane"]["installTimeSettings"]:
    if b.get("name") == "controllerCPURequest":
        b["value"] = "250m"
(scratch / "completed.yaml").write_text(yaml.safe_dump(manifest))
for case in ("bad-site-chart", "bad-site-subject"):
    fixture = copy.deepcopy(manifest)
    target = fixture["managementPlane"]
    if case == "bad-site-chart":
        target = target["components"]["capnico"]
    target["digest"] = "sha256:" + "0" * 64
    (scratch / case).write_text(yaml.safe_dump(fixture))
PY
expect_failure 'choose one install source' --install-manifest "$scratch/bad-site-chart"
SITE_FILE="$scratch/legacy.yaml" "$dir/bootstrap-colima.sh" --dry-run --install-manifest "$scratch/completed.yaml" > "$scratch/local.log" 2>&1
SITE_FILE="$scratch/legacy.yaml" expect_failure 'chart digest mismatch for site/capnico' --install-manifest "$scratch/bad-site-chart"
SITE_FILE="$scratch/legacy.yaml" expect_failure 'site preflight' --install-manifest "$scratch/bad-site-subject"
echo "Signed seed-only and completed local manifests passed. Open literals, untrusted signatures, conflicting sources and corrupt descriptors failed before kind."

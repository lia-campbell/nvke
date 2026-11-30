#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/bootstrap-colima.sh
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
python3 - "${INSTALL_MANIFEST:?}" "$scratch" <<'PYFIXTURE'
import copy, pathlib, sys, yaml
manifest = yaml.safe_load(pathlib.Path(sys.argv[1]).read_bytes())
dest = pathlib.Path(sys.argv[2])
for case in ("seed-only", "bad-site-chart", "bad-site-subject"):
    fixture = copy.deepcopy(manifest)
    if case == "seed-only":
        del fixture["managementPlane"]
    elif case == "bad-site-chart":
        fixture["managementPlane"]["components"]["capnico"]["digest"] = "sha256:" + "0" * 64
    else:
        fixture["managementPlane"]["digest"] = "sha256:" + "0" * 64
    (dest / case).write_text(yaml.safe_dump(fixture))
PYFIXTURE
INSTALL_MANIFEST="$scratch/seed-only" bash "$script" --dry-run >"$scratch/seed-log" 2>&1
for fixture in bad-site-chart bad-site-subject; do
  if INSTALL_MANIFEST="$scratch/$fixture" bash "$script" >"$scratch/$fixture-log" 2>&1; then
    echo "Unexpected success for $fixture" >&2
    exit 1
  fi
  grep -q 'phase=preflight outcome=failed' "$scratch/$fixture-log"
  if grep -q 'phase=bootstrap_cluster' "$scratch/$fixture-log"; then exit 1; fi
done
grep -q 'chart digest mismatch for site/capnico' "$scratch/bad-site-chart-log"
echo "Seed-only dry run passed. Both invalid site descriptors failed before kind."

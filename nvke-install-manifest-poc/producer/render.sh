#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail
out=$(mkdir -p "${1:?usage: render.sh OUTPUT_DIRECTORY}" && cd "$1" && pwd)
cd "$(dirname "$0")"
inventory=${INVENTORY:-$PWD/../demo/testdata/inventory.local.yaml}
seed=seed
case "${SEED_PROVIDER:-provisioned}" in
  provisioned) ;;
  nico) seed=seed-nico ;;
  *) echo "SEED_PROVIDER must be provisioned or nico" >&2; exit 1 ;;
esac
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
config=$stage/config.yaml
catalog=$stage/catalog
options=()
if [[ ${NVKE_INSTALL_LAB_STORAGE:-0} == 1 ]]; then options+=(--lab-storage); fi
python3 prepare-catalog.py "$catalog" "${options[@]}"
python3 - "$inventory" "$config" <<'PYCONFIG'
from pathlib import Path
import sys, yaml
config = yaml.safe_load(Path("config/seed.yaml").read_bytes())
config["spec"]["recipe"]["artifacts"]["inventory"] = str(Path(sys.argv[1]).resolve(strict=True))
Path(sys.argv[2]).write_text(yaml.safe_dump(config))
PYCONFIG
for role in seed site; do
  recipe=$role
  if [[ $role == seed ]]; then recipe=$seed; fi
  "${AICR:-aicr}" bundle --external-only --data "$catalog" --config "$config" \
    --recipe "$catalog/overlays/$recipe.yaml" --deployer helmfile --output "$out/$role" "${@:2}"
done

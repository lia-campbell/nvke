#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
aicr=${AICR:-aicr}
out=${1:?usage: render.sh OUTPUT_DIRECTORY}
mkdir -p "$out"
config=$(mktemp)
trap 'rm -f "$config"' EXIT
sed "s|inventory: inventory.yaml|inventory: $PWD/testdata/inventory.local.yaml|" config/seed.yaml >"$config"
for role in seed site; do
  "$aicr" bundle --external-only --data catalog --config "$config" \
    --recipe "catalog/overlays/$role.yaml" --deployer helmfile --output "$out/$role" "${@:2}"
done

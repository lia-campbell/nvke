#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

# Assemble the catalog inputs. clusterctl generates YAML locally; Helmfile owns installation.
set -euo pipefail
producer=$(cd "$(dirname "$0")" && pwd)
cd "$producer/../.."
components="$producer/catalog/components"
capi=$("${MAKE:-make}" -s print-CAPI_VERSION)
cert_manager=$("${MAKE:-make}" -s print-CERT_MANAGER_VERSION)
fetch() {
  mkdir -p "$components/$1"
  curl -fsSL --retry 3 "$2" -o "$components/$1/resources.yaml.tmp"
  mv "$components/$1/resources.yaml.tmp" "$components/$1/resources.yaml"
}
fetch cert-manager "https://github.com/cert-manager/cert-manager/releases/download/$cert_manager/cert-manager.yaml"
for entry in capi-core:core:cluster-api capi-bootstrap:bootstrap:kubeadm capi-control-plane:control-plane:kubeadm; do
  IFS=: read -r name option provider <<<"$entry"
  mkdir -p "$components/$name"
  clusterctl generate provider "--$option" "$provider:$capi" > "$components/$name/resources.yaml.tmp"
  mv "$components/$name/resources.yaml.tmp" "$components/$name/resources.yaml"
done
mkdir -p "$components"/{provisioned-provider,capnico}
cp cli/internal/bootstrap/controllerdeploy/manifests/provisioned-provider.yaml "$components/provisioned-provider/resources.yaml"
cp deploy/nico/capnico/capnico.yaml "$components/capnico/resources.yaml"
python3 "$producer/split-resources.py"

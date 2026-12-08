#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail
source /root/nvke-local-site/env.sh
inventory="$PWD/hosts.csv"
if [[ -n ${SITE_FILE:-} ]]; then cd "$(dirname "$SITE_FILE")"; fi
nvkectl=${NVKECTL:-nvkectl}
node_version=$(nerdctl exec nvkectl-e2e-node1 kubelet --version | awk '{sub(/^v/, "", $2); print $2}')
vip=()
if ((NVKECTL_E2E_NODES > 1)); then vip=(--set cluster.controlPlaneVIP=172.26.1.1); fi
exec "$nvkectl" generate sitespec local-site --nodes "$inventory" "${vip[@]}" --set "cluster.k8sVersion=$node_version" \
  --set cluster.podCidr=10.244.0.0/16 --set cluster.kubeletConfig.systemReservedMemory=512Mi --set spire.upstreamCA=true \
  --install-manifest "${INSTALL_MANIFEST_REF:?set INSTALL_MANIFEST_REF to the pinned export reference}" \
  --bundle-key "${BUNDLE_KEY:?}" --bundle-plain-http 172.26.0.1:5123 --bundle-offline-key

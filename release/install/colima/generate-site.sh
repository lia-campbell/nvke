#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail
source /root/nvke-local-site/env.sh
nvkectl=${NVKECTL:-nvkectl}
node_version=$(nerdctl exec nvkectl-e2e-node1 kubelet --version | awk '{sub(/^v/, "", $2); print $2}')
exec "$nvkectl" generate sitespec local-site --nodes hosts.csv --set "cluster.k8sVersion=$node_version" \
  --set cluster.podCidr=10.244.0.0/16 --set cluster.kubeletConfig.systemReservedMemory=512Mi --set spire.upstreamCA=true \
  --install-manifest "${INSTALL_MANIFEST_REF:?set INSTALL_MANIFEST_REF to the published OCI reference}" \
  --bundle-key "${BUNDLE_KEY:?}" --bundle-plain-http 172.26.0.1:5123 --bundle-offline-key

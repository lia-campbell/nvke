#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

set -euo pipefail
source /root/nvke-local-site/env.sh
nvkectl=${NVKECTL:-nvkectl}
export NVKECTL_NICO_ALLOW_INSECURE_ENDPOINT=1 NVKECTL_NICO_ENDPOINT=http://172.26.0.1:18080 NVKECTL_NICO_ORG_ID=novxwn552ssc
node_version=$(nerdctl exec nvkectl-e2e-node1 kubelet --version | awk '{sub(/^v/, "", $2); print $2}')
"$nvkectl" generate sitespec local-site --nodes hosts.csv --set "cluster.k8sVersion=$node_version" --set cluster.podCidr=10.244.0.0/16 --set cluster.kubeletConfig.systemReservedMemory=512Mi --set spire.upstreamCA=true > sitespec.yaml
exec "$nvkectl" bootstrap site -f sitespec.yaml --install-manifest "${INSTALL_MANIFEST:?set INSTALL_MANIFEST to the published release manifest}" --bundle-key "${BUNDLE_KEY:?set BUNDLE_KEY to the trusted public key}" --bundle-plain-http 172.26.0.1:5123 --bundle-offline-key --timeout 25m "$@"

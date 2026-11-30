#!/usr/bin/env bash
set -euo pipefail
source /root/nvke-local-site/env.sh
nvkectl=/usr/local/bin/nvke-poc-cli
"$nvkectl" generate sitespec local-site --nodes hosts.csv --set cluster.k8sVersion=1.34.8 --set cluster.podCidr=10.244.0.0/16 --set cluster.kubeletConfig.systemReservedMemory=512Mi --set spire.upstreamCA=true > sitespec.yaml
exec "$nvkectl" bootstrap site -f sitespec.yaml --install-manifest /root/nvke-poc-release/install-manifest.yaml --bundle-key /root/nvke-poc-signer/cosign.pub --timeout 25m "$@"

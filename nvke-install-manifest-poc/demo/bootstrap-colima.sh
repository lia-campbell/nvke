#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail
source /root/nvke-local-site/env.sh
nvkectl=${NVKECTL:-nvkectl}
export NVKECTL_NICO_ALLOW_INSECURE_ENDPOINT=1 NVKECTL_NICO_ENDPOINT=http://172.26.0.1:18080 NVKECTL_NICO_ORG_ID=novxwn552ssc
exec "$nvkectl" bootstrap site -f "${SITE_FILE:-/root/nvke-local-site/site.yaml}" --bundle-key "${BUNDLE_KEY:?}" \
  --bundle-plain-http 172.26.0.1:5123 --bundle-offline-key --timeout 25m "$@"

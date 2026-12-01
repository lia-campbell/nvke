#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

# The late-start experiment: require a working production stack while the simulator is absent.
set -euo pipefail
source /root/nvke-local-site/operator.env
repo=${NVKE_REPO}
site=/root/nvke-local-site/local-site.kubeconfig
test -s "$site"
kubectl --kubeconfig "$site" wait --for=condition=Ready node --all --timeout=2m
kubectl --kubeconfig "$site" get nodes -l node-role.kubernetes.io/control-plane -o json |
  jq -e '(.items | length) == 3' >/dev/null || { echo 'Expected three Ready site control-plane nodes' >&2; exit 1; }
kubectl --kubeconfig "$site" -n nvke-controller rollout status deploy/nvke-controller --timeout=2m
kubectl --kubeconfig "$site" -n capnico-system rollout status deploy/controller-manager --timeout=2m
for entry in cert-manager/cert-manager capi-system/capi-controller-manager; do
  kubectl --kubeconfig "$site" -n "${entry%/*}" rollout status "deploy/${entry#*/}" --timeout=2m
done
kubectl --kubeconfig "$site" apply -f nvke-api-clients.yaml
# Keep the operator's bridge source address for the lab API NetworkPolicy.
kubectl --kubeconfig "$site" -n nvke-controller patch svc nvke-controller-external --type=merge -p '{"spec":{"externalTrafficPolicy":"Local"}}'
# With externalTrafficPolicy=Local the NodePort serves requests only on
# nodes with a Ready controller endpoint.
node=$(kubectl --kubeconfig "$site" -n nvke-controller get endpointslices \
  -l kubernetes.io/service-name=nvke-controller-external -o json | \
  jq -er 'first(.items[].endpoints[] | select(.conditions.ready == true) | .nodeName)')
ip=$(kubectl --kubeconfig "$site" get node "$node" -o json | jq -er 'first(.status.addresses[] | select(.type=="InternalIP") | .address)')
port=$(kubectl --kubeconfig "$site" -n nvke-controller get svc nvke-controller-external -o jsonpath='{.spec.ports[0].nodePort}')
url="http://$ip:$port"
curl -fsS --retry 5 --retry-all-errors --max-time 5 "$url/readyz"
if [[ ! -s .simulator-offline ]]; then
  if curl -fsS --max-time 2 "$NVKECTL_NICO_ENDPOINT/healthz" >/dev/null 2>&1; then
    echo 'Expected NICo Simulator to be offline on the first run' >&2
    exit 1
  fi
  date -u '+site healthy; simulator offline at %FT%TZ' > .simulator-offline
fi
cat .simulator-offline
bash "$repo/hack/local-site.sh" start-simulator
date -u '+simulator started at %FT%TZ'
printf '%s\n' "$url" > controller.url
# Keep the generated tenant release records aligned with the simulated image.
python3 - "$K8S_VERSION" <<'PYINPUT'
from pathlib import Path
import sys
import yaml

for path in (Path("releases/clusterrelease.yaml"), Path("releases/nodepoolrelease.yaml"), Path("tenant.yaml")):
    data = yaml.safe_load(path.read_bytes())
    if path.name == "tenant.yaml":
        data["controlPlaneKubernetesVersion"] = sys.argv[1]
    else:
        data["metadata"]["annotations"]["internal.nvke.nvidia.com/machine-init-kubernetes-version"] = sys.argv[1]
    path.write_text(yaml.safe_dump(data, sort_keys=False))
PYINPUT
printf 'Controller endpoint saved to %s/controller.url\n' "$PWD"

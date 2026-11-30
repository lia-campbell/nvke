#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

# The late-start experiment: require a working production stack while the simulator is absent.
set -euo pipefail
source /root/nvke-local-site/env.sh
repo=${NVKE_REPO}
cli=${NVKECTL:-nvkectl}
site=/root/nvke-local-site/local-site.kubeconfig
test -s "$site"
kubectl --kubeconfig "$site" get nodes
kubectl --kubeconfig "$site" -n nvke-controller rollout status deploy/nvke-controller --timeout=2m
kubectl --kubeconfig "$site" -n capnico-system rollout status deploy/controller-manager --timeout=2m
for entry in cert-manager/cert-manager capi-system/capi-controller-manager; do
  kubectl --kubeconfig "$site" -n "${entry%/*}" rollout status "deploy/${entry#*/}" --timeout=2m
done
kubectl --kubeconfig "$site" apply -f nvke-api-clients.yaml
# Keep the operator's bridge source address for the lab API NetworkPolicy.
kubectl --kubeconfig "$site" -n nvke-controller patch svc nvke-controller-external --type=merge -p '{"spec":{"externalTrafficPolicy":"Local"}}'
curl -fsS --retry 3 --retry-all-errors --max-time 5 http://172.26.0.10:30080/readyz
if curl -fsS --max-time 2 http://172.26.0.1:18080/healthz >/dev/null 2>&1; then
  echo "late-start evidence requires an offline simulator before this step" >&2
  exit 1
fi
date -u '+site healthy; simulator offline at %FT%TZ'
bash "$repo/hack/local-site.sh" start-simulator
date -u '+simulator started at %FT%TZ'
"$cli" config set-site --name local-site --url http://172.26.0.10:30080 --kubeconfig "$site"
# Match the published lab release records to the actual simulated node image.
node_version=$(nerdctl exec nvkectl-e2e-node1 kubelet --version | awk '{sub(/^v/,"",$2);print $2}')
inputs=$(mktemp -d)
python3 - "$inputs" "$node_version" <<'PYINPUT'
import pathlib,sys,yaml
out=pathlib.Path(sys.argv[1])
for kind in ("machineimage","clusterrelease","nodepoolrelease"):
    value=yaml.safe_load((pathlib.Path("releases")/(kind+".yaml")).read_bytes())
    if kind != "machineimage":
        value["metadata"]["annotations"]["internal.nvke.nvidia.com/machine-init-kubernetes-version"]=sys.argv[2]
    (out/(kind+".yaml")).write_text(yaml.safe_dump(value))
tenant=yaml.safe_load(pathlib.Path("tenant.yaml").read_bytes())
tenant["controlPlaneKubernetesVersion"]=sys.argv[2]
(out/"tenant.yaml").write_text(yaml.safe_dump(tenant))
PYINPUT
for kind in machineimage clusterrelease nodepoolrelease; do
  "$cli" --site local-site create "$kind" -f "$inputs/$kind.yaml"
done
"$cli" --site local-site create cluster -f "$inputs/tenant.yaml"
for i in $(seq 1 90); do
  "$cli" --site local-site get clusters
  if "$cli" --site local-site get kubeconfig tenant-1 --output-file tenant-1.kubeconfig 2>/dev/null; then
    if [[ $(kubectl --kubeconfig tenant-1.kubeconfig get nodes -o name | wc -l) -ge 2 ]] &&
      kubectl --kubeconfig tenant-1.kubeconfig wait --for=condition=Ready node --all --timeout=5s; then
      kubectl --kubeconfig tenant-1.kubeconfig get nodes -o json | jq -e '(.items | length) == 2 and ([.items[] | select(.metadata.labels | has("node-role.kubernetes.io/control-plane"))] | length) == 1' >/dev/null
      kubectl --kubeconfig "$site" get nicomachines -A
      kubectl --kubeconfig tenant-1.kubeconfig get nodes -o wide
      exit 0
    fi
  fi
  sleep 10
done
echo "tenant did not reach two Ready nodes" >&2
exit 1

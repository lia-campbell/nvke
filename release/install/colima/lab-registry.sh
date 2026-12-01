#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

# Run as root inside the dedicated Colima guest, before provisioning any nodes.
set -euo pipefail
export CONTAINERD_ADDRESS=/run/containerd-nerdctl/containerd.sock
addr=172.26.0.1:5123
dir="/etc/containerd/certs.d/$addr"
mkdir -p "$dir"
printf 'server = "http://%s"\n[host."http://%s"]\n  capabilities = ["pull","resolve","push"]\n' "$addr" "$addr" > "$dir/hosts.toml"
container=${NVKE_INSTALL_REGISTRY_CONTAINER:-nvke-install-registry}
# The registry listens on the future nodes' gateway. A short-lived container
# materializes the CNI bridge before the data center has supplied any nodes.
network=nvkectl-e2e-nodes
nerdctl network inspect "$network" >/dev/null 2>&1 ||
  nerdctl network create --driver bridge --subnet 172.26.0.0/24 "$network"
if ! ip -4 addr show | grep -F '172.26.0.1/24' >/dev/null; then
  nerdctl run --rm --net "$network" --ip 172.26.0.250 --entrypoint /bin/true registry:2
fi
if ! curl -fsS --max-time 2 "http://$addr/v2/" >/dev/null 2>&1; then
  if nerdctl inspect "$container" >/dev/null 2>&1; then
    nerdctl start "$container"
  else
    nerdctl run -d --name "$container" --net host -e REGISTRY_HTTP_ADDR="$addr" registry:2
  fi
  curl -fsS --retry 12 --retry-connrefused "http://$addr/v2/" >/dev/null
fi
repo=$(cd "$(dirname "$0")/../../.." && pwd)
export BUILDKIT_HOST=unix:///run/buildkit-nerdctl/buildkitd.sock
make -C "$repo/cli" images CONTROLLER_IMAGE=nvke.local/nke-controller:install-manifest
nerdctl build -t nvke.local/controller-profiles:local -f "$repo/controller/test/fixtures/Dockerfile" "$repo/controller/test/fixtures"
for pair in 'controller nvke.local/nke-controller:install-manifest' 'provider cluster-api-provider-provisioned:latest' 'profiles nvke.local/controller-profiles:local'; do
  read -r name source <<<"$pair"
  nerdctl tag "$source" "$addr/nvke/$name:lab"
  nerdctl --insecure-registry push "$addr/nvke/$name:lab"
done

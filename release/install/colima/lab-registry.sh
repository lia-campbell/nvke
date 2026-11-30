#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

# Run as root inside the dedicated Colima guest, after creating the node bridge.
set -euo pipefail
export CONTAINERD_ADDRESS=/run/containerd-nerdctl/containerd.sock
addr=172.26.0.1:5123
dir="/etc/containerd/certs.d/$addr"
mkdir -p "$dir"
printf 'server = "http://%s"\n[host."http://%s"]\n  capabilities = ["pull","resolve","push"]\n' "$addr" "$addr" > "$dir/hosts.toml"
container=${NVKE_INSTALL_REGISTRY_CONTAINER:-nvke-install-registry}
if ! nerdctl inspect "$container" >/dev/null 2>&1; then
  nerdctl run -d --name "$container" --net host -e REGISTRY_HTTP_ADDR="$addr" registry:2
fi
repo=$(cd "$(dirname "$0")/../../.." && pwd)
export BUILDKIT_HOST=unix:///run/buildkit-nerdctl/buildkitd.sock
nerdctl build -t nvke.local/nke-controller:install-manifest -f "$repo/controller/Dockerfile" "$repo"
for pair in 'controller nvke.local/nke-controller:install-manifest' 'provider cluster-api-provider-provisioned:latest' 'profiles nvke.local/controller-profiles:local'; do
  read -r name source <<<"$pair"
  nerdctl tag "$source" "$addr/nvke/$name:lab"
  nerdctl --insecure-registry push "$addr/nvke/$name:lab"
done
nerdctl exec nvkectl-e2e-node1 mkdir -p "$dir"
nerdctl cp "$dir/hosts.toml" "nvkectl-e2e-node1:$dir/hosts.toml"

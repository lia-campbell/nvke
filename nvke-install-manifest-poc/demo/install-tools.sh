#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail

if [[ $(uname -sm) != 'Linux aarch64' ]]; then
  echo "Run this inside the arm64 Colima guest." >&2
  exit 1
fi
mkdir -p "${1:?usage: install-tools.sh TOOL_DIRECTORY}"
dest=$(cd "$1" && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
cd "$scratch"

# Digests are from the versioned upstream release assets.
fetch() {
  local name=$1 url=$2 sha=$3
  printf 'Downloading %s\n' "$name"
  curl --fail --silent --show-error --location --retry 3 --connect-timeout 15 "$url" -o "$name"
  printf '%s  %s\n' "$sha" "$name" | sha256sum --check
}

github=https://github.com
fetch go.tgz https://go.dev/dl/go1.27.4.linux-arm64.tar.gz 3392582988a273a87ab5043ee1b2c9c17a2c3c00580bf9326c47a2e0aaaeac92
fetch kind "$github/kubernetes-sigs/kind/releases/download/v0.32.0/kind-linux-arm64" b92cd615e97585de8ddade28ed5cd7feb4248d717c233eea5b03c37298900f5d
fetch kubectl https://dl.k8s.io/release/v1.36.0/bin/linux/arm64/kubectl 9f9d9c44a7b5264515ac9da5991584e2395bd50662e651132337e7b4d0c56f8f
fetch clusterctl "$github/kubernetes-sigs/cluster-api/releases/download/v1.13.6/clusterctl-linux-arm64" c3fe61fd44fa63d2efcee2a93432619527909b210a84cda7ee86eea1425de8c2
fetch helm.tgz https://get.helm.sh/helm-v4.2.4-linux-arm64.tar.gz 564de2191b881e9f71b5606b25345821ea1682f06ab90499d3ab22b530176da1
fetch helmfile.tgz "$github/helmfile/helmfile/releases/download/v1.8.6/helmfile_1.8.6_linux_arm64.tar.gz" 99badd01aeff4e0478e925f2d10c3307a4e9ce0630033c4a77629bdcaf27760d
fetch oras.tgz "$github/oras-project/oras/releases/download/v1.3.3/oras_1.3.3_linux_arm64.tar.gz" ac7156f93a21e903f7ad606c792f3560f17e0cd0e36365634701b1e7cc4e4eca
fetch cosign "$github/sigstore/cosign/releases/download/v2.6.1/cosign-linux-arm64" 56a16480bdd56ec789abaa65924402f6b92c0041f06885995853c05567b76f34

mkdir -p "$dest/bin" "$dest/go1.27.4"
tar -xzf go.tgz --strip-components=1 -C "$dest/go1.27.4"
ln -sfn ../go1.27.4/bin/go "$dest/bin/go"
ln -sfn ../go1.27.4/bin/gofmt "$dest/bin/gofmt"
tar -xzf helm.tgz linux-arm64/helm
tar -xzf helmfile.tgz helmfile
tar -xzf oras.tgz oras
install -m 0755 kind kubectl clusterctl linux-arm64/helm helmfile oras cosign "$dest/bin/"

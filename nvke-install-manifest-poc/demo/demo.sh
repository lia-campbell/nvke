#!/usr/bin/env bash
# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail
dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo=$(cd "$dir/../.." && pwd)
producer="$repo/nvke-install-manifest-poc/producer"
workspace=/root/nvke-local-site
tools=/root/nvke-demo-tools
release=/root/nvke-demo-release
registry=172.26.0.1:5123

log() { printf '[colima-demo] %s\n' "$*" >&2; }
die() { log "$*"; exit 1; }

guest_shell() {
  [[ $(uname -sm) == 'Darwin arm64' ]] || die 'Run shell on an Apple Silicon Mac with Colima installed.'
  export COLIMA_PROFILE=${COLIMA_PROFILE:-nvke-install-lab}
  export COLIMA_CPUS=10 COLIMA_MEMORY_GIB=28 COLIMA_DISK_GIB=150 COLIMA_INOTIFY_MAX_USER_INSTANCES=2048
  if ! make -C "$repo/controller" host-up; then
    # Older Ubuntu base images may have a kernel whose extra modules are no
    # longer in the package index. Boot the supported kernel in this lab VM.
    colima ssh --profile "$COLIMA_PROFILE" -- test ! -c /dev/vtpmx || return 1
    colima ssh --profile "$COLIMA_PROFILE" -- sudo apt-get update
    colima ssh --profile "$COLIMA_PROFILE" -- sudo apt-get install -y --no-install-recommends linux-image-generic linux-firmware-minimal
    colima restart --profile "$COLIMA_PROFILE"
    make -C "$repo/controller" host-up
  fi
  # Work on the VM disk. The mounted Mac checkout supplies the fork revision,
  # including private commits, without sending Git credentials into the guest.
  colima ssh --profile "$COLIMA_PROFILE" -- sudo -H bash "$dir/demo.sh" enter \
    "$(git -C "$repo" branch --show-current)" "$(git -C "$repo" rev-parse HEAD)"
}

enter() {
  if [[ ! -d /root/nvke-demo ]]; then
    git -c safe.directory="$repo" clone --depth 1 --no-tags --branch "$1" "file://$repo" /root/nvke-demo
  fi
  cd /root/nvke-demo
  if [[ $(git rev-parse HEAD) != "$2" ]]; then
    git -c safe.directory="$repo" fetch "file://$repo" "$1"
    git merge --ff-only "$2"
  fi
  export PATH="$PWD/nvke-install-manifest-poc/demo:$PATH"
  export DEMO="$PWD/nvke-install-manifest-poc/demo/demo.sh"
  exec bash -i
}

guest_tools() {
  [[ $(uname -sm) == 'Linux aarch64' && $EUID == 0 ]] || die 'Run this phase in the root Bash shell opened by nvke-demo shell.'
  export PATH="$tools/bin:$PATH"
  export CONTAINERD_ADDRESS=/run/containerd-nerdctl/containerd.sock CONTAINERD_NAMESPACE=default
  export BUILDKIT_HOST=unix:///run/buildkit-nerdctl/buildkitd.sock
  local packages=(build-essential dpkg-dev git ca-certificates curl jq iptables openssl python3-yaml python3-jsonschema)
  local status pkg missing=()
  for pkg in "${packages[@]}"; do
    status=$(dpkg-query -W -f='${Status}' "$pkg" 2>/dev/null) || true
    [[ $status == 'install ok installed' ]] || missing+=("$pkg")
  done
  if ((${#missing[@]})); then apt-get update && apt-get install -y "${missing[@]}"; fi
  if ! (cd "$dir" && sha256sum -c "$tools/installed.sha256" >/dev/null 2>&1); then
    "$dir/install-tools.sh" "$tools"
    (cd "$dir" && sha256sum install-tools.sh > "$tools/installed.sha256")
  fi
  if ! nerdctl info >/dev/null 2>&1 || [[ ! -S /run/buildkit-nerdctl/buildkitd.sock ]]; then
    export NERDCTL_VERSION NERDCTL_FULL_SHA256_ARM64 NERDCTL_FULL_SHA256_AMD64
    NERDCTL_VERSION=$(make -s -C "$repo" print-NERDCTL_VERSION)
    NERDCTL_FULL_SHA256_ARM64=$(make -s -C "$repo" print-NERDCTL_FULL_SHA256_ARM64)
    NERDCTL_FULL_SHA256_AMD64=$(make -s -C "$repo" print-NERDCTL_FULL_SHA256_AMD64)
    "$repo/cli/hack/bootstrap-e2e-host.sh" install-runtime
  fi
}

publish() {
  guest_tools
  mkdir -p "$release"
  local src=${AICR_SOURCE:-$release/aicr}
  if [[ -z ${AICR_SOURCE:-} ]]; then
    if [[ -d $src/.git ]]; then
      git -C "$src" pull --ff-only origin main
    else
      git clone --depth 1 --branch main https://github.com/NVIDIA/aicr.git "$src"
    fi
  fi
  local revision
  revision=$(git -c safe.directory="$src" -C "$src" rev-parse HEAD)
  log "Building AICR $revision"
  export AICR="$tools/bin/aicr"
  (cd "$src" && go build -buildvcs=false -o "$AICR" ./cmd/aicr)
  "$dir/lab-registry.sh"
  local image
  for image in controller provider profiles; do
    oras resolve --plain-http "$registry/nvke/$image:lab" > "$release/$image.digest"
  done
  jq -n --rawfile c "$release/controller.digest" --rawfile p "$release/provider.digest" \
    --rawfile f "$release/profiles.digest" '{controller:$c,provider:$p,profiles:$f}|map_values(rtrimstr("\n"))' > "$release/images.json"
  "$producer/prepare-providers.sh"
  NVKE_INSTALL_LAB_STORAGE=1 "$producer/render.sh" "$release"
  python3 "$dir/package.py" "$release" "$release/images.json"
  python3 "$producer/check-bundles.py" "$release"
  install -d -m 700 "$release/signer"
  export COSIGN_PASSWORD='' COSIGN_KEY="$release/signer/publisher.key"
  if [[ ! -e $COSIGN_KEY ]]; then cosign generate-key-pair --output-key-prefix "$release/signer/publisher"; fi
  export NVKE_INSTALL_PLAIN_HTTP=1 NVKE_INSTALL_OFFLINE_KEY=1
  export NVKE_INSTALL_REGISTRY="$registry/nvke" NVKE_INSTALL_TAG=colima
  "$producer/publish.sh" "$release" "$release/published" "$dir/exports/colima-full.yaml"
  log "Operator inputs: $(cat "$release/published/install-manifest.ref") and $release/signer/publisher.pub"
}

nodes() {
  guest_tools
  test -c /dev/vtpmx || die 'The Colima guest needs tpm_vtpm_proxy. Run the host-up target for this profile.'
  # Docker's distro containerd and nerdctl-full need their matching shims.
  if [[ -x /usr/bin/containerd && ! -e /etc/systemd/system/containerd.service.d/nvke-demo.conf ]]; then
    mkdir -p /etc/systemd/system/containerd.service.d
    printf '[Service]\nExecStart=\nExecStart=/usr/bin/containerd\nEnvironment="PATH=/usr/bin:/usr/sbin:/bin:/sbin"\n' > /etc/systemd/system/containerd.service.d/nvke-demo.conf
    systemctl daemon-reload
    systemctl restart containerd.service
  fi
  sysctl -w fs.inotify.max_user_instances=2048
  bash "$repo/hack/local-site.sh" setup-before-simulator 3
  [[ $(wc -l < "$workspace/hosts.csv") -eq 4 ]] || die 'Expected three inventory rows plus the CSV header.'
  # shellcheck source=../../cli/e2e/bootstrap/bgp-lib.sh
  source "$repo/cli/e2e/bootstrap/bgp-lib.sh"
  NODE_NETWORK=nvkectl-e2e-nodes BGP_CONTAINER=nvke-local-site-bgp
  BGP_RENDER_DIR="$workspace/bgp" BGP_FILES_DIR="$repo/controller/hack/bgp-containers"
  FRR_IMAGE=${NVKECTL_E2E_FRR_IMAGE:-quay.io/frrouting/frr:9.1.0}
  if ! nerdctl exec "$BGP_CONTAINER" vtysh -c 'show version' >/dev/null 2>&1; then
    start_bgp_speaker || die 'Could not start the BGP peer for the site VIP.'
  fi
  cat "$workspace/hosts.csv"
}

prepare_host() {
  guest_tools
  [[ -s $workspace/env.sh ]] || die 'Provision the three site nodes first.'
  local ref=${INSTALL_MANIFEST_REF:-} key=${BUNDLE_KEY:-$release/signer/publisher.pub}
  local lab=false
  if [[ -z $ref ]]; then
    lab=true
    read -r ref < "$release/published/install-manifest.ref"
    if [[ $ref == file:* ]]; then
      install -m 600 "$release/published/install-manifest.yaml" "$workspace/install-manifest.yaml"
      cosign verify-blob --new-bundle-format --insecure-ignore-tlog --key "$key" \
        --bundle "$release/published/install-manifest.sigstore.json" "$workspace/install-manifest.yaml"
    fi
  fi
  [[ -s $key ]] || die "Missing public signing key: $key"
  key=$(realpath "$key")
  source "$workspace/env.sh"
  local version trust=(--bundle-key "$key")
  version=$(nerdctl exec nvkectl-e2e-node1 kubelet --version | awk '{sub(/^v/,"",$2);print $2}')
  [[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die 'Could not determine the site node Kubernetes version.'
  if [[ $lab == true || $ref == oci://"$registry"/* ]]; then
    trust+=(--bundle-plain-http "$registry" --bundle-offline-key)
    local hostdir=/etc/containerd/certs.d/$registry node
    mkdir -p "$hostdir"
    printf 'server = "http://%s"\n[host."http://%s"]\n  capabilities = ["pull","resolve"]\n' "$registry" "$registry" > "$hostdir/hosts.toml"
    for node in nvkectl-e2e-node{1..3}; do
      nerdctl exec "$node" mkdir -p "$hostdir"
      nerdctl cp "$hostdir/hosts.toml" "$node:$hostdir/hosts.toml"
    done
  fi
  {
    printf 'source %q\n' "$workspace/env.sh"
    printf 'export PATH=%q:"$PATH"\n' "$repo/cli/bin:$tools/bin:$dir"
    printf 'export DEMO=%q INSTALL_MANIFEST_REF=%q BUNDLE_KEY=%q K8S_VERSION=%q\n' "$dir/demo.sh" "$ref" "$key" "$version"
    printf 'export NVKECTL_NICO_ALLOW_INSECURE_ENDPOINT=1 NVKECTL_NICO_ENDPOINT=http://172.26.0.1:18080 NVKECTL_NICO_ORG_ID=novxwn552ssc\n'
    printf 'BUNDLE_TRUST=('; printf '%q ' "${trust[@]}"; printf ')\n'
  } > "$workspace/operator.env"
  log "Run: source $workspace/operator.env"
}

case "${1:-}" in
  shell) guest_shell ;;
  enter) enter "${2:?branch}" "${3:?commit}" ;;
  publish) publish ;;
  nodes) nodes ;;
  prepare-host) prepare_host ;;
  start-simulator) exec "$dir/start-simulator.sh" ;;
  *) die "usage: $0 {shell|publish|nodes|prepare-host|start-simulator}" ;;
esac

# Build an NVKE install manifest

Install Python 3 with PyYAML and jsonschema on the producer.

The catalog in this directory lets NVKE exercise the NVKR producer contract. A release carries an operator-facing manifest plus independently signed OCI artifacts for the seed and site. The bootstrap command and secret inputs are documented in the [operator guide](../../cli/docs/install-manifest.md).

The CLI owns the versioned schemas used by release tooling and site authors. [NVKEInstallManifest](../../cli/schemas/v1alpha1/install-manifest.schema.yaml) · [NVKESite](../../cli/schemas/v1alpha1/site.schema.yaml)

## Release inputs

1. Run `release/install/prepare-providers.sh` in a checkout with `clusterctl`, curl, Python and GNU Make. It uses the repository's CAPI and cert-manager versions and the in-tree CAPNICo and provisioned-provider manifests. The script splits oversized inputs at Kubernetes document boundaries for AICR. It can be rerun after changing a provider pin.
2. Point `INVENTORY` at the release inventory. Run `AICR=/path/to/aicr release/install/render.sh "$out" --vendor-charts`. Set `SEED_PROVIDER=nico` for the gated NICo seed recipe. Supply a StorageClass for the site. The site recipe includes CAPNICo. The separate storage fixture can be enabled in Colima with `NVKE_INSTALL_LAB_STORAGE=1`.
3. For each role, run `python3 release/install/prepare-charts.py "$out/seed" "$prepared/seed"` and the equivalent for `site`. This preserves the bytes of upstream packaged charts and packages AICR-generated manifest charts once. Publish those exact chart archives and multi-architecture workload images as NVKR outputs alongside nvkectl. Retain the prepared directories for assembly. Repackaging a chart can change its digest.
4. On a Linux release builder run the assembler with the trusted signer policy, cosign binary and pinned tool digest. It invokes NVKR verification and checks the prepared Helmfile graph against the verified publication. Every rendered image reference must resolve to an amd64/arm64 index in that publication.

```sh
python3 release/install/assemble.py --reference "$RELEASE_REF" \
  --issuer "$OIDC_ISSUER" --identity "$BUILD_IDENTITY_REGEXP" \
  --cosign "$COSIGN_PATH" --cosign-digest "$COSIGN_DIGEST" \
  --seed "$prepared/seed" --site "$prepared/site" --provider provisioned \
  --name "$RELEASE_NAME" --output "$archives"
NVKE_INSTALL_REGISTRY="$registry/nvke" NVKE_INSTALL_TAG="$RELEASE_NAME" COSIGN_KEY="$key" \
  release/install/publish.sh "$archives" "$published"
```

The publisher signs full and seed-only manifests as separate OCI artifacts. Give operators the digest-pinned reference from `install-manifest.ref` or `seed-only.ref` and distribute the trusted public key independently. The adjacent YAML files contain the exact published manifest payloads. Descriptors use the signed OCI subject digest. Each component entry uses the SHA-256 of its individual chart archive. The hosted NVKR publisher still owns attaching the artifacts and manifests to its Run.

## Run the POC locally on Colima

Use a fresh, named Docker profile on an Apple Silicon Mac. The commands below use one simulated pre-provisioned site node and two Docker-backed tenant nodes. Run step 1 on the Mac and steps 2–7 in the same root Bash shell inside the guest. Allow network access to GitHub, Go modules, Helm repositories and public container registries.

### 1. Start the guest (Mac)

```bash
git clone --branch poc/install-manifest https://github.com/lia-campbell/nvke.git nvke-install-lab
cd nvke-install-lab
export COLIMA_PROFILE=nvke-install-lab
COLIMA_CPUS=10 COLIMA_MEMORY_GIB=28 COLIMA_DISK_GIB=150 make -C controller host-up
colima ssh --profile "$COLIMA_PROFILE"
sudo -i
```

The host target enables the virtual TPM. If Ubuntu lacks the module for its running kernel, install `linux-image-generic` in this guest, restart this **named** profile from the Mac, and rerun `host-up` with the same settings.

### 2. Prepare the guest and build the tools

The Docker runtime comes with the Colima guest. These commands install the Ubuntu packages and a private, checksum-verified arm64 toolchain for the lab, including Go, kind, kubectl, clusterctl, Helm, Helmfile, ORAS and cosign. Use Ubuntu 24.04 with Python 3.12 or later. [Local site prerequisites](../../docs/get-started/local-site.md#before-you-begin)

```bash
set -e
apt-get update
apt-get install -y build-essential dpkg-dev git ca-certificates curl jq iptables openssl python3-venv
git clone --branch poc/install-manifest https://github.com/lia-campbell/nvke.git /root/nvke
export NVKE_REPO=/root/nvke
cd "$NVKE_REPO"
python3 -m venv /root/nvke-lab-tools
source /root/nvke-lab-tools/bin/activate
python -m pip install PyYAML jsonschema
release/install/colima/install-tools.sh /root/nvke-lab-tools
export CONTAINERD_ADDRESS=/run/containerd-nerdctl/containerd.sock
export BUILDKIT_HOST=unix:///run/buildkit-nerdctl/buildkitd.sock CONTAINERD_NAMESPACE=default
export NERDCTL_VERSION="$(make -s print-NERDCTL_VERSION)"
export NERDCTL_FULL_SHA256_ARM64="$(make -s print-NERDCTL_FULL_SHA256_ARM64)"
export NERDCTL_FULL_SHA256_AMD64="$(make -s print-NERDCTL_FULL_SHA256_AMD64)"
cli/hack/bootstrap-e2e-host.sh install-runtime
test -c /dev/vtpmx
docker info >/dev/null
nerdctl info >/dev/null
make -C cli build
export NVKECTL="$NVKE_REPO/cli/bin/nvkectl"
git clone https://github.com/NVIDIA/aicr.git /root/aicr
git -C /root/aicr checkout --detach 6760b116fb73b2f09c283179dbbcefd032d26949
export AICR=/root/nvke-lab-tools/bin/aicr
(cd /root/aicr && go build -o "$AICR" ./cmd/aicr)
```

### 3. Prepare the node and publish the workload images

Keep NICo Simulator stopped until step 7. Docker launches its tenant nodes later. The standalone nerdctl runtime hosts the seed and simulated site node. On the tested Ubuntu image the two daemons needed their matching containerd shims. If Docker reports a shim/TTRPC version mismatch, configure its distro `containerd.service` to run `/usr/bin/containerd` with `PATH=/usr/bin:/usr/sbin:/bin:/sbin` and restart that service in the fresh guest.

```bash
cd "$NVKE_REPO"
sysctl -w fs.inotify.max_user_instances=2048
bash hack/local-site.sh setup-before-simulator
source /root/nvke-local-site/env.sh
make -C "$NVKE_REPO/cli" ensure-provisioned-provider-image
nerdctl build -t nvke.local/controller-profiles:local \
  -f "$NVKE_REPO/controller/test/fixtures/Dockerfile" "$NVKE_REPO/controller/test/fixtures"
export INSTALL_TOOLS="$NVKE_REPO/release/install"
"$INSTALL_TOOLS/colima/lab-registry.sh"
export REGISTRY=172.26.0.1:5123/nvke
export OUT=/root/nvke-install-build
mkdir -p "$OUT"
for image in controller provider profiles; do
  oras resolve --plain-http "$REGISTRY/$image:lab" > "$OUT/$image.digest"
done
jq -n --arg controller "$(cat "$OUT/controller.digest")" \
  --arg provider "$(cat "$OUT/provider.digest")" --arg profiles "$(cat "$OUT/profiles.digest")" \
  '{controller:$controller, provider:$provider, profiles:$profiles}' > "$OUT/images.json"
```

### 4. Render and package the seed and management plane

```bash
"$INSTALL_TOOLS/prepare-providers.sh"
NVKE_INSTALL_LAB_STORAGE=1 "$INSTALL_TOOLS/render.sh" "$OUT"
python3 "$INSTALL_TOOLS/colima/package.py" "$OUT" "$OUT/images.json"
python3 "$INSTALL_TOOLS/check-bundles.py" "$OUT"
```

Expect 12 Helm releases per role with the lab storage fixture. Both include cert-manager and CAPI. The seed includes the provisioned provider and the management plane includes CAPNICo. The packager obtains Temporal and SPIRE from their public chart repositories, checks their archive digests and builds the NVKE and PostgreSQL charts from the checkout.

### 5. Sign the bundles and produce the install manifest

```bash
export SIGNER_DIR=/root/nvke-local-signer
mkdir -m 700 "$SIGNER_DIR"
export COSIGN_PASSWORD=''
cosign generate-key-pair --output-key-prefix "$SIGNER_DIR/publisher"
export COSIGN_KEY="$SIGNER_DIR/publisher.key" BUNDLE_KEY="$SIGNER_DIR/publisher.pub"
export NVKE_INSTALL_PLAIN_HTTP=1 NVKE_INSTALL_OFFLINE_KEY=1
export NVKE_INSTALL_REGISTRY="$REGISTRY" NVKE_INSTALL_TAG=local-poc
"$INSTALL_TOOLS/publish.sh" "$OUT" "$OUT/published"
export PUBLISHED_DIR="$OUT/published"
export INSTALL_MANIFEST_REF="$(cat "$PUBLISHED_DIR/install-manifest.ref")"
export SEED_ONLY_REF="$(cat "$PUBLISHED_DIR/seed-only.ref")"
```

The published file has `siteNodeProvider: provisioned`, a required `seed` descriptor and an optional `managementPlane` descriptor. Each descriptor points to a signed OCI subject. `$OUT/published/seed-only.yaml` is the external-installer variant. The disposable key, HTTP registry and offline signing options are scoped to this lab.

### 6. Fill in the site and bootstrap it

The completed site file from the Colima run contains the lab node's public TPM thumbprint, the signed manifest reference and the operator's `250m` CPU request. Generate a fresh file for your node and release. [Colima site file](testdata/colima-site.yaml) · [Matching published install manifest](testdata/published-install-manifest.yaml)

```bash
"$INSTALL_TOOLS/colima/verify-preflight.sh"
export SITE_FILE=/root/nvke-local-site/site.yaml
"$INSTALL_TOOLS/colima/generate-site.sh" > "$SITE_FILE"
# This recipe declares one open value. Choose the management-plane controller's CPU request.
sed -i 's/value: null/value: "250m"/' "$SITE_FILE"
"$NVKECTL" validate sitespec -f "$SITE_FILE" --bundle-key "$BUNDLE_KEY" \
  --bundle-plain-http 172.26.0.1:5123 --bundle-offline-key
"$INSTALL_TOOLS/colima/bootstrap-colima.sh" --dry-run
"$INSTALL_TOOLS/colima/bootstrap-colima.sh"
kubectl --kubeconfig /root/nvke-local-site/local-site.kubeconfig get nodes
kubectl --kubeconfig /root/nvke-local-site/local-site.kubeconfig -n nvke-controller \
  get deployment nvke-controller -o json | jq '.spec.template.spec.containers[] | {name, cpu: .resources.requests.cpu}'
```

The preflight script exercises the signed seed-only release and the completed local-manifest path and rejection of an unfilled literal, an untrusted signer, conflicting manifest sources and two corrupt management-plane descriptors. `generate-site.sh` reads the node inventory and the signed release. The bootstrap wrapper reads the saved `NVKESite`, verifies the manifest and both bundles, and installs the management plane. Its controller container should request `250m` CPU. If only that install failed after the handoff was saved, rerun the wrapper with `--resume-site-bundle`.

### 7. Start the simulator and verify the tenant

```bash
"$INSTALL_TOOLS/colima/tenant-colima.sh"
"$NVKECTL" --site local-site get clusters
kubectl --kubeconfig /root/nvke-local-site/tenant-1.kubeconfig get nodes
kubectl --kubeconfig /root/nvke-local-site/tenant-1.kubeconfig get --raw=/readyz
```

The tenant script first checks the site controller, CAPNICo, CAPI and cert-manager and confirms the simulator is offline. It then starts NICo Simulator separately, registers the release inputs and creates `tenant-1`. Success is a Ready control-plane node, a Ready worker and an `ok` response from the tenant API. To pause the lab afterwards, run `colima stop --profile nvke-install-lab` on the Mac.

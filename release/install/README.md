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

Use an Apple Silicon Mac with Git, Make and Colima. The demo uses a Docker profile with 10 CPUs, 28 GiB RAM and 150 GiB disk. Allow access to public Go modules, GitHub, chart repositories and image registries. Start on the Mac and run the remaining steps in the guest shell it opens.

### 1. Start Colima and enter the VM

```bash
git clone --branch poc/install-manifest https://github.com/lia-campbell/nvke.git nvke-install-lab
cd nvke-install-lab
release/install/colima/nvke-demo shell
```

The launcher enables the virtual TPM, copies the checked-out fork revision onto the VM disk and opens a root Bash shell where `nvke-demo` is on `PATH`. The default profile is `nvke-install-lab`. If Ubuntu needs a newer kernel for its TPM module, the launcher installs it and restarts that profile.

### 2. Publish the release as NVKR would

```bash
nvke-demo publish
```

This installs the producer tools, builds AICR, starts the local registry, builds the workload images, renders and checks both Helmfile bundles, and signs and publishes them with the install manifest. The seed contains the provisioned provider. The management plane contains CAPNICo. Both install cert-manager and CAPI. Publication can run before any site nodes exist.

The handoff is a digest-pinned manifest reference and a public verification key. To use a hosted NVKR release, skip this step and export `INSTALL_MANIFEST_REF` and `BUNDLE_KEY` in the guest before step 4. The demo enables HTTP and offline signing only for its local registry.

### 3. Pre-provision three site nodes

```bash
nvke-demo nodes
```

This produces `/root/nvke-local-site/hosts.csv` with three IPs and TPM endorsement-key thumbprints, the SPIRE bootstrap CA, and the BGP peer for the site API VIP at `172.26.1.1`. NICo Simulator starts in step 6.

### 4. Prepare the bootstrap host and build the CLI

```bash
nvke-demo prepare-host
source /root/nvke-local-site/operator.env
make -C "$NVKE_REPO/cli" build
nvkectl version
```

The environment selects the newly built CLI, node inventory, site credentials and release verification options. The working directory contains the operator inputs. The producer's signing key stays in its own directory.

### 5. Generate, complete and bootstrap the site

```bash
nvkectl generate sitespec local-site --nodes hosts.csv \
  --set "cluster.k8sVersion=$K8S_VERSION" --set cluster.controlPlaneVIP=172.26.1.1 \
  --set cluster.podCidr=10.244.0.0/16 --set cluster.kubeletConfig.systemReservedMemory=512Mi \
  --set spire.upstreamCA=true --install-manifest "$INSTALL_MANIFEST_REF" "${BUNDLE_TRUST[@]}" > site.yaml
sed -i 's/value: null/value: "250m"/' site.yaml
nvkectl validate sitespec -f site.yaml "${BUNDLE_TRUST[@]}"
nvkectl bootstrap site -f site.yaml "${BUNDLE_TRUST[@]}" --timeout 25m
kubectl --kubeconfig local-site.kubeconfig get nodes -o wide
```

The sample release leaves one value open, `controllerCPURequest`. The edit sets it to `250m`. Expect three Ready site control-plane nodes. If the management-plane install failed after the CLI saved the site handoff, rerun the same bootstrap command with `--resume-site-bundle`. [Example site file](testdata/colima-site.yaml) · [Matching install manifest](testdata/published-install-manifest.yaml)

### 6. Start NICo Simulator separately and create a tenant

```bash
nvke-demo start-simulator
nvkectl config set-site --name local-site --url "$(cat controller.url)" --kubeconfig local-site.kubeconfig
nvkectl --site local-site create machineimage -f releases/machineimage.yaml
nvkectl --site local-site create clusterrelease -f releases/clusterrelease.yaml
nvkectl --site local-site create nodepoolrelease -f releases/nodepoolrelease.yaml
nvkectl --site local-site create cluster -f tenant.yaml
nvkectl --site local-site get clusters
```

The simulator step verifies the site controller, CAPNICo, CAPI and cert-manager while NICo is offline, then starts the simulator and writes the controller endpoint. Once `get clusters` reports `tenant-1` as `Provisioned`, verify its control plane, worker and API.

```bash
nvkectl --site local-site get kubeconfig tenant-1 --output-file tenant-1.kubeconfig
kubectl --kubeconfig tenant-1.kubeconfig get nodes -o wide
kubectl --kubeconfig tenant-1.kubeconfig get --raw=/readyz
```

Expect two Ready tenant nodes and an `ok` response. To pause the lab, exit the guest and run `colima stop --profile nvke-install-lab` on the Mac.

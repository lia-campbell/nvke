# Run the POC locally on Colima

Use an Apple Silicon Mac with Git, Make and Colima. The demo uses a Docker profile with 10 CPUs, 28 GiB RAM and 150 GiB disk. Allow access to public Go modules, GitHub, chart repositories and image registries. Start on the Mac and run the remaining steps in the guest shell it opens.

### 1. Start Colima and enter the VM

```bash
git clone --branch poc/install-manifest https://github.com/lia-campbell/nvke.git nvke-install-lab
cd nvke-install-lab
nvke-install-manifest-poc/demo/nvke-demo shell
```

The launcher enables the virtual TPM, copies the checked-out fork revision onto the VM disk and opens a root Bash shell where `nvke-demo` is on `PATH`. The default profile is `nvke-install-lab`. If Ubuntu needs a newer kernel for its TPM module, the launcher installs it and restarts that profile.

### 2. Publish the release as NVKR would

```bash
nvke-demo publish
```

This installs the producer tools, builds AICR, starts the local registry, builds the workload images, renders and checks both Helmfile bundles, and publishes the signed role bundles to OCI. The seed contains the provisioned provider. The management plane contains CAPNICo. Both install cert-manager and CAPI. Publication can run before any site nodes exist.

The publisher fills the Colima full and provisioned seed-only export specs and signs each YAML file with the lab key. The handoff is the exported YAML, its Sigstore verification bundle, its file digest and the trusted public key. For a hosted ADR-33 export, verify the Release and export under your signer policy, place the verified YAML beside the site file and supply its pinned file reference and bundle trust inputs before step 4. The demo enables HTTP and offline signing only for its local registry.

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

For the lab file flow, host preparation verifies the exported YAML with the public key and saves it beside the site. The environment selects the newly built CLI, node inventory, site credentials and release verification options. The working directory contains the operator inputs. The producer's signing key stays in its own directory.

To exercise ADR-33 OCI delivery with that same verified lab export, set `NVKR_REPO` to an absolute path to the NVKR source checkout accessible in the guest. The following helper calls NVKR’s document writer directly. The CLI build uses its existing ORAS dependency.

```bash
publication=/root/nvke-demo-release/published
GOWORK=off go -C "$NVKR_REPO" run "$NVKE_REPO/nvke-install-manifest-poc/demo/push-export.go" \
  -plain-http 172.26.0.1:5123/nvke/exports/install \
  "$publication/install-manifest.yaml" "$publication/install-manifest.sigstore.json" > export-refs.json
export INSTALL_MANIFEST_REF=$(jq -er .file export-refs.json)
```

Use this reference in step 5. The lab uses a disposable signing key. The hosted workflow verifies the selected Release and the separate proof reference under the operator’s signer policy. [Export verification](../../cli/docs/install-manifest.md#using-an-adr-33-export)

### 5. Generate, validate and bootstrap the site

```bash
nvkectl generate sitespec local-site --nodes hosts.csv \
  --set "cluster.k8sVersion=$K8S_VERSION" --set cluster.controlPlaneVIP=172.26.1.1 \
  --set cluster.podCidr=10.244.0.0/16 --set cluster.kubeletConfig.systemReservedMemory=512Mi \
  --set spire.upstreamCA=true --install-manifest "$INSTALL_MANIFEST_REF" "${BUNDLE_TRUST[@]}" > site.yaml
nvkectl validate sitespec -f site.yaml "${BUNDLE_TRUST[@]}"
nvkectl bootstrap site -f site.yaml "${BUNDLE_TRUST[@]}" --timeout 25m
kubectl --kubeconfig local-site.kubeconfig get nodes -o wide
```

The sample release defaults `controllerCPURequest` to `250m`. The generated site is ready to use. To try an override, change that entry’s `value` to `"500m"` in `site.yaml` before validation. Expect three Ready site control-plane nodes. If the management-plane install failed after the CLI saved the site handoff, rerun the same bootstrap command with `--resume-site-bundle`. [Example site file](testdata/colima-site.yaml) · [Matching install manifest](testdata/published-install-manifest.yaml)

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

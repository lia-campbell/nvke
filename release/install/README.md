# Build an NVKE install manifest

Install Python 3 with PyYAML and jsonschema on the producer.

The catalog in this directory lets NVKE exercise the NVKR producer contract. A release carries an operator-facing manifest plus independently signed OCI artifacts for the seed and site. The bootstrap command and secret inputs are documented in the [operator guide](../../cli/docs/install-manifest.md).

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

The output directory contains a full and a seed-only manifest. Descriptors use the signed OCI subject digest. Each component entry uses the SHA-256 of its individual chart archive. The hosted NVKR publisher still owns attaching the artifacts and manifests to its Run.

## Colima qualification

Use a dedicated Linux Colima guest with the NVKE local-site node image, virtual TPM, standalone nerdctl runtime and the tools from the operator guide. On the host, render the local fixture with `NVKE_INSTALL_LAB_STORAGE=1` and the matching AICR binary. In the guest, `hack/local-site.sh setup-before-simulator` creates the simulated pre-provisioned node. Run `release/install/colima/lab-registry.sh` to build and push the controller, provisioned provider and profiles to the lab registry. The producer consumes their digests as `controller`, `provider` and `profiles` in `images.json`.

```sh
python3 release/install/colima/package.py "$out" images.json
python3 release/install/check-bundles.py "$out"
```

Publish the archives using the command above. The HTTP lab registry and disposable cosign key use `NVKE_INSTALL_PLAIN_HTTP=1` and `NVKE_INSTALL_OFFLINE_KEY=1`. Inside the guest export `NVKECTL`, `INSTALL_MANIFEST` and `BUNDLE_KEY`, then run these checks in order.

```sh
release/install/colima/verify-preflight.sh
release/install/colima/bootstrap-colima.sh
release/install/colima/tenant-colima.sh
```

The last command checks the site controller, CAPNICo, cert-manager and CAPI, records the simulator's offline state, starts it independently, then submits a tenant and waits for its control plane and worker. The fixture uses guest-local image digests. Stock release assembly additionally requires Run membership and multi-architecture images.

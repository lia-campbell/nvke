# NVKE install manifest proof of concept

The [AICR catalog](producer/catalog/) and publishing tools in `producer/` stand in for NVKR. A release carries an operator-facing manifest plus independently signed OCI artifacts for the seed and site. The bootstrap command and secret inputs are documented in the [operator guide](../cli/docs/install-manifest.md).

To run the flow locally, start with the [Colima demo](demo/README.md). It covers publication, provisioning three site nodes, bootstrapping the management plane and creating a tenant.

The CLI owns the versioned schemas used by release tooling and site authors. [NVKEInstallManifest](../cli/schemas/v1alpha1/install-manifest.schema.yaml) · [NVKESite](../cli/schemas/v1alpha1/site.schema.yaml)

## Build and publish a release

Run the commands below from the repository root. The producer requires Python 3 with PyYAML and jsonschema.

1. Run `nvke-install-manifest-poc/producer/prepare-providers.sh` in a checkout with `clusterctl`, curl, Python and GNU Make. It uses the repository's CAPI and cert-manager versions and the in-tree CAPNICo and provisioned-provider manifests. The script splits oversized inputs at Kubernetes document boundaries for AICR. It can be rerun after changing a provider pin.
2. Point `INVENTORY` at the release inventory. Run `AICR=/path/to/aicr nvke-install-manifest-poc/producer/render.sh "$out" --vendor-charts`. Set `SEED_PROVIDER=nico` for the gated NICo seed recipe. Supply a StorageClass for the site. The site recipe includes CAPNICo. The separate storage fixture can be enabled in Colima with `NVKE_INSTALL_LAB_STORAGE=1`.
3. For each role, run `python3 nvke-install-manifest-poc/producer/prepare-charts.py "$out/seed" "$prepared/seed"` and the equivalent for `site`. This preserves the bytes of upstream packaged charts and packages AICR-generated manifest charts once. Publish those exact chart archives and multi-architecture workload images as NVKR outputs alongside nvkectl. Retain the prepared directories for assembly. Repackaging a chart can change its digest.
4. On a Linux release builder run the assembler with the trusted signer policy, cosign binary and pinned tool digest. It invokes NVKR verification and checks the prepared Helmfile graph against the verified publication. Every rendered image reference must resolve to an amd64/arm64 index in that publication.

```sh
python3 nvke-install-manifest-poc/producer/assemble.py --reference "$RELEASE_REF" \
  --issuer "$OIDC_ISSUER" --identity "$BUILD_IDENTITY_REGEXP" \
  --cosign "$COSIGN_PATH" --cosign-digest "$COSIGN_DIGEST" \
  --seed "$prepared/seed" --site "$prepared/site" --provider provisioned \
  --name "$RELEASE_NAME" --output "$archives"
NVKE_INSTALL_REGISTRY="$registry/nvke" NVKE_INSTALL_TAG="$RELEASE_NAME" COSIGN_KEY="$key" \
  nvke-install-manifest-poc/producer/publish.sh "$archives" "$published"
```

The publisher signs full and seed-only manifests as separate OCI artifacts. Give operators the digest-pinned reference from `install-manifest.ref` or `seed-only.ref` and distribute the trusted public key independently. The adjacent YAML files contain the exact published manifest payloads. Descriptors use the signed OCI subject digest. Each component entry uses the SHA-256 of its individual chart archive. The hosted NVKR publisher still owns attaching the artifacts and manifests to its Run.

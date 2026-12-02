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

The producer signs each role bundle, records its OCI repository and subject digest, then fills the selected NVKE export spec with those two facts per role. It checks the result against the CLI-owned schema and the packaged component and settings inventory. Full and seed-only files are signed with a disposable key for the Colima test. Hosted ADR-33 keyless signing, Release-bound in-toto attestations and identity/issuer checks belong to NVKR. [Production export specs](../release/exports/) · [Colima full spec](demo/exports/colima-full.yaml)

File delivery is the default. The publisher emits the YAML, a detached Sigstore bundle and a `file:./…@sha256:…` reference. The lab also supports signed OCI manifest references with `NVKE_INSTALL_PUBLISH_MANIFEST_OCI=1`. In either mode the seed and site software bundles come from OCI. Distribute the trusted public verification key independently.

To preview the exact checked-in Colima export offline:

```bash
python3 nvke-install-manifest-poc/producer/export_preview.py \
  nvke-install-manifest-poc/demo/exports/colima-full.yaml \
  nvke-install-manifest-poc/demo/testdata/release-outputs.json
```

The JSON contains the two named outputs observed during lab publication. The preview implements the directives used by these specs and validates the filled YAML against the local schema. It creates no signature or Release verification evidence. The Python conformance tests also render the four production variants, check missing facts and compare the Colima export byte-for-byte with the published example.

# Site installation contracts

An NVKE site comprises a Kubernetes management cluster and the NVKE management plane software it hosts. Operators pass one site file to `nvkectl bootstrap site`. It describes the management cluster and references the install manifest. One manifest can serve multiple clusters. Any conforming tool can publish it. NVKR is the recommended publisher.

| Document | Who supplies it | What the recipient does with it |
|---|---|---|
| [ReleaseExport](nvkr-provisioned-full.yaml) | NVKE maintains a template for each provider and installation choice. | NVKR fills it from the verified Release, validates the result against the pinned install manifest schema, and signs the exported YAML. |
| [NVKEInstallManifest](../../cli/schemas/v1alpha1/install-manifest.schema.yaml) | The customer’s chosen release tool publishes the manifest. | The operator verifies the manifest. The CLI uses it to locate the seed and optional management plane bundles and discover which settings the operator can supply. |
| [NVKESite](../../cli/schemas/v1alpha1/site.schema.yaml) | The operator generates or writes one site file and completes its settings. | The operator passes this file to `nvkectl bootstrap site`. It references the verified install manifest and describes the nodes, network and identity for the management cluster. |

## What the operator chooses

nvkectl installs the **seed bundle** on a temporary bootstrap cluster. Its controllers provision the management cluster. A **full** export also references a **management plane bundle** in the `managementPlane` field. nvkectl installs this bundle on the new cluster. With a **seed-only** export, the operator installs the management plane software independently after bootstrap. Operators who already have a cluster can apply the management plane bundle directly using Helmfile.

The install manifest’s required `bootstrapInfraProvider` selects how bootstrap obtains nodes for the management cluster. With `provisioned`, the operator lists existing nodes in `NVKESite.spec.cluster.nodes`. With `nico`, the operator supplies the allocation details in `NVKESite.spec.infra.nico`. Bootstrap validates those inputs after resolving the manifest.

The site file pins the manifest in `spec.install.manifestRef`. For a local file, the SHA-256 covers its YAML bytes and the path resolves relative to the site file. For OCI delivery, the reference pins the OCI manifest of the YAML artifact. The operator verifies the manifest under their trust policy using the publisher’s verification procedure. For NVKR, this includes verifying the Release and its export. During bootstrap, the CLI verifies each referenced bundle before creating the temporary cluster. The bundled Helmfile lists the releases and chart paths nvkectl uses to check the bundle and provider.

The install manifest declares which values nvkectl may pass to each Helm release. For example, a binding from `clusterName` to the `spire` component at `global.spire.clusterName` sets that chart value from `NVKESite.metadata.name`. The production full exports also declare `controllerCPURequest` without a default. The operator must supply a value such as `250m` in the site file before bootstrap. A release can instead publish a default. Omitting that site entry inherits the default, an explicit value overrides it, and an explicit `null` is an unfinished input.

## What NVKR consumes

NVKR defines the `ReleaseExport` kind for export templates. The root NVKR Definition selects a template based on how bootstrap obtains the management cluster nodes and whether it should install the management plane. NVKE defines the schemas for the rendered install manifest and the operator’s site file.

| Bootstrap infrastructure provider | Create management cluster | Create management cluster and install management plane |
|---|---|---|
| Pre-provisioned hosts | [Provisioned seed-only](nvkr-provisioned-seed-only.yaml) | [Provisioned full](nvkr-provisioned-full.yaml) |
| NICo-allocated hosts | [NICo seed-only](nvkr-nico-seed-only.yaml) | [NICo full](nvkr-nico-full.yaml) |

| ReleaseExport field | Meaning for this integration |
|---|---|
| `apiVersion` and `kind` | Select NVKR’s `nvkr.dev/release-export/v1` template format and the `ReleaseExport` document kind. |
| `name` | Identifies this export in the root Definition. The selected spec and Definition entry use the same name. |
| `schema.pin` | Names the `export-file/v1` lock entry for NVKE’s install manifest JSON Schema. NVKR validates the filled document with those schema bytes. |
| `output.format` | Requests YAML serialization of the filled document. |
| `template` | Contains the output’s NVKE API version, kind, provider, role descriptors, and install settings. NVKE owns the meaning of those fields. |
| `$from` | Reads one fact from a named output of the verified Release. Each role uses `ociURL` for the repository and `digest` for the OCI manifest digest. The seed output is `nvke-seed-bundle`. Full variants also require `nvke-management-plane-bundle`. |

NVKR pins both the selected spec and the output schema by source repository, revision, path and file SHA-256. For example, a root Definition selecting the provisioned full export can request optional OCI publication as follows.

```yaml
exports:
  - name: nvkr-provisioned-full
    spec: {pin: nvkr-provisioned-full}
    push: true
```

The NVKR export design calls for CI to publish the signed YAML and its Sigstore proof as a Run artifact. With OCI publication enabled, the YAML and proof are also separate digest-pinned OCI artifacts, and the proof refers to the YAML artifact. The site file references the YAML artifact. Contributors can find the export format and signing rules in [NVKR’s release export design](https://github.com/dsx-ai-factory/nvkr/pull/606).

## Follow the Colima example

1. Start with the [recorded bundle repositories and digests](testdata/colima/release-outputs.json). The [Colima full export spec](testdata/colima/nvkr-colima-full.yaml) supplies the lab’s `250m` CPU default. NVKR would fill the four `$from` references using the recorded facts.
2. Compare the [full install manifest](testdata/colima/install-manifest.yaml) with the [seed-only install manifest](testdata/colima/seed-only.yaml). Both reference the same seed bundle. The full example adds the management-plane bundle and its settings.
3. Open the [operator’s three-node site file](testdata/colima/site.yaml). Its relative `manifestRef` resolves to the full manifest alongside it. That manifest selects `provisioned`, so the site file supplies the management cluster’s node inventory. The file pins those exact bytes and supplies `250m` for the named setting `controllerCPURequest`.

The registry addresses, node inventory and TPM public-key fingerprints belong to the disposable Colima lab. These examples apply the proposed contract to the POC’s recorded bundle references and node inventory. The proof of concept used a local signing key. [Colima POC](https://github.com/lia-campbell/nvke/pull/3)

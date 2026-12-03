# Site installation contracts

Operators bootstrap a site from one site file and its referenced install manifest. Customers can use any tool that produces the manifest and bundles required by the contract. NVKR is the recommended publisher. One release can serve multiple sites.

| Document | Who supplies it | What the recipient does with it |
|---|---|---|
| [ReleaseExport](nvkr-provisioned-full.yaml) | NVKE maintains a template for each provider and installation choice. | NVKR fills it from the verified Release, validates the result against the pinned install manifest schema, and signs the exported YAML. |
| [NVKEInstallManifest](../../cli/schemas/v1alpha1/install-manifest.schema.yaml) | The customer’s chosen release tool publishes the manifest. | The operator verifies the manifest. The CLI uses it to locate the seed and optional site bundles and discover which settings the operator can supply. |
| [NVKESite](../../cli/schemas/v1alpha1/site.schema.yaml) | The operator generates or writes one site file and completes its settings. | The operator passes this file to `nvkectl bootstrap site`. It references the verified install manifest and describes the machines, network and identity for this site. |

## What the operator chooses

The **seed bundle** runs on a temporary cluster and provisions the site. A **full** export also supplies a **site bundle**, named `managementPlane` in the manifest, to install the NVKE controller stack on the new site. With a **seed-only** export, bootstrap creates the site and the operator can install the management plane independently. On an existing cluster, the operator can apply the published site bundle directly using Helmfile.

The install manifest’s required `siteInfraProvider` selects how site nodes are obtained. With `provisioned`, the operator lists existing nodes in `NVKESite.spec.cluster.nodes`. With `nico`, the operator supplies the allocation details in `NVKESite.spec.infra.nico`. Bootstrap validates those inputs after resolving the manifest.

The site file pins the manifest in `spec.install.manifestRef`. For a local file, the SHA-256 covers its YAML bytes and the path resolves relative to the site file. For OCI delivery, the reference pins the OCI manifest of the YAML artifact. The operator verifies the manifest under their trust policy using the publisher’s verification procedure. For NVKR, this includes verifying the Release and its export. During bootstrap, the CLI verifies each referenced role bundle before creating the seed. The verified Helmfiles supply the chart paths and releases used to check the selected role and provider. [NVKR export and verification proposal](https://github.com/dsx-ai-factory/nvkr/pull/606)

The release declares which site values can reach which chart settings. For example, the production full exports declare `controllerCPURequest` without a default. The operator must supply a value such as `250m` in the site file before bootstrap. A release can instead publish a default. Omitting that site entry inherits the default, an explicit value overrides it, and an explicit `null` is an unfinished input.

## What NVKR consumes

The root NVKR Definition selects a spec according to how site nodes are supplied and whether the site stack should be installed. The NVKE API version applies to the rendered manifest and site file. NVKR versions the outer export format separately.

| Site infrastructure provider | Create site only | Create site and install management plane |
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
| `$from` | Reads one fact from a named output of the verified Release. Each role uses `ociURL` for the repository and `digest` for the OCI manifest digest. The seed output is `nvke-seed-bundle`. Full variants also require `nvke-site-bundle`. |

NVKR pins both the selected spec and the output schema by source repository, revision, path and file SHA-256. For example, a root Definition selecting the provisioned full export can request optional OCI publication as follows.

```yaml
exports:
  - name: nvkr-provisioned-full
    spec: {pin: nvkr-provisioned-full}
    push: true
```

Under ADR-33, CI publishes the signed YAML and its Sigstore proof as a Run artifact. With OCI publication enabled, the YAML and proof are also separate digest-pinned OCI artifacts, and the proof refers to the YAML artifact. The site file references the YAML. [ADR-33](https://github.com/dsx-ai-factory/nvkr/pull/606)

## Follow the Colima example

1. Start with the [recorded bundle repositories and digests](testdata/colima/release-outputs.json). The [Colima full export spec](testdata/colima/nvkr-colima-full.yaml) supplies the lab’s `250m` CPU default. NVKR would fill the four `$from` references using the recorded facts.
2. Compare the [full install manifest](testdata/colima/install-manifest.yaml) with the [seed-only install manifest](testdata/colima/seed-only.yaml). Both reference the same seed bundle. The full example adds the management-plane bundle and its settings.
3. Open the [operator’s three-node site file](testdata/colima/site.yaml). Its relative `manifestRef` resolves to the full manifest alongside it. That manifest selects `provisioned`, so the site supplies the node inventory. The file pins those exact bytes and supplies `250m` for the named setting `controllerCPURequest`.

The registry addresses, node inventory and TPM public-key fingerprints belong to the disposable Colima lab. These examples apply the proposed contract to the POC’s recorded bundle references and node inventory. The proof of concept used a local signing key. [Colima POC](https://github.com/lia-campbell/nvke/pull/3)

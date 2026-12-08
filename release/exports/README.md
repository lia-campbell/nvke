# NVKE management plane installation contracts

An operator passes an `NVKEManagementPlane` file to `nvkectl bootstrap site`. The file describes the Kubernetes management cluster and references the install manifest for its software. One manifest can serve multiple clusters. Any conforming tool can publish it. NVKR is the recommended publisher.

| Document | Who supplies it | What the recipient does with it |
|---|---|---|
| [ReleaseExport](nvkr-provisioned-full.yaml) | NVKE maintains a template for each provider and installation choice. | NVKR fills it from the verified Release, validates the result against the pinned install manifest schema, and signs the exported YAML. |
| [NVKEInstallManifest](../../cli/schemas/v1alpha1/install-manifest.schema.yaml) | The customer’s chosen release tool publishes the manifest. | The operator verifies the manifest. The CLI uses it to locate the seed and optional management plane bundles and discover which settings the operator can supply. |
| [NVKEManagementPlane](../../cli/schemas/v1alpha1/management-plane.schema.yaml) | The operator supplies the management plane configuration. | The operator passes this file to `nvkectl bootstrap site`. It pins the completed install manifest and describes the nodes, network and identity for the management cluster. |

The versioned schemas in `cli/schemas/v1alpha1/` are public inputs for release tools, editors and CI. A JSON Schema `default` documents the value that omission means. Validation leaves the document as written, including the bytes used for digest verification. For a value derived during bootstrap, such as the SPIFFE trust domain, the field description gives the rule. Open install-manifest literals still need an explicit value before bootstrap.

## What the operator chooses

nvkectl installs the **seed bundle** from `spec.seed` on a temporary bootstrap cluster. Its controllers provision the management cluster. A **full** export also references a **management plane bundle** in `spec.managementPlane`. nvkectl installs this bundle on the new cluster. With a **seed-only** export, the operator installs the management plane software independently after bootstrap. Operators who already have a cluster can apply the management plane bundle directly using Helmfile.

The install manifest’s required `spec.bootstrapInfraProvider` selects how bootstrap obtains nodes for the management cluster. With `provisioned`, the operator lists existing nodes in `NVKEManagementPlane.spec.cluster.nodes`. With `nico`, the operator supplies the allocation details in `NVKEManagementPlane.spec.infra.nico`. Bootstrap validates those inputs after resolving the manifest.

The management plane configuration pins the manifest in `spec.installManifestRef`. For a local file, the SHA-256 covers its YAML bytes and the path resolves relative to the management plane configuration file. For OCI delivery, the reference pins the OCI manifest of the YAML artifact. The operator verifies the manifest under their trust policy using the publisher’s verification procedure. For NVKR, this includes verifying the Release and its export. During bootstrap, the CLI verifies each referenced bundle before creating the temporary cluster. The bundled Helmfile lists the releases and chart paths nvkectl uses to check the bundle and provider.

The install manifest supports two forms of install-time setting. Both use `to.component` for the Helm release name and `to.path` for a chart values path. Within each bundle, only one binding may target a given pair of component and path. Bootstrap checks the pair across literal and spec bindings. The seed and management plane bundles may each configure the same destination. The release producer qualifies each destination against its bundled charts before signing the manifest. Install-time values must preserve the charts and images selected by the release.

- A **spec binding** names a source that nvkectl resolves from the management plane configuration or bootstrap state. For example, `from: clusterName` supplies `NVKEManagementPlane.metadata.name`. The Colima release maps it to `global.spire.clusterName` in the `spire` Helm release. A release with a different chart layout can declare a different destination for the same source.
- A **literal** uses `from: constant` and carries its typed `value` in the install manifest itself. The production full exports leave `resources.requests.cpu` open for the `nvke-controller` Helm release with `value: null`. The operator fills in a value such as `250m` in that binding before bootstrap. The Colima export supplies `value: 250m` directly.

The schema root validates a release export, including open literals. Its `#bootstrap` entry point validates a completed manifest and requires every literal in both bundles to have a non-null value. When completing a signed export locally, verify the original first, compare the completed file against it to confirm only the intended literal values changed, then pin the completed file’s SHA-256 in `NVKEManagementPlane.spec.installManifestRef`. The publisher’s signature covers the original bytes. If your policy requires a signed final manifest, have the producer publish the completed version or sign it with an identity your policy trusts.

## Sources resolved at install time

| Source | Bundle | Value supplied to the chart |
|---|---|---|
| `bootstrap.clusterName` | Seed | Actual name of the temporary Kind cluster, used for seed SPIRE. |
| `clusterName` | Either | Management cluster name from `NVKEManagementPlane.metadata.name`. The management plane recipe uses it for SPIRE. |
| `spire.trustDomain` | Either | Effective SPIFFE trust domain shared by both clusters, including bootstrap’s default when omitted. |
| `spire.upstreamCA` | Either | Boolean from `spec.spire.upstreamCA`. When true, prepare the upstream CA Secret in the target cluster before installing SPIRE. The recipe supplies its name and mount settings. Certificate and private key bytes stay in the credential flow. |
| `managementPlane.controlPlaneEndpoint` | Management plane | Host address from `spec.cluster.controlPlaneVIP`, or the single provisioned node’s IP. Rendering a NICo management plane requires the VIP. |
| `cluster.nodeAgentPort` | Seed | Effective node-agent port as a decimal string, default `15005`. Sets `NODE_AGENT_PORT` on the seed controller. |
| `cluster.oidcProviders` | Seed | List of provider objects from `spec.cluster.oidcProviders` in declaration order. An omitted list resolves to `[]`. |
| `spire.tpmAttestorEnabled` | Seed | Enables TPM attestation when SPIRE runs and the seed either uses NICo or has provisioned nodes with endorsement-key thumbprints. |
| `cluster.tpmEkThumbprints` | Provisioned seed | List of nonempty `spec.cluster.nodes[].tpmEkThumbprint` values in inventory order. A NICo recipe uses the dynamic TPM allowlist populated as machines are allocated. |
| `spire.externalAddress` | NICo seed | Address from `spec.spire.externalAddress` at which newly allocated nodes reach seed SPIRE. The NICo recipe sets the matching server port. |

Copy lists as YAML values so OIDC objects and TPM hashes retain their structure. For the controller chart’s environment list, `env[name=NODE_AGENT_PORT].value` updates the named entry or appends it when absent. Resolve it against the bundle’s effective values, preserve sibling entries, and reject duplicate matches, an existing `valueFrom`, or a source that resolves to a non-string. Apply bindings targeting the same list together. Reject overlapping writes such as a binding for the entire list alongside a binding for one entry.

The sources follow the upstream seed bootstrap and management-plane renderer. Recipes must also qualify chart values derived from these inputs, including the SPIRE admin identity derived from the trust domain and OIDC discovery URLs derived from the endpoint. A plain binding copies its resolved value directly. [Upstream seed configuration](https://github.com/dsx-ai-factory/nvke/blob/2b72df430ab055f84165e9dfcb0f7fb717cac72f/cli/internal/nvkectl/bootstrap.go#L1138-L1173) · [Upstream management-plane renderer](https://github.com/dsx-ai-factory/nvke/blob/2b72df430ab055f84165e9dfcb0f7fb717cac72f/cli/internal/deploypath/site.go#L130-L213)

## What NVKR consumes

NVKR defines the `ReleaseExport` kind for export templates. The root NVKR Definition selects a template based on how bootstrap obtains the management cluster nodes and whether it should install the management plane. NVKE defines the schemas for the rendered install manifest and the operator’s management plane configuration.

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

The NVKR export design calls for CI to publish the signed YAML and its Sigstore proof as a Run artifact. With OCI publication enabled, the YAML and proof are also separate digest-pinned OCI artifacts, and the proof refers to the YAML artifact. A management plane configuration can pin the published YAML artifact directly when all literals are complete. Contributors can find the export format and signing rules in [NVKR’s release export design](https://github.com/dsx-ai-factory/nvkr/pull/606).

## Follow the Colima example

1. Start with the [recorded bundle repositories and digests](testdata/colima/release-outputs.json). The [Colima full export spec](testdata/colima/nvkr-colima-full.yaml) supplies the lab’s `250m` CPU request. NVKR would fill the four `$from` references using the recorded facts.
2. Compare the [full install manifest](testdata/colima/install-manifest.yaml) with the [seed-only install manifest](testdata/colima/seed-only.yaml). Both reference the same seed bundle. The full example adds the management-plane bundle and its settings.
3. Open the [three-node management plane example](testdata/colima/management-plane.yaml). Its relative `spec.installManifestRef` resolves to the full manifest alongside it. That manifest selects `provisioned`, so this file supplies the management cluster’s node inventory. The file pins those exact bytes. The referenced manifest already contains the `250m` CPU request.

The registry addresses, node inventory and TPM public-key fingerprints belong to the disposable Colima lab. These examples apply the proposed contract to the POC’s recorded bundle references and node inventory. The earlier live run used a local signing key and the POC’s original resolver. The new source bindings and named environment entry have been checked by rendering the export templates and Helm charts. [Colima POC](https://github.com/lia-campbell/nvke/pull/3)

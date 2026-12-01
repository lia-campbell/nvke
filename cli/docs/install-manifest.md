# Install a site from a release manifest

Use a site spec to describe the machines and cluster identity. Obtain the release's NVKE Install Manifest and the publisher's trusted public key. Keep the key's trust decision independent of the manifest download. Install Helm, Helmfile, cosign and the ordinary bootstrap prerequisites on the host. Colima qualification used Helm 4.2.4, Helmfile 1.8.6 and cosign 2.6.1.

For a manifest with a site bundle, supply the CAPNICo endpoint, organization and token in `NVKECTL_NICO_ENDPOINT`, `NVKECTL_NICO_ORG_ID` and `NVKECTL_NICO_TOKEN`. Set `NVKECTL_NODE_USER` and `NVKECTL_NODE_PASSWORD` for tenant node login. The default NICo API name is `forge`. Supply `NVKECTL_NICO_API_NAME` to select another. The CLI can generate the database password or read it from `NVKECTL_DATABASE_PASSWORD`. Supply credentials through the operator environment and restrict access to it.

```bash
nvkectl generate sitespec lab --nodes hosts.csv --install-manifest "$INSTALL_MANIFEST_REF" \
  --bundle-key publisher.pub > site.yaml
# Review the defaults and fill any open values under spec.install.settings.
nvkectl validate sitespec -f site.yaml --bundle-key publisher.pub
nvkectl bootstrap site -f site.yaml --bundle-key publisher.pub --dry-run
nvkectl bootstrap site -f site.yaml --bundle-key publisher.pub
```

NVKR declares each literal in the role’s `installTimeSettings`. The Colima release supplies a default for the management-plane NVKE controller’s CPU request.

```yaml
- from: constant
  name: controllerCPURequest
  type: quantity
  default: "250m"
  to: {component: nvke-controller, path: resources.requests.cpu}
```

Generation verifies the manifest and copies its default into `NVKESite.spec.install.settings`. The operator can accept the generated value or choose a site-specific request. This site requests half a CPU.

```yaml
settings:
  - name: controllerCPURequest
    value: "500m"
```

Bootstrap uses the site’s `value` when the entry is present and the release’s `default` when the entry is omitted. If NVKR omits the default, generation emits `value: null` and the operator must fill it before bootstrap. Preflight rejects an explicit null site value even when the release has a default. Fixed settings that operators never tune belong in the bundle’s Helm values.

The legacy two-file command accepts `--install-manifest ./install-manifest.yaml` with each required literal supplied as a `default` in that local file. For a local file from the earlier POC, rename a binding’s `value` to `default`. The single-file flow keeps the signed release bytes intact and checks the manifest signature again at bootstrap.

Literal destinations on the NVKE controller chart support positive Kubernetes quantities for CPU and memory requests, a boolean for `serviceMonitor.enabled`, a number from 0 to 1 for `nodeAgent.readiness.jitter`, and a service name for `tracing.serviceName`. Names must be unique across roles. A chart destination can have one binding per role.

Preflight verifies every named OCI subject, unpacks its sole Helmfile layer and renders the charts with the site's settings before creating the temporary kind cluster. Each descriptor maps every reachable Helm release to a vendored chart path and SHA-256 digest. Required releases include cert-manager, CAPI core and kubeadm, PostgreSQL, Temporal, SPIRE and NVKE. A provisioned seed requires the provisioned provider. A NICo seed and the site require CAPNICo. The CLI checks that each required chart renders its expected workload or CRD. For a bundle containing CAPNICo, it also checks that the rendered NVKE controller configuration enables the NICo controllers and selects the NICo infrastructure provider. These controllers publish the tenant machines’ TPM endorsement keys for SPIRE attestation. The [schema](../schemas/v1alpha1/install-manifest.schema.yaml) and [signed lab example](../../nvke-install-manifest-poc/demo/testdata/published-install-manifest.yaml) show the on-disk format.

The CLI creates credential Secrets on the target before the corresponding workloads start. PostgreSQL and Temporal share a database password through separate Secrets in their own namespaces. NVKE receives a connection string, and CAPNICo and the tenant controller receive their own credentials. The site spec supplies the effective trust domain and cluster name. The SPIRE settings also use the configured upstream CA and the provisioned seed's TPM endorsement-key hashes. A site controller can bind its advertised SPIRE address to `site.controlPlaneEndpoint`. The CLI uses the control-plane VIP, the single provisioned node, or the resolved site kubeconfig endpoint when NICo allocates that node. All cluster nodes need pull access to the workload image registries. Registry credentials used by the host to fetch the bundle apply to the host only.

When `managementPlane` is present, the CLI installs it using the newly created site's kubeconfig and checks controller health. After a failed site install, correct the failure and rerun the same command with `--resume-site-bundle`. Keep the original site spec, manifest, kubeconfig and adjacent `.install.yaml` handoff. The handoff binds recovery to the live cluster’s kube-system UID and identifies the original seed, site digest, trust domain, cluster name, pinned manifest reference and resolved literal settings. With a seed-only manifest, bootstrap stops after producing the plain site and protected handoff. An external site installer then takes responsibility for the stack and credentials.

Local producer development can use `file:./seed.tar.gz` and the explicit `--allow-unsigned-local-bundles` option. OCI bundles always require a trusted signer. The Colima harness uses a host-scoped HTTP registry exception and offline key verification for its disposable signer.

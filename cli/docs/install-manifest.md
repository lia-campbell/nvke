# Install a site from a release manifest

Use a site spec to describe the machines and cluster identity. Obtain the release's NVKE Install Manifest and the publisher's trusted public key. Keep the key's trust decision independent of the manifest download. Install Helm, Helmfile, cosign and the ordinary bootstrap prerequisites on the host. Colima qualification used Helm 4.2.4, Helmfile 1.8.6 and cosign 2.6.1.

For a manifest with a site bundle, supply the CAPNICo endpoint, organization and token in `NVKECTL_NICO_ENDPOINT`, `NVKECTL_NICO_ORG_ID` and `NVKECTL_NICO_TOKEN`. Set `NVKECTL_NODE_USER` and `NVKECTL_NODE_PASSWORD` for tenant node login. The default NICo API name is `forge`. Supply `NVKECTL_NICO_API_NAME` to select another. The CLI can generate the database password or read it from `NVKECTL_DATABASE_PASSWORD`. Supply credentials through the operator environment and restrict access to it.

```bash
nvkectl bootstrap site -f site.yaml --install-manifest install-manifest.yaml --bundle-key publisher.pub --dry-run
nvkectl bootstrap site -f site.yaml --install-manifest install-manifest.yaml --bundle-key publisher.pub
```

Preflight verifies every named OCI subject, unpacks its sole Helmfile layer and renders the charts with the site's settings before creating the temporary kind cluster. Each descriptor maps every reachable Helm release to a vendored chart path and SHA-256 digest. Required releases include cert-manager, CAPI core and kubeadm, PostgreSQL, Temporal, SPIRE and NVKE. A provisioned seed requires the provisioned provider. A NICo seed and the site require CAPNICo. The CLI checks that each required chart renders its expected workload or CRD. The [schema](../../release/install/manifest.schema.yaml) and [signed lab example](../../release/install/testdata/published-install-manifest.yaml) show the on-disk format.

The CLI creates credential Secrets on the target before the corresponding workloads start. PostgreSQL and Temporal share a database password through separate Secrets in their own namespaces. NVKE receives a connection string, and CAPNICo and the tenant controller receive their own credentials. The site spec supplies the effective trust domain and cluster name. The SPIRE settings also use the configured upstream CA and the provisioned seed's TPM endorsement-key hashes. All cluster nodes need pull access to the workload image registries. Registry credentials used by the host to fetch the bundle apply to the host only.

When `siteBundle` is present, the CLI installs it using the newly created site's kubeconfig and checks controller health. After a failed site install, correct the failure and rerun the same command with `--resume-site-bundle`. Keep the original site spec, manifest, kubeconfig and adjacent `.install.yaml` handoff. The handoff identifies the original seed, site digest, trust domain and cluster name. With a seed-only manifest, bootstrap stops after producing the plain site and protected handoff. An external site installer then takes responsibility for the stack and credentials.

Local producer development can use `file:./seed.tar.gz` and the explicit `--allow-unsigned-local-bundles` option. OCI bundles always require a trusted signer. The Colima harness uses a host-scoped HTTP registry exception and offline key verification for its disposable signer.

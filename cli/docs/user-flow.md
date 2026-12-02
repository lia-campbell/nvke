# Bootstrap a site and create a tenant cluster

Use one `NVKESite` file with `nvkectl bootstrap site`. It describes the machines, network, cluster identity and site-specific install values. Its `spec.install.manifestRef` pins the release’s **NVKEInstallManifest**, which selects the signed software for the seed and optional management plane. The Colima run shows both sides of this contract. The release declares the chart inventory and a default CPU request. The site pins that release and supplies `250m`. [Published install manifest](../../nvke-install-manifest-poc/demo/testdata/published-install-manifest.yaml) · [Completed NVKESite](../../nvke-install-manifest-poc/demo/testdata/colima-site.yaml)

### 1. Obtain the release and its signing key

Use the release’s `nvkectl` binary. Set `INSTALL_MANIFEST_REF` to the SHA-256-pinned verified export file or the signed OCI manifest reference. For an NVKR publication, verify the Run against your release policy and verify the exported manifest for that Release and signer. Obtain the trusted bundle publisher’s public key independently and save it as `publisher.pub`. The Colima producer in this branch can also publish a manifest and signed bundles. [Release verification](../../docs/operate/build-node-images.md) · [Local producer](../../nvke-install-manifest-poc/README.md)

| Manifest field | What bootstrap does with it |
|---|---|
| `siteNodeProvider` | Checks that the declared provider matches the site spec’s effective provider. Use `provisioned` for existing hosts or `nico` for NICo-allocated site nodes. |
| `seed` | Requires this signed Helmfile bundle. It supplies the temporary seed’s NVKE controller, CAPI, cert-manager and infrastructure provider. The seed creates the site. |
| `managementPlane` | When present, installs this bundle on the new site. It supplies the long-lived NVKE controller stack and CAPNICo for tenant machines. A provisioned seed can therefore create a site that serves NICo tenants. |

### 2. Describe the site

For pre-provisioned hosts, put the node names, addresses and applicable TPM endorsement-key thumbprints in `hosts.csv`. Supply the control-plane VIP for a multi-node site and the Kubernetes version supported by your node image.

```bash
nvkectl generate sitespec my-tier0-site --nodes hosts.csv \
  --set "cluster.k8sVersion=$KUBERNETES_VERSION" \
  --set "cluster.controlPlaneVIP=$SITE_VIP" \
  --install-manifest "$INSTALL_MANIFEST_REF" --bundle-key publisher.pub > site.yaml
```

The sample release pre-fills `controllerCPURequest` with `"250m"` under `spec.install.settings`. Keep it or set a different positive Kubernetes quantity. Fill any `value: null` entries before validating the site.

```bash
nvkectl validate sitespec -f site.yaml --bundle-key publisher.pub
```

For a single control-plane node you can omit the VIP. For a NICo-provisioned site, start from the [NICo site spec](../examples/sitespec-nico.yaml). The [site spec guide](sitespec.md) covers network settings, node attestation and upstream SPIRE CA inputs.

### 3. Verify the bundles before creating the seed

Install the bootstrap tools on the operator host, including nerdctl, containerd, kind, kubectl, Helm, Helmfile and cosign. Give the host access to the bundle registry and give the cluster nodes pull access to the workload images. For a manifest with `managementPlane`, supply `NVKECTL_NICO_ENDPOINT`, `NVKECTL_NICO_ORG_ID`, `NVKECTL_NICO_TOKEN`, `NVKECTL_NODE_USER` and `NVKECTL_NODE_PASSWORD` through your credential environment. [Install inputs and trust policy](install-manifest.md)

```bash
nvkectl bootstrap site -f site.yaml --bundle-key publisher.pub --dry-run
```

The dry run verifies every named bundle’s signature and digest, checks each chart against the manifest inventory and renders the required workloads with this site's settings. An invalid management-plane bundle stops bootstrap before it creates kind.

### 4. Bootstrap the site and install the management plane

```bash
nvkectl bootstrap site -f site.yaml --bundle-key publisher.pub
kubectl --kubeconfig my-tier0-site.kubeconfig get nodes
```

Bootstrap installs the seed bundle on kind, provisions the site and writes its kubeconfig and adjacent `.install.yaml` handoff. With `managementPlane` present, it creates the required Secrets on the site, installs the verified bundle through Helmfile and waits for the NVKE controller API. CAPI and cert-manager are installed from the bundles. Protect the kubeconfig, handoff and any emitted etcd encryption key.

### 5. Resume an interrupted install or complete a seed-only handoff

After a site installation failure, use the original inputs and saved kubeconfig to retry on the existing site.

```bash
nvkectl bootstrap site -f site.yaml --bundle-key publisher.pub --resume-site-bundle
```

With a seed-only manifest, a ready Kubernetes site and the protected handoff are the completion point. The operator installs the management software using the separately supplied site artifact and its instructions before connecting the CLI. In either flow, expose the controller API to your operator network according to your site's access policy.

### 6. Point the CLI at the management plane

On the machine the CLI lives on:

```bash
nvkectl config set-site --name my-tier0-site \
  --url "$NVKE_CONTROLLER_URL" \
  --kubeconfig ./my-tier0-site.kubeconfig
nvkectl config view
```

`--url` is the controller's API. Set `NVKE_CONTROLLER_URL` to the reachable controller URL. Use a TLS endpoint for bearer-token authentication outside a trusted lab network. `--kubeconfig` is the site cluster's kubeconfig; `get
providers` and `get kubeconfig` read the cluster directly and need it. Each `set-site` call replaces the whole entry for `--name`, so repeat every setting you want to keep, and makes that site the current one. `nvkectl config use-site <name>` switches between configured sites.

#### Export a site's telemetry

To send the spans and log records of the commands that use this site (`get`,
`create`, `patch`, `delete` and the like) to an OpenTelemetry collector or
backend, add its OTLP/gRPC address to the same `set-site` call:

```bash
nvkectl config set-site --name my-tier0-site \
  --url "$NVKE_CONTROLLER_URL" \
  --kubeconfig ./my-tier0-site.kubeconfig \
  --otlp-endpoint <COLLECTOR_HOST>:4317
```

- **Removing it.** Run `set-site` again without `--otlp-endpoint`.
- **TLS.** The connection uses TLS. For an endpoint without it, use `http://` or
  pass `--otlp-insecure`, which needs `--otlp-endpoint` in the same call.
- **Headers.** They come only from `OTEL_EXPORTER_OTLP_HEADERS` in the shell
  that runs the command and are never stored in the config.
- **A bad endpoint or an unreachable collector.** `set-site` rejects an endpoint
  that is not a usable OTLP/gRPC address with an error and stores nothing. A
  collector that cannot be reached when a command runs does not fail it: the
  command succeeds and logs one warning.
- **Precedence.** The site's endpoint takes precedence over
  `OTEL_EXPORTER_OTLP_ENDPOINT`, which applies to commands that have no site
  endpoint. The `--otlp-endpoint` and `--otlp-insecure` flags of `bootstrap site`
  apply to that command only; the commands above never read them. See
  [Send nvkectl's telemetry to a backend](bootstrap-troubleshooting.md#send-nvkectls-telemetry-to-a-backend)
  for `bootstrap site`.

Controller API commands (`get`/`create`/`patch`/`delete` clusters) use that
kubeconfig to authenticate: they read the audience and mint a TokenRequest for
`nke-clients/nke-client`. The audience comes first from `apiAuth` in the
controller's settings ConfigMap, `nvke-controller-config` (or
`nke-controller-config` on a site that pins the older name), when that section
is enabled. When it is off or absent, as for a controller from before `apiAuth`
became its only source, which read `AUTH_CONFIG_PATH`, the CLI falls back to the
authentication ConfigMap: `nvke-auth-config` first, then `nke-auth-config`,
which a site installed before the `nvke` rename kept. A current chart renders
neither, so the fallback matters only for a site still on an older controller.
Each pair of names is searched in `nvke-controller`, then `nke-controller` for a
site installed before the `nvke` rename, then `cloud-workflow-engine`, and the
first *readable* one is used.

Readable matters because RBAC scoped to `resourceNames` denies the names it does
not grant: a site that grants `get` on its pinned name alone answers Forbidden
for the other. The search moves past such a denial to the next candidate, so a
kubeconfig that can read only the pinned ConfigMap still mints a token.

The CLI sends no bearer token only when nothing readable turns authentication
on; that is read as authentication being off. A denial is not that — it is
kept, and if nothing readable turns authentication on the command fails with it
rather than sending a bare request the controller would reject.

The kubeconfig identity needs `create` on `serviceaccounts/token` for
`nke-client`, and `get` on the controller's settings ConfigMap, plus the
authentication ConfigMap on a site still running an older controller. See
[Configuring NVKE API Authentication](../../controller/docs/configuring-api-authentication.md).

### 7. Check the infrastructure providers

A tenant cluster is created on an infrastructure provider: a controller running
on the site cluster that holds credentials for its backend and creates machines
there. After the management plane is installed, confirm the site can use it:

```bash
nvkectl get providers
```

`get providers` lists each provider the CLI knows about and its state, so you
can tell an uninstalled provider from a misconfigured one before creating a
cluster on it. `CONFIGURED` means the provider's CRDs are established, its
controller is running, and its credentials are in place; it does not prove the
credentials work. Needs `kubectl` on `PATH` and the site kubeconfig from
step 6.

`CREDENTIALS` answers whether they work: it is the provider's own last
credential check, read from the `NicoIdentity` that names its credentials
Secret, and `LAST CHECK` says how long ago that check ran. Look for `CONFIGURED`
with `HEALTHY`. `HEALTHY` means the credentials authenticated recently; it does
not prove that provisioning will succeed. `NO-IDENTITY` and `UNSUPPORTED` mean
nothing is checking the credentials yet; see
[Infrastructure providers](https://github.com/dsx-ai-factory/nvke/blob/main/cli/README.md#infrastructure-providers) for what each
value means.

`nvkectl` only reads this state and never changes it, so it makes no difference
whether Helm, Argo CD, or a person applied the provider — the same command
reports it either way. On a site managed by Argo CD, that makes `get providers`
the check that what Argo synced is something a provider can actually use.

### 8. Register release inputs and create a tenant cluster

Obtain the MachineImage, ClusterRelease and NodePoolRelease files from your release owner. Register them once on a new management plane. Choose a tenant spec with the matching versions, NICo identifiers and available node types. The layout for a NICo tenant is shown in the [example request](../examples/nico-cluster.yaml).

```bash
nvkectl create machineimage -f releases/machineimage.yaml
nvkectl create clusterrelease -f releases/clusterrelease.yaml
nvkectl create nodepoolrelease -f releases/nodepoolrelease.yaml
nvkectl create cluster -f tenant.yaml
```

The request starts provisioning asynchronously. A local simulation needs NICo Simulator running at the configured endpoint before this step.

### 9. Watch it come up

```bash
nvkectl get clusters
nvkectl get clusters <cluster-name>
nvkectl get clusters <cluster-name> -o yaml
```

### 10. Get the tenant cluster's kubeconfig

```bash
nvkectl get kubeconfig <cluster-name> --output-file ./tenant.kubeconfig
```

Without `--output-file`, the kubeconfig is written to stdout. This reads the
site cluster directly, the same as `get providers`, so it needs the site
kubeconfig from step 6.

### 11. Patch the tenant cluster

```bash
# Bump the Kubernetes version
nvkectl patch cluster my-cluster --patch 'controlPlaneKubernetesVersion: 1.31.0'

# From a patch file
nvkectl patch cluster my-cluster --patch-file patch.yaml
```

Only the fields in the patch document are changed. `nvkectl patch cluster
--help` covers `--patch`, `--patch-file`, and field clearing in full.

### 12. Add a node pool

```bash
nvkectl create nodepool -f pool.yaml

# or from stdin
cat pool.yaml | nvkectl create nodepool -f -
```

The spec is a `CreateNodePoolRequest`; the schema is served at `/api/docs` on
the management plane. A file holding several documents is rejected; create one
pool per invocation.

`name`, `nodeNamePrefix`, `desiredNodeCount` and `clusterID` are required;
`nvkectl get clusters <name>` reports the cluster's ID. A pool carries the
same `nico` or `infra` payload as its cluster, and that is where the node type
is chosen. `nvkectl create nodepool` adds workers; the control plane is managed
through the cluster's `controlPlaneConfig`.

[examples/nico-mock-nodepool.yaml](https://github.com/dsx-ai-factory/nvke/blob/main/cli/examples/nico-mock-nodepool.yaml) is a
starting point. Provisioning is asynchronous, the same as cluster creation.

### 13. Scale a node pool

```bash
nvkectl patch nodepool <nodepool-name> --cluster <cluster-name> --patch 'desiredNodeCount: 8'

# From a file ('-' reads stdin)
nvkectl patch nodepool <nodepool-name> --cluster <cluster-name> --patch-file patch.yaml
```

Node pool names are unique within a cluster, so `--cluster` is what decides
which pool is scaled. `desiredNodeCount` is the only field this command
supports today; the API accepts more, but anything else is rejected before the
request is sent.

Scaling is asynchronous: the command returns once the controller has recorded the change,
and the management plane provisions or tears down nodes to match it. A rejected
scale-up, such as one the cluster's pod CIDR has no room for, is reported with
the controller's own message. There is no confirmation prompt. A lower count removes
only pending nodes that provisioning has not started; running nodes stay until you
delete them.


### 14. Delete a node pool

```bash
nvkectl delete nodepool <nodepool-name> --cluster <cluster-name>
```

Node pool names are unique within a cluster, so `--cluster` is what decides
which pool is resolved. Deletion is asynchronous and the nodes are drained
before removal; run `nvkectl get nodepools --cluster <cluster-name>` to check
on it. On a management plane with the control-plane controller off, deleting a
cluster's last joined control-plane node pool is rejected with the NVKE controller's own
message — delete the cluster instead.

### 15. Delete the tenant cluster

```bash
nvkectl delete cluster <cluster-name>
```

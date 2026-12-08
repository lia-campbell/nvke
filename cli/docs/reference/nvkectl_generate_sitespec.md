> **Generated file -- do not edit.** This page is written from the nvkectl
> command tree in `cli/internal/nvkectl`. To change what it says, change the
> command's own metadata -- its Short, Long, Example, Args, Aliases, deprecation
> notice or flag usage strings -- and run `make -C cli docs`. An edit made here
> is lost on the next run, and `make -C cli docs-check` fails until the
> committed pages match the tree again.

## nvkectl generate sitespec

Generate a site spec file for a tier-0 cluster

### Required options

`--nodes`

### Synopsis

Write a complete site spec for "nvkectl bootstrap site" to standard output.

The hosts come from a CSV so a real site can be described without repeating a
flag per machine. With --install-manifest, supply the digest-pinned OCI or local file
reference verified by nvkr release export verify. Keep a local file relative to the
generated NVKESite. Older NVKE-signed OCI manifests require --bundle-key. Fill in any null values under
spec.install.settings before validating or bootstrapping the site.

The CSV needs a header naming its columns, in any order. name and ip are
required; tpm_ek_thumbprint is optional per row and enables TPM attestation for
that host.

```
name,ip,tpm_ek_thumbprint
cp-01,10.10.50.2,0000000000000000000000000000000000000000000000000000000000000000
cp-02,10.10.50.3,
cp-03,10.10.50.4,
```

Anything the CSV does not cover is set with --set, using the same field paths
the file itself uses. Run with an unknown path to list them.

The generated file depends only on the arguments given: unlike bootstrap site,
this command ignores the inventory environment variables, so a site spec never
carries a value nobody typed.

```
nvkectl generate sitespec <cluster-name> [flags]
```

### Examples

```
  # Generate a site spec and bootstrap from it
  nvkectl generate sitespec my-tier0-site --nodes hosts.csv \
    --set cluster.controlPlaneVIP=10.10.50.10 > sitespec.yaml
  nvkectl bootstrap site -f sitespec.yaml

  # Override fields the CSV does not carry
  nvkectl generate sitespec my-tier0-site --nodes hosts.csv \
    --set cluster.controlPlaneVIP=10.10.50.10 \
    --set cluster.podCidr=10.244.0.0/16 > sitespec.yaml
```

### Options

```
      --bundle-key string                 Trusted cosign public key for OCI role bundles and legacy NVKE-signed OCI manifests
      --bundle-offline-key[=true|false]   Verify signatures using the supplied key without a transparency log (private registry)
      --bundle-plain-http strings         Allow HTTP for these OCI registry hosts
  -h, --help[=true|false]                 help for sitespec
      --install-manifest string           Digest-pinned OCI manifest or verified file:./path@sha256:<digest> for this site
      --nodes string                      Path to the node CSV, or '-' to read standard input (required)
      --set stringArray                   Set a field, as path=value. Repeatable. Accepts: cluster.cniName, cluster.cniVersion, cluster.controlPlaneVIP, cluster.etcdEncryption, cluster.k8sVersion, cluster.kubeletConfig.systemReservedMemory, cluster.nodeAgentPort, cluster.podCidr, cluster.serviceCidr, clusterName, spire.trustDomain, spire.upstreamCA
```

### Options inherited from parent commands

```
      --json-logs[=true|false]   Emit logs as JSON
      --site string              Override the active site for this invocation
  -v, --verbose[=true|false]     Enable debug logging
```

### SEE ALSO

* [nvkectl generate](nvkectl_generate.md)	 - Generate NVKE configuration files


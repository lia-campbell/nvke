# NVKE release export specs

NVKR's proposed ADR-33 defines how a root Definition selects a pinned `ReleaseExport`. These NVKE-owned specs generate an `NVKEInstallManifest`. Operators pass the rendered manifest to the CLI. [ADR-33](https://github.com/dsx-ai-factory/nvkr/pull/606) · [Output schema](../../cli/schemas/v1alpha1/install-manifest.schema.yaml)

| Site node provider | Seed only | Seed and management plane |
|---|---|---|
| Provisioned | [provisioned-seed.yaml](provisioned-seed.yaml) | [provisioned-full.yaml](provisioned-full.yaml) |
| NICo | [nico-seed.yaml](nico-seed.yaml) | [nico-full.yaml](nico-full.yaml) |

Each root Definition supplies its provider's `nvke-seed-bundle` output. A full install also requires `nvke-site-bundle`. Each output supplies its OCI repository (`ociURL`) and OCI manifest digest (`digest`). The template owns the remaining fields, including install-time bindings and release defaults. Production full specs leave the controller CPU request open for the operator. The Colima spec defaults it to `250m`. The producer checks chart provenance before packaging. The CLI verifies the role bundle and checks its actual Helmfile graph and required rendered workloads.

For hosted integration, add an `export-file/v1` lock entry in NVKR for each selected spec and another named `nvke-install-schema` for the JSON Schema at `cli/schemas/v1alpha1/install-manifest.schema.yaml` (draft 2020-12). Pin the NVKE source, commit, file path and file SHA-256. Read the source revision with `git rev-parse HEAD` and the file digests with `shasum -a 256 release/exports/*.yaml cli/schemas/v1alpha1/install-manifest.schema.yaml`. Select the spec pin in the root Definition's `exports` list. For example, with a spec pin named `nvke-provisioned-full`:

```yaml
exports:
  - name: nvke-provisioned-full
    spec: {pin: nvke-provisioned-full}
```

ADR-33 delivers the YAML and its Sigstore verification bundle as a Run artifact. Verify the Release under your policy, then verify the export for that Release, identity and issuer. Archive the verified file and proof for retries. NVKE also supports OCI delivery of the manifest when a publisher provides it. The Colima recipe includes a lab storage chart, and its export supplies the lab setting defaults. [Operator handoff](../../cli/docs/install-manifest.md) · [Colima spec](../../nvke-install-manifest-poc/demo/exports/colima-full.yaml)

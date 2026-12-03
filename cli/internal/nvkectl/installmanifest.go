// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package nvkectl

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/dsx-ai-factory/nvke/cli/internal/bootstrap/installbundle"
	"github.com/dsx-ai-factory/nvke/cli/internal/bootstrap/sitespec"
)

func bindReleaseTrust(cmd *cobra.Command, t *installbundle.Trust) {
	cmd.Flags().StringVar(&t.Key, "bundle-key", "", "Trusted cosign public key for OCI role bundles and legacy NVKE-signed OCI manifests")
	cmd.Flags().StringSliceVar(&t.PlainHTTP, "bundle-plain-http", nil, "Allow HTTP for these OCI registry hosts")
	cmd.Flags().BoolVar(&t.OfflineKey, "bundle-offline-key", false, "Verify signatures using the supplied key without a transparency log (private registry)")
}

func readInstallManifest(ctx context.Context, spec *sitespec.SiteSpec, local string, trust installbundle.Trust) (installbundle.Manifest, error) {
	provider := "provisioned"
	if spec.IsNico() {
		provider = "nico"
	}
	if spec.Install == nil {
		return installbundle.Load(local, provider)
	}
	if local != "" {
		return installbundle.Manifest{}, errors.New("choose one install source: NVKESite spec.install.manifestRef or --install-manifest")
	}
	trust.ManifestDir = spec.ResolvePath(".")
	return installbundle.FetchManifest(ctx, spec.Install.ManifestRef, provider, trust)
}

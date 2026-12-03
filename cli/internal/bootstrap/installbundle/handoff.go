// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package installbundle

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/dsx-ai-factory/nvke/cli/internal/bootstrap/untaint"
	"github.com/dsx-ai-factory/nvke/cli/internal/util"
)

type handoff struct {
	ManifestRef    string `yaml:"manifestRef,omitempty"`
	SettingsDigest string `yaml:"settingsDigest,omitempty"`
	ClusterUID     string `yaml:"clusterUID"`
	Version        int    `yaml:"contractVersion"`
	Kubeconfig     string `yaml:"kubeconfig"`
	SeedDigest     string `yaml:"seedDigest"`
	SiteDigest     string `yaml:"siteDigest,omitempty"`
	ClusterName    string `yaml:"clusterName"`
	TrustDomain    string `yaml:"trustDomain"`
}

func siteHandoff(ctx context.Context, kube string, m Manifest, i Inputs) (handoff, error) {
	abs, err := filepath.Abs(kube)
	if err != nil {
		return handoff{}, err
	}
	client, err := untaint.NewClient(abs)
	if err != nil {
		return handoff{}, err
	}
	system, err := client.CoreV1().Namespaces().Get(ctx, "kube-system", meta.GetOptions{})
	if err != nil {
		return handoff{}, err
	}
	if system.UID == "" {
		return handoff{}, errors.New("site has no kube-system identity")
	}
	h := handoff{ClusterUID: string(system.UID), Version: 1, Kubeconfig: abs, SeedDigest: m.Seed.Digest, ClusterName: i.Site.ClusterName, TrustDomain: i.Domain}
	if i.Site.Install != nil {
		h.ManifestRef = i.Site.Install.ManifestRef
	}
	bindings, err := m.literalBindings()
	if err != nil {
		return handoff{}, err
	}
	if len(bindings) > 0 {
		// The signed subject identifies each binding's role. A local manifest must bind the roles here.
		var digestInput any = bindings
		if h.ManifestRef == "" {
			roles := map[string][]Binding{"seed": m.Seed.Settings}
			if m.ManagementPlane != nil {
				roles["managementPlane"] = m.ManagementPlane.Settings
			}
			digestInput = roles
		}
		data, err := json.Marshal(digestInput)
		if err != nil {
			return handoff{}, err
		}
		h.SettingsDigest = fmt.Sprintf("sha256:%x", sha256.Sum256(data))
	}
	if m.ManagementPlane != nil {
		h.SiteDigest = m.ManagementPlane.Digest
	}
	return h, err
}

func WriteHandoff(ctx context.Context, kube string, m Manifest, i Inputs) error {
	h, err := siteHandoff(ctx, kube, m, i)
	if err != nil {
		return err
	}
	b, err := yaml.Marshal(h)
	if err != nil {
		return err
	}
	return util.WritePrivateFile(kube+".install.yaml", b)
}

func CheckHandoff(ctx context.Context, kube string, m Manifest, i Inputs) error {
	want, err := siteHandoff(ctx, kube, m, i)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(kube + ".install.yaml")
	if err != nil {
		return err
	}
	var got handoff
	if err = decode(b, &got); err != nil {
		return err
	}
	if got != want {
		return errors.New("saved site handoff differs from requested site, release or install settings")
	}
	return nil
}

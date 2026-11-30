// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package installbundle

import (
	"errors"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/dsx-ai-factory/nvke/cli/internal/util"
)

type handoff struct {
	Version     int    `yaml:"contractVersion"`
	Kubeconfig  string `yaml:"kubeconfig"`
	SeedDigest  string `yaml:"seedDigest"`
	SiteDigest  string `yaml:"siteDigest,omitempty"`
	ClusterName string `yaml:"clusterName"`
	TrustDomain string `yaml:"trustDomain"`
}

func siteHandoff(kube string, m Manifest, i Inputs) (handoff, error) {
	abs, err := filepath.Abs(kube)
	h := handoff{Version: 1, Kubeconfig: abs, SeedDigest: m.Seed.Digest, ClusterName: i.Site.ClusterName, TrustDomain: i.Domain}
	if m.Site != nil {
		h.SiteDigest = m.Site.Digest
	}
	return h, err
}

func WriteHandoff(kube string, m Manifest, i Inputs) error {
	h, err := siteHandoff(kube, m, i)
	if err != nil {
		return err
	}
	b, err := yaml.Marshal(h)
	if err != nil {
		return err
	}
	return util.WritePrivateFile(kube+".install.yaml", b)
}

func CheckHandoff(kube string, m Manifest, i Inputs) error {
	want, err := siteHandoff(kube, m, i)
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
		return errors.New("saved site handoff differs from requested site or bundle digest")
	}
	return nil
}

// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package sitespec

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

const siteVersion = "nvke.nvidia.com/v1alpha1"

// SiteInstall selects the published release and supplies its named install settings.
type SiteInstall struct {
	ManifestRef string           `yaml:"manifestRef"`
	Settings    []InstallSetting `yaml:"settings,omitempty"`
}

// InstallSetting supplies a YAML scalar for a release-declared input.
type InstallSetting struct {
	Name  string `yaml:"name"`
	Value any    `yaml:"value"`
}

type siteDocument struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Cluster yaml.Node    `yaml:"cluster"`
		Infra   yaml.Node    `yaml:"infra,omitempty"`
		Spire   yaml.Node    `yaml:"spire,omitempty"`
		Install *SiteInstall `yaml:"install"`
	} `yaml:"spec"`
}

// RenderSite returns a versioned NVKESite with the annotated cluster configuration.
func (spec *SiteSpec) RenderSite(install SiteInstall) ([]byte, error) {
	inventory := *spec
	inventory.Install = nil
	rendered, err := inventory.Render()
	if err != nil {
		return nil, err
	}
	var site siteDocument
	if err := yaml.Unmarshal(rendered, &site.Spec); err != nil {
		return nil, err
	}
	site.APIVersion, site.Kind, site.Metadata.Name = siteVersion, "NVKESite", spec.ClusterName
	site.Spec.Install = &install
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(site); err != nil {
		return nil, err
	}
	return buf.Bytes(), enc.Close()
}

func readSite(data []byte, v *viper.Viper) (*SiteInstall, error) {
	if err := v.ReadConfig(bytes.NewReader(data)); err != nil {
		return nil, err
	}
	if !v.InConfig("kind") && !v.InConfig("apiVersion") {
		return nil, nil
	}
	var site siteDocument
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&site); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("expected exactly one NVKESite document")
	}
	if site.Kind != "NVKESite" || site.APIVersion != siteVersion || site.Metadata.Name == "" {
		return nil, errors.New("invalid NVKESite identity or version")
	}
	if site.Spec.Install == nil || site.Spec.Install.ManifestRef == "" {
		return nil, errors.New("NVKESite requires spec.install.manifestRef")
	}
	install := site.Spec.Install
	// Reuse the existing site decoder, environment bindings and relative path handling.
	fields := map[string]yaml.Node{"cluster": site.Spec.Cluster}
	if !site.Spec.Infra.IsZero() {
		fields["infra"] = site.Spec.Infra
	}
	if !site.Spec.Spire.IsZero() {
		fields["spire"] = site.Spec.Spire
	}
	body, err := yaml.Marshal(fields)
	if err != nil {
		return nil, err
	}
	if err := v.ReadConfig(bytes.NewReader(body)); err != nil {
		return nil, fmt.Errorf("NVKESite spec: %w", err)
	}
	v.Set(pathClusterName, site.Metadata.Name)
	return install, nil
}

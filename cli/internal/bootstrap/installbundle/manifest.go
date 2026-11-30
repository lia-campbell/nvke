// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

// Package installbundle verifies and installs digest-addressed NVKE controller bundles.
package installbundle

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
	"oras.land/oras-go/v2/registry"
)

type Manifest struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	ContractVersion int         `yaml:"contractVersion"`
	Provider        string      `yaml:"capiInfraProvider"`
	Seed            Descriptor  `yaml:"seedBundle"`
	Site            *Descriptor `yaml:"siteBundle,omitempty"`
}
type Descriptor struct {
	BundleInfo     string               `yaml:"bundleInfo,omitempty"`
	DeploymentTool string               `yaml:"deploymentTool"`
	Location       string               `yaml:"location"`
	Digest         string               `yaml:"digest"`
	Components     map[string]Component `yaml:"components"`
	Settings       []Binding            `yaml:"installTimeSettings"`
}
type Component struct {
	Chart  string `yaml:"chart"`
	Digest string `yaml:"digest"`
}
type Binding struct {
	From string `yaml:"from"`
	To   struct {
		Component string `yaml:"component"`
		Path      string `yaml:"path"`
	} `yaml:"to"`
}

var (
	sha256Digest = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
	identifier   = regexp.MustCompile("^[a-z0-9]([-a-z0-9]*[a-z0-9])?$")
	localPath    = regexp.MustCompile("^[.]/[a-zA-Z0-9._/-]+$")
)

func safeFile(s string) bool {
	return localPath.MatchString(s) && "./"+path.Clean(s) == s && !strings.HasPrefix(s, "./../") && s != "./.."
}

func decode(data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return err
	}
	var next any
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		return errors.New("expected exactly one YAML document")
	}
	return nil
}

func Load(filename, provider string) (Manifest, error) {
	var m Manifest
	b, err := os.ReadFile(filename)
	if err != nil {
		return m, err
	}
	if err = decode(b, &m); err != nil {
		return m, err
	}
	if m.APIVersion != "nvke.nvidia.com/v1alpha1" || m.Kind != "NVKEInstallManifest" || m.ContractVersion != 1 || !identifier.MatchString(m.Metadata.Name) {
		return m, errors.New("invalid NVKEInstallManifest identity or version")
	}
	if m.Provider != provider {
		return m, fmt.Errorf("seed provider %q does not match site spec provider %q", m.Provider, provider)
	}
	if err = m.Seed.validate("seed", provider); err != nil {
		return m, err
	}
	if m.Site != nil {
		err = m.Site.validate("site", provider)
	}
	return m, err
}

func (d Descriptor) validate(role, provider string) error {
	repo := strings.TrimPrefix(d.Location, "oci://")
	ref, err := registry.ParseReference(repo)
	local := strings.TrimPrefix(d.Location, "file:")
	localArchive := local != d.Location && safeFile(local) && path.Dir(local) == "." && strings.HasSuffix(local, ".tar.gz")
	if (!localArchive && (repo == d.Location || err != nil || ref.Reference != "")) || d.DeploymentTool != "helmfile" || !sha256Digest.MatchString(d.Digest) {
		return fmt.Errorf("%s: expected Helmfile, an OCI repository and a sha256 subject", role)
	}
	required := []string{"cert-manager", "capi-core", "capi-bootstrap", "capi-control-plane", "postgres", "temporal", "spire", "spire-crds", "nvke-controller"}
	infra := "capnico"
	if role == "seed" && provider == "provisioned" {
		infra = "provisioned-provider"
	}
	for _, excluded := range []string{"nico-sim", "nico-simulator", "capnico", "provisioned-provider"} {
		if _, present := d.Components[excluded]; present && excluded != infra {
			return fmt.Errorf("%s bundle must exclude component %q", role, excluded)
		}
	}
	for _, name := range append(required, infra) {
		if _, ok := d.Components[name]; !ok {
			return fmt.Errorf("%s bundle missing required component %q", role, name)
		}
	}
	for name, c := range d.Components {
		if !identifier.MatchString(name) || !safeFile(c.Chart) || !strings.HasSuffix(c.Chart, ".tgz") || !sha256Digest.MatchString(c.Digest) {
			return fmt.Errorf("invalid chart descriptor for %s/%s", role, name)
		}
	}
	seen := map[string]bool{}
	for _, b := range d.Settings {
		target := b.To.Component + "." + b.To.Path
		allowed := map[string]string{"spire.global.spire.clusterName": "clusterName", "spire.global.spire.trustDomain": "spire.trustDomain", "nvke-controller.spiffe.trustDomain": "spire.trustDomain"}
		if role == "site" {
			allowed["nvke-controller.spiffe.spire.serverAddress"] = "site.controlPlaneEndpoint"
		}
		source, ok := allowed[target]
		if !ok || b.From != source || seen[target] {
			return fmt.Errorf("%s: unsupported or duplicate binding %s -> %s", role, b.From, target)
		}
		seen[target] = true
	}
	return nil
}

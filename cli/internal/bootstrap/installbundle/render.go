// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package installbundle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"
	syaml "k8s.io/apimachinery/pkg/util/yaml"
)

// These workloads are checked in the rendered chart, before a seed exists.
// The chart archive identity alone cannot distinguish an empty or disabled controller.
var requiredResources = map[string]string{
	"cert-manager": "Deployment/cert-manager", "capi-core": "Deployment/capi-controller-manager",
	"capi-bootstrap":       "Deployment/capi-kubeadm-bootstrap-controller-manager",
	"capi-control-plane":   "Deployment/capi-kubeadm-control-plane-controller-manager",
	"provisioned-provider": "Deployment/provisioned-controller-manager", "capnico": "Deployment/controller-manager",
	"nvke-controller": "Deployment/nvke-controller", "postgres": "Deployment/postgres-postgresql",
	"spire": "StatefulSet/spire-server", "temporal": "Deployment/temporal-frontend",
	"spire-crds": "CustomResourceDefinition/clusterspiffeids.spire.spiffe.io",
}

func (b *Verified) ValidateRender(ctx context.Context, i Inputs) error {
	for _, l := range b.levels {
		for _, r := range l.releases {
			if err := b.renderRelease(ctx, r, i); err != nil {
				return fmt.Errorf("%s/%s: %w", b.role, r.Name, err)
			}
		}
	}
	return nil
}

func (b *Verified) renderRelease(ctx context.Context, r release, i Inputs) error {
	raw, err := os.ReadFile(filepath.Join(b.directory, r.Chart))
	if err != nil {
		return err
	}
	remaining := int64(maxBundleSize)
	if err := checkChart(raw, &remaining, 0); err != nil {
		return err
	}
	args := []string{"template", r.Name, r.Chart, "--include-crds", "--namespace", r.Namespace}
	for _, file := range r.Values {
		args = append(args, "-f", file)
	}
	values, e := yaml.Marshal(b.overrides(r.Name, i))
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(b.directory), "values-*.yaml")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(values)
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	cmd := exec.CommandContext(ctx, "helm", append(args, "-f", f.Name())...)
	cmd.Dir = b.directory
	cmd.Env = toolEnv(b.directory)
	cmd.Stderr = os.Stderr
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	if e = cmd.Start(); e != nil {
		return e
	}
	expected := requiredResources[r.Name]
	found := false
	_, usesNICo := b.descriptor.Components["capnico"]
	needsNICoConfig := r.Name == "nvke-controller" && usesNICo
	var nicoConfigFound bool
	dec := syaml.NewYAMLOrJSONDecoder(pipe, 4096)
	for {
		var obj struct {
			Kind     string
			Data     json.RawMessage
			Metadata struct {
				Name        string
				Annotations map[string]string
			}
		}
		e = dec.Decode(&obj)
		if errors.Is(e, io.EOF) {
			e = nil
			break
		}
		if e != nil {
			break
		}
		hook := obj.Metadata.Annotations["helm.sh/hook"]
		if hook != "" && hook != "test" && hook != "test-success" {
			e = fmt.Errorf("unsupported Helm hook %q", hook)
			break
		}
		if needsNICoConfig && obj.Kind == "ConfigMap" && obj.Metadata.Name == "nvke-controller-config" {
			if e = checkNICoConfig(obj.Data); e != nil {
				break
			}
			nicoConfigFound = true
		}
		if obj.Kind+"/"+obj.Metadata.Name == expected {
			found = true
		}
	}
	if e != nil {
		_ = pipe.Close()
	}
	wait := cmd.Wait()
	if e != nil {
		return e
	}
	if wait != nil {
		return wait
	}
	if needsNICoConfig && !nicoConfigFound {
		return errors.New("missing rendered NVKE controller configuration for CAPNICo")
	}
	if expected != "" && !found {
		return fmt.Errorf("chart does not render required %s", expected)
	}
	return nil
}

// CAPNICo can allocate machines without the NVKE controllers that admit their TPM keys.
func checkNICoConfig(data json.RawMessage) error {
	var files map[string]string
	if err := json.Unmarshal(data, &files); err != nil {
		return err
	}
	var config struct {
		Enabled   bool     `yaml:"nicoControllersEnabled"`
		Providers []string `yaml:"supportedInfraProviders"`
	}
	if err := yaml.Unmarshal([]byte(files["config.yaml"]), &config); err != nil {
		return err
	}
	if !config.Enabled || !slices.Contains(config.Providers, "nico") {
		return errors.New("CAPNICo requires nicoControllersEnabled and the nico provider in nvke-controller-config")
	}
	return nil
}

func toolEnv(home string) []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "HELMFILE_DISABLE_INSECURE_FEATURES=true", "HELM_NO_PLUGINS=1"}
}

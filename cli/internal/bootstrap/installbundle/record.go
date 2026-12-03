// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package installbundle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

func (b *Verified) checkRecord() error {
	file := b.descriptor.BundleInfo
	if file == "" {
		file = "bundle-info.yaml"
		if _, err := os.Stat(filepath.Join(b.directory, file)); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	if !safeFile("./"+file) || !strings.HasSuffix(file, ".yaml") {
		return errors.New("invalid bundleInfo path")
	}
	data, err := os.ReadFile(filepath.Join(b.directory, file))
	if err != nil {
		return err
	}
	var record struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string
		Build      struct {
			Deployer string
			Settings struct {
				VendorCharts bool `yaml:"vendorCharts"`
			}
		}
		Layout struct {
			Entrypoint string
			Releases   []struct{ Name, Namespace, Component string }
		}
	}
	if err = yaml.Unmarshal(data, &record); err != nil {
		return err
	}
	if record.Kind == "" || record.APIVersion == "" {
		return errors.New("missing build record type")
	}
	if record.APIVersion != "aicr.run/v1" || record.Kind != "BundleInfo" {
		return nil
	}
	if record.Build.Deployer != "helmfile" || !record.Build.Settings.VendorCharts || record.Layout.Entrypoint != "helmfile.yaml" {
		return errors.New("AICR build record does not describe vendored Helmfile content")
	}
	remaining := map[string]string{}
	for _, l := range b.levels {
		for _, r := range l.releases {
			remaining[r.Name] = r.Namespace
		}
	}
	for _, r := range record.Layout.Releases {
		if r.Component == "" || remaining[r.Name] != r.Namespace || r.Namespace == "" {
			return fmt.Errorf("AICR build record mismatch for release %q", r.Name)
		}
		delete(remaining, r.Name)
	}
	if len(remaining) > 0 {
		return errors.New("AICR build record omits releases")
	}
	return nil
}

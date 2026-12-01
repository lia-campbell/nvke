// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package installbundle

import (
	"fmt"
	"regexp"

	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/dsx-ai-factory/nvke/cli/internal/bootstrap/sitespec"
)

var (
	settingName  = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]{0,62}$")
	serviceName  = regexp.MustCompile("^[a-zA-Z0-9._-]{0,128}$")
	literalTypes = map[string]string{
		"resources.requests.cpu": "quantity", "resources.requests.memory": "quantity",
		"serviceMonitor.enabled": "boolean", "nodeAgent.readiness.jitter": "fraction",
		"tracing.serviceName": "string",
	}
)

func validLiteral(kind string, value any) bool {
	switch kind {
	case "quantity":
		s, ok := value.(string)
		q, err := resource.ParseQuantity(s)
		return ok && err == nil && q.Sign() > 0
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "fraction":
		switch n := value.(type) {
		case int:
			return n == 0 || n == 1
		case float64:
			return n >= 0 && n <= 1
		}
	case "string":
		s, ok := value.(string)
		return ok && serviceName.MatchString(s)
	}
	return false
}

func (m *Manifest) literalBindings() ([]*Binding, error) {
	var bindings []*Binding
	seen := map[string]bool{}
	for _, role := range []*Descriptor{&m.Seed, m.ManagementPlane} {
		if role == nil {
			continue
		}
		for idx := range role.Settings {
			b := &role.Settings[idx]
			if b.From != "constant" {
				continue
			}
			if seen[b.Name] {
				return nil, fmt.Errorf("duplicate install setting declaration %q", b.Name)
			}
			seen[b.Name] = true
			bindings = append(bindings, b)
		}
	}
	return bindings, nil
}

// SiteSettings returns literal inputs in release order, including any published defaults.
func (m *Manifest) SiteSettings() ([]sitespec.InstallSetting, error) {
	bindings, err := m.literalBindings()
	if err != nil {
		return nil, err
	}
	var settings []sitespec.InstallSetting
	for _, b := range bindings {
		settings = append(settings, sitespec.InstallSetting{Name: b.Name, Value: b.Default})
	}
	return settings, nil
}

// ResolveSettings validates operator inputs and places each effective value in its role binding.
func (m *Manifest) ResolveSettings(settings []sitespec.InstallSetting) error {
	bindings, err := m.literalBindings()
	if err != nil {
		return err
	}
	values := make(map[string]any, len(settings))
	for _, setting := range settings {
		if _, ok := values[setting.Name]; ok {
			return fmt.Errorf("duplicate install setting %q", setting.Name)
		}
		values[setting.Name] = setting.Value
	}
	resolved := make([]any, len(bindings))
	for idx, binding := range bindings {
		effective := binding.Default
		if value, ok := values[binding.Name]; ok {
			effective = value
			delete(values, binding.Name)
		}
		if effective == nil {
			return fmt.Errorf("install setting %q requires a value (%s)", binding.Name, binding.Type)
		}
		if !validLiteral(binding.Type, effective) {
			return fmt.Errorf("install setting %q requires a valid %s", binding.Name, binding.Type)
		}
		resolved[idx] = effective
	}
	for name := range values {
		return fmt.Errorf("unknown install setting %q", name)
	}
	for idx, binding := range bindings {
		binding.Value = resolved[idx]
	}
	return nil
}

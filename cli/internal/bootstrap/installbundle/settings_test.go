// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package installbundle

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dsx-ai-factory/nvke/cli/internal/bootstrap/sitespec"
)

func TestInstallSettingReachesChart(t *testing.T) {
	m, err := Load("../../../../nvke-install-manifest-poc/demo/testdata/published-install-manifest.yaml", "provisioned")
	if err != nil {
		t.Fatal(err)
	}
	settings, err := m.SiteSettings()
	if err != nil || len(settings) != 1 || settings[0].Name != "controllerCPURequest" || settings[0].Value != nil {
		t.Fatalf("generated placeholders: %+v, %v", settings, err)
	}
	if err := m.ResolveSettings(nil); err == nil {
		t.Fatal("unfilled release accepted")
	}
	site, err := sitespec.LoadDescription("../../../../nvke-install-manifest-poc/demo/testdata/colima-site.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if site.Install == nil {
		t.Fatal("Colima NVKESite has no install configuration")
	}
	if err := m.ResolveSettings(site.Install.Settings); err != nil {
		t.Fatal(err)
	}
	inputs := Inputs{Site: site}
	for _, role := range []struct {
		name string
		desc Descriptor
		want any
	}{
		{"seed", m.Seed, nil},
		{"site", *m.ManagementPlane, map[string]any{"requests": map[string]any{"cpu": "250m"}}},
	} {
		v := Verified{role: role.name, descriptor: role.desc}
		if got := v.overrides("nvke-controller", inputs)["resources"]; !reflect.DeepEqual(got, role.want) {
			t.Errorf("%s resources: %#v", role.name, got)
		}
	}
}

func TestLiteralScalarTypes(t *testing.T) {
	for _, test := range []struct {
		path, kind string
		value      any
		valid      bool
	}{
		{"tracing.serviceName", "string", "", true},
		{"tracing.serviceName", "string", "{{ .Release }}", false},
		{"nodeAgent.readiness.jitter", "fraction", 0, true},
		{"nodeAgent.readiness.jitter", "fraction", 1.1, false},
		{"serviceMonitor.enabled", "boolean", false, true},
		{"serviceMonitor.enabled", "boolean", "false", false},
		{"resources.requests.cpu", "quantity", "0", false},
		{"resources.requests.cpu", "quantity", 250, false},
		{"resources.requests.memory", "quantity", "256Mi", true},
		{"image.repository", "string", "example", false},
		{"spiffe.trustDomain", "string", "forged", false},
		{"resources.requests.cpu", "string", "250m", false},
	} {
		m, err := Load("../../../../nvke-install-manifest-poc/demo/testdata/published-install-manifest.yaml", "provisioned")
		if err != nil {
			t.Fatal(err)
		}
		b := Binding{From: "constant", Name: "example", Type: test.kind, Value: test.value}
		b.To.Component, b.To.Path = "nvke-controller", test.path
		m.Seed.Settings = append(m.Seed.Settings, b)
		err = m.Seed.validate("seed", "provisioned")
		if (err == nil) != test.valid {
			t.Errorf("%s = %#v: %v", test.path, test.value, err)
			continue
		}
		if err != nil {
			continue
		}
		v := Verified{role: "seed", descriptor: m.Seed}
		var got any = v.overrides("nvke-controller", Inputs{Site: &sitespec.SiteSpec{}})
		for _, key := range strings.Split(test.path, ".") {
			got = got.(map[string]any)[key]
		}
		if !reflect.DeepEqual(got, test.value) {
			t.Errorf("type/value lost for %s: %#v", test.path, got)
		}
	}
}

func TestRejectInvalidSiteSettings(t *testing.T) {
	for _, s := range [][]sitespec.InstallSetting{
		{{Name: "other", Value: "250m"}},
		{{Name: "controllerCPURequest", Value: map[string]any{"cpu": "250m"}}},
		{{Name: "controllerCPURequest", Value: "250m"}, {Name: "controllerCPURequest", Value: "500m"}},
		{{Name: "controllerCPURequest", Value: nil}},
	} {
		m, err := Load("../../../../nvke-install-manifest-poc/demo/testdata/published-install-manifest.yaml", "provisioned")
		if err != nil {
			t.Fatal(err)
		}
		if err = m.ResolveSettings(s); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}

func TestReleaseLiteralDefaultsAndConflicts(t *testing.T) {
	m, err := Load("../../../../nvke-install-manifest-poc/demo/testdata/published-install-manifest.yaml", "provisioned")
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := m.literalBindings()
	if err != nil {
		t.Fatal(err)
	}
	b := bindings[0]
	b.Value = "125m"
	if err = m.ResolveSettings(nil); err != nil {
		t.Fatalf("local manifest with a completed literal: %v", err)
	}
	m.Seed.Settings = append(m.Seed.Settings, *b)
	if _, err = m.SiteSettings(); err == nil {
		t.Error("accepted duplicate name across roles")
	}
	duplicate := *b
	duplicate.Name = "other"
	m.ManagementPlane.Settings = append(m.ManagementPlane.Settings, duplicate)
	if err = m.ManagementPlane.validate("site", "provisioned"); err == nil {
		t.Error("accepted duplicate target")
	}
}

func TestManifestRefMustPinSubject(t *testing.T) {
	for _, ref := range []string{"manifest.yaml", "oci://example.org/release:latest", "oci://example.org/release:latest@sha256:" + strings.Repeat("a", 64), "oci://example.org/release@sha256:abc"} {
		if _, err := FetchManifest(t.Context(), ref, "provisioned", Trust{}); err == nil || !strings.Contains(err.Error(), "manifestRef") {
			t.Errorf("invalid reference %q: %v", ref, err)
		}
	}
}

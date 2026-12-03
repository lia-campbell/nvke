// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package sitespec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNVKESiteInventoryRoundTrip(t *testing.T) {
	spec, err := Build("west", []Node{{Name: "cp-01", IP: "192.0.2.10"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ref := "oci://registry.example/site@sha256:" + strings.Repeat("a", 64)
	b, err := spec.RenderSite(SiteInstall{ManifestRef: ref, Settings: []InstallSetting{{Name: "cpu"}}})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "site.yaml")
	write := func(s string) {
		t.Helper()
		if e := os.WriteFile(file, []byte(s), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	write(string(b))
	got, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if got.ClusterName != "west" || got.Install.ManifestRef != ref || got.Install.Settings[0].Value != nil || len(got.Cluster.Nodes) != 1 || got.ResolvePath("rel") != filepath.Join(filepath.Dir(file), "rel") {
		t.Fatalf("loaded %+v", got)
	}
	for _, invalid := range []string{strings.Replace(string(b), "kind: NVKESite", "kind: Other", 1), strings.Replace(string(b), "manifestRef:", "manifsetRef:", 1), strings.Replace(string(b), "spec:", "spec:\n  clusterName: extra", 1), string(b) + "---\n{}\n"} {
		write(invalid)
		if _, e := Load(file); e == nil {
			t.Error("accepted invalid site")
		}
	}
}

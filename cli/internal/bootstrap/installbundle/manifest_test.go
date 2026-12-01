// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package installbundle

import (
	"strings"
	"testing"
)

func TestLoadPublishedManifest(t *testing.T) {
	const fixture = "../../../../nvke-install-manifest-poc/demo/testdata/published-install-manifest.yaml"
	if _, err := Load(fixture, "provisioned"); err != nil {
		t.Fatal(err)
	}
}

func TestRequiredComponents(t *testing.T) {
	components := map[string]Component{}
	for _, name := range []string{"cert-manager", "capi-core", "capi-bootstrap", "capi-control-plane", "postgres", "temporal", "spire", "spire-crds", "nvke-controller", "provisioned-provider"} {
		components[name] = Component{Chart: "./charts/" + name + ".tgz", Digest: "sha256:" + strings.Repeat("a", 64)}
	}
	d := Descriptor{DeploymentTool: "helmfile", Location: "oci://registry.example/team/seed", Digest: "sha256:" + strings.Repeat("a", 64), Components: components}
	if err := d.validate("seed", "provisioned"); err != nil {
		t.Fatal(err)
	}
	components["capnico"] = components["provisioned-provider"]
	if err := d.validate("seed", "provisioned"); err == nil {
		t.Fatal("accepted both infrastructure providers")
	}
	delete(components, "capnico")
	delete(components, "provisioned-provider")
	if err := d.validate("seed", "provisioned"); err == nil || !strings.Contains(err.Error(), "provisioned-provider") {
		t.Fatalf("missing required provider: %v", err)
	}
}

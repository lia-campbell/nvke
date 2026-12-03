// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package installbundle

import "testing"

func TestLoadPublishedManifest(t *testing.T) {
	const fixture = "../../../../nvke-install-manifest-poc/demo/testdata/published-install-manifest.yaml"
	if _, err := Load(fixture, "provisioned"); err != nil {
		t.Fatal(err)
	}
}

// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1alpha1_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

func TestInstallContracts(t *testing.T) {
	t.Parallel()

	const (
		manifestSchema = "install-manifest.schema.yaml"
		planeSchema    = "management-plane.schema.yaml"
		manifestFile   = "../../examples/install-manifest.yaml"
		planeFile      = "../../examples/management-plane.yaml"
	)

	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	for _, path := range []string{manifestSchema, planeSchema} {
		require.NoError(t, compiler.AddResource(path, readYAML(t, path)))
	}
	publish, err := compiler.Compile(manifestSchema)
	require.NoError(t, err)
	bootstrap, err := compiler.Compile(manifestSchema + "#bootstrap")
	require.NoError(t, err)
	managementPlane, err := compiler.Compile(planeSchema)
	require.NoError(t, err)

	t.Run("Colima examples", func(t *testing.T) {
		manifest := readYAML(t, manifestFile)
		require.NoError(t, publish.Validate(manifest))
		require.NoError(t, bootstrap.Validate(manifest))
		require.Contains(t, objectField(t, manifest, "spec"), "managementPlane")

		plane := readYAML(t, planeFile)
		require.NoError(t, managementPlane.Validate(plane))
		raw, err := os.ReadFile(manifestFile)
		require.NoError(t, err)
		wantRef := fmt.Sprintf("file:./install-manifest.yaml@sha256:%x", sha256.Sum256(raw))
		require.Equal(t, wantRef, objectField(t, plane, "spec")["installManifestRef"])
	})

	for _, role := range []string{"seed", "managementPlane"} {
		t.Run(role+" literal setting", func(t *testing.T) {
			manifest := readYAML(t, manifestFile)
			spec := objectField(t, manifest, "spec")
			if role == "seed" {
				delete(spec, "managementPlane") // Exercise a seed-only manifest.
			}
			setting := map[string]any{
				"from": "literal",
				"type": "quantity",
				"to":   map[string]any{"component": "nvke-controller", "path": "resources.requests.cpu"},
			}
			objectField(t, spec, role)["installTimeSettings"] = []any{setting}

			require.NoError(t, publish.Validate(manifest), "NVKR may omit the literal value")
			require.Error(t, bootstrap.Validate(manifest), "bootstrap requires the literal value")

			setting["value"] = nil
			require.NoError(t, publish.Validate(manifest), "NVKR may leave the literal null")
			require.Error(t, bootstrap.Validate(manifest), "bootstrap rejects null")

			setting["value"] = "250m"
			require.NoError(t, publish.Validate(manifest))
			require.NoError(t, bootstrap.Validate(manifest))
		})
	}
}

func readYAML(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, yaml.UnmarshalStrict(data, &doc), "decoding %s", path)
	return doc
}

func objectField(t *testing.T, doc map[string]any, key string) map[string]any {
	t.Helper()
	object, ok := doc[key].(map[string]any)
	require.True(t, ok, "expected %s to be an object, got %T", key, doc[key])
	return object
}

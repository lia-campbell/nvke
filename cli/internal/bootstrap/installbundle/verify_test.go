// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package installbundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestInspectComponentGraph(t *testing.T) {
	dir := t.TempDir()
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("helmfile.yaml", "helmfiles:\n- path: level-0.yaml\n")
	chart := "chart bytes"
	write("provider.tgz", chart)
	descriptor := Descriptor{Components: map[string]Component{"provisioned-provider": {Chart: "./provider.tgz"}}}
	state := "helmDefaults: {wait: true, timeout: 600}\nreleases:\n- name: provisioned-provider\n  namespace: kube-system\n  chart: ./provider.tgz\n"
	for _, c := range []struct{ name, state, want string }{
		{"valid", state, ""},
		{"missing", "helmDefaults: {wait: true, timeout: 600}\nreleases: []", "missing"},
		{"different archive", strings.ReplaceAll(state, "./provider.tgz", "./other.tgz"), "mismatched"},
		{"host hook", state + "  hooks: [{command: bash}]", "hooks"},
		{"external values", state + "  values: [https://example.test/x]", "values path"},
	} {
		t.Run(c.name, func(t *testing.T) {
			write("level-0.yaml", c.state)
			_, e := inspect(dir, "seed", descriptor)
			if c.want == "" {
				if e != nil {
					t.Fatal(e)
				}
			} else if e == nil || !strings.Contains(e.Error(), c.want) {
				t.Fatalf("expected %q, got %v", c.want, e)
			}
		})
	}
	write("level-0.yaml", state)
	// Older manifests can also pin the chart bytes inside the signed bundle.
	descriptor.Components["provisioned-provider"] = Component{Chart: "./provider.tgz", Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(chart)))}
	if _, err := inspect(dir, "seed", descriptor); err != nil {
		t.Fatal(err)
	}
	write("provider.tgz", "changed")
	if _, err := inspect(dir, "seed", descriptor); err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatal(err)
	}
}

func TestUnpackRejectsUnsafeMembers(t *testing.T) {
	for _, name := range []string{"../escape.yaml", "/abs.yaml", "file.sh", "value.gotmpl"} {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600}); err != nil {
			t.Fatal(err)
		}
		tw.Close()
		gz.Close()
		if err := unpack(buf.Bytes(), t.TempDir()); err == nil {
			t.Fatal(name)
		}
	}
}

func TestSecretRetryKeepsWinningPassword(t *testing.T) {
	k := fake.NewClientset()
	ctx := context.Background()
	get := func(password string, generated bool) (*core.Secret, error) {
		return ensureSecret(ctx, k, "postgres", "db", map[string][]byte{"username": []byte("postgres"), "password": []byte(password)}, generated)
	}
	first, err := get("first", true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := get("second", true)
	if err != nil || !bytes.Equal(first.Data["password"], second.Data["password"]) {
		t.Fatal("generated password changed", err)
	}
	if _, err = get("second", false); err == nil {
		t.Fatal("conflicting explicit password accepted")
	}
}

func TestChartRepeatedDependencies(t *testing.T) {
	for _, tc := range []struct {
		second string
		valid  bool
	}{{"same bytes", true}, {"other bytes", false}} {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for _, data := range []string{"same bytes", tc.second} {
			if err := tw.WriteHeader(&tar.Header{Name: "spire/charts/dep/Chart.yaml", Size: int64(len(data)), Mode: 0o600}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		remaining := int64(maxBundleSize)
		if err := checkChart(buf.Bytes(), &remaining, 0); (err == nil) != tc.valid {
			t.Fatalf("second member %q: %v", tc.second, err)
		}
	}
}

func TestNICoControllerConfiguration(t *testing.T) {
	for _, tc := range []struct {
		config string
		valid  bool
	}{
		{"nicoControllersEnabled: true\nsupportedInfraProviders: [nico]", true},
		{"nicoControllersEnabled: false\nsupportedInfraProviders: [nico, infra]", false},
		{"nicoControllersEnabled: true\nsupportedInfraProviders: [infra]", false},
		{"", false},
	} {
		data, err := json.Marshal(map[string]string{"config.yaml": tc.config})
		if err != nil {
			t.Fatal(err)
		}
		if err = checkNICoConfig(data); (err == nil) != tc.valid {
			t.Fatalf("config %q: %v", tc.config, err)
		}
	}
}

func TestOCIExportTransport(t *testing.T) {
	payload := []byte("test export")
	desc := ocispec.Descriptor{MediaType: releaseExportYAML, Digest: digest.FromBytes(payload), Size: int64(len(payload))}
	const proofType = "application/vnd.dev.sigstore.bundle.v0.3+json"
	for _, tc := range []struct {
		name, artifact, config, layer string
		count                         int
		format                        artifactFormat
		wantError                     string
	}{
		{"NVKR export", "", releaseExportYAML, releaseExportYAML, 1, manifestArtifact, ""},
		{"changed layer bytes", "", releaseExportYAML, releaseExportYAML, 1, manifestArtifact, "mismatched digest"},
		{"proof as export", "", proofType, proofType, 1, manifestArtifact, "media types"},
		{"extra layer", "", releaseExportYAML, releaseExportYAML, 2, manifestArtifact, "single-layer"},
		{"wrong config", "", proofType, releaseExportYAML, 1, manifestArtifact, "media types"},
		{"wrong layer", "", releaseExportYAML, proofType, 1, manifestArtifact, "media types"},
		{"conflicting wrapper", manifestArtifact.artifact, releaseExportYAML, releaseExportYAML, 1, manifestArtifact, "media types"},
		{"export as role bundle", "", releaseExportYAML, releaseExportYAML, 1, bundleArtifact, "media types"},
		{"legacy needs signature", manifestArtifact.artifact, "", manifestArtifact.layer, 1, manifestArtifact, "--bundle-key"},
		{"role needs signature", bundleArtifact.artifact, "", bundleArtifact.layer, 1, bundleArtifact, "--bundle-key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := ocispec.Manifest{Versioned: specs.Versioned{SchemaVersion: 2}, MediaType: ocispec.MediaTypeImageManifest, ArtifactType: tc.artifact, Config: desc}
			m.Config.MediaType = tc.config
			layer := desc
			layer.MediaType = tc.layer
			for range tc.count {
				m.Layers = append(m.Layers, layer)
			}
			wrapper, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			pin := digest.FromBytes(wrapper).String()
			mux := http.NewServeMux()
			mux.HandleFunc("/v2/test/manifests/"+pin, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", ocispec.MediaTypeImageManifest)
				w.Header().Set("Content-Length", strconv.Itoa(len(wrapper)))
				w.Header().Set("Docker-Content-Digest", pin)
				_, _ = w.Write(wrapper)
			})
			mux.HandleFunc("/v2/test/blobs/"+desc.Digest.String(), func(w http.ResponseWriter, _ *http.Request) {
				served := payload
				if tc.name == "changed layer bytes" {
					served = bytes.Repeat([]byte("x"), len(payload))
				}
				_, _ = w.Write(served)
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			host := strings.TrimPrefix(server.URL, "http://")
			got, err := fetchOCIArtifact(t.Context(), "test", host+"/test", pin, Trust{PlainHTTP: []string{host}}, tc.format)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("want %q, got %v", tc.wantError, err)
				}
			} else if err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("payload %q, error %v", got, err)
			}
		})
	}
}

func TestPinnedFileExport(t *testing.T) {
	const fixture = "../../../../nvke-install-manifest-poc/demo/testdata/published-install-manifest.yaml"
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "export.yaml")
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ref := fmt.Sprintf("file:./export.yaml@sha256:%x", sha256.Sum256(raw))
	trust := Trust{ManifestDir: dir}
	if _, err := FetchManifest(t.Context(), ref, "provisioned", trust); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := FetchManifest(t.Context(), ref, "provisioned", trust); err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("changed export: %v", err)
	}
	if _, err := FetchManifest(t.Context(), strings.Replace(ref, "./export", "./../export", 1), "provisioned", trust); err == nil || !strings.Contains(err.Error(), "relative file") {
		t.Fatalf("escaping file reference: %v", err)
	}
}

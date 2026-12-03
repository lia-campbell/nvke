// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package installbundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/registry"

	"github.com/dsx-ai-factory/nvke/cli/internal/deploypath"
)

const maxBundleSize = 150 << 20

type Trust struct {
	AllowLocal  bool
	ManifestDir string
	Key         string
	PlainHTTP   []string
	OfflineKey  bool
}
type Verified struct {
	directory         string
	descriptor        Descriptor
	levels            []level
	role              string
	requiredWorkloads map[string]string
}
type level struct {
	file     string
	releases []release
}
type release struct {
	Name            string   `yaml:"name"`
	Namespace       string   `yaml:"namespace"`
	Chart           string   `yaml:"chart"`
	Values          []string `yaml:"values"`
	CreateNamespace *bool    `yaml:"createNamespace,omitempty"`
	Needs           []string `yaml:"needs,omitempty"`
}
type defaults struct {
	Wait            bool `yaml:"wait"`
	Timeout         int  `yaml:"timeout"`
	CreateNamespace bool `yaml:"createNamespace"`
}

func Verify(ctx context.Context, stage, role, provider string, d Descriptor, trust Trust) (*Verified, error) {
	for _, t := range []string{"helm", "helmfile"} {
		if _, err := exec.LookPath(t); err != nil {
			return nil, err
		}
	}
	var raw []byte
	var err error
	if local, ok := strings.CutPrefix(d.Location, "file:"); ok {
		if !trust.AllowLocal {
			return nil, errors.New("unsigned file bundle requires --allow-unsigned-local-bundles")
		}
		f, e := os.Open(filepath.Join(trust.ManifestDir, local))
		if e != nil {
			return nil, e
		}
		defer f.Close()
		raw, e = io.ReadAll(io.LimitReader(f, maxBundleSize+1))
		if e != nil {
			return nil, e
		}
		if len(raw) > maxBundleSize || fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != d.Digest {
			return nil, fmt.Errorf("%s local archive digest mismatch", role)
		}
		fmt.Fprintf(os.Stderr, "WARNING: %s bundle %s is unsigned and unverified\n", role, d.Digest)
	} else {
		raw, err = fetchOCIArtifact(ctx, role, strings.TrimPrefix(d.Location, "oci://"), d.Digest, trust, bundleArtifact)
		if err != nil {
			return nil, err
		}
	}
	dir := filepath.Join(stage, role)
	if err = os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}
	if err = unpack(raw, dir); err != nil {
		return nil, err
	}
	return inspect(dir, role, provider, d)
}

type artifactFormat struct {
	artifact, layer string
	limit           int64
}

const releaseExportYAML = "application/vnd.nvkr.release-export.v1+yaml"

var (
	bundleArtifact   = artifactFormat{"application/vnd.nvke.install.v1", "application/vnd.nvke.helmfile.v1+gzip", maxBundleSize}
	manifestArtifact = artifactFormat{"application/vnd.nvke.install.manifest.v1", "application/vnd.nvke.install.manifest.v1+yaml", 1 << 20}
)

// FetchManifest checks a pinned OCI artifact or the exact local file returned by export verification.
func FetchManifest(ctx context.Context, reference, provider string, trust Trust) (Manifest, error) {
	source, digest, ok := strings.Cut(reference, "@")
	if !ok || !sha256Digest.MatchString(digest) {
		return Manifest{}, errors.New("manifestRef requires a SHA-256 digest")
	}
	var raw []byte
	var err error
	if file, local := strings.CutPrefix(source, "file:"); local {
		if !safeFile(file) {
			return Manifest{}, errors.New("manifestRef requires a relative file:./path")
		}
		f, err := os.Open(filepath.Join(trust.ManifestDir, file))
		if err != nil {
			return Manifest{}, err
		}
		defer f.Close()
		raw, err = io.ReadAll(io.LimitReader(f, manifestArtifact.limit+1))
		if err != nil {
			return Manifest{}, err
		}
		if int64(len(raw)) > manifestArtifact.limit || fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != digest {
			return Manifest{}, errors.New("exported install manifest file digest mismatch or size limit exceeded")
		}
	} else {
		repository, oci := strings.CutPrefix(source, "oci://")
		ref, e := registry.ParseReference(repository)
		if !oci || e != nil || ref.Reference != "" {
			return Manifest{}, errors.New("manifestRef requires oci://repository or file:./path with a digest")
		}
		raw, err = fetchOCIArtifact(ctx, "install manifest", repository, digest, trust, manifestArtifact)
		if err != nil {
			return Manifest{}, err
		}
	}
	m, err := parseManifest(raw, provider)
	if err == nil && (strings.HasPrefix(m.Seed.Location, "file:") || (m.ManagementPlane != nil && strings.HasPrefix(m.ManagementPlane.Location, "file:"))) {
		return Manifest{}, errors.New("a published manifest requires OCI bundle locations")
	}
	return m, err
}

func verifyOCISignature(ctx context.Context, role, repository, digest string, trust Trust) error {
	if trust.Key == "" {
		return errors.New("signed OCI artifact requires --bundle-key")
	}
	ref, err := registry.ParseReference(repository)
	if err != nil {
		return err
	}
	args := []string{"verify", "--key", trust.Key}
	if trust.OfflineKey {
		args = append(args, "--insecure-ignore-tlog")
	}
	if slices.Contains(trust.PlainHTTP, ref.Registry) {
		args = append(args, "--allow-insecure-registry")
	}
	cmd := exec.CommandContext(ctx, "cosign", append(args, repository+"@"+digest)...)
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("verify %s signature: %w", role, err)
	}
	return nil
}

func fetchOCIArtifact(ctx context.Context, role, repository, digest string, trust Trust, format artifactFormat) ([]byte, error) {
	repo, err := deploypath.Registries(trust.PlainHTTP)(repository)
	if err != nil {
		return nil, err
	}
	desc, err := repo.Resolve(ctx, digest)
	if err != nil {
		return nil, err
	}
	if desc.MediaType != ocispec.MediaTypeImageManifest || desc.Digest.String() != digest || desc.Size > 1<<20 || desc.Size < 1 {
		return nil, errors.New("invalid OCI subject")
	}
	raw, err := content.FetchAll(ctx, repo, desc)
	if err != nil {
		return nil, err
	}
	var m ocispec.Manifest
	if err = json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if m.SchemaVersion != 2 || len(m.Layers) != 1 {
		return nil, fmt.Errorf("expected a single-layer OCI manifest for %s", role)
	}
	layer := m.Layers[0]
	if layer.Size < 1 || layer.Size > format.limit || !sha256Digest.MatchString(layer.Digest.String()) || len(layer.URLs) != 0 {
		return nil, fmt.Errorf("invalid %s layer", role)
	}
	// ADR-33 operators verify the file and its separate Sigstore proof before
	// selecting this digest, just as they do for a pinned local file.
	switch {
	case format == manifestArtifact && m.ArtifactType == "" && m.Config.MediaType == releaseExportYAML && layer.MediaType == releaseExportYAML:
		if m.MediaType != ocispec.MediaTypeImageManifest || !sha256Digest.MatchString(m.Config.Digest.String()) || m.Config.Size < 1 {
			return nil, errors.New("invalid NVKR release export descriptor")
		}
	case m.ArtifactType == format.artifact && layer.MediaType == format.layer:
		if err := verifyOCISignature(ctx, role, repository, digest, trust); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unexpected OCI media types for %s", role)
	}
	return content.FetchAll(ctx, repo, layer)
}

func unpack(raw []byte, dir string) error {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var total int64
	for n := 0; n < 4096; n++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		total += h.Size
		if !safeFile("./"+h.Name) || h.Typeflag != tar.TypeReg || total > maxBundleSize || (!strings.HasSuffix(h.Name, ".yaml") && !strings.HasSuffix(h.Name, ".tgz")) {
			return fmt.Errorf("unsupported bundle member %q", h.Name)
		}
		p := filepath.Join(dir, h.Name)
		if err = os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.CopyN(f, tr, h.Size)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return errors.New("too many archive members")
}

var levelName = regexp.MustCompile("^level-[0-9]+[.]yaml$")

func inspect(dir, role, provider string, d Descriptor) (*Verified, error) {
	read := func(filename string, v any) error {
		b, e := os.ReadFile(filepath.Join(dir, filename))
		if e != nil {
			return e
		}
		return decode(b, v)
	}
	var entry struct {
		Helmfiles []struct {
			Path string `yaml:"path"`
		} `yaml:"helmfiles"`
	}
	if e := read("helmfile.yaml", &entry); e != nil {
		return nil, e
	}
	result := &Verified{directory: dir, descriptor: d, role: role}
	seen := map[string]bool{}
	for _, child := range entry.Helmfiles {
		if !levelName.MatchString(child.Path) {
			return nil, fmt.Errorf("invalid state path %q", child.Path)
		}
		var state struct {
			Defaults defaults  `yaml:"helmDefaults"`
			Releases []release `yaml:"releases"`
		}
		if e := read(child.Path, &state); e != nil {
			return nil, e
		}
		if !state.Defaults.Wait || state.Defaults.Timeout < 1 || state.Defaults.Timeout > 3600 {
			return nil, errors.New("invalid Helmfile wait or timeout")
		}
		for _, r := range state.Releases {
			if seen[r.Name] || !identifier.MatchString(r.Name) || !identifier.MatchString(r.Namespace) {
				return nil, fmt.Errorf("%s: invalid or duplicate release %q in namespace %q", role, r.Name, r.Namespace)
			}
			if !safeFile(r.Chart) || path.Ext(r.Chart) != ".tgz" {
				return nil, fmt.Errorf("%s/%s: invalid local chart path %q", role, r.Name, r.Chart)
			}
			if info, err := os.Stat(filepath.Join(dir, r.Chart)); err != nil || !info.Mode().IsRegular() {
				return nil, fmt.Errorf("%s/%s: missing vendored chart %q", role, r.Name, r.Chart)
			}
			for _, v := range r.Values {
				if !safeFile(v) || path.Ext(v) != ".yaml" {
					return nil, fmt.Errorf("%s: invalid values path %q", r.Name, v)
				}
				data, err := os.ReadFile(filepath.Join(dir, v))
				if err != nil {
					return nil, err
				}
				if bytes.Contains(data, []byte("ref+")) {
					return nil, fmt.Errorf("%s: external values references are unsupported", r.Name)
				}
				var obj map[string]any
				if e := decode(data, &obj); e != nil {
					return nil, e
				}
				decoded, e := json.Marshal(obj)
				if e != nil {
					return nil, e
				}
				if bytes.Contains(decoded, []byte("ref+")) {
					return nil, fmt.Errorf("%s: external values references are unsupported", r.Name)
				}
			}
			for _, need := range r.Needs {
				if !identifier.MatchString(need) {
					return nil, fmt.Errorf("invalid dependency %q", need)
				}
			}
			seen[r.Name] = true
		}
		result.levels = append(result.levels, level{child.Path, state.Releases})
	}
	workloads, err := requiredBundleWorkloads(role, provider, seen)
	if err != nil {
		return nil, err
	}
	result.requiredWorkloads = workloads
	return result, result.checkRecord()
}

//go:embed bundle-requirements.yaml
var bundleRequirements []byte

func requiredBundleWorkloads(role, provider string, releases map[string]bool) (map[string]string, error) {
	var rules struct {
		Required       map[string]string            `yaml:"required"`
		Infrastructure map[string]string            `yaml:"infrastructure"`
		ProviderByRole map[string]map[string]string `yaml:"providerByRole"`
		Forbidden      []string                     `yaml:"forbidden"`
	}
	if err := decode(bundleRequirements, &rules); err != nil {
		return nil, err
	}
	infra := rules.ProviderByRole[role][provider]
	if infra == "" {
		return nil, fmt.Errorf("unsupported bundle role %q or site provider %q", role, provider)
	}
	for name := range rules.Infrastructure {
		if name != infra {
			rules.Forbidden = append(rules.Forbidden, name)
		}
	}
	for _, name := range rules.Forbidden {
		if releases[name] {
			return nil, fmt.Errorf("%s bundle must exclude release %q", role, name)
		}
	}
	rules.Required[infra] = rules.Infrastructure[infra]
	for name := range rules.Required {
		if !releases[name] {
			return nil, fmt.Errorf("%s bundle missing required release %q", role, name)
		}
	}
	return rules.Required, nil
}

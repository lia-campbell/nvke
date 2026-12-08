// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package installbundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// Limit nested dependency expansion before Helm opens the vendored chart.
func checkChart(raw []byte, remaining *int64, depth int) error {
	if depth > 8 {
		return errors.New("too many nested chart dependencies")
	}
	gz, e := gzip.NewReader(bytes.NewReader(raw))
	if e != nil {
		return e
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	type member struct {
		kind   byte
		digest [sha256.Size]byte
	}
	seen := map[string]member{}
	for n := 0; n < 8192; n++ {
		h, e := tr.Next()
		if errors.Is(e, io.EOF) {
			return nil
		}
		if e != nil {
			return e
		}
		name := strings.TrimSuffix(h.Name, "/")
		if path.Clean(name) != name || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") || name == ".." || name == "." || name == "" {
			return fmt.Errorf("unsafe chart member %q", name)
		}
		current := member{kind: h.Typeflag}
		if h.Typeflag == tar.TypeDir {
			if prior, ok := seen[name]; ok && prior != current {
				return fmt.Errorf("conflicting chart member %q", name)
			}
			seen[name] = current
			continue
		}
		if h.Typeflag != tar.TypeReg || h.Size > *remaining {
			return fmt.Errorf("unsupported or oversized chart member %q", name)
		}
		*remaining -= h.Size
		hasher := sha256.New()
		if strings.HasSuffix(name, ".tgz") {
			inner, e := io.ReadAll(io.TeeReader(tr, hasher))
			if e != nil {
				return e
			}
			if e = checkChart(inner, remaining, depth+1); e != nil {
				return e
			}
		} else if _, err := io.Copy(hasher, tr); err != nil {
			return err
		}
		copy(current.digest[:], hasher.Sum(nil))
		// Some published charts repeat identical dependencies. Reject ambiguous content.
		if prior, ok := seen[name]; ok && prior != current {
			return fmt.Errorf("conflicting chart member %q", name)
		}
		seen[name] = current
	}
	return errors.New("chart member count exceeded")
}

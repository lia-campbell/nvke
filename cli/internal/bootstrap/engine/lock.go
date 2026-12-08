// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package engine

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
)

// LockSeed serializes the kind existence check, creation and cleanup. Keep the
// lock file between runs so a waiter and a new arrival always lock the same inode.
func LockSeed(name string) (*os.File, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir = filepath.Join(dir, "nvkectl", "bootstrap-locks")
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("%x.lock", sha256.Sum256([]byte(name)))), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err = tryLock(f); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("locking bootstrap cluster %q (another bootstrap may be running): %w", name, err)
	}
	return f, nil
}

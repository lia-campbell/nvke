// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package engine

import (
	"testing"

	"github.com/google/uuid"
)

func TestConcurrentSeedOwnership(t *testing.T) {
	name := uuid.NewString()
	f, err := LockSeed(name)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := LockSeed(name); err == nil {
		other.Close()
		t.Fatal("second invocation acquired the same seed")
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	f, err = LockSeed(name)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

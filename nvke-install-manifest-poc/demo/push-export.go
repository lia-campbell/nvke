// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build ignore

// Run this file from an NVKR checkout to exercise its document writer on a lab registry.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"

	"github.com/dsx-ai-factory/nvkr/pkg/nvkr/delivery"
)

func main() {
	plainHTTP := flag.Bool("plain-http", false, "use HTTP for the local registry")
	flag.Parse()
	if flag.NArg() != 3 {
		log.Fatal("usage: push-export [-plain-http] repository export.yaml proof.json")
	}
	options := delivery.RegistryOptions{PlainHTTP: *plainHTTP, Anonymous: true}
	push := func(path, mediaType string) string {
		raw, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		ref, err := delivery.PushDocumentArtifact(context.Background(), flag.Arg(0), mediaType, raw, options)
		if err != nil {
			log.Fatal(err)
		}
		return "oci://" + ref
	}
	refs := map[string]string{
		"file":  push(flag.Arg(1), "application/vnd.nvkr.release-export.v1+yaml"),
		"proof": push(flag.Arg(2), "application/vnd.dev.sigstore.bundle.v0.3+json"),
	}
	if err := json.NewEncoder(os.Stdout).Encode(refs); err != nil {
		log.Fatal(err)
	}
}

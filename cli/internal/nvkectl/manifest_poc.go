// SPDX-License-Identifier: Apache-2.0

package nvkectl

import (
	"context"
	_ "embed"
	"os"
	"os/exec"
)

//go:embed manifest_poc.py
var manifestPOCInstaller string

func runManifestPOC(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "python3", append([]string{"-c", manifestPOCInstaller}, args...)...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

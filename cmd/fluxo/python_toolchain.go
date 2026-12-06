package main

import (
	"context"
	"os"

	"fluxo/internal/services/packages"
	"fluxo/internal/services/pythontoolchain"
)

func installPythonToolchain(ctx context.Context) (pythontoolchain.Status, error) {
	if id := os.Getenv("FLUXO_PYTHON_INSTALLER_LEASE_ID"); id != "" {
		return pythontoolchain.InstallForInstaller(ctx, id)
	}
	lease, err := packages.AcquireAPTLifecycle(ctx)
	if err != nil {
		return pythontoolchain.Status{}, err
	}
	defer lease.Close()
	return pythontoolchain.Install(ctx, lease)
}

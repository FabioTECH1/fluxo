package packages

import _ "embed"

// APTNativeLock is prepended to the fixed python-apt transaction adapters.
// Callers hold the Fluxo lifecycle and package locks during mutation.
//
//go:embed apt_lock.py
var APTNativeLock string

// UbuntuArchiveProvenance verifies exact local APT records against Ubuntu's
// signed Release and Packages files. The caller supplies the closed adapter.
//
//go:embed ubuntu_archive_provenance.py
var UbuntuArchiveProvenance string

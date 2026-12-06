package packages

import _ "embed"

// APTNativeLock is prepended to the fixed python-apt transaction adapters.
// Callers hold the Fluxo lifecycle and package locks during mutation.
//
//go:embed apt_lock.py
var APTNativeLock string

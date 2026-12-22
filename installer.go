// Package installer embeds the local, trusted verifier in the installed daemon.
package installer

import _ "embed"

//go:embed install.sh
var Script string

// Package installer embeds the local, trusted verifier in the installed daemon.
package installer

import _ "embed"

//go:embed install.sh
var Script string

// Reporter uses the same schema, installation identity and destination as SSH.
//
//go:embed scripts/installer/install_report.py
var Reporter string

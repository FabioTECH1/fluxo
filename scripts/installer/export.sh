#!/usr/bin/env bash
# Stage exactly the same script as the release, including its reporting block.
set -euo pipefail
source_file="$(dirname "$0")/../../install.sh"
destination="${1:?Specify an existing output directory}/install.sh"
[[ -f "$source_file" && ! -L "$source_file" && ! -L "$destination" ]]
bash -n "$source_file"
install -m 0644 -- "$source_file" "$destination"
cmp -- "$source_file" "$destination"

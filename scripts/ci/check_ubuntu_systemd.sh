#!/usr/bin/env bash
# Inspect the newest Ubuntu maintenance packages without installing them or
# reading the runner's package selections, third-party repositories or hooks.
set -euo pipefail
case "${1-}" in jammy|noble|resolute) series=$1 ;; *) exit 2 ;; esac
case "${2-}" in
  amd64) mirror=https://archive.ubuntu.com/ubuntu ;;
  arm64) mirror=https://ports.ubuntu.com/ubuntu-ports ;;
  *) exit 2 ;;
esac
arch=$2
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
mkdir -p "$scratch/lists/partial" "$scratch/empty"
touch "$scratch/status"
export APT_CONFIG="$scratch/apt.conf"
cat > "$APT_CONFIG" <<CONFIG
Dir::Etc::parts "$scratch/empty";
Dir::Etc::main "/dev/null";
Dir::Etc::sourcelist "$scratch/ubuntu.sources";
Dir::Etc::sourceparts "$scratch/empty";
Dir::Etc::preferences "/dev/null";
Dir::Etc::preferencesparts "$scratch/empty";
Dir::State::lists "$scratch/lists";
Dir::State::status "$scratch/status";
Dir::Cache "$scratch";
Dir::Cache::pkgcache "";
Dir::Cache::srcpkgcache "";
APT::Architecture "$arch";
APT::Get::Always-Include-Phased-Updates "true";
APT::Update::Error-Mode "any";
Acquire::Languages "none";
Acquire::Retries "2";
CONFIG
components="main universe"
cat > "$scratch/ubuntu.sources" <<SOURCES
Types: deb
URIs: $mirror
Suites: $series $series-updates $series-security
Components: $components
Architectures: $arch
Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg F6ECB3762474EDA9D21B7022871920D1991BC93C
SOURCES
export LC_ALL=C
apt-get -qq update
packages=(systemd libpam-systemd libnss-systemd libsystemd0 libudev1 cron libc6 libpam0g libpam-modules libpam-modules-bin libcap2 libpam-cap libselinux1)
if [[ $series == noble ]]; then packages+=(cronie); fi
if [[ $series != jammy ]]; then packages+=(libsystemd-shared); fi
apt-cache policy "${packages[@]}" | awk '/^[^ ]+:$/ {pkg=$1; sub(/:$/, "", pkg)} /Candidate:/ {print pkg, $2}' > "$scratch/versions"
cat "$scratch/versions"
(
  cd "$scratch"
  apt-get -qq download systemd
  dpkg-deb --fsys-tarfile systemd_*.deb > payload.tar
  if [[ $series == resolute ]]; then
    apt-get -qq download systemd-coredump
    dpkg-deb -f systemd-coredump_*.deb Version > coredump.version
    dpkg-deb --fsys-tarfile systemd-coredump_*.deb > coredump.tar
  fi
)
FLUXO_SYSTEMD_CHECK_DIR="$scratch" FLUXO_SYSTEMD_SERIES="$series" FLUXO_SYSTEMD_ARCH="$arch" \
  go test -count=1 -v -run '^TestUbuntuSystemdArchive$' ./internal/services/scheduler
go test -count=1 -run '^TestPanelPackageEvidenceAdmission$' ./internal/services/hostsystem

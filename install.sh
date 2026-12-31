#!/usr/bin/env bash
set -euo pipefail

REPO="nav-shubham/mytube-go"
ASSET="mytube-linux-amd64"
CHECKSUMS="SHA256SUMS.txt"
INSTALL_DIR="${MYTUBE_INSTALL_DIR:-$HOME/.local/bin}"
DEST="${INSTALL_DIR}/mytube"

command -v gh >/dev/null 2>&1 || {
  echo "Error: GitHub CLI (gh) is required." >&2
  exit 1
}
command -v sha256sum >/dev/null 2>&1 || {
  echo "Error: sha256sum is required." >&2
  exit 1
}

TMPDIR="$(mktemp -d)"
trap 'rm -rf "$TMPDIR"' EXIT

echo "Downloading latest release from ${REPO}..."
gh release download --repo "$REPO" --dir "$TMPDIR" --pattern "$ASSET" --pattern "$CHECKSUMS"

echo "Verifying SHA-256 checksum..."
(cd "$TMPDIR" && grep -F " ${ASSET}" "$CHECKSUMS" | sha256sum -c -)

mkdir -p "$INSTALL_DIR"
install -m 0755 "${TMPDIR}/${ASSET}" "$DEST"

echo "Installed MyTube to ${DEST}"
echo "Version: $("$DEST" version 2>/dev/null || echo 'unknown')"
echo "Note: Set MYTUBE_DATA_DIR if your data folder is not /mnt/d/ToolData/mytube."

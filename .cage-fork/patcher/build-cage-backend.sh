#!/usr/bin/env bash
# Usage: build-cage-backend.sh <Cage source checkout> <output dir>
#
# Builds only the Windows backend (resources\cage.exe) the way
# scripts/build-windows.ps1 does: the embedded workbench UI, Lima guest agent,
# Lima templates and Tailscale environment components, then cmd/cage with the
# release tags and ldflags. The Go toolchain is the one the official Windows
# build installs (the tools/tailnet minimum), so the result matches a release.
set -euo pipefail
SRC="$1"; OUT="$2"
HERE="$(cd "$(dirname "$0")" && pwd)"
TOOLS="${CAGE_PATCHER_TOOLS:-/f/AI/Tools}"
export PATH="$TOOLS/go/bin:$TOOLS/uv:$PATH"
export GOPATH="${GOPATH:-F:/AI/Tools/gopath}" GOCACHE="${GOCACHE:-F:/AI/Tools/gopath/cache}" UV_CACHE_DIR="${UV_CACHE_DIR:-F:/AI/Tools/uv/cache}" GOFLAGS=
mkdir -p "$OUT"
cd "$SRC"

# Git symlinks are checked out as text files without Windows Developer Mode.
git ls-files -s | awk '$1==120000{print $4}' > "$OUT/links.txt"
python -I "$HERE/resolve_links.py" "$SRC" "$OUT/links.txt"
rm -f "$OUT/links.txt"

npm --prefix ui ci --no-audit --no-fund
npm run --prefix ui build

TOOLCHAIN="go$(awk '$1=="go"{print $2; exit}' tools/tailnet/go.mod)"
LIMA_VERSION=$(tr -d '\r\n' < internal/limaembed/lima-version)
VERSION=$(tr -d '\r\n' < VERSION)
mkdir -p internal/limaembed/assets/templates internal/tailnetassets/assets
GOTOOLCHAIN=$TOOLCHAIN GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X github.com/lima-vm/lima/v2/pkg/version.Version=$LIMA_VERSION" \
  -o internal/limaembed/assets/lima-guestagent.Linux-x86_64 github.com/lima-vm/lima/v2/cmd/lima-guestagent
gzip -9 -f internal/limaembed/assets/lima-guestagent.Linux-x86_64
cp -r third_party/lima/templates/* internal/limaembed/assets/templates/
(
  cd tools/tailnet
  for arch in amd64 arm64; do
    GOTOOLCHAIN=$TOOLCHAIN GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o "../../internal/tailnetassets/assets/cage-tailnet-linux-$arch" .
    gzip -9 -f "../../internal/tailnetassets/assets/cage-tailnet-linux-$arch"
  done
)

# The patched packages must still pass their tests on this tag.
GOTOOLCHAIN=$TOOLCHAIN go test -count=1 ./internal/managedproxy/ ./internal/appupdate/

GOTOOLCHAIN=$TOOLCHAIN GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -tags external_hcs,external_wsl2,yq_noxml,yq_nolua,yq_noini,yq_nohcl,yq_notoml,yq_noprops,yq_nocsv,yq_nouri,yq_nobase64,yq_nosh,yq_noshell \
  -ldflags "-s -w -X github.com/Lee-xeo/Claude-Cage/internal/version.Version=$VERSION -X github.com/lima-vm/lima/v2/pkg/version.Version=$LIMA_VERSION" \
  -o "$OUT/cage.exe.partial" ./cmd/cage
mv -f "$OUT/cage.exe.partial" "$OUT/cage.exe"
echo "BUILD_OK $VERSION $TOOLCHAIN"

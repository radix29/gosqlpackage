#!/usr/bin/env bash
# Build one executable per target into dist/. VERSION overrides the git tag.
set -euo pipefail
cd "$(dirname "$0")/.."
version=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo '(devel)')}
for target in windows/amd64 windows/arm64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  os=${target%/*} arch=${target#*/} ext=
  [ "$os" = windows ] && ext=.exe
  echo "building $os/$arch $version"
  GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X 'github.com/radix29/gosqlpackage/internal/version.Version=$version'" \
    -o "dist/gosqlpackage_${os}_${arch}$ext" ./cmd/gosqlpackage
done

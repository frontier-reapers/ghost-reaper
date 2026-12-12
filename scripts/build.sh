#!/usr/bin/env bash
set -euo pipefail

OUT_DIR="${1:-dist}"
mkdir -p "$OUT_DIR"

echo "Building linux/amd64..."
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$OUT_DIR/ghost-reaper-linux-amd64" ./cmd/ghost-reaper

echo "Building linux/arm64..."
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o "$OUT_DIR/ghost-reaper-linux-arm64" ./cmd/ghost-reaper

echo "Building windows/amd64..."
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H=windowsgui" -o "$OUT_DIR/ghost-reaper-windows-amd64.exe" ./cmd/ghost-reaper

if [[ "$(uname -s)" == "Darwin" ]]; then
  echo "Building darwin/arm64..."
  CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o "$OUT_DIR/ghost-reaper-darwin-arm64" ./cmd/ghost-reaper
  echo "Building darwin/amd64..."
  CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$OUT_DIR/ghost-reaper-darwin-amd64" ./cmd/ghost-reaper
else
  echo "Skipping macOS build on non-macOS host (fyne.io/systray uses AppKit via CGo on darwin; build on macOS or GitHub Actions macos-latest)."
fi

(
  cd "$OUT_DIR"
  python3 - <<'PY'
import glob, hashlib
files = sorted(glob.glob("ghost-reaper-*"))
for alg, out_name in [("sha256", "SHA256SUMS.txt"), ("sha3_256", "SHA3-256SUMS.txt")]:
    lines = []
    for path in files:
        h = hashlib.new(alg)
        with open(path, "rb") as f:
            for chunk in iter(lambda: f.read(65536), b""):
                h.update(chunk)
        lines.append(f"{h.hexdigest()}  {path}\n")
    with open(out_name, "w", encoding="utf-8") as out:
        out.writelines(lines)
PY
)

ls -lh "$OUT_DIR"

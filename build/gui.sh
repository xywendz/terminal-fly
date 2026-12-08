#!/usr/bin/env bash
# Build the terminal-fly macOS app bundle (.app) and installer (.dmg).
#
# Wails v3 on macOS requires CGO (WebKit via system WKWebView), so this
# script must run on a macOS host — the GitHub workflow uses macos-latest.
# See build/gui.ps1 for the Windows equivalent.
set -euo pipefail
cd "$(dirname "$0")/.."

# ---- 1. Version (same ldflags contract as the Windows build) ----
version="dev"
if git_ver=$(git describe --tags --always 2>/dev/null); then
  version="$git_ver"
fi
echo "==> Version: $version"

# ---- 2. Frontend ----
echo "==> Building frontend"
(
  cd frontend
  if [ ! -d node_modules ]; then
    npm install
  fi
  npm run build
)

# ---- 3. Embedded assets ----
echo "==> Copying frontend assets"
rm -rf cmd/terminal-fly-gui/assets
mkdir -p cmd/terminal-fly-gui/assets
cp -R frontend/dist/. cmd/terminal-fly-gui/assets/

# ---- 4. Icon (.icns from logo.png, single source of truth) ----
echo "==> Generating macOS icon"
mkdir -p build/darwin
wails3 generate icons -input logo.png -macfilename build/darwin/icon.icns

# ---- 5. Go build per architecture (CGO required), then lipo ----
APP="dist/terminal-fly.app"
BIN_DIR="$APP/Contents/MacOS"
RES_DIR="$APP/Contents/Resources"
rm -rf "$APP"
mkdir -p "$BIN_DIR" "$RES_DIR"

LD_FLAGS="-s -w -X github.com/xywendz/terminal-fly/internal/bridge.Version=$version"
if [ -n "${TERMINAL_FLY_GITHUB_CLIENT_ID:-}" ]; then
  LD_FLAGS="$LD_FLAGS -X github.com/xywendz/terminal-fly/internal/platform/github.ClientID=$TERMINAL_FLY_GITHUB_CLIENT_ID"
fi

build_arch() {
  echo "==> Building darwin/$1"
  GOOS=darwin GOARCH="$1" CGO_ENABLED=1 \
    go build -trimpath -ldflags "$LD_FLAGS" \
    -o "$BIN_DIR/terminal-fly-$1" ./cmd/terminal-fly-gui
}

arch_inputs=()
for arch in arm64 amd64; do
  # 单架构失败不致命：以能构建成功的架构继续打包。
  if build_arch "$arch"; then
    arch_inputs+=("$BIN_DIR/terminal-fly-$arch")
  fi
done
if [ ${#arch_inputs[@]} -eq 0 ]; then
  echo "no darwin binary was built" >&2
  exit 1
fi

if lipo -create -output "$BIN_DIR/terminal-fly" "${arch_inputs[@]}" 2>/dev/null; then
  arch_tag="universal"
  echo "==> Universal binary (lipo)"
else
  mv "${arch_inputs[0]}" "$BIN_DIR/terminal-fly"
  arch_tag="${arch_inputs[0]##*-}"
  echo "==> Single-arch binary: $arch_tag"
fi
rm -f "$BIN_DIR"/terminal-fly-arm64 "$BIN_DIR"/terminal-fly-amd64

# ---- 6. App bundle layout ----
# Info.plist 的版本字段必须是 X.Y.Z：去掉前导 v 与 git describe 的后缀。
plist_version="$(printf '%s' "${version#v}" | sed 's/-.*//')"
[ -n "$plist_version" ] || plist_version="0.0.0"
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundlePackageType</key>
    <string>APPL</string>
    <key>CFBundleName</key>
    <string>terminal-fly</string>
    <key>CFBundleDisplayName</key>
    <string>terminal-fly</string>
    <key>CFBundleExecutable</key>
    <string>terminal-fly</string>
    <key>CFBundleIdentifier</key>
    <string>com.xywendz.terminal-fly</string>
    <key>CFBundleVersion</key>
    <string>$plist_version</string>
    <key>CFBundleShortVersionString</key>
    <string>$plist_version</string>
    <key>CFBundleIconFile</key>
    <string>icon.icns</string>
    <key>LSMinimumSystemVersion</key>
    <string>11.0</string>
    <key>NSHighResolutionCapable</key>
    <true/>
    <key>NSPrincipalClass</key>
    <string>NSApplication</string>
</dict>
</plist>
PLIST
cp build/darwin/icon.icns "$RES_DIR/icon.icns"
cat > "$APP/Contents/PkgInfo" <<'PKG'
APPL????
PKG

# 未签名应用在 Apple Silicon 上会被 Gatekeeper 直接拦截，至少做 ad-hoc 签名。
if command -v codesign >/dev/null 2>&1; then
  codesign --force --deep --sign - "$APP" || echo "==> codesign failed (continuing, unsigned)"
fi

# ---- 7. DMG installer ----
DMG="dist/terminal-fly-setup-darwin-${arch_tag}.dmg"
STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT
cp -R "$APP" "$STAGE/terminal-fly.app"
ln -s /Applications "$STAGE/Applications"
echo "==> Creating $DMG"
hdiutil create -volname "terminal-fly" -srcfolder "$STAGE" -ov -format UDZO "$DMG"

echo "==> Built $DMG ($(du -h "$DMG" | cut -f1))"

# ---- 8. Updater payload ----
# 更新器解压 zip 后拿到顶层 .app 目录，再原地替换正在运行的 bundle；
# dmg 是首次安装用的，不能被更新器当作替换载荷。
ZIP="dist/terminal-fly-gui-darwin-${arch_tag}.zip"
rm -f "$ZIP"
ditto -c -k --keepParent "$APP" "$ZIP"
echo "==> Built $ZIP ($(du -h "$ZIP" | cut -f1))"

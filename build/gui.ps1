# Build the terminal-fly Windows GUI (Wails v3 + Vue 3).
#
# Wails v3 on Windows is pure Go: CGO_ENABLED=0, no mingw-w64 required.
# The real entry is cmd/terminal-fly-gui/main.go (//go:build windows);
# stub.go only exists so `go build ./...` works on non-Windows hosts.
#
# NOTE: keep this file ASCII-only. Windows PowerShell 5.1 decodes BOM-less
# UTF-8 .ps1 files as ANSI, which corrupts non-ASCII text and breaks parsing.
$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")

# ---- 1. Version (injected into internal/bridge.Version) ----
$version = "dev"
try { $version = (git describe --tags --always 2>$null).Trim() } catch { }
if (-not $version) { $version = "dev" }
Write-Host "==> Version: $version"

# ---- 2. Build the Vue frontend ----
Write-Host "==> Building frontend"
Push-Location frontend
if (-not (Test-Path node_modules)) {
    npm install
    if ($LASTEXITCODE -ne 0) { Pop-Location; exit $LASTEXITCODE }
}
npm run build
if ($LASTEXITCODE -ne 0) { Pop-Location; exit $LASTEXITCODE }
Pop-Location

# ---- 3. Copy frontend output into the Go embed directory ----
$assets = "cmd/terminal-fly-gui/assets"
Remove-Item -Recurse -Force $assets -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force -Path $assets | Out-Null
Copy-Item -Recurse -Force frontend/dist/* $assets/
Write-Host "==> Assets copied to $assets"

# ---- 4. Icon resources (single source of truth: logo.png) ----
$wails = Get-Command wails3 -ErrorAction SilentlyContinue
if (-not $wails) {
    throw "wails3 CLI not found. Install it with: go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0"
}

$guiDir = "cmd/terminal-fly-gui"
$iconDir = "build/windows"
$iconFile = Join-Path $iconDir "icon.ico"
$arch = (go env GOARCH).Trim()
$syso = Join-Path $guiDir "rsrc_windows_$arch.syso"

Copy-Item -Force logo.png (Join-Path $guiDir "icon.png")
New-Item -ItemType Directory -Force -Path $iconDir | Out-Null

$macTmp = Join-Path $env:TEMP "terminal-fly-icon.icns"
wails3 generate icons -input logo.png -windowsfilename $iconFile -macfilename $macTmp
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

# Embeds the .ico, the app manifest and version info as PE resources.
wails3 generate syso -icon $iconFile `
    -manifest (Join-Path $iconDir "wails.exe.manifest") `
    -info (Join-Path $iconDir "info.json") `
    -arch $arch -out $syso
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Write-Host "==> Windows icon resource: $syso"

# ---- 5. Go build (pure Go, no CGO) ----
$env:CGO_ENABLED = "0"
$env:GOOS = "windows"

New-Item -ItemType Directory -Force -Path dist | Out-Null
$ldflags = "-s -w -buildid= -H windowsgui -X github.com/xywendz/terminal-fly/internal/bridge.Version=$version"
if ($env:TERMINAL_FLY_GITHUB_CLIENT_ID) {
  $ldflags += " -X github.com/xywendz/terminal-fly/internal/platform/github.ClientID=$env:TERMINAL_FLY_GITHUB_CLIENT_ID"
}
go build -trimpath `
  -ldflags "$ldflags" `
  -o dist/terminal-fly-gui.exe ./cmd/terminal-fly-gui
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

$size = [math]::Round((Get-Item dist/terminal-fly-gui.exe).Length / 1MB, 1)
Write-Host "==> Built dist/terminal-fly-gui.exe ($size MB)"

# ---- 6. NSIS installer (admin manifest) ----
# NSIS is optional: if makensis is not on PATH, only the portable exe is built.
# Set TERMINAL_FLY_SKIP_INSTALLER=1 to skip the installer explicitly.
if ($env:TERMINAL_FLY_SKIP_INSTALLER -ne "1") {
    if (Get-Command makensis -ErrorAction SilentlyContinue) {
        Write-Host "==> Building NSIS installer (admin manifest)"
        & (Join-Path $PSScriptRoot "installer.ps1")
    } else {
        Write-Host "==> makensis not found; skipping NSIS installer (portable exe only)"
    }
} else {
    Write-Host "==> Skipping NSIS installer (TERMINAL_FLY_SKIP_INSTALLER=1)"
}

Write-Host "==> Done"

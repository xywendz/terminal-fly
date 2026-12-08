# Build the terminal-fly Windows installer from the GUI exe produced by gui.ps1.
# Requires NSIS 3 (makensis on PATH). Keep this script ASCII-only for PS 5.1.
$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")

$exe = "dist/terminal-fly-gui.exe"
if (-not (Test-Path $exe)) {
    throw "dist/terminal-fly-gui.exe not found. Run ./build/gui.ps1 first."
}

# CI compiles installer.nsi under the ACP code page. Non-ASCII literals become
# mojibake in the installer UI, so keep the source ASCII-only.
$nsi = Join-Path $PSScriptRoot "windows\installer.nsi"
$nsiBytes = [System.IO.File]::ReadAllBytes($nsi)
if (@($nsiBytes | Where-Object { $_ -gt 127 }).Count -gt 0) {
    throw "installer.nsi must be ASCII-only to avoid garbled installer UI text."
}

$makensis = Get-Command makensis -ErrorAction SilentlyContinue
if (-not $makensis) {
    throw "makensis not found. Install NSIS 3 and add it to PATH (https://nsis.sourceforge.io/)."
}

# Same version source as gui.ps1 so installer/About/update agree.
$version = "dev"
try { $version = (git describe --tags --always 2>$null).Trim() }
catch { }
if (-not $version) { $version = "dev" }

# NSIS version resource needs four numeric components (dev -> 0.0.0.0).
$numericVersion = "0.0.0.0"
$match = [regex]::Match($version, '(\d+)\.(\d+)\.(\d+)')
if ($match.Success) {
    $numericVersion = "{0}.{1}.{2}.0" -f $match.Groups[1].Value, $match.Groups[2].Value, $match.Groups[3].Value
}
$displayVersion = $version -replace '^v', ''

Push-Location (Join-Path $PSScriptRoot "windows")
try {
    & $makensis.Source "/DAPP_VERSION=$displayVersion" "/DAPP_VERSION_NUM=$numericVersion" installer.nsi
    if ($LASTEXITCODE -ne 0) { throw "makensis failed with exit code $LASTEXITCODE" }
}
finally {
    Pop-Location
}

$setup = "dist/terminal-fly-setup-windows-amd64.exe"
if (-not (Test-Path $setup)) { throw "Installer was not produced: $setup" }

# Guard against a silently stale/incorrect manifest: the NSIS source declares
# RequestExecutionLevel admin, so the compiled EXE must embed a manifest with
# requireAdministrator (or NSIS's level="admin" spelling).
$fullPath = (Resolve-Path $setup).Path
$bytes = [System.IO.File]::ReadAllBytes($fullPath)
$text = [System.Text.Encoding]::ASCII.GetString($bytes)
if ($text -notmatch 'requireAdministrator' -and $text -notmatch 'level="admin"') {
    throw "Installer manifest does not request administrator privileges. Check RequestExecutionLevel in build/windows/installer.nsi."
}

$sizeMB = [math]::Round((Get-Item $setup).Length / 1MB, 1)
Write-Host "Built $setup ($sizeMB MB, version $version, admin manifest verified)"

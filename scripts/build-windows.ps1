$ErrorActionPreference = "Stop"
Set-Location (Split-Path -Parent $PSScriptRoot)

$version = (git describe --tags --abbrev=0 2>$null)
if (-not $version) {
    $version = "0.0.0"
} else {
    $version = $version.TrimStart("v")
}

New-Item -ItemType Directory -Force -Path build | Out-Null
go run ./tools/winres -version $version

$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w -H=windowsgui -X dot/internal/update.Version=$version" -o build\dot-vaultr.exe ./cmd/dot
Write-Host "Built build\dot-vaultr.exe (Windows GUI, no terminal)"

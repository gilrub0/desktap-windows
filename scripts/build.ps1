$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent $PSScriptRoot
Push-Location $Root
try {
    $goExe = (Get-Command go -ErrorAction SilentlyContinue).Source
    if (-not $goExe) {
        $candidate = "C:\Program Files\Go\bin\go.exe"
        if (Test-Path $candidate) { $goExe = $candidate }
    }
    if (-not $goExe) {
        throw "Go compiler not found on PATH or in C:\Program Files\Go\bin\go.exe"
    }

    $binDir = Join-Path $Root "bin"
    New-Item -ItemType Directory -Force -Path $binDir | Out-Null
    $outExe = Join-Path $binDir "desktap.exe"

    $env:CGO_ENABLED = "0"
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"

    # Generate Windows PE version info, manifest, and icon resource (.syso)
    Write-Host "Embedding Windows PE version info, manifest, and icon..."
    & $goExe run github.com/tc-hib/go-winres@v0.3.3 make --in cmd/desktap/winres/winres.json --out cmd/desktap/rsrc --arch amd64
    if ($LASTEXITCODE -ne 0) {
        throw "go-winres failed with exit code $LASTEXITCODE"
    }

    # Note: intentionally omitting -s -w to preserve Go symbols and reduce Windows Defender false positives
    Write-Host "Building DeskTap ($outExe)..."
    & $goExe build -trimpath -ldflags="-H=windowsgui" -o $outExe ./cmd/desktap
    if ($LASTEXITCODE -ne 0) {
        throw "go build failed with exit code $LASTEXITCODE"
    }

    $sizeMB = [Math]::Round((Get-Item $outExe).Length / 1MB, 2)
    Write-Host "Build succeeded: $outExe ($sizeMB MB)"
}
finally {
    Pop-Location
}

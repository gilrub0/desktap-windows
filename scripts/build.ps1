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

    Write-Host "Building DeskTap ($outExe)..."
    & $goExe build -trimpath -ldflags="-s -w -H=windowsgui" -o $outExe ./cmd/desktap
    if ($LASTEXITCODE -ne 0) {
        throw "go build failed with exit code $LASTEXITCODE"
    }

    $sizeMB = [Math]::Round((Get-Item $outExe).Length / 1MB, 2)
    Write-Host "Build succeeded: $outExe ($sizeMB MB)"
}
finally {
    Pop-Location
}

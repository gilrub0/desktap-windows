param(
    [switch]$RemoveData
)

$ErrorActionPreference = "Stop"

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Host "Requesting Administrator privileges to uninstall DeskTap service & firewall rule..."
    $argList = @(
        "-NoProfile",
        "-ExecutionPolicy", "Bypass",
        "-File", "`"$PSCommandPath`""
    )
    if ($RemoveData) { $argList += "-RemoveData" }
    Start-Process -FilePath "powershell.exe" -Verb RunAs -ArgumentList $argList -Wait
    exit $LASTEXITCODE
}

$TaskName = "DeskTapHost"
$FirewallRuleName = "DeskTap LAN Host"
$InstallDir = Join-Path $env:LOCALAPPDATA "DeskTap"

Get-Process -Name "desktap" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 300

if (Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue) {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
    Write-Host "Removed Scheduled Task: $TaskName"
}

$rules = Get-NetFirewallRule -DisplayName $FirewallRuleName -ErrorAction SilentlyContinue
if ($rules) {
    $rules | Remove-NetFirewallRule
    Write-Host "Removed Firewall rule: $FirewallRuleName"
}

if ($RemoveData -and (Test-Path $InstallDir)) {
    Remove-Item -Path $InstallDir -Recurse -Force
    Write-Host "Removed $InstallDir"
} else {
    $exePath = Join-Path $InstallDir "desktap.exe"
    if (Test-Path $exePath) {
        Remove-Item -Path $exePath -Force
        Write-Host "Removed $exePath (kept config.json; pass -RemoveData to remove all)"
    }
}

Write-Host "DeskTap has been uninstalled." -ForegroundColor Green

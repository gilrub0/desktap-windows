param(
    [int]$Port = 8765,
    [switch]$NoLaunch
)

$ErrorActionPreference = "Stop"

# Self-elevate via UAC once so we can register an elevated logon task and Windows Firewall rule
$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Host "Requesting Administrator privileges for one-time DeskTap service & firewall setup..."
    $argList = @(
        "-NoProfile",
        "-ExecutionPolicy", "Bypass",
        "-File", "`"$PSCommandPath`"",
        "-Port", $Port
    )
    if ($NoLaunch) { $argList += "-NoLaunch" }
    Start-Process -FilePath "powershell.exe" -Verb RunAs -ArgumentList $argList -Wait
    exit $LASTEXITCODE
}

$Root = Split-Path -Parent $PSScriptRoot
$SourceExe = Join-Path $Root "bin\desktap.exe"

if (-not (Test-Path $SourceExe)) {
    Write-Host "bin\desktap.exe not found; running build script first..."
    & (Join-Path $PSScriptRoot "build.ps1")
}

$InstallDir = Join-Path $env:LOCALAPPDATA "DeskTap"
$TargetExe = Join-Path $InstallDir "desktap.exe"
$TaskName = "DeskTapHost"
$FirewallRuleName = "DeskTap LAN Host"

# Stop existing running instance before replacing binary
Get-Process -Name "desktap" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 300

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
Copy-Item -Path $SourceExe -Destination $TargetExe -Force
Write-Host "Installed binary to $TargetExe"

# Register Windows Scheduled Task to autostart silently at login with Highest Privileges
$currentUser = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
$action = New-ScheduledTaskAction -Execute $TargetExe -Argument "--autostart --port $Port" -WorkingDirectory $InstallDir
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $currentUser
$taskPrincipal = New-ScheduledTaskPrincipal -UserId $currentUser -LogonType Interactive -RunLevel Highest
$settings = New-ScheduledTaskSettingsSet `
    -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries `
    -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -MultipleInstances IgnoreNew `
    -RestartCount 3 `
    -RestartInterval (New-TimeSpan -Minutes 1)

if (Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue) {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
}
Register-ScheduledTask `
    -TaskName $TaskName `
    -Action $action `
    -Trigger $trigger `
    -Principal $taskPrincipal `
    -Settings $settings `
    -Description "DeskTap elevated LAN keyboard & trackpad host (starts automatically at Windows login)." | Out-Null
Write-Host "Registered elevated autostart Scheduled Task: $TaskName"

# Configure Windows Defender Firewall rule strictly for Private LAN networks
Get-NetFirewallRule -DisplayName $FirewallRuleName -ErrorAction SilentlyContinue | Remove-NetFirewallRule -ErrorAction SilentlyContinue
New-NetFirewallRule `
    -DisplayName $FirewallRuleName `
    -Direction Inbound `
    -Action Allow `
    -Protocol TCP `
    -LocalPort $Port `
    -Program $TargetExe `
    -Profile Private `
    -Description "Allow phone devices on Private LAN networks to reach DeskTap." | Out-Null
Write-Host "Configured Private-LAN Windows Firewall rule: $FirewallRuleName (TCP $Port)"

if (-not $NoLaunch) {
    Write-Host "Starting DeskTap and opening the Connect QR Code window..."
    Start-ScheduledTask -TaskName $TaskName
    Start-Sleep -Milliseconds 900
    # Second launch signals the running single-instance host to pop up its Connect QR window
    Start-Process -FilePath $TargetExe -ArgumentList "--show-qr"
}

Write-Host ""
Write-Host "DeskTap is installed and running in your System Tray!" -ForegroundColor Green

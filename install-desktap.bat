@echo off
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\install-service.ps1" %*
if %ERRORLEVEL% NEQ 0 pause

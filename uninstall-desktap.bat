@echo off
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\uninstall-service.ps1" %*
if %ERRORLEVEL% NEQ 0 pause

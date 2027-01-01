# DeskTap

**DeskTap** is a fast, native Go Windows background host and mobile web app (PWA) that turns your phone into a secure wireless keyboard, media deck, and multi-touch trackpad for your PC over your local LAN.

## Features
- **Zero phone app install**: Scan the QR code from the PC System Tray in Safari or Chrome (or Add to Home Screen as a PWA).
- **Dynamic 6-digit PIN security**: Every new session shows a fresh one-time PIN in an always-on-top, non-focus-stealing PC popup (60s expiry, single-use, brute-force lockout, CSWSH Origin protection, LAN-only IP filtering, and automatic stuck-key release on disconnect).
- **Multi-touch Trackpad**: 1-finger move with velocity curve, tap-to-click, double-tap-and-drag, Drag Lock button, 2-finger tap right-click, 2-finger smooth vertical/horizontal scroll, and 3-finger middle-click.
- **Full Keyboard & Special/Media Keys**: Live typing with IME/swipe/Unicode/emoji support, Compose & Send mode, sticky modifiers (`Ctrl`, `Alt`, `Shift`, `Win`), quick combos (`Copy`, `Paste`, `Undo`, `Alt+Tab`), arrow D-pad, `F1–F12`, and media/volume keys.
- **Elevated Windows Autostart Service**: Runs silently at login via Task Scheduler (`RunLevel: Highest`) so it can control even elevated Admin windows like Task Manager, with a Private-network-only Windows Firewall rule.

## Quick Start

1. **Install Autostart Service & Firewall Rule** (prompts UAC once):
   Double-click `install-desktap.bat`, or run in PowerShell:
   ```powershell
   powershell -ExecutionPolicy Bypass -File .\scripts\install-service.ps1
   ```
   DeskTap builds automatically if needed, installs into `%LOCALAPPDATA%\DeskTap\desktap.exe`, starts silently in your System Tray, and opens the **Connect QR Code** window. Scan it on your phone (same Wi-Fi LAN), enter the 6-digit PIN displayed on your PC, and start controlling!

2. **Uninstall**:
   Double-click `uninstall-desktap.bat`, or run:
   ```powershell
   powershell -ExecutionPolicy Bypass -File .\scripts\uninstall-service.ps1
   ```
   (Add `-RemoveData` to also delete `%LOCALAPPDATA%\DeskTap\config.json`.)

## Configuration
Settings are saved at `%LOCALAPPDATA%\DeskTap\config.json` (defaults: port `8765`, PIN TTL `60s`, idle lock `30m`, `lan_only: true`).

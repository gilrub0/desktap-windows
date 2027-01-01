# DeskTap

**DeskTap** is a fast, native Go Windows background host and mobile web app (PWA) that turns your phone into a secure wireless keyboard, media deck, and multi-touch trackpad for your PC over your local LAN.

## Download & Run (Single `.exe` — Self-Installing)

1. Download **`desktap.exe`** from [GitHub Releases](https://github.com/gilrub0/desktap-windows/releases/latest).
2. Double-click **`desktap.exe`**:
   - Choose **Yes** to install DeskTap automatically (copies to `%LOCALAPPDATA%\DeskTap\desktap.exe`, registers the elevated Windows login autostart task `DeskTapHost`, configures a Private-LAN-only Windows Firewall rule, and launches).
   - Or choose **No** to run once in portable mode without installing.
3. Scan the **Connect QR Code** with your phone camera (on the same Wi-Fi network), enter the **6-digit PIN** shown in the corner of your PC screen, and start controlling!

> **Uninstall anytime**: Right-click the DeskTap icon in the Windows System Tray → **Uninstall DeskTap...** (or run `desktap.exe --uninstall`).

## Features
- **Zero phone app install**: Works in Safari or Chrome on any phone on your Wi-Fi LAN (supports Add to Home Screen as a PWA).
- **Dynamic 6-digit PIN security**: Every new session shows a fresh one-time PIN in an always-on-top, non-focus-stealing PC popup (60s expiry, single-use, brute-force lockout, CSWSH Origin validation, LAN-only IP filtering, and automatic stuck-key release on disconnect).
- **Multi-touch Trackpad**: 1-finger move with velocity curve, tap-to-click, double-tap-and-drag, Drag Lock button, 2-finger tap right-click, 2-finger smooth vertical/horizontal scroll, and 3-finger middle-click.
- **Full Keyboard & Special/Media Keys**: Live typing with IME/swipe/Unicode/emoji support, Compose & Send mode, sticky modifiers (`Ctrl`, `Alt`, `Shift`, `Win`), quick combos (`Copy`, `Paste`, `Undo`, `Alt+Tab`), arrow D-pad, `F1–F12`, and media/volume keys.
- **Elevated Windows Autostart Service**: Runs silently at login via Task Scheduler (`RunLevel: Highest`) so it can control even elevated Admin windows like Task Manager, with a Private-network-only Windows Firewall rule.

## Building from Source

Requires Go 1.24+ on Windows (`CGO_ENABLED=0`, zero C/C++ build tools required):

```powershell
go test -v ./...
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1
```

You can also install or uninstall via CLI flags or the helper scripts:
- `desktap.exe --install` / `desktap.exe --uninstall`
- `desktap.exe --portable` (run once without install prompt)
- `desktap.exe --show-qr` (focus/show the Connect QR Code window)
- `install-desktap.bat` / `uninstall-desktap.bat`

## Configuration
Settings are stored at `%LOCALAPPDATA%\DeskTap\config.json` (defaults: port `8765`, PIN TTL `60s`, idle lock `30m`, `lan_only: true`).

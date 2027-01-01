# DeskTap

**DeskTap** is a fast, native Go Windows background host and mobile web app (PWA) that turns your phone into a secure wireless keyboard, media deck, multi-touch trackpad, and **microphone** for your PC over your local LAN.

## Download & Run (Single `.exe` — Self-Installing)

1. Download **`desktap.exe`** from [GitHub Releases](https://github.com/gilrub0/desktap-windows/releases/latest).
2. Double-click **`desktap.exe`**:
   - Choose **Install DeskTap** (with the preselected **VB-Audio Virtual Cable** checkbox for Phone Microphone support) to copy to `%LOCALAPPDATA%\DeskTap\desktap.exe`, register the elevated Windows login autostart task `DeskTapHost`, configure a Private-LAN-only Windows Firewall rule, and launch.
   - Or uncheck VB-CABLE / click **Run Portable** — the **Mic** button stays disabled until VB-CABLE is installed, and you can install it anytime later from DeskTap **Settings** or the System Tray menu.
3. Scan the **Connect QR Code** (`https://<LAN-IP>:8765`, accept the local certificate once or install DeskTap's Root CA from Settings), enter the **6-digit PIN** shown in the corner of your PC screen, and start controlling!

> **Uninstall anytime**: Right-click the DeskTap icon in the Windows System Tray → **Uninstall DeskTap...** (or run `desktap.exe --uninstall`).

## Features
- **Phone Microphone Passthrough**: Streams low-latency 48kHz PCM audio from your phone mic over HTTPS/WSS into **VB-Audio Virtual Cable** (`CABLE Output` appears as a real Windows Microphone in Discord, Zoom, OBS, and games). Includes Toggle Mute & Push-to-Talk modes, live VU meter, noise suppression / echo cancellation / auto-gain toggles, Mic Gain boost, and a red **Mic LIVE** tray indicator + instant Mute in the Windows System Tray.
- **Built-in Local HTTPS**: Auto-generates a persistent Local Root CA and LAN-IP SAN certificate (`https://<LAN-IP>:8765`) with automatic HTTP→HTTPS redirect on the same port and a downloadable Root CA in Settings.
- **Dynamic 6-digit PIN security**: Every new session shows a fresh one-time PIN in an always-on-top, non-focus-stealing PC popup (60s expiry, single-use, brute-force lockout, CSWSH Origin validation, LAN-only IP filtering, and automatic stuck-key release on disconnect).
- **Built-in Self-Updater**: Manually check GitHub Releases and apply SHA-256-verified in-place updates directly from the Windows System Tray (`Check for Updates...`) or Phone Settings (`DeskTap Updates`) with clean restart handover (no UAC prompt required).
- **Multi-touch Trackpad**: 1-finger move with velocity curve, tap-to-click, double-tap-and-drag, Drag Lock button, 2-finger tap right-click, 2-finger smooth vertical/horizontal scroll, and 3-finger middle-click.
- **Full Keyboard & Special/Media Keys**: Compact Live Type streaming bar with `Home` / `←` / `→` / `End` cursor buttons and IME/swipe/Unicode/emoji support, Compose & Send mode, sticky modifiers (`Ctrl`, `Alt`, `Shift`, `Win`), quick combos (`Copy`, `Paste`, `Undo`, `Alt+Tab`), arrow D-pad, `F1–F12`, **Task Manager** (`Ctrl+Shift+Esc`), and media/volume keys.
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

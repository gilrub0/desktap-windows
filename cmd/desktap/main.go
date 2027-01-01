//go:build windows

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"desktap/internal/audio"
	"desktap/internal/auth"
	"desktap/internal/config"
	"desktap/internal/input"
	"desktap/internal/installer"
	"desktap/internal/server"
	"desktap/internal/tlsutil"
	"desktap/internal/winui"
	"desktap/web"
)

func main() {
	portFlag := flag.Int("port", 0, "TCP port to listen on (overrides config.json)")
	showQRFlag := flag.Bool("show-qr", false, "Open the Connect QR Code window immediately on start")
	autostartFlag := flag.Bool("autostart", false, "Run silently in the System Tray (used by Windows login task)")
	portableFlag := flag.Bool("portable", false, "Run once without prompting to install autostart service")
	headlessFlag := flag.Bool("headless", false, "Run without tray icon or native popups (logs PINs to stdout)")
	installFlag := flag.Bool("install", false, "Install DeskTap autostart service and Private-LAN firewall rule")
	withVBCableFlag := flag.Bool("with-vbcable", false, "Also install VB-Audio Virtual Cable during --install")
	installVBCableOnlyFlag := flag.Bool("install-vbcable", false, "Install VB-Audio Virtual Cable driver only")
	uninstallFlag := flag.Bool("uninstall", false, "Remove DeskTap autostart service, firewall rule, and binary")
	noLaunchFlag := flag.Bool("no-launch", false, "Do not launch DeskTap after --install")
	targetDirFlag := flag.String("target-dir", "", "Internal: install target directory passed across UAC")
	targetUserFlag := flag.String("target-user", "", "Internal: Windows logon user passed across UAC")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Printf("config warning: %v (using defaults)", err)
		cfg = config.Default()
	}
	if *portFlag > 0 && *portFlag <= 65535 {
		cfg.Port = *portFlag
	}

	// Standalone VB-CABLE driver installation (invoked from Settings or Tray)
	if *installVBCableOnlyFlag {
		relaunched, err := installer.InstallVBCableElevated()
		if err != nil {
			installer.ShowError("VB-CABLE Install Failed", err.Error())
			os.Exit(1)
		}
		if !relaunched {
			installer.ShowInfo("VB-Audio Virtual Cable Installed", "VB-Audio Virtual Cable is installed! Phone microphone passthrough is now available in DeskTap (a reboot may be required if Windows doesn't show CABLE Input yet).")
		}
		return
	}

	// Explicit --install mode
	if *installFlag {
		opts := installer.DefaultOptions(cfg.Port)
		if *targetDirFlag != "" {
			opts.TargetDir = *targetDirFlag
		}
		if *targetUserFlag != "" {
			opts.TargetUser = *targetUserFlag
		}
		opts.NoLaunch = *noLaunchFlag
		opts.InstallVBCable = *withVBCableFlag
		if _, err := installer.Install(opts); err != nil {
			installer.ShowError("DeskTap Install Failed", err.Error())
			os.Exit(1)
		}
		return
	}

	// Explicit --uninstall mode
	if *uninstallFlag {
		targetDir := *targetDirFlag
		if targetDir == "" {
			targetDir = config.DataDir()
		}
		relaunched, err := installer.Uninstall(targetDir)
		if err != nil {
			installer.ShowError("DeskTap Uninstall Failed", err.Error())
			os.Exit(1)
		}
		if !relaunched {
			installer.ShowInfo("DeskTap Uninstalled", "DeskTap's autostart task, Private-LAN firewall rule, and installed binary have been removed.")
		}
		return
	}

	// Single-instance check: if already running, wake it to open the Connect QR window and exit.
	if !*headlessFlag {
		mutexHandle, isFirst := winui.AcquireSingleInstance()
		if !isFirst {
			os.Exit(0)
		}
		defer syscall.CloseHandle(syscall.Handle(mutexHandle))
	}

	audioEng := audio.NewWinMMController()
	initialAudio := audioEng.Status()

	// First-run self-installer experience when a user double-clicks a downloaded desktap.exe
	isInstalled := installer.IsRunningFromInstallDir() || installer.IsInstalled()
	autoShowQR := *showQRFlag
	if !*headlessFlag && !*autostartFlag {
		if !installer.IsRunningFromInstallDir() && !*portableFlag && !*showQRFlag {
			res := installer.PromptSetupDialog(initialAudio.VBCableInstalled)
			switch res.Choice {
			case installer.ChoiceInstall:
				opts := installer.DefaultOptions(cfg.Port)
				opts.InstallVBCable = res.InstallVBCable
				if _, err := installer.Install(opts); err != nil {
					installer.ShowError("DeskTap Install Failed", err.Error())
					os.Exit(1)
				}
				return
			case installer.ChoiceCancel:
				return
			case installer.ChoicePortable:
				autoShowQR = true
			}
		} else {
			autoShowQR = true
		}
	}

	certDir := filepath.Join(config.DataDir(), "certs")
	tlsBundle, err := tlsutil.LoadOrCreate(certDir)
	if err != nil {
		if !*headlessFlag {
			installer.ShowError("DeskTap TLS Error", fmt.Sprintf("Failed to initialize local HTTPS certificate:\n%v", err))
		}
		log.Fatalf("DeskTap TLS init failed: %v", err)
	}

	ctrl := input.NewWin32Controller()
	var srv *server.Server
	var uiApp *winui.App

	callbacks := auth.Callbacks{
		OnPINRequested: func(ch auth.PendingChallenge) {
			if *headlessFlag {
				log.Printf("[DeskTap] PIN requested by %s (%s): %s (expires %s)",
					ch.DeviceName, ch.ClientIP, ch.PIN, ch.ExpiresAt.Format(time.Kitchen))
				return
			}
			if uiApp != nil {
				uiApp.ShowPIN(ch)
			}
		},
		OnPINClosed: func(reason string) {
			if *headlessFlag {
				log.Printf("[DeskTap] PIN closed: %s", reason)
				return
			}
			if uiApp != nil {
				uiApp.HidePIN()
			}
		},
		OnSessionChanged: func(active *auth.Session) {
			if active == nil && srv != nil {
				srv.KickActiveSession("disconnected")
			}
			if *headlessFlag {
				if active != nil {
					log.Printf("[DeskTap] Session connected: %s (%s)", active.DeviceName, active.ClientIP)
				} else {
					log.Printf("[DeskTap] Session disconnected")
				}
				return
			}
			if uiApp != nil {
				uiApp.UpdateSession(active)
			}
		},
		OnPauseChanged: func(paused bool) {
			if srv != nil {
				srv.NotifyPause(paused)
			}
			if uiApp != nil {
				uiApp.UpdatePaused(paused)
			}
		},
	}

	authMgr := auth.NewManager(cfg, callbacks)
	srv = server.New(cfg, authMgr, ctrl, web.FS(), server.Options{
		Audio:     audioEng,
		CACertPEM: tlsBundle.CACertPEM,
		OnMicChanged: func(live bool, vbInstalled bool) {
			if *headlessFlag {
				log.Printf("[DeskTap] Mic state changed: live=%v vbInstalled=%v", live, vbInstalled)
				return
			}
			if uiApp != nil {
				uiApp.UpdateMicState(live, vbInstalled)
			}
		},
		OnInstallVBCable: func() error {
			_, err := installer.InstallVBCableElevated()
			return err
		},
	})

	stopReaper := make(chan struct{})
	go authMgr.StartReaper(stopReaper)

	addr := fmt.Sprintf("0.0.0.0:%d", cfg.Port)
	rawLn, err := net.Listen("tcp", addr)
	if err != nil {
		if !*headlessFlag {
			installer.ShowError("DeskTap Port In Use", fmt.Sprintf("Could not listen on %s:\n%v", addr, err))
		}
		log.Fatalf("DeskTap failed to listen on %s: %v", addr, err)
	}
	httpsLn := tlsutil.WrapHTTPSWithRedirect(rawLn, tlsBundle.TLSConfig)

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := httpServer.Serve(httpsLn); err != nil && err != http.ErrServerClosed {
			log.Printf("HTTPS server error: %v", err)
		}
	}()

	var stopOnce bool
	shutdown := func() {
		if stopOnce {
			return
		}
		stopOnce = true
		close(stopReaper)
		audioEng.Stop()
		authMgr.DisconnectAll()
		ctrl.ReleaseAll()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	}

	if *headlessFlag {
		log.Printf("DeskTap headless HTTPS listening on https://%s (vbcable=%v)", addr, initialAudio.VBCableInstalled)
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		<-sigCh
		shutdown()
		return
	}

	uiApp = winui.New(winui.Actions{
		Port:             cfg.Port,
		IsInstalled:      isInstalled,
		VBCableInstalled: initialAudio.VBCableInstalled,
		OnDenyPIN: func() {
			authMgr.DenyPending()
		},
		OnDisconnect: func() {
			authMgr.DisconnectAll()
		},
		OnTogglePause: func() bool {
			next := !authMgr.IsPaused()
			authMgr.SetPaused(next)
			return next
		},
		OnMuteMic: func() {
			srv.MuteMic()
		},
		OnInstallVBCable: func() {
			audioEng.SetInstalling(true, "")
			srv.BroadcastAudioStatus()
			_, err := installer.InstallVBCableElevated()
			for i := 0; i < 6; i++ {
				if audioEng.RefreshDevices().VBCableInstalled {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			errMsg := ""
			if err != nil {
				errMsg = err.Error()
				installer.ShowError("VB-CABLE Install Failed", err.Error())
			}
			audioEng.SetInstalling(false, errMsg)
			audioEng.RefreshDevices()
			srv.BroadcastAudioStatus()
		},
		OnInstall: func() {
			res := installer.PromptSetupDialog(audioEng.RefreshDevices().VBCableInstalled)
			if res.Choice != installer.ChoiceInstall {
				return
			}
			opts := installer.DefaultOptions(cfg.Port)
			opts.InstallVBCable = res.InstallVBCable
			if _, err := installer.Install(opts); err != nil {
				installer.ShowError("DeskTap Install Failed", err.Error())
				return
			}
			shutdown()
			uiApp.Quit()
		},
		OnUninstall: func() {
			if !installer.ConfirmUninstall() {
				return
			}
			relaunched, err := installer.Uninstall(config.DataDir())
			if err != nil {
				installer.ShowError("DeskTap Uninstall Failed", err.Error())
				return
			}
			if !relaunched {
				installer.ShowInfo("DeskTap Uninstalled", "DeskTap's autostart task, Private-LAN firewall rule, and installed binary have been removed.")
			}
			shutdown()
			uiApp.Quit()
		},
		OnExit: func() {
			shutdown()
			uiApp.Quit()
		},
	})

	if err := uiApp.Run(autoShowQR); err != nil {
		log.Printf("WinUI exited with error: %v", err)
	}
	shutdown()
}

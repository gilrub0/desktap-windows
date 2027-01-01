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
	"syscall"
	"time"

	"desktap/internal/auth"
	"desktap/internal/config"
	"desktap/internal/input"
	"desktap/internal/server"
	"desktap/internal/winui"
	"desktap/web"
)

func main() {
	portFlag := flag.Int("port", 0, "TCP port to listen on (overrides config.json)")
	showQRFlag := flag.Bool("show-qr", false, "Open the Connect QR Code window immediately on start")
	headlessFlag := flag.Bool("headless", false, "Run without tray icon or native popups (logs PINs to stdout)")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Printf("config warning: %v (using defaults)", err)
		cfg = config.Default()
	}
	if *portFlag > 0 && *portFlag <= 65535 {
		cfg.Port = *portFlag
	}

	if !*headlessFlag {
		mutexHandle, isFirst := winui.AcquireSingleInstance()
		if !isFirst {
			// Another DeskTap instance is already running and was signaled to show its QR window.
			os.Exit(0)
		}
		defer syscall.CloseHandle(syscall.Handle(mutexHandle))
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
	srv = server.New(cfg, authMgr, ctrl, web.FS())

	stopReaper := make(chan struct{})
	go authMgr.StartReaper(stopReaper)

	addr := fmt.Sprintf("0.0.0.0:%d", cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("DeskTap failed to listen on %s: %v", addr, err)
	}

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("HTTP server error: %v", err)
		}
	}()

	shutdown := func() {
		close(stopReaper)
		authMgr.DisconnectAll()
		ctrl.ReleaseAll()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	}

	if *headlessFlag {
		log.Printf("DeskTap headless listening on http://%s", addr)
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		<-sigCh
		shutdown()
		return
	}

	uiApp = winui.New(winui.Actions{
		Port: cfg.Port,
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
		OnExit: func() {
			shutdown()
			uiApp.Quit()
		},
	})

	if err := uiApp.Run(*showQRFlag); err != nil {
		log.Printf("WinUI exited with error: %v", err)
	}
	shutdown()
}

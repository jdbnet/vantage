package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"github.com/jdbnet/vantage/internal/vaults"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const devListen = "127.0.0.1:7689"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dev := hasDevFlag(os.Args[1:])
	if !dev {
		maybeSelfInstall()
	}

	home := desktopDataDir()
	listen := vaults.ListenAddr
	title := "Vantage"
	if dev {
		dir, err := os.MkdirTemp("", "vantage-dev-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		home = dir
		listen = devListen
		title = "Vantage (dev)"
		log.Printf("dev mode: data %s (deleted on exit), API %s", dir, listen)
	}

	mgr, err := vaults.OpenListen(home, listen)
	if err != nil {
		return err
	}
	defer mgr.Close()

	go func() {
		log.Printf("vantage desktop API on %s (home %s, data %s)", mgr.Listen(), home, mgr.DataDir())
		if err := http.ListenAndServe(mgr.Listen(), vaults.LoopbackGuard(mgr)); err != nil {
			log.Printf("local http: %v", err)
		}
	}()

	desktop := NewDesktop(mgr.Listen())
	app := application.New(application.Options{
		Name:        "Vantage",
		Description: "SSH, VNC, and RDP client",
		Services: []application.Service{
			application.NewService(desktop),
		},
		Assets: application.AssetOptions{
			Handler: mgr,
		},
		OnShutdown: func() {
			_ = mgr.Close()
		},
	})

	if runtime.GOOS == "darwin" {
		appMenu := app.Menu.New()
		appMenu.AddRole(application.AppMenu)
		appMenu.AddRole(application.EditMenu)
		app.Menu.Set(appMenu)
	}

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            title,
		Width:            1400,
		Height:           900,
		MinWidth:         800,
		MinHeight:        600,
		MaxWidth:         16384,
		MaxHeight:        16384,
		BackgroundColour: application.NewRGB(13, 17, 23),
	})
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		application.InvokeSync(func() {
			enableWebkitPopouts(window.ID())
		})
	})

	return app.Run()
}

func hasDevFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--dev" || arg == "-dev" {
			return true
		}
	}
	return false
}

func desktopDataDir() string {
	if d := os.Getenv("VANTAGE_DATA_DIR"); d != "" {
		return d
	}
	switch runtime.GOOS {
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "vantage")
		}
	case "darwin":
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, "Library", "Application Support", "vantage")
		}
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "vantage")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "./data"
	}
	return filepath.Join(home, ".local", "share", "vantage")
}

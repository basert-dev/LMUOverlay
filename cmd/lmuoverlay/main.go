// lmuoverlay reads Le Mans Ultimate's shared memory, computes strategy values
// and shows HTML overlays in transparent, click-through, always-on-top windows.
//
// The overlays are also reachable in a browser at http://127.0.0.1:8397/overlays/
// (handy for a second screen, a tablet, or OBS). Run with -headless to skip
// the overlay windows.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"

	"github.com/wailsapp/wails/v3/pkg/application"

	"lmuoverlay/internal/config"
	"lmuoverlay/internal/demo"
	"lmuoverlay/internal/engine"
	"lmuoverlay/internal/lmu"
	"lmuoverlay/internal/server"
)

func main() {
	cfgPath := flag.String("config", "config.json", "config file (created with defaults if missing)")
	headless := flag.Bool("headless", false, "no overlay windows, only the web server")
	demoMode := flag.Bool("demo", false, "feed a simulated race instead of reading the game")
	flag.Parse()

	if err := run(*cfgPath, *headless, *demoMode); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(cfgPath string, headless, demoMode bool) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	eng := engine.New(cfg.Strategy)
	if demoMode {
		eng.SetConnected(true)
		go demo.Run(ctx, eng.Process)
	} else {
		go lmu.Run(ctx, eng.Process, eng.SetConnected)
	}

	srv := server.New(eng, cfg.OverlayDir, cfg.Hz)
	go srv.WatchOverlays(ctx.Done())

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Listen, err)
	}
	httpSrv := &http.Server{Handler: srv.Handler()}
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server", "err", err)
		}
	}()
	defer httpSrv.Close()
	base := "http://" + ln.Addr().String()
	slog.Info("overlays available", "url", base+"/overlays/")

	if headless {
		<-ctx.Done()
		return nil
	}
	return runWindows(ctx, cancel, cfgPath, &cfg, base)
}

// runWindows opens one transparent, click-through window per enabled overlay
// and a tray icon with "Edit layout" (shows frames so you can move/resize,
// saves positions when turned off) and "Quit".
func runWindows(ctx context.Context, cancel context.CancelFunc, cfgPath string, cfg *config.Config, base string) error {
	app := application.New(application.Options{
		Name:        "LMU Overlay",
		Description: "Le Mans Ultimate overlays",
	})

	type win struct {
		cfg *config.Window
		w   *application.WebviewWindow
	}
	var wins []win
	for i := range cfg.Windows {
		wc := &cfg.Windows[i]
		if !wc.Enabled {
			continue
		}
		w := app.Window.NewWithOptions(application.WebviewWindowOptions{
			Name:              wc.Name,
			Title:             "LMU Overlay - " + wc.Name,
			URL:               base + "/overlays/" + wc.Page,
			X:                 wc.X,
			Y:                 wc.Y,
			Width:             wc.Width,
			Height:            wc.Height,
			Frameless:         true,
			AlwaysOnTop:       true,
			IgnoreMouseEvents: true,
			BackgroundType:    application.BackgroundTypeTransparent,
			BackgroundColour:  application.NewRGBA(0, 0, 0, 0),
			Windows: application.WindowsWindow{
				HiddenOnTaskbar: true,
			},
		})
		wins = append(wins, win{wc, w})
	}

	setEdit := func(on bool) {
		for _, x := range wins {
			x.w.SetFrameless(!on)
			x.w.SetIgnoreMouseEvents(!on)
			if !on {
				x.cfg.X, x.cfg.Y = x.w.Position()
				x.cfg.Width, x.cfg.Height = x.w.Size()
			}
		}
		if !on {
			cfg.Strategy = mergePlanned(cfg.Strategy)
			if err := config.Save(cfgPath, *cfg); err != nil {
				slog.Error("saving layout", "err", err)
			} else {
				slog.Info("layout saved", "file", cfgPath)
			}
		}
	}

	menu := app.Menu.New()
	menu.AddCheckbox("Edit layout", false).OnClick(func(c *application.Context) {
		setEdit(c.ClickedMenuItem().Checked())
	})
	menu.Add("Open in browser").OnClick(func(*application.Context) {
		app.Browser.OpenURL(base + "/overlays/")
	})
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { app.Quit() })
	tray := app.SystemTray.New()
	tray.SetTooltip("LMU Overlay")
	tray.SetMenu(menu)

	go func() {
		<-ctx.Done()
		app.Quit()
	}()
	err := app.Run()
	cancel()
	return err
}

// mergePlanned keeps the strategy settings as configured; the planned lap is
// a per-race value and is not persisted.
func mergePlanned(s engine.Settings) engine.Settings {
	s.PlannedLap = 0
	return s
}

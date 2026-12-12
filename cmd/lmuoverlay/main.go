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
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"lmuoverlay/internal/config"
	"lmuoverlay/internal/demo"
	"lmuoverlay/internal/engine"
	"lmuoverlay/internal/lmu"
	"lmuoverlay/internal/record"
	"lmuoverlay/internal/server"
)

func main() {
	cfgPath := flag.String("config", "config.json", "config file (created with defaults if missing)")
	headless := flag.Bool("headless", false, "no overlay windows, only the web server")
	demoMode := flag.Bool("demo", false, "feed a simulated race instead of reading the game")
	recordOn := flag.Bool("record", false, "start with recording on (otherwise switch it on in the tray menu)")
	flag.Parse()

	if err := run(*cfgPath, *headless, *demoMode, *recordOn); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(cfgPath string, headless, demoMode, recordOn bool) error {
	root := appRoot()
	if !filepath.IsAbs(cfgPath) {
		cfgPath = filepath.Join(root, cfgPath)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if !filepath.IsAbs(cfg.OverlayDir) {
		cfg.OverlayDir = filepath.Join(root, cfg.OverlayDir)
	}
	slog.Info("using", "config", cfgPath, "overlays", cfg.OverlayDir)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	eng := engine.New(cfg.Strategy)

	// The recorder (off until switched on in the tray menu) sees everything the
	// engine sees, so a saved recording can be replayed with cmd/lmureplay.
	rec := record.New(30*time.Minute, func() int { return eng.Settings().PlannedLap })
	rec.SetOn(recordOn)
	recDir := filepath.Join(root, "recordings")
	onFrame := func(s *lmu.Snapshot) {
		rec.Snapshot(s)
		eng.Process(s)
	}
	onWear := func(w lmu.Wearables) {
		rec.Wearables(w)
		eng.SetWearables(w)
	}

	if demoMode {
		eng.SetConnected(true)
		go demo.Run(ctx, onFrame)
		go demo.RunWear(ctx, onWear)
	} else {
		eng.SetFocusCheck(lmu.GameInFront)
		go lmu.Run(ctx, onFrame, eng.SetConnected)
		go lmu.PollWearables(ctx, time.Second, onWear)
	}

	srv := server.New(eng, cfg.OverlayDir, cfg.Hz)
	srv.SetRecorder(rec, recDir)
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
	saveRecording := func() (string, error) { return rec.SaveFile(recDir, eng.Settings()) }
	return runWindows(ctx, cancel, cfgPath, &cfg, base, srv, rec.SetOn, saveRecording, recDir, recordOn)
}

// runWindows opens one transparent, click-through window per enabled overlay
// and a tray icon with "Edit layout" (overlays become draggable, with a resize
// handle; positions are saved when it is turned off) and "Quit".
func runWindows(ctx context.Context, cancel context.CancelFunc, cfgPath string, cfg *config.Config, base string, srv *server.Server,
	setRecording func(bool), saveRecording func() (string, error), recDir string, recordOn bool) error {
	app := application.New(application.Options{
		Name:        "LMU Overlay",
		Description: "Le Mans Ultimate overlays",
	})

	type win struct {
		cfg *config.Window
		w   *application.WebviewWindow
	}
	var wins []win
	byName := windowControl{}
	for i := range cfg.Windows {
		wc := &cfg.Windows[i]
		if !wc.Enabled {
			continue
		}
		w := app.Window.NewWithOptions(application.WebviewWindowOptions{
			Name:             wc.Name,
			Title:            "LMU Overlay - " + wc.Name,
			URL:              base + "/overlays/" + wc.Page + "?win=" + url.QueryEscape(wc.Name),
			InitialPosition:  application.WindowXY,
			X:                wc.X,
			Y:                wc.Y,
			Width:            wc.Width,
			Height:           wc.Height,
			Frameless:        true,
			AlwaysOnTop:      true,
			BackgroundType:   application.BackgroundTypeTransparent,
			BackgroundColour: application.NewRGBA(0, 0, 0, 0),
			Windows: application.WindowsWindow{
				HiddenOnTaskbar:                   true,
				DisableFramelessWindowDecorations: true, // no caption buttons or shadow
			},
		})
		wins = append(wins, win{wc, w})
		byName[wc.Name] = w
	}
	srv.SetWindowControl(byName)
	var editing atomic.Bool
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		for _, x := range wins {
			go initClickThrough(x.w, editing.Load)
		}
	})

	setEdit := func(on bool) {
		editing.Store(on)
		for _, x := range wins {
			setClickThrough(x.w, !on)
			if !on {
				x.cfg.X, x.cfg.Y = x.w.Position()
				x.cfg.Width, x.cfg.Height = x.w.Size()
			}
		}
		srv.SetEditing(on)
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
	// Recording: off by default. Saving only updates the menu label, so no
	// window pops up over the game.
	menu.AddCheckbox("Record (last 30 min)", recordOn).OnClick(func(c *application.Context) {
		on := c.ClickedMenuItem().Checked()
		setRecording(on)
		slog.Info("recording", "on", on)
	})
	saveItem := menu.Add("Save recording")
	saveItem.OnClick(func(*application.Context) {
		path, err := saveRecording()
		if err != nil {
			slog.Error("saving recording", "err", err)
			saveItem.SetLabel("Save recording (nothing recorded)")
		} else {
			slog.Info("recording saved", "file", path)
			saveItem.SetLabel("Save recording (saved " + filepath.Base(path) + ")")
		}
		menu.Update()
	})
	menu.Add("Open recordings folder").OnClick(func(*application.Context) {
		os.MkdirAll(recDir, 0o755)
		app.Browser.OpenFile(recDir)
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

// appRoot finds the folder holding "overlays": the working directory, the
// exe's folder, or its parent (so bin\lmuoverlay.exe works when double-clicked).
func appRoot() string {
	var candidates []string
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, wd)
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, dir, filepath.Dir(dir))
	}
	for _, c := range candidates {
		if fi, err := os.Stat(filepath.Join(c, "overlays")); err == nil && fi.IsDir() {
			return c
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return "."
}

// windowControl lets overlay pages move and resize their own windows in
// layout edit mode (see server.WindowControl).
type windowControl map[string]*application.WebviewWindow

func (wc windowControl) Move(name string, dx, dy int) {
	if w := wc[name]; w != nil {
		x, y := w.Position()
		w.SetPosition(x+dx, y+dy)
	}
}

func (wc windowControl) Resize(name string, dw, dh int) {
	if w := wc[name]; w != nil {
		width, height := w.Size()
		w.SetSize(max(width+dw, 80), max(height+dh, 40))
	}
}

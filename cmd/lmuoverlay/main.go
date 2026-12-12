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
	"sync"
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
	recDir := filepath.Join(root, "recordings")
	rec := record.New(recDir, eng.Settings)
	if recordOn {
		if path, err := rec.Start(); err != nil {
			slog.Error("recording", "err", err)
		} else {
			slog.Info("recording", "file", path)
		}
	}
	defer rec.Stop() // finish the file on quit
	go func() {
		// Flushes the file and stops recording after the race, also when the
		// game no longer sends frames.
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				rec.Tick(now)
			}
		}
	}()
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
	srv.SetRecorder(rec)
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
	return runWindows(ctx, cancel, cfgPath, &cfg, base, srv, rec, recDir)
}

// runWindows opens one transparent, click-through window per enabled overlay
// and a tray icon with "Edit layout" (overlays become draggable, with a resize
// handle; positions are saved when it is turned off) and "Quit".
func runWindows(ctx context.Context, cancel context.CancelFunc, cfgPath string, cfg *config.Config, base string, srv *server.Server,
	rec *record.Recorder, recDir string) error {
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
	// layoutMu orders the layout guard against edit mode saving positions.
	var layoutMu sync.Mutex
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		for _, x := range wins {
			placeWindow(app, x.w, x.cfg.X, x.cfg.Y)
			go initClickThrough(x.w, editing.Load)
		}
		// Windows moves windows around when a screen is connected or removed,
		// on resume, and so on. Outside edit mode, put them back every 2 s.
		go func() {
			t := time.NewTicker(2 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
				layoutMu.Lock()
				if !editing.Load() {
					for _, x := range wins {
						placeWindow(app, x.w, x.cfg.X, x.cfg.Y)
					}
				}
				layoutMu.Unlock()
			}
		}()
	})

	setEdit := func(on bool) {
		layoutMu.Lock()
		for _, x := range wins {
			setClickThrough(x.w, !on)
			if !on {
				x.cfg.X, x.cfg.Y = x.w.Position()
				x.cfg.Width, x.cfg.Height = x.w.Size()
			}
		}
		editing.Store(on)
		layoutMu.Unlock()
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
	// Recording (off by default): streams to recordings\ until unticked, or
	// until 5 minutes after the race ends. No window pops up over the game.
	recItem := menu.AddCheckbox("Record race", rec.Status().On)
	recItem.OnClick(func(c *application.Context) {
		if !c.ClickedMenuItem().Checked() {
			path, _ := rec.Stop()
			slog.Info("recording stopped", "file", path)
			return
		}
		path, err := rec.Start()
		if err != nil {
			slog.Error("recording", "err", err)
			recItem.SetChecked(false)
			menu.Update()
			return
		}
		slog.Info("recording", "file", path)
	})
	rec.OnStop(func(path string) {
		slog.Info("recording stopped after the race", "file", path)
		go application.InvokeSync(func() {
			recItem.SetChecked(false)
			menu.Update()
		})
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
// layout edit mode, and fit their height to the content at any time (see
// server.WindowControl).
type windowControl map[string]*application.WebviewWindow

func (wc windowControl) Move(name string, dx, dy int) {
	if w := wc[name]; w != nil {
		x, y := w.Position()
		w.SetPosition(x+dx, y+dy)
	}
}

func (wc windowControl) FitHeight(name string, h int) {
	if w := wc[name]; w != nil {
		if width, height := w.Size(); height != h {
			w.SetSize(width, h)
		}
	}
}

func (wc windowControl) Resize(name string, dw, dh int) {
	if w := wc[name]; w != nil {
		width, height := w.Size()
		w.SetSize(max(width+dw, 80), max(height+dh, 40))
	}
}

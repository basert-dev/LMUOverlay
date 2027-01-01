// lmuoverlay reads Le Mans Ultimate's shared memory, computes strategy values
// and shows HTML overlays in transparent, click-through, always-on-top windows.
//
// The web server takes a free port (see listen); the overlays are also
// reachable in a browser through "Open in browser" in the tray menu, or at
// the address it logs. Run with -headless to skip the overlay windows.
//
// With -replay it plays a recording (tray menu > Record race) instead of
// reading the game; speed and pause are in the tray menu:
//
//	lmuoverlay -replay recordings\rec-....jsonl.gz -speed 10 -from 2500
package main

// The exe icon (Explorer, taskbar): regenerate after changing internal/appicon.
//go:generate go run ../mkicon -o rsrc_windows_amd64.syso

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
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

	"lmuoverlay/internal/appicon"
	"lmuoverlay/internal/config"
	"lmuoverlay/internal/demo"
	"lmuoverlay/internal/engine"
	"lmuoverlay/internal/lmu"
	"lmuoverlay/internal/record"
	"lmuoverlay/internal/server"
)

func main() {
	attachParentConsole()
	logFile := setupLog()
	if logFile != nil {
		defer logFile.Close()
	}

	cfgPath := flag.String("config", "config.json", "config file (created with defaults if missing)")
	headless := flag.Bool("headless", false, "no overlay windows, only the web server")
	demoMode := flag.Bool("demo", false, "feed a simulated race instead of reading the game")
	recordOn := flag.Bool("record", false, "start with recording on (otherwise switch it on in the tray menu)")
	replay := flag.String("replay", "", "play this recording instead of reading the game")
	speed := flag.Float64("speed", 1, "replay speed (1 = real time; also in the tray menu)")
	from := flag.Float64("from", 0, "replay: start at this session time (s) of the race (earlier frames are fed at once)")
	flag.Parse()

	opts := runOpts{headless: *headless, demo: *demoMode, record: *recordOn, replay: *replay, speed: *speed, from: *from}
	if err := run(*cfgPath, opts); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

type runOpts struct {
	headless, demo, record bool
	replay                 string  // recording to play, "" = read the game
	speed, from            float64 // replay speed and start (session time)
}

func run(cfgPath string, o runOpts) error {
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
	watchQuitEvent(ctx, quitEventName, cancel)

	eng := engine.New(cfg.Strategy)

	// The recorder (off until switched on in the tray menu) sees everything the
	// engine sees, so a saved recording can be replayed with cmd/lmureplay.
	recDir := filepath.Join(root, "recordings")
	rec := record.New(recDir, eng.Settings)
	if o.record && o.replay == "" {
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

	var player *record.Player
	switch {
	case o.replay != "":
		h, frames, err := record.ReadFile(o.replay)
		if err != nil {
			return fmt.Errorf("replay: %w", err)
		}
		slog.Info("replaying", "file", o.replay, "recorded", h.StartedAt.Format("2006-01-02 15:04"), "frames", len(frames), "speed", o.speed)
		player = record.NewPlayer(h, frames)
		player.SetSpeed(o.speed)
		eng.SetConnected(true)
		// Not recorded: a replay must not end up in a new recording.
		go func() {
			player.Run(ctx, o.from, func(s *lmu.Snapshot, planned int) {
				eng.SetPlannedLap(planned)
				eng.Process(s)
			}, eng.SetWearables)
			slog.Info("replay finished")
		}()
	case o.demo:
		eng.SetConnected(true)
		go demo.Run(ctx, onFrame)
		go demo.RunWear(ctx, onWear)
	default:
		eng.SetFocusCheck(lmu.GameInFront)
		go lmu.Run(ctx, onFrame, eng.SetConnected)
		go lmu.PollWearables(ctx, time.Second, onWear)
	}

	srv := server.New(eng, cfg.OverlayDir, cfg.Hz)
	srv.SetRecorder(rec)
	go srv.WatchOverlays(ctx.Done())

	ln, err := listen(cfg.Listen, o.replay != "")
	if err != nil {
		return err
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

	if o.headless {
		<-ctx.Done()
		return nil
	}
	return runWindows(ctx, cancel, cfgPath, &cfg, base, srv, rec, recDir, player)
}

// runWindows opens one transparent, click-through window per enabled overlay
// and a tray icon with "Edit layout" (overlays become draggable, with a resize
// handle; positions are saved when it is turned off) and "Quit".
func runWindows(ctx context.Context, cancel context.CancelFunc, cfgPath string, cfg *config.Config, base string, srv *server.Server,
	rec *record.Recorder, recDir string, player *record.Player) error {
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
	menu.Add("Open debug data").OnClick(func(*application.Context) {
		app.Browser.OpenURL(base + "/api/debug")
	})
	menu.AddSeparator()
	if player != nil {
		addReplayMenu(ctx, menu, player)
	} else {
		addRecordMenu(app, menu, rec, recDir)
	}
	menu.AddSeparator()
	menu.Add("Quit").OnClick(func(*application.Context) { app.Quit() })
	tray := app.SystemTray.New()
	icon := appicon.PNG(trayIconSize())
	tray.SetIcon(icon)
	tray.SetDarkModeIcon(icon) // red works on light and dark taskbars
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

// addRecordMenu adds "Record race" and "Open recordings folder".
func addRecordMenu(app *application.App, menu *application.Menu, rec *record.Recorder, recDir string) {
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
}

// listen opens the web server's port: any free one by default ("…:0"), or a
// port set in config.json's listen (for a fixed link). Replays, and a set
// port that is taken, get a free one. The overlay windows get the actual
// address, and the pages only use relative URLs.
func listen(addr string, replay bool) (net.Listener, error) {
	if !replay {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			return ln, nil
		}
		slog.Warn("port taken, using a free one", "listen", addr, "err", err)
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = "127.0.0.1"
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}
	return ln, nil
}

// mergePlanned keeps the strategy settings as configured; the planned lap is
// a per-race value and is not persisted.
func mergePlanned(s engine.Settings) engine.Settings {
	s.PlannedLap = 0
	return s
}

// setupLog sends the log to the terminal (when started from one) and to
// lmuoverlay.log in the app folder, rewritten at every start: the exe has no
// console window of its own.
func setupLog() *os.File {
	f, err := os.Create(filepath.Join(appRoot(), "lmuoverlay.log"))
	if err != nil {
		return nil
	}
	// The file first: MultiWriter stops at the first writer that fails, and
	// stderr does when there is no console.
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(f, os.Stderr), nil)))
	return f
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

package main

import (
	"net/url"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"lmuoverlay/internal/config"
)

// overlayWindows holds the overlay windows. An overlay's window is made when
// it is first switched on, so unused overlays cost nothing; switching it off
// again only hides it. It also lets overlay pages move and resize their own
// windows (see server.WindowControl).
type overlayWindows struct {
	app     *application.App
	base    string // the web server's address
	editing func() bool

	mu   sync.Mutex // guards wins: pages ask from the web server's goroutines
	wins []overlayWindow
}

type overlayWindow struct {
	cfg *config.Window
	w   *application.WebviewWindow
}

// newOverlayWindows makes the windows of the enabled overlays. The entries
// of cfgs are kept and updated by setEditable.
func newOverlayWindows(app *application.App, base string, cfgs []config.Window, editing func() bool) *overlayWindows {
	o := &overlayWindows{app: app, base: base, editing: editing}
	for i := range cfgs {
		if cfgs[i].Enabled {
			o.create(&cfgs[i])
		}
	}
	return o
}

func (o *overlayWindows) create(wc *config.Window) *application.WebviewWindow {
	w := o.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             wc.Name,
		Title:            "LMU Overlay - " + wc.Name,
		URL:              o.base + "/overlays/" + wc.Page + "?win=" + url.QueryEscape(wc.Name),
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
	o.mu.Lock()
	o.wins = append(o.wins, overlayWindow{wc, w})
	o.mu.Unlock()
	return w
}

// all returns the windows made so far. Window calls wait for the UI thread,
// so they are made on this copy, without holding mu.
func (o *overlayWindows) all() []overlayWindow {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]overlayWindow(nil), o.wins...)
}

func (o *overlayWindows) byName(name string) *application.WebviewWindow {
	for _, x := range o.all() {
		if x.cfg.Name == name {
			return x.w
		}
	}
	return nil
}

// ready finishes the first windows once the app runs.
func (o *overlayWindows) ready() {
	o.place()
	for _, x := range o.all() {
		go initClickThrough(x.w, o.editing)
	}
}

// place puts all windows at their saved positions.
func (o *overlayWindows) place() {
	for _, x := range o.all() {
		placeWindow(o.app, x.w, x.cfg.X, x.cfg.Y)
	}
}

// setShown switches one overlay on or off while the app runs.
func (o *overlayWindows) setShown(wc *config.Window, on bool) {
	w := o.byName(wc.Name)
	switch {
	case !on && w != nil:
		w.Hide()
	case on && w != nil:
		w.Show()
	case on:
		w = o.create(wc)
		placeWindow(o.app, w, wc.X, wc.Y)
		go initClickThrough(w, o.editing)
	}
}

// setEditable lets the windows receive the mouse (on), or makes them
// click-through again and takes over their positions and sizes (off).
func (o *overlayWindows) setEditable(on bool) {
	for _, x := range o.all() {
		setClickThrough(x.w, !on)
		if !on {
			x.cfg.X, x.cfg.Y = x.w.Position()
			x.cfg.Width, x.cfg.Height = x.w.Size()
		}
	}
}

func (o *overlayWindows) Move(name string, dx, dy int) {
	if w := o.byName(name); w != nil {
		x, y := w.Position()
		w.SetPosition(x+dx, y+dy)
	}
}

func (o *overlayWindows) FitHeight(name string, h int) {
	if w := o.byName(name); w != nil {
		if width, height := w.Size(); height != h {
			w.SetSize(width, h)
		}
	}
}

func (o *overlayWindows) Resize(name string, dw, dh int) {
	if w := o.byName(name); w != nil {
		width, height := w.Size()
		w.SetSize(max(width+dw, 80), max(height+dh, 40))
	}
}

// overlayLabel is an overlay's name in the tray menu. (No "&" in it: Windows
// takes that as a keyboard shortcut mark.)
func overlayLabel(name string) string {
	switch name {
	case "fuel":
		return "Fuel / virtual energy"
	case "damage":
		return "Damage"
	case "lift":
		return "Lift and coast"
	}
	return name
}

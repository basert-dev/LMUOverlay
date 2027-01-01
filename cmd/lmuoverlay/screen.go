package main

import "github.com/wailsapp/wails/v3/pkg/application"

// minVisible is how much of a window (in DIP) must be on some screen for it
// to count as visible.
const minVisible = 40

// keepOnScreen returns where to put a window so it can be seen. A layout
// saved on another monitor setup or resolution can leave a window outside
// every screen; then it moves into the primary work area, keeping its offset
// from the top-left as far as it fits. screens are whole screens, with the
// taskbar: the game covers it, so an overlay may sit there. All values are
// DIP (logical pixels).
func keepOnScreen(win application.Rect, screens []application.Rect, primary application.Rect) (x, y int) {
	for _, s := range screens {
		w := min(win.X+win.Width, s.X+s.Width) - max(win.X, s.X)
		h := min(win.Y+win.Height, s.Y+s.Height) - max(win.Y, s.Y)
		if w >= min(minVisible, win.Width) && h >= min(minVisible, win.Height) {
			return win.X, win.Y
		}
	}
	x = min(max(win.X, primary.X), primary.X+primary.Width-win.Width)
	y = min(max(win.Y, primary.Y), primary.Y+primary.Height-win.Height)
	return max(x, primary.X), max(y, primary.Y)
}

// placeWindow puts a window at its saved layout position (x, y), or where
// keepOnScreen moves that when it isn't visible on the screens connected
// now. Nothing happens when it is already there.
func placeWindow(app *application.App, w *application.WebviewWindow, x, y int) {
	var screens []application.Rect
	var primary application.Rect
	for _, s := range app.Screen.GetAll() {
		screens = append(screens, s.Bounds)
		if s.IsPrimary {
			primary = s.WorkArea
		}
	}
	if len(screens) == 0 {
		return
	}
	if primary.Width == 0 {
		primary = screens[0]
	}
	width, height := w.Size()
	tx, ty := keepOnScreen(application.Rect{X: x, Y: y, Width: width, Height: height}, screens, primary)
	if cx, cy := w.Position(); abs(cx-tx) > 1 || abs(cy-ty) > 1 {
		w.SetPosition(tx, ty)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

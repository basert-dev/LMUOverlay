package main

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestKeepOnScreen(t *testing.T) {
	full := application.Rect{X: 0, Y: 0, Width: 1920, Height: 1080}
	primary := application.Rect{X: 0, Y: 0, Width: 1920, Height: 1040} // without the taskbar
	right := application.Rect{X: 1920, Y: 0, Width: 2560, Height: 1400}
	for _, c := range []struct {
		name         string
		win          application.Rect
		screens      []application.Rect
		wantX, wantY int
	}{
		{"visible stays", application.Rect{X: 40, Y: 400, Width: 340, Height: 220}, []application.Rect{primary}, 40, 400},
		{"partly visible stays", application.Rect{X: 1800, Y: 900, Width: 340, Height: 220}, []application.Rect{primary}, 1800, 900},
		{"thin, over the taskbar stays", application.Rect{X: 800, Y: 1036, Width: 340, Height: 44}, []application.Rect{full}, 800, 1036},
		{"below the screen", application.Rect{X: 800, Y: 1078, Width: 340, Height: 44}, []application.Rect{full}, 800, 996},
		{"on second monitor stays", application.Rect{X: 3000, Y: 1200, Width: 340, Height: 150}, []application.Rect{primary, right}, 3000, 1200},
		{"saved on a bigger screen", application.Rect{X: 3000, Y: 1200, Width: 340, Height: 220}, []application.Rect{primary}, 1580, 820},
		{"left of everything", application.Rect{X: -900, Y: 300, Width: 340, Height: 220}, []application.Rect{primary}, 0, 300},
		{"bigger than the screen", application.Rect{X: 5000, Y: 0, Width: 3000, Height: 220}, []application.Rect{primary}, 0, 0},
	} {
		x, y := keepOnScreen(c.win, c.screens, primary)
		if x != c.wantX || y != c.wantY {
			t.Errorf("%s: got %d,%d, want %d,%d", c.name, x, y, c.wantX, c.wantY)
		}
	}
}

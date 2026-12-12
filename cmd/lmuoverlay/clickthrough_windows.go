//go:build windows

package main

import (
	"log/slog"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

// Wails gives a window created with IgnoreMouseEvents the classic layered
// style instead of its DirectComposition path, and the WebView's transparent
// background then shows up white. So windows are created normally (real
// transparency) and click-through is switched on here afterwards.

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procGetWindowLongPtr = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
)

const (
	gwlExStyle       = ^uintptr(19) // GWL_EXSTYLE = -20
	wsExLayered      = 0x00080000
	wsExTransparent  = 0x00000020
	clickThroughWait = 5 * time.Second
)

// setClickThrough makes a window pass mouse input through (on) or receive it (off).
// It retries briefly if the native window doesn't exist yet.
func setClickThrough(w *application.WebviewWindow, on bool) {
	if hwnd := waitHWND(w); hwnd != 0 {
		applyClickThrough(hwnd, on)
	}
}

// initClickThrough turns click-through on at startup. Wails finishes setting
// up a new window after its HWND exists and clears WS_EX_TRANSPARENT on the
// way, so for a few seconds the style is checked and put back if it was lost.
// editing reports whether layout edit mode is on (then it is left alone).
func initClickThrough(w *application.WebviewWindow, editing func() bool) {
	hwnd := waitHWND(w)
	if hwnd == 0 {
		return
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if editing() {
			return
		}
		ex, _, _ := procGetWindowLongPtr.Call(hwnd, gwlExStyle)
		if ex&(wsExLayered|wsExTransparent) != wsExLayered|wsExTransparent {
			applyClickThrough(hwnd, true)
		}
	}
}

func waitHWND(w *application.WebviewWindow) uintptr {
	for deadline := time.Now().Add(clickThroughWait); ; time.Sleep(50 * time.Millisecond) {
		if hwnd := uintptr(w.NativeWindow()); hwnd != 0 {
			return hwnd
		}
		if time.Now().After(deadline) {
			slog.Warn("no native window to set click-through on", "window", w.Name())
			return 0
		}
	}
}

// applyClickThrough toggles WS_EX_LAYERED|WS_EX_TRANSPARENT (Windows only
// passes clicks through layered+transparent windows). SetLayeredWindowAttributes
// is deliberately NOT called: it switches the window to a redirection bitmap,
// which paints the transparent WebView white. In edit mode both styles are
// removed, so Wails (which calls it on moves of layered windows) doesn't either.
func applyClickThrough(hwnd uintptr, on bool) {
	ex, _, _ := procGetWindowLongPtr.Call(hwnd, gwlExStyle)
	if on {
		ex |= wsExLayered | wsExTransparent
	} else {
		ex &^= wsExLayered | wsExTransparent
	}
	procSetWindowLongPtr.Call(hwnd, gwlExStyle, ex)
}

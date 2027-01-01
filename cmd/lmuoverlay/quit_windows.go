package main

import (
	"context"
	"log/slog"

	"golang.org/x/sys/windows"
)

// quitEventName is a named Windows event: setting it from a script quits the
// app like the tray menu's "Quit". (Closing the overlay windows from outside,
// as taskkill does, doesn't end the app.) In PowerShell:
//
//	[Threading.EventWaitHandle]::OpenExisting('LMUOverlayQuit').Set()
const quitEventName = "LMUOverlayQuit"

// watchQuitEvent calls quit when the event is set. The event is manual-reset,
// so it reaches every running instance; it disappears with the last of them.
func watchQuitEvent(ctx context.Context, name string, quit func()) {
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		slog.Warn("quit event", "err", err)
		return
	}
	h, err := windows.CreateEvent(nil, 1, 0, n)
	if h == 0 { // err is also set when the event already existed
		slog.Warn("quit event", "err", err)
		return
	}
	go func() {
		defer windows.CloseHandle(h)
		for ctx.Err() == nil {
			switch r, err := windows.WaitForSingleObject(h, 500); r {
			case windows.WAIT_OBJECT_0:
				slog.Info("quit event set, quitting")
				quit()
				return
			case uint32(windows.WAIT_TIMEOUT):
			default:
				slog.Warn("quit event", "err", err)
				return
			}
		}
	}()
}

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// attachParentConsole sends output to the terminal the app was started from.
// The exe is built as a GUI app (-H=windowsgui) so no console window opens
// when it is double-clicked; then there is no parent console and nothing
// changes (the log file still gets everything). Redirected output is kept.
// trayIconSize is the size Windows draws tray icons at (SM_CXSMICON: 16 px
// at 100 % scaling, more on scaled displays).
func trayIconSize() int {
	const smCxSmIcon = 49
	r, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("GetSystemMetrics").Call(smCxSmIcon)
	if r < 16 || r > 256 {
		return 32
	}
	return int(r)
}

func attachParentConsole() {
	// Output redirected (to a file or pipe): keep it.
	if h, err := windows.GetStdHandle(windows.STD_ERROR_HANDLE); err == nil && h != 0 && h != windows.InvalidHandle {
		return
	}
	const attachParentProcess = ^uintptr(0) // ATTACH_PARENT_PROCESS (-1)
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")
	if r, _, _ := proc.Call(attachParentProcess); r == 0 {
		return
	}
	if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout, os.Stderr = f, f
	}
}

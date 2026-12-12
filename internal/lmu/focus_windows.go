package lmu

import (
	"os"

	"golang.org/x/sys/windows"
)

var procGetAncestor = windows.NewLazySystemDLL("user32.dll").NewProc("GetAncestor")

const gaRoot = 2

// GameInFront reports whether the game window (gameHWND, from shared memory)
// or one of this program's own windows is the foreground window. With no
// known game window it reports true, so overlays are not hidden by mistake.
func GameInFront(gameHWND uintptr) bool {
	if gameHWND == 0 {
		return true
	}
	fg := windows.GetForegroundWindow()
	if fg == 0 {
		return false
	}
	if root(uintptr(fg)) == root(gameHWND) {
		return true
	}
	var pid uint32
	windows.GetWindowThreadProcessId(fg, &pid)
	return int(pid) == os.Getpid() // an overlay window itself (e.g. while editing the layout)
}

func root(h uintptr) uintptr {
	if r, _, _ := procGetAncestor.Call(h, gaRoot); r != 0 {
		return r
	}
	return h
}

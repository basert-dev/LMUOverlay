package main

import (
	"context"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestQuitEvent(t *testing.T) {
	const name = "LMUOverlayQuitTest"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Two instances: one signal must reach both.
	a, b := make(chan struct{}), make(chan struct{})
	watchQuitEvent(ctx, name, func() { close(a) })
	watchQuitEvent(ctx, name, func() { close(b) })

	n, _ := windows.UTF16PtrFromString(name)
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, n)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	select {
	case <-a:
		t.Fatal("quit before the event was set")
	case <-time.After(50 * time.Millisecond):
	}
	if err := windows.SetEvent(h); err != nil {
		t.Fatal(err)
	}
	for _, c := range []chan struct{}{a, b} {
		select {
		case <-c:
		case <-time.After(3 * time.Second):
			t.Fatal("quit not called")
		}
	}
}

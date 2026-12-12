//go:build windows

package lmu

import (
	"context"
	"log/slog"
	"time"
	"unsafe"
)

const sizeofObjectOut = unsafe.Sizeof(ObjectOut{})

// Run connects to the game (retrying while it is not running), reads every
// frame, and calls onFrame with a fresh Snapshot whenever scoring or telemetry
// changed. onStatus reports connection changes. Run returns when ctx ends.
func Run(ctx context.Context, onFrame func(*Snapshot), onStatus func(connected bool)) {
	buf := new(ObjectOut) // ~320 KB, keep it off the stack
	connected := false
	for ctx.Err() == nil {
		r, err := Open()
		if err != nil {
			if connected {
				connected = false
				onStatus(false)
				slog.Info("disconnected from LMU_Data")
			}
			sleep(ctx, 2*time.Second)
			continue
		}
		if !connected {
			connected = true
			slog.Info("connected to LMU_Data",
				"frameEvents", r.HasFrameEvents(),
				"mappedBytes", r.MappedSize,
				"layoutBytes", sizeofObjectOut)
			if r.MappedSize != 0 && r.MappedSize < sizeofObjectOut {
				slog.Warn("mapping is smaller than our struct layout; the game's header probably changed")
			}
			onStatus(true)
		}
		// Returns after ~5 s without frames (menus, pause, or game gone). We
		// then close and reopen: reopening fails only if the mapping is gone.
		readLoop(ctx, r, buf, onFrame)
		r.Close()
	}
}

func readLoop(ctx context.Context, r *Reader, buf *ObjectOut, onFrame func(*Snapshot)) {
	lastFrame := time.Now()
	for ctx.Err() == nil {
		if !r.WaitForNextFrame(200 * time.Millisecond) {
			// No frames: game paused, in menus, or gone. Our handle keeps the
			// mapping alive after the game exits, so reconnect after a while to
			// find out whether it still exists.
			if time.Since(lastFrame) > 5*time.Second {
				return
			}
			continue
		}
		u, err := r.Copy(buf)
		if err != nil {
			continue
		}
		if !u.Scoring && !u.Telemetry {
			if !r.HasFrameEvents() && time.Since(lastFrame) > 5*time.Second {
				return // polling mode: data has gone stale
			}
			continue
		}
		lastFrame = time.Now()
		onFrame(NewSnapshot(buf, lastFrame))
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

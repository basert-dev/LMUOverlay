package main

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"lmuoverlay/internal/record"
)

// replaySpeeds are the speeds offered in the tray menu.
var replaySpeeds = []float64{1, 2, 5, 10, 30, 60}

// addReplayMenu adds the replay controls: where it is (updated every second),
// pause, and the speed.
func addReplayMenu(ctx context.Context, menu *application.Menu, p *record.Player) {
	status := menu.Add(replayStatus(p.Pos())).SetEnabled(false)
	pause := menu.AddCheckbox("Pause", false)
	pause.OnClick(func(c *application.Context) { p.SetPaused(c.ClickedMenuItem().Checked()) })
	sub := menu.AddSubmenu("Speed")
	cur := p.Pos().Speed
	for _, s := range replaySpeeds {
		sub.AddRadio("×"+strconv.FormatFloat(s, 'f', -1, 64), s == cur).OnClick(func(*application.Context) { p.SetSpeed(s) })
	}
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		last := ""
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if s := replayStatus(p.Pos()); s != last {
				last = s
				application.InvokeSync(func() {
					status.SetLabel(s)
					menu.Update()
				})
			}
		}
	}()
}

// replayStatus is the tray line: "Replay · Race 12:34 / 60:00 · ×10".
func replayStatus(pos record.PlayerPos) string {
	switch {
	case pos.Done:
		return "Replay finished"
	case pos.Frame == 0:
		return "Replay starting…"
	case pos.Skipping:
		return fmt.Sprintf("Replay · skipping to the start (%d%%)", 100*pos.Frame/max(pos.Frames, 1))
	}
	at := clock(pos.ET)
	if pos.EndET > 0 && pos.EndET < 1e6 {
		at += " / " + clock(pos.EndET)
	}
	s := fmt.Sprintf("Replay · %s %s · ×%s", sessionName(pos.Session), at, strconv.FormatFloat(pos.Speed, 'f', -1, 64))
	if pos.Paused {
		s += " · paused"
	}
	return s
}

func clock(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	n := int(sec)
	if n >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
	}
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

// sessionName names LMU's session types.
func sessionName(s int) string {
	switch {
	case s == 0:
		return "Test day"
	case s <= 4:
		return "Practice"
	case s <= 8:
		return "Qualifying"
	case s == 9:
		return "Warmup"
	case s <= 13:
		return "Race"
	}
	return "Session"
}

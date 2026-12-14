package record

import (
	"context"
	"sync"
	"time"

	"lmuoverlay/internal/lmu"
)

// maxGap is the longest wait between two frames (at speed 1). Longer gaps in
// a recording (game in the menus, loading the next session) are cut to it.
const maxGap = 2 * time.Second

// Player plays a recording back in (scaled) real time, for the overlays to
// show it as it happened. Speed and pause can change while it plays.
type Player struct {
	h      Header
	frames []Frame

	mu     sync.Mutex
	speed  float64
	paused bool
	wake   chan struct{} // closed and replaced on every change, to cut a wait short
	pos    PlayerPos
}

// PlayerPos is where the playback is.
type PlayerPos struct {
	Session   int     // game session type of the current frame (10.. = race)
	ET        float64 // its session time in seconds
	EndET     float64 // when the session ends (0 = unknown)
	Frame     int     // frames played
	Frames    int     // frames in the recording
	Done      bool    // reached the end
	Skipping  bool    // fast-forwarding to the start point
	Speed     float64
	Paused    bool
	StartedAt time.Time // when the recording was made
}

// NewPlayer plays frames at speed 1.
func NewPlayer(h Header, frames []Frame) *Player {
	return &Player{h: h, frames: frames, speed: 1, wake: make(chan struct{}),
		pos: PlayerPos{Frames: len(frames), Speed: 1, StartedAt: h.StartedAt}}
}

// SetSpeed sets the playback speed (1 = real time).
func (p *Player) SetSpeed(x float64) {
	if x <= 0 {
		return
	}
	p.mu.Lock()
	p.speed, p.pos.Speed = x, x
	p.poke()
	p.mu.Unlock()
}

// SetPaused pauses or resumes the playback.
func (p *Player) SetPaused(on bool) {
	p.mu.Lock()
	p.paused, p.pos.Paused = on, on
	p.poke()
	p.mu.Unlock()
}

// Pos returns where the playback is.
func (p *Player) Pos() PlayerPos {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pos
}

func (p *Player) poke() {
	close(p.wake)
	p.wake = make(chan struct{})
}

// Run plays the recording until its end or ctx is done. Frames before the
// start point go through at once (so averages are complete when playback
// starts): from is a session time in the first race session, or in the last
// session when there is no race; 0 starts at the beginning.
func (p *Player) Run(ctx context.Context, from float64, onFrame func(*lmu.Snapshot, int), onWear func(lmu.Wearables)) {
	start := p.startIndex(from)
	var prev time.Time
	for i, f := range p.frames {
		if ctx.Err() != nil {
			return
		}
		skipping := i < start
		if !skipping && !prev.IsZero() && !p.wait(ctx, min(max(f.At.Sub(prev), 0), maxGap)) {
			return
		}
		prev = f.At
		switch {
		case f.Wear != nil:
			onWear(*f.Wear)
		case f.Snap != nil:
			onFrame(f.Snap, f.PlannedLap)
			p.mu.Lock()
			p.pos.Session, p.pos.ET, p.pos.EndET = int(f.Snap.Session), f.Snap.CurrentET, f.Snap.EndET
			p.mu.Unlock()
		}
		p.mu.Lock()
		p.pos.Frame, p.pos.Skipping = i+1, skipping
		p.mu.Unlock()
	}
	p.mu.Lock()
	p.pos.Done = true
	p.mu.Unlock()
}

// wait sleeps for d of recording time at the current speed, following speed
// changes and pauses. It returns false when ctx is done.
func (p *Player) wait(ctx context.Context, d time.Duration) bool {
	left := float64(d) // recording time still to wait
	for {
		p.mu.Lock()
		speed, paused, wake := p.speed, p.paused, p.wake
		p.mu.Unlock()
		if !paused && left <= 0 {
			return true
		}
		var timer <-chan time.Time
		var t *time.Timer
		began := time.Now()
		if !paused {
			t = time.NewTimer(time.Duration(left / speed))
			timer = t.C
		}
		select {
		case <-ctx.Done():
			return false
		case <-timer:
			return true
		case <-wake:
			if t != nil {
				t.Stop()
				left -= float64(time.Since(began)) * speed
			}
		}
	}
}

// startIndex finds the first frame at session time from (see Run).
func (p *Player) startIndex(from float64) int {
	if from <= 0 {
		return 0
	}
	// The session to look in: the first race, else the last session.
	target := -1
	for _, f := range p.frames {
		if f.Snap == nil {
			continue
		}
		target = int(f.Snap.Session)
		if f.Snap.IsRace() {
			break
		}
	}
	for i, f := range p.frames {
		if f.Snap != nil && int(f.Snap.Session) == target && f.Snap.CurrentET >= from {
			return i
		}
	}
	return len(p.frames)
}

package record

import (
	"context"
	"testing"
	"time"

	"lmuoverlay/internal/lmu"
)

// frames makes n snapshots 100 ms apart in session sess, from session time et0.
func testFrames(t0 time.Time, sess int32, et0 float64, n int) []Frame {
	var out []Frame
	for i := range n {
		out = append(out, Frame{At: t0.Add(time.Duration(i) * 100 * time.Millisecond),
			Snap: &lmu.Snapshot{Session: sess, CurrentET: et0 + float64(i)*0.1}})
	}
	return out
}

func TestPlayer_Speed(t *testing.T) {
	t0 := time.Now()
	fr := testFrames(t0, 10, 0, 21) // 2 s of recording
	p := NewPlayer(Header{}, fr)
	p.SetSpeed(20) // 0.1 s
	n := 0
	began := time.Now()
	p.Run(context.Background(), 0, func(*lmu.Snapshot, int) { n++ }, func(lmu.Wearables) {})
	took := time.Since(began)
	if n != 21 || !p.Pos().Done {
		t.Fatalf("played %d frames, done %v", n, p.Pos().Done)
	}
	if took < 80*time.Millisecond || took > 600*time.Millisecond {
		t.Errorf("2 s at x20 took %v, want about 100 ms", took)
	}
}

func TestPlayer_PauseAndFrom(t *testing.T) {
	t0 := time.Now()
	// Practice to ET 60, a 10-minute gap, then the race from ET 0.
	fr := append(testFrames(t0, 5, 50, 101), testFrames(t0.Add(10*time.Minute), 10, 0, 101)...)
	p := NewPlayer(Header{}, fr)
	p.SetSpeed(100)
	// Start at race time 5 s: everything before goes through at once.
	if i := p.startIndex(5); fr[i].Snap.Session != 10 || fr[i].Snap.CurrentET < 5 {
		t.Fatalf("start index %d: %+v", i, fr[i].Snap)
	}
	p.SetPaused(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		p.Run(ctx, 5, func(*lmu.Snapshot, int) {}, func(lmu.Wearables) {})
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	pos := p.Pos()
	if pos.Done || pos.Session != 10 || pos.ET < 4.9 || pos.ET > 5.1 {
		t.Fatalf("paused at %+v, want race ET 5", pos)
	}
	p.SetPaused(false) // 5 s left at x100 = 50 ms
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("did not finish after resuming")
	}
}

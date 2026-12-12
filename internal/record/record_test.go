package record

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"
	"time"

	"lmuoverlay/internal/engine"
	"lmuoverlay/internal/lmu"
)

// race simulates two cars at 50 Hz: a leader (1:40 laps) and me (1:42 laps,
// varying fuel use, one pit lap with a refuel and a yellow).
func race(onFrame func(*lmu.Snapshot)) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	const lapLen = 5000.0
	fuel, ve := 80.0, 0.95
	for et := 0.0; et <= 1500; et += 0.02 {
		me := et / 102
		lap := int(me)
		inPits := lap == 7 && math.Mod(me, 1) > 0.9
		if inPits && fuel < 70 {
			fuel, ve = 80, 0.95 // refuel
		}
		fuel -= 0.02 / 102 * (2.0 + 0.1*float64(lap%3))
		ve -= 0.02 / 102 * 0.03
		onFrame(&lmu.Snapshot{
			At: start.Add(time.Duration(et * float64(time.Second))), Track: "Test", Session: 10,
			CurrentET: et, EndET: 3600, MaxLaps: math.MaxInt32, LapLength: lapLen, GamePhase: 5,
			InRealtime: true, PlayerIdx: 1, LeaderIdx: 0,
			Vehicles: []lmu.Vehicle{
				{ID: 1, Place: 1, TotalLaps: int16(et / 100), LapDist: math.Mod(et/100, 1) * lapLen},
				{ID: 2, Place: 2, TotalLaps: int16(lap), LapDist: math.Mod(me, 1) * lapLen, IsPlayer: true,
					InPits: inPits, UnderYellow: lap == 4 && math.Mod(me, 1) < 0.1},
			},
			Player: &lmu.PlayerTelemetry{Fuel: fuel, FuelCapacity: 117, VirtualEnergy: ve},
		})
	}
}

func TestRecordReplay_MatchesLive(t *testing.T) {
	live := engine.New(engine.DefaultSettings())
	live.SetConnected(true)
	rec := New(time.Hour, func() int { return live.Settings().PlannedLap })
	rec.SetOn(true)
	n := 0
	race(func(s *lmu.Snapshot) {
		n++
		rec.Snapshot(s)
		live.Process(s)
	})

	var buf bytes.Buffer
	if err := rec.WriteTo(&buf, live.Settings()); err != nil {
		t.Fatal(err)
	}
	size := buf.Len()
	h, frames, err := Read(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) == 0 || len(frames) > n/10 {
		t.Fatalf("kept %d of %d frames, want a small share", len(frames), n)
	}
	t.Logf("kept %d of %d frames, %d bytes gzipped", len(frames), n, size)

	replayed := Replay(h, frames, nil)
	if a, b := mustJSON(t, live.State()), mustJSON(t, replayed.State()); a != b {
		t.Errorf("replayed state differs:\nlive   %s\nreplay %s", a, b)
	}
	ld, rd := live.Debug(), replayed.Debug()
	if a, b := mustJSON(t, ld.Me), mustJSON(t, rd.Me); a != b {
		t.Errorf("replayed lap samples differ:\nlive   %s\nreplay %s", a, b)
	}
	// The pit lap and the yellow lap were skipped, with reasons.
	skipped := map[string]bool{}
	for _, l := range ld.Me.Laps {
		skipped[l.Skipped] = true
	}
	if !skipped["pits"] || !skipped["yellow"] || !skipped["first lap"] {
		t.Errorf("expected pits, yellow and first-lap skips, got laps %+v", ld.Me.Laps)
	}
}

func TestRecorder_OffByDefault(t *testing.T) {
	rec := New(time.Hour, nil)
	race(rec.Snapshot)
	if on, frames, _ := rec.Status(); on || frames != 0 {
		t.Fatalf("on=%v frames=%d, want off and empty", on, frames)
	}
	if err := rec.WriteTo(&bytes.Buffer{}, engine.Settings{}); err == nil {
		t.Error("saving an empty recording should fail")
	}
}

func TestRecorder_KeepsOnlyWindow(t *testing.T) {
	rec := New(5*time.Minute, nil)
	rec.SetOn(true)
	race(rec.Snapshot)
	_, _, span := rec.Status()
	if span > 5*time.Minute || span < 4*time.Minute {
		t.Errorf("span = %v, want just under 5m", span)
	}
	// Switching off keeps the data; switching on again starts fresh.
	rec.SetOn(false)
	if _, frames, _ := rec.Status(); frames == 0 {
		t.Error("switching off should keep the recording")
	}
	rec.SetOn(true)
	if _, frames, _ := rec.Status(); frames != 0 {
		t.Error("switching on should start a fresh recording")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

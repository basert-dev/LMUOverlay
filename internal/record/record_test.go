package record

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lmuoverlay/internal/engine"
	"lmuoverlay/internal/lmu"
)

var start = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

// race simulates a race at 50 Hz for `until` seconds: a leader (1:40 laps)
// and me (1:42 laps, varying fuel use, one pit lap with a refuel and a
// yellow). From raceOver on, the session is over (game phase 8).
func race(until, raceOver float64, onFrame func(*lmu.Snapshot)) {
	const lapLen = 5000.0
	fuel, ve := 80.0, 0.95
	for et := 0.0; et <= until; et += 0.02 {
		me := et / 102
		lap := int(me)
		inPits := lap == 7 && math.Mod(me, 1) > 0.9
		if inPits && fuel < 70 {
			fuel, ve = 80, 0.95 // refuel
		}
		fuel -= 0.02 / 102 * (2.0 + 0.1*float64(lap%3))
		ve -= 0.02 / 102 * 0.03
		phase := uint8(5)
		if et >= raceOver {
			phase = 8
		}
		onFrame(&lmu.Snapshot{
			At: start.Add(time.Duration(et * float64(time.Second))), Track: "Test", Session: 10,
			CurrentET: et, EndET: 3600, MaxLaps: math.MaxInt32, LapLength: lapLen, GamePhase: phase,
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
	rec := New(t.TempDir(), live.Settings)
	path, err := rec.Start()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	race(1500, math.Inf(1), func(s *lmu.Snapshot) {
		n++
		rec.Snapshot(s)
		live.Process(s)
	})
	if _, err := rec.Stop(); err != nil {
		t.Fatal(err)
	}

	h, frames, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) == 0 || len(frames) > n/10 {
		t.Fatalf("kept %d of %d frames, want a small share", len(frames), n)
	}
	if fi, err := os.Stat(path); err == nil {
		t.Logf("kept %d of %d frames, %d bytes gzipped", len(frames), n, fi.Size())
	}

	replayed := Replay(h, frames, nil)
	if a, b := mustJSON(t, live.State()), mustJSON(t, replayed.State()); a != b {
		t.Errorf("replayed state differs:\nlive   %s\nreplay %s", a, b)
	}
	ld, rd := live.Debug(), replayed.Debug()
	if a, b := mustJSON(t, ld.Me), mustJSON(t, rd.Me); a != b {
		t.Errorf("replayed lap samples differ:\nlive   %s\nreplay %s", a, b)
	}
	// Only the pit lap and the first lap were skipped. The lap under a local
	// yellow (lap 5) counts: yellows don't matter in LMU.
	skipped := map[string]bool{}
	for _, l := range ld.Me.Laps {
		skipped[l.Skipped] = true
		if l.Lap == 5 && !l.Counted {
			t.Errorf("lap under a local yellow was skipped: %+v", l)
		}
	}
	if len(skipped) != 3 || !skipped["pits"] || !skipped["first lap"] {
		t.Errorf("expected only pits and first-lap skips, got laps %+v", ld.Me.Laps)
	}
}

func TestRecorder_OffByDefault(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "recordings")
	rec := New(dir, nil)
	race(300, math.Inf(1), rec.Snapshot)
	if st := rec.Status(); st.On || st.Frames != 0 || st.File != "" {
		t.Fatalf("status %+v, want off and empty", st)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("nothing should be written while off")
	}
}

func TestRecorder_StopsAfterRace(t *testing.T) {
	rec := New(t.TempDir(), nil)
	var stoppedWith string
	rec.OnStop(func(path string) { stoppedWith = path })
	path, err := rec.Start()
	if err != nil {
		t.Fatal(err)
	}
	// The race is over at 1000 s; the simulation runs on to 1600 s.
	var lastET float64
	race(1600, 1000, func(s *lmu.Snapshot) {
		rec.Snapshot(s)
		if rec.Status().On {
			lastET = s.CurrentET
		}
	})
	st := rec.Status()
	if st.On || stoppedWith != path {
		t.Fatalf("status %+v, onStop got %q, want stopped with %q", st, stoppedWith, path)
	}
	if want := 1000 + AfterRace.Seconds(); math.Abs(lastET-want) > 1 {
		t.Errorf("recorded until %.1f s, want about %.0f s (race end + %v)", lastET, want, AfterRace)
	}
	_, frames, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if last := frames[len(frames)-1].Snap.CurrentET; last > lastET+0.1 {
		t.Errorf("file has frames until %.1f s, after recording stopped at %.1f s", last, lastET)
	}
}

func TestRecorder_KeepsRecordingAcrossSessions(t *testing.T) {
	// Practice (session 1) ends; the recording must go on into the race.
	rec := New(t.TempDir(), nil)
	rec.Start()
	defer rec.Stop()
	at := start
	for i := 0; i < 600; i++ {
		at = at.Add(time.Second)
		rec.Snapshot(&lmu.Snapshot{At: at, Session: 1, GamePhase: 8, PlayerIdx: -1, LeaderIdx: -1})
	}
	if !rec.Status().On {
		t.Fatal("recording stopped after a non-race session")
	}
	rec.Stop()
}

func TestRead_FileStillBeingWritten(t *testing.T) {
	rec := New(t.TempDir(), nil)
	path, _ := rec.Start()
	race(400, math.Inf(1), rec.Snapshot)
	rec.Tick(start.Add(time.Hour)) // flush, as the app's ticker does

	_, frames, err := ReadFile(path)
	if err != nil {
		t.Fatalf("reading a file that is still being written: %v", err)
	}
	if len(frames) < 300 {
		t.Errorf("read %d frames of an ongoing recording, want them all (~%d)", len(frames), rec.Status().Frames)
	}
	rec.Stop()
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

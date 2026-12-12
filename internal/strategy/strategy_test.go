package strategy

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// Timed race, no pace noise. Leader and I both lap in 100 s.
func TestLapsToGo_Timed_Basic(t *testing.T) {
	r := Race{
		Timed:    true,
		TimeLeft: 250,
		Leader:   Car{LapFrac: 0.5, Pace: 100}, // crosses at 50, 150, 250 (flag: first >= 250)
		Me:       Car{LapFrac: 0.2, Pace: 100}, // crosses at 80, 180, 280 -> finish at 280
	}
	got := LapsToGo(r, 0, 0)
	// distance: 0.8 to first crossing + 2 more laps
	if !near(got.Expected, 2.8) || got.ExtraLapRisk {
		t.Fatalf("got %+v, want expected 2.8, no risk", got)
	}
}

// The case from the brief: the leader crosses the line just BEHIND me when the
// clock hits zero, so I have to do one more lap.
func TestLapsToGo_Timed_LeaderJustBehindMe(t *testing.T) {
	r := Race{
		Timed:    true,
		TimeLeft: 101,
		Leader:   Car{LapFrac: 0.0, Pace: 100},  // crosses at 100 (< 101), 200 -> flag at 200
		Me:       Car{LapFrac: 0.01, Pace: 100}, // crosses at 99, 199 (before flag), 299 -> finish
	}
	if got := LapsToGo(r, 0, 0); !near(got.Expected, 2.99) {
		t.Fatalf("expected 2.99 laps, got %+v", got)
	}

	// Leader a bit further around: flag at 101+ ... crosses at 99.5? no: at 0.995 frac -> 0.5 s, then 100.5, 200.5.
	r.Leader.LapFrac = 0.995
	if got := LapsToGo(r, 0, 0); !near(got.Expected, 2.99) {
		t.Fatalf("expected 2.99 laps, got %+v", got)
	}
}

// When the timing is on a knife edge, pace noise must show the extra-lap risk.
func TestLapsToGo_Timed_RiskFlag(t *testing.T) {
	r := Race{
		Timed:    true,
		TimeLeft: 200,
		Leader:   Car{LapFrac: 0, Pace: 100, PaceSigma: 1}, // crosses at 100, 200 -> flag at 200
		Me:       Car{LapFrac: 0, Pace: 100, PaceSigma: 1}, // crosses at 100, 200 (== flag), 300
	}
	got := LapsToGo(r, 0, 1)
	if !got.ExtraLapRisk || got.Safe <= got.Expected {
		t.Fatalf("expected an extra-lap risk, got %+v", got)
	}
}

func TestLapsToGo_MeIsLeader(t *testing.T) {
	r := Race{
		Timed:      true,
		TimeLeft:   250,
		MeIsLeader: true,
		Me:         Car{LapFrac: 0.5, Pace: 100}, // 50, 150, 250 -> flag at 250
	}
	if got := LapsToGo(r, 0, 0); !near(got.Expected, 2.5) {
		t.Fatalf("expected 2.5, got %+v", got)
	}
}

func TestLapsToGo_LapRace(t *testing.T) {
	r := Race{
		LeaderLapsToGo: 3,                            // leader finishes on their 3rd crossing from now
		Leader:         Car{LapFrac: 0.5, Pace: 90},  // 45, 135, 225
		Me:             Car{LapFrac: 0.9, Pace: 100}, // 10, 110, 210, 310 -> finish 310
	}
	if got := LapsToGo(r, 0, 0); !near(got.Expected, 3.1) {
		t.Fatalf("expected 3.1, got %+v", got)
	}
}

func TestLapsToGo_LeaderFinished(t *testing.T) {
	r := Race{Timed: true, Leader: Car{Finished: true, Pace: 100}, Me: Car{LapFrac: 0.3, Pace: 100}}
	if got := LapsToGo(r, 0, 0); !near(got.Expected, 0.7) {
		t.Fatalf("expected 0.7, got %+v", got)
	}
}

func TestLapsToGo_PitStopCanRemoveALap(t *testing.T) {
	r := Race{
		Timed:    true,
		TimeLeft: 250,
		Leader:   Car{LapFrac: 0.5, Pace: 100}, // flag at 250
		Me:       Car{LapFrac: 0.2, Pace: 100}, // 80, 180, 280 -> 2.8 laps
	}
	// 30 s pit loss: crossings 110, 210, 310 -> still 2.8; 75 s: 155, 255 -> 1.8.
	if got := LapsToGo(r, 75, 0); !near(got.Expected, 1.8) {
		t.Fatalf("expected 1.8 with pit loss, got %+v", got)
	}
}

func TestCompute_NoStop(t *testing.T) {
	r := Race{Timed: true, TimeLeft: 250, Leader: Car{LapFrac: 0.5, Pace: 100}, Me: Car{LapFrac: 0.2, Pace: 100}}
	res := Resource{Current: 50, Capacity: 100, PerLap: 10}
	p := Compute(r, res, 10, 0, Params{ReserveLaps: 0.5})
	if !p.NoStopNeeded {
		t.Fatalf("expected no stop, got %+v", p)
	}
}

func TestCompute_StopNowVsPlanned(t *testing.T) {
	// 20 laps of 100 s to go, 10 L/lap, 60 L in a 100 L tank.
	r := Race{Timed: true, TimeLeft: 2000, Leader: Car{LapFrac: 0, Pace: 100}, Me: Car{LapFrac: 0, Pace: 100}, MeIsLeader: true}
	res := Resource{Current: 60, Capacity: 100, PerLap: 10}
	p := Compute(r, res, 5, 0, Params{})
	if p.NoStopNeeded {
		t.Fatal("expected a stop")
	}
	if !near(p.NeedTotal, 200) {
		t.Fatalf("need total = %v, want 200", p.NeedTotal)
	}
	// Stop now (end of lap 6): 19 laps left = 190 L -> pit menu 100 %, 90 L short.
	if !p.Now.Capped || !near(p.Now.Target, 100) || !near(p.Now.TargetPct, 1) || !near(p.Now.Shortfall, 90) || !near(p.Now.Add, 50) {
		t.Fatalf("now = %+v", p.Now)
	}
	// Latest stop: lap 11 with 0 L left; 14 laps left = 140 L -> 100 %, 40 L short -> two stops.
	if p.WindowClose != 11 || !p.Planned.Reachable || !near(p.Planned.Target, 100) || !near(p.Planned.Shortfall, 40) || !p.TwoStops {
		t.Fatalf("planned = %+v windowClose=%d twoStops=%v", p.Planned, p.WindowClose, p.TwoStops)
	}
}

func TestCompute_Window(t *testing.T) {
	// 12 laps to go, 10 L/lap, 50 L in a 100 L tank.
	r := Race{Timed: true, TimeLeft: 1200, Me: Car{Pace: 100}, MeIsLeader: true}
	res := Resource{Current: 50, Capacity: 100, PerLap: 10}
	p := Compute(r, res, 0, 0, Params{ReserveLaps: 0})
	// Single stop works from lap 2 (after it 10 laps = 100 L) until lap 5 (tank empty).
	if p.WindowOpen != 2 || p.WindowClose != 5 || p.TwoStops {
		t.Fatalf("window %d..%d twoStops=%v", p.WindowOpen, p.WindowClose, p.TwoStops)
	}
	// Stop now (lap 1): 11 laps left -> 110 L, capped at 100 %.
	if !p.Now.Capped || !near(p.Now.Target, 100) {
		t.Fatalf("now = %+v", p.Now)
	}
	// Planned (latest, lap 5): 7 laps left -> pit menu 70 L / 70 %.
	if p.Planned.AtLap != 5 || !near(p.Planned.Target, 70) || !near(p.Planned.TargetPct, 0.7) || p.Planned.Capped {
		t.Fatalf("planned = %+v", p.Planned)
	}
}

func TestCompute_PlannedLapWithReserve(t *testing.T) {
	r := Race{Timed: true, TimeLeft: 1200, Me: Car{Pace: 100}, MeIsLeader: true}
	res := Resource{Current: 50, Capacity: 100, PerLap: 10}
	p := Compute(r, res, 0, 3, Params{ReserveLaps: 0.5})
	// Stop at lap 3: 9 laps + 0.5 reserve -> 95 L.
	if p.Planned.AtLap != 3 || !near(p.Planned.Target, 95) || !near(p.Planned.AtStop, 20) {
		t.Fatalf("planned = %+v", p.Planned)
	}
}

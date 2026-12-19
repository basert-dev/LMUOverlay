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

func TestExtensions(t *testing.T) {
	// 17 units left, 3 per lap, at the line: the stint ends after lap 5.
	ext := extensions(17, 3, 0, 5, 30, 0)
	if len(ext) != 3 {
		t.Fatalf("got %d extensions, want 3", len(ext))
	}
	// +1 lap: 17 over 6 laps = 2.833/lap -> save 0.167/lap.
	want := []struct {
		atLap int
		save  float64
	}{{6, 3 - 17.0/6}, {7, 3 - 17.0/7}, {8, 3 - 17.0/8}}
	for i, w := range want {
		if ext[i].AtLap != w.atLap || !near(ext[i].SavePerLap, w.save) || ext[i].ReachesFlag {
			t.Errorf("ext[%d] = %+v, want atLap %d save %.4f", i, ext[i], w.atLap, w.save)
		}
	}
}

func TestExtensions_ReachesFlag(t *testing.T) {
	// 6.5 laps to the flag, stint ends after lap 5: +2 would pass the flag,
	// so it becomes "save enough to finish" (6.5 laps + 0.3 reserve) and the list ends.
	ext := extensions(17, 3, 0, 5, 6.5, 0.3)
	if len(ext) != 2 || ext[0].ReachesFlag || !ext[1].ReachesFlag {
		t.Fatalf("got %+v", ext)
	}
	if !near(ext[1].TargetPerLap, 17/6.8) {
		t.Errorf("to-flag target = %v, want %v", ext[1].TargetPerLap, 17/6.8)
	}
}

func TestCompute_HasExtensions(t *testing.T) {
	r := Race{Timed: true, TimeLeft: 2000, Me: Car{Pace: 100}, MeIsLeader: true}
	p := Compute(r, Resource{Current: 60, Capacity: 100, PerLap: 10}, 5, 0, Params{})
	// Window closes at lap 11 (6 laps on 60); +1 = 60 over 7 laps.
	if len(p.Extend) != 3 || p.Extend[0].AtLap != 12 || !near(p.Extend[0].SavePerLap, 10-60.0/7) {
		t.Fatalf("extend = %+v", p.Extend)
	}
}

func TestCompute_RiskyTarget(t *testing.T) {
	// Leader and I cross the line together when the clock runs out: the
	// worst case adds a lap. Big tank, so nothing is capped.
	r := Race{
		Timed:    true,
		TimeLeft: 1000,
		Leader:   Car{LapFrac: 0, Pace: 100, PaceSigma: 1},
		Me:       Car{LapFrac: 0, Pace: 100, PaceSigma: 1},
	}
	p := Compute(r, Resource{Current: 50, Capacity: 300, PerLap: 10}, 0, 0, Params{SigmaK: 1})
	f := p.Finish
	if !f.ExtraLapRisk {
		t.Fatalf("expected an extra-lap risk, got %+v", f)
	}
	for name, st := range map[string]Stop{"now": p.Now, "planned": p.Planned} {
		wantGap := (f.Safe - f.Expected) * p.PerLapUsed
		if st.Capped || st.RiskyCapped || !near(st.Target-st.Risky, wantGap) || st.Risky >= st.Target {
			t.Errorf("%s: target %v risky %v, want gap %v", name, st.Target, st.Risky, wantGap)
		}
	}
}

// A stop's time is the pit lane plus refuelling what the crew puts in.
func TestCompute_StopTime(t *testing.T) {
	// 20 laps of 100 s to go, 10 L/lap, 60 L in a 100 L tank, 4 L/s.
	r := Race{Timed: true, TimeLeft: 2000, Leader: Car{LapFrac: 0, Pace: 100}, Me: Car{LapFrac: 0, Pace: 100}, MeIsLeader: true}
	res := Resource{Current: 60, Capacity: 100, PerLap: 10}
	p := Compute(r, res, 5, 0, Params{PitLoss: 30, RefuelRate: 4})
	// Stop now: 50 L in (to a full tank) = 12.5 s + 30 s.
	if !near(p.Now.StopTime, 42.5) {
		t.Errorf("stop now = %v s, want 42.5", p.Now.StopTime)
	}
	// Latest stop arrives empty and fills 100 L = 25 s + 30 s.
	if !near(p.Planned.StopTime, 55) {
		t.Errorf("planned stop = %v s, want 55", p.Planned.StopTime)
	}
	// Without a refuel rate only the pit lane counts.
	if q := Compute(r, res, 5, 0, Params{PitLoss: 30}); !near(q.Now.StopTime, 30) {
		t.Errorf("no rate: %v s, want 30", q.Now.StopTime)
	}
	// The nozzle going in and out adds a fixed time to every refuel.
	if q := Compute(r, res, 5, 0, Params{PitLoss: 30, RefuelRate: 4, RefuelFixed: 2}); !near(q.Now.StopTime, 44.5) {
		t.Errorf("with fixed refuel time: %v s, want 44.5", q.Now.StopTime)
	}
}

func TestCompute_HoldClose(t *testing.T) {
	// 20 laps to go, 10 L/lap, from lap 5.0: 60 L reach to lap 11.0.
	r := Race{Timed: true, TimeLeft: 2000, Leader: Car{Pace: 100}, Me: Car{Pace: 100}, MeIsLeader: true}
	close := func(cur float64, hold int) int {
		return Compute(r, Resource{Current: cur, Capacity: 100, PerLap: 10}, 5, 0, Params{HoldClose: hold}).WindowClose
	}
	// Without a previous window: the latest reachable lap.
	if c := close(60.2, 0); c != 11 {
		t.Errorf("no hold: close %d, want 11", c)
	}
	// Just past lap 11 (by 0.02 laps): stays on the lap shown before.
	if c := close(60.2, 10); c != 10 {
		t.Errorf("on the edge: close %d, want held 10", c)
	}
	// Clearly past it (0.2 laps): moves on.
	if c := close(62, 10); c != 11 {
		t.Errorf("clearly reachable: close %d, want 11", c)
	}
	// Short of the lap shown, even by 0.01 laps: moves back, a box lap is
	// always reachable.
	if c := close(59.9, 11); c != 10 {
		t.Errorf("just short: close %d, want 10", c)
	}
}

func TestCompute_TargetPerLap(t *testing.T) {
	r := Race{Timed: true, TimeLeft: 2000, Leader: Car{Pace: 100}, Me: Car{Pace: 100}, MeIsLeader: true}
	// 60 L at 10 L/lap from lap 5.0: the latest box lap is 11, 6 laps away.
	p := Compute(r, Resource{Current: 60, Capacity: 100, PerLap: 9.5}, 5, 0, Params{})
	if p.Planned.AtLap != 11 || !near(p.TargetPerLap, 10) {
		t.Errorf("box L%d target %v, want L11 and 10 L/lap", p.Planned.AtLap, p.TargetPerLap)
	}
	// A box lap set later (L12, 7 laps): less per lap.
	if p := Compute(r, Resource{Current: 60, Capacity: 100, PerLap: 9.5}, 5, 12, Params{}); !near(p.TargetPerLap, 60.0/7) {
		t.Errorf("planned L12: target %v, want %v", p.TargetPerLap, 60.0/7)
	}
	// No stop needed: to the flag (20 laps) plus the reserve (1 lap).
	if p := Compute(r, Resource{Current: 99, Capacity: 100, PerLap: 4}, 5, 0, Params{ReserveLaps: 1}); !p.NoStopNeeded || !near(p.TargetPerLap, 99.0/21) {
		t.Errorf("no stop: %v target %v, want %v", p.NoStopNeeded, p.TargetPerLap, 99.0/21)
	}
}

// Never below MinLeft: not at the box lap, not at the flag.
func TestCompute_MinLeft(t *testing.T) {
	r := Race{Timed: true, TimeLeft: 2000, Leader: Car{Pace: 100}, Me: Car{Pace: 100}, MeIsLeader: true}
	res := Resource{Current: 60, Capacity: 100, PerLap: 10}
	// Without: lap 11 is reached with exactly 0 left.
	if p := Compute(r, res, 5, 0, Params{}); p.WindowClose != 11 || p.Planned.AtStop != 0 {
		t.Fatalf("without: close %d arrives with %v", p.WindowClose, p.Planned.AtStop)
	}
	p := Compute(r, res, 5, 0, Params{MinLeft: 0.5})
	if p.WindowClose != 10 || p.Planned.AtStop < 0.5 {
		t.Errorf("box L%d arrives with %v, want L10 with at least 0.5", p.WindowClose, p.Planned.AtStop)
	}
	if !near(p.TargetPerLap, 59.5/5) {
		t.Errorf("target %v, want %v", p.TargetPerLap, 59.5/5)
	}
	// Lap 11 arrives with 0: reachable, but below the minimum.
	if q := Compute(r, res, 5, 11, Params{MinLeft: 0.5}); !q.Planned.Reachable || !q.Planned.Low {
		t.Errorf("L11 with nothing left: reachable %v low %v, want true, true", q.Planned.Reachable, q.Planned.Low)
	}
	// Lap 12 runs dry.
	if q := Compute(r, res, 5, 12, Params{MinLeft: 0.5}); q.Planned.Reachable {
		t.Errorf("L12 past running dry counts as reachable")
	}
	// The box lap arrives above the minimum.
	if p.Planned.Low {
		t.Errorf("box L%d arrives with %v: low", p.Planned.AtLap, p.Planned.AtStop)
	}
	// The pit target covers the minimum at the flag: from L10, 10 laps to go.
	if !near(p.Planned.Target, 100.5) && !p.Planned.Capped {
		t.Errorf("target at the stop %v, want 100.5 (capped)", p.Planned.Target)
	}
	// No stop: needs the laps, the reserve and the minimum.
	q := Compute(r, Resource{Current: 99, Capacity: 100, PerLap: 4}, 5, 0, Params{ReserveLaps: 1, MinLeft: 0.5})
	if !q.NoStopNeeded || !near(q.NeedTotal, 21*4+0.5) {
		t.Errorf("no stop %v, need %v, want %v", q.NoStopNeeded, q.NeedTotal, 21*4+0.5)
	}
}

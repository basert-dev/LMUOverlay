package engine

import (
	"fmt"
	"math"
	"testing"
	"time"

	"lmuoverlay/internal/lmu"
	"lmuoverlay/internal/strategy"
)

// Simulates a timed race: the leader laps in 95 s, I lap in 100 s using 3 L/lap.
func TestEngine_SimulatedRace(t *testing.T) {
	e := New(DefaultSettings())
	const lapLen = 5000.0
	fuel := 60.0
	for et := 0.0; et <= 520; et += 0.5 {
		myDist := math.Mod(et, 100) / 100 * lapLen
		leadDist := math.Mod(et, 95) / 95 * lapLen
		fuel = 60 - et/100*3
		s := &lmu.Snapshot{
			Track: "Test", Session: 10, CurrentET: et, EndET: 3600, MaxLaps: math.MaxInt32,
			LapLength: lapLen, GamePhase: 5, PlayerIdx: 1, LeaderIdx: 0,
			Vehicles: []lmu.Vehicle{
				{ID: 1, Place: 1, TotalLaps: int16(et / 95), LapDist: leadDist},
				{ID: 2, Place: 2, TotalLaps: int16(et / 100), LapDist: myDist, IsPlayer: true},
			},
			Player: &lmu.PlayerTelemetry{Fuel: fuel, FuelCapacity: 100},
		}
		e.Process(s)
	}
	st := e.State()
	if st.Fuel == nil || st.Fuel.Samples < 3 {
		t.Fatalf("expected fuel samples, got %+v", st.Fuel)
	}
	if math.Abs(st.Fuel.PerLap-3) > 0.05 {
		t.Errorf("per lap = %v, want 3", st.Fuel.PerLap)
	}
	if math.Abs(st.Me.Pace-100) > 0.6 || math.Abs(st.Leader.Pace-95) > 0.6 {
		t.Errorf("pace me=%v leader=%v", st.Me.Pace, st.Leader.Pace)
	}
	p := st.Fuel.Plan
	// ~3080 s left: the leader does ~33 more laps, I do ~31 -> ~93 L + reserve, have ~44 L.
	if p.NoStopNeeded || p.Finish.Expected < 29 || p.Finish.Expected > 33 {
		t.Errorf("unexpected plan: %+v", p)
	}
	if p.Now.Add <= 0 || p.Planned.AtLap <= int(st.Me.Laps) {
		t.Errorf("unexpected stops: now=%+v planned=%+v", p.Now, p.Planned)
	}
	t.Logf("laps to go %.2f (safe %.2f, risk %v), add now %.1f L, planned lap %d add %.1f L, window %d-%d",
		p.Finish.Expected, p.Finish.Safe, p.Finish.ExtraLapRisk, p.Now.Add, p.Planned.AtLap, p.Planned.Add, p.WindowOpen, p.WindowClose)
}

// Joining mid-lap must not record the partial first lap as a sample.
func TestEngine_IgnoresPartialFirstLap(t *testing.T) {
	e := New(DefaultSettings())
	const lapLen = 5000.0
	for et := 0.0; et <= 260; et += 0.5 {
		pos := et/100 + 0.7 // start 70% into a lap
		s := &lmu.Snapshot{
			Track: "Test", Session: 10, CurrentET: et, EndET: 3600, MaxLaps: math.MaxInt32,
			LapLength: lapLen, GamePhase: 5, PlayerIdx: 0, LeaderIdx: 0,
			Vehicles: []lmu.Vehicle{{ID: 1, Place: 1, TotalLaps: int16(pos), LapDist: math.Mod(pos, 1) * lapLen, IsPlayer: true}},
			Player:   &lmu.PlayerTelemetry{Fuel: 60 - pos*3, FuelCapacity: 100},
		}
		e.Process(s)
	}
	st := e.State()
	if st.Me.Samples != 2 || math.Abs(st.Me.Pace-100) > 0.6 {
		t.Fatalf("samples=%d pace=%v, want 2 full laps at 100 s", st.Me.Samples, st.Me.Pace)
	}
}

// A VE car: only virtual energy is planned, plus the pit-menu fuel ratio.
func TestEngine_VECar_FuelRatio(t *testing.T) {
	e := New(DefaultSettings())
	const lapLen = 5000.0
	for et := 0.0; et <= 520; et += 0.5 {
		pos := et / 100
		e.Process(&lmu.Snapshot{
			Track: "Test", Session: 10, CurrentET: et, EndET: 3600, MaxLaps: math.MaxInt32,
			LapLength: lapLen, GamePhase: 5, PlayerIdx: 0, LeaderIdx: 0,
			Vehicles: []lmu.Vehicle{{ID: 1, Place: 1, TotalLaps: int16(pos), LapDist: math.Mod(pos, 1) * lapLen, IsPlayer: true}},
			// 2.0 L and 3 % VE per lap.
			Player: &lmu.PlayerTelemetry{Fuel: 70 - pos*2, FuelCapacity: 117, VirtualEnergy: 0.95 - pos*0.03},
		})
	}
	st := e.State()
	if st.Fuel != nil {
		t.Errorf("VE car should not get a fuel plan, got %+v", st.Fuel)
	}
	if st.Energy == nil || st.Energy.Samples < 3 {
		t.Fatalf("expected VE samples, got %+v", st.Energy)
	}
	if math.Abs(st.Energy.LastLap-0.03) > 1e-6 || !st.Energy.LastCounted {
		t.Errorf("last lap = %v (counted %v), want 0.03 counted", st.Energy.LastLap, st.Energy.LastCounted)
	}
	// Service time: 0.4 s per 1 % VE until the game reports its own rate.
	if st.Energy.RefuelRate != 0.025 {
		t.Errorf("VE refuel rate = %v, want the default 0.025", st.Energy.RefuelRate)
	}
	e.SetWearables(lmu.Wearables{Suspension: [4]float64{}, VEFillRate: 0.05, FuelFillRate: 3.4})
	e.Process(e.lastSnap)
	if r := e.State().Energy.RefuelRate; r != 0.05 {
		t.Errorf("VE refuel rate after REST = %v, want 0.05", r)
	}
	// The game's pit menu stop time and suspension damage per corner.
	e.SetWearables(lmu.Wearables{MenuStopTime: 87.8, Suspension: [4]float64{0, 0.45, 0, 0.35}})
	e.Process(e.lastSnap)
	if st := e.State(); st.Energy.PitMenuStop != 87.8 || st.Damage.SuspDamage != [4]float64{0, 0.45, 0, 0.35} {
		t.Errorf("pit menu stop %v, susp damage %v", st.Energy.PitMenuStop, st.Damage.SuspDamage)
	}
	// 2.0 / 0.03 / 100 = 0.6667 -> rounded up to 0.67 (constant use: sigma 0).
	if st.Energy.FuelRatio != 0.67 {
		t.Errorf("fuel ratio = %v, want 0.67", st.Energy.FuelRatio)
	}
}

func TestFuelRatio_RoundsUpAndAddsMargin(t *testing.T) {
	fuel, ve := &stats{n: 5}, &stats{n: 5}
	for _, v := range []float64{2.0, 2.2} {
		fuel.add(v)
	}
	for _, v := range []float64{0.03, 0.03} {
		ve.add(v)
	}
	// mean 2.1 L, sigma 0.1414 -> (2.1+0.1414)/0.03/100 = 0.7471 -> 0.75
	if r := fuelRatio(fuel, ve, 1); r != 0.75 {
		t.Errorf("ratio = %v, want 0.75", r)
	}
	if r := fuelRatio(&stats{n: 5}, ve, 1); r != 0 {
		t.Errorf("ratio without fuel samples = %v, want 0", r)
	}
}

// The ratio always rounds up to the next 0.01, never to the nearest: 0.692
// must be 0.70, or fuel runs out before VE. Exact steps stay as they are.
func TestFuelRatio_AlwaysRoundsUp(t *testing.T) {
	for _, c := range []struct{ raw, want float64 }{
		{0.692, 0.70}, {0.6901, 0.70}, {0.699, 0.70}, {0.69, 0.69}, {0.70, 0.70}, {0.7001, 0.71}, {0.68, 0.68},
	} {
		// Two identical laps: sigma 0, so the ratio is fuel / VE / 100.
		fuel, ve := &stats{n: 5}, &stats{n: 5}
		for range 2 {
			fuel.add(c.raw * 3.5)
			ve.add(0.035)
		}
		if r := fuelRatio(fuel, ve, 1); r != c.want {
			t.Errorf("raw ratio %v -> %v, want %v", c.raw, r, c.want)
		}
	}
}

func TestDamageIntegrity(t *testing.T) {
	d := &DamageInfo{Dents: [8]uint8{2, 1, 0, 0, 0, 0, 0, 1}}
	for i := range d.Wheels {
		d.Wheels[i].Wear = 0.9
	}
	d.Wheels[3].Wear = 0.6
	d.setIntegrity(&lmu.Wearables{Aero: 0.2, Suspension: [4]float64{0, 0.5, 0, 0}})
	if d.Body != 0.75 || d.Aero != 0.8 || d.Susp != 0.5 || d.Tyre != 0.6 {
		t.Errorf("body %v aero %v susp %v tyre %v", d.Body, d.Aero, d.Susp, d.Tyre)
	}
	if d.Overall != 0.5 || d.Corners != [4]float64{1, 0.5, 1, 1} {
		t.Errorf("overall %v corners %v", d.Overall, d.Corners)
	}

	// No REST data: aero/susp unknown, a flat zeroes its corner and the overall.
	d.Wheels[2].Flat = true
	d.setIntegrity(nil)
	if d.Aero != -1 || d.Susp != -1 || d.Tyre != 0 || d.Overall != 0 || d.Corners != [4]float64{-1, -1, 0, -1} {
		t.Errorf("no-rest: %+v", d)
	}
}

func TestState_Driving(t *testing.T) {
	e := New(DefaultSettings())
	snap := &lmu.Snapshot{Track: "Test", Session: 10, LapLength: 5000, PlayerIdx: -1, LeaderIdx: -1}
	e.Process(snap)
	if e.State().Driving {
		t.Error("menus/garage: driving should be false")
	}
	snap.InRealtime = true
	e.Process(snap)
	if st := e.State(); !st.Driving || !st.Show {
		t.Errorf("on track: driving %v show %v, want both true", st.Driving, st.Show)
	}

	// Spectating on track also counts.
	snap.InRealtime, snap.OptionsLocation = false, 3
	e.Process(snap)
	if !e.State().Show {
		t.Error("watching on track: show should be true")
	}

	// Another app in front hides it.
	e.SetFocusCheck(func(uintptr) bool { return false })
	e.Process(snap)
	if st := e.State(); !st.Driving || st.Show {
		t.Errorf("game in background: driving %v show %v", st.Driving, st.Show)
	}
}

// Before the first clean lap the plan starts from the game's estimate, then
// the lap you are on, then your own laps.
func TestEngine_StartEstimates(t *testing.T) {
	e := New(DefaultSettings())
	e.SetWearables(lmu.Wearables{EstVEPerLap: 0.038})
	const lapLen = 5000.0
	at := func(pos float64) *ResourceInfo {
		e.Process(&lmu.Snapshot{
			Track: "Test", Session: 10, CurrentET: pos * 100, EndET: 3600, MaxLaps: math.MaxInt32,
			LapLength: lapLen, GamePhase: 5, PlayerIdx: 0, LeaderIdx: 0,
			Vehicles: []lmu.Vehicle{{ID: 1, Place: 1, TotalLaps: int16(pos), LapDist: math.Mod(pos, 1) * lapLen, IsPlayer: true}},
			// 2.0 L and 3 % VE per lap.
			Player: &lmu.PlayerTelemetry{Fuel: 70 - pos*2, FuelCapacity: 117, VirtualEnergy: 0.95 - pos*0.03},
		})
		return e.State().Energy
	}
	// Joined at 10 % of the lap: only the game's estimate so far.
	at(0.1)
	if r := at(0.2); r.Source != "game" || r.PerLap != 0.038 || r.Plan.PerLapUsed == 0 {
		t.Errorf("start: source %q per lap %v plan %+v", r.Source, r.PerLap, r.Plan.PerLapUsed)
	}
	// 40 % of the lap seen: its projection (3 %) blended 40:60 with the
	// game's 3.8 %, with a fuel ratio.
	if r := at(0.5); r.Source != "lap" || math.Abs(r.PerLap-0.0348) > 1e-6 || r.FuelRatio == 0 {
		t.Errorf("projected: source %q per lap %v ratio %v", r.Source, r.PerLap, r.FuelRatio)
	}
	// After the line: the partial first lap doesn't count, a quarter into the next projects again.
	var r *ResourceInfo
	for pos := 0.55; pos <= 1.3; pos += 0.05 {
		r = at(pos)
	}
	if r.Source != "lap" || r.Samples != 0 {
		t.Errorf("second lap: source %q samples %d", r.Source, r.Samples)
	}
	// One clean lap done: measured, the game's estimate is ignored.
	for pos := 1.35; pos <= 2.05; pos += 0.05 {
		r = at(pos)
	}
	if r.Source != "laps" || r.Samples != 1 || math.Abs(r.PerLap-0.03) > 1e-6 {
		t.Errorf("measured: source %q samples %d per lap %v", r.Source, r.Samples, r.PerLap)
	}
}

// Before the green flag of a race the race clock is no use: no plan, only the
// use per lap.
func TestEngine_NoPlanBeforeGreen(t *testing.T) {
	e := New(DefaultSettings())
	e.SetWearables(lmu.Wearables{EstVEPerLap: 0.038})
	snap := func(phase uint8, endET float64) *lmu.Snapshot {
		return &lmu.Snapshot{
			Track: "Test", Session: 10, CurrentET: 80, EndET: endET, MaxLaps: math.MaxInt32,
			LapLength: 5000, GamePhase: phase, PlayerIdx: 0, LeaderIdx: 0,
			Vehicles: []lmu.Vehicle{{ID: 1, Place: 1, LapDist: 3000, IsPlayer: true}},
			Player:   &lmu.PlayerTelemetry{Fuel: 70, FuelCapacity: 117, VirtualEnergy: 1},
		}
	}
	// Formation lap: the game's end time is garbage.
	e.Process(snap(3, -2147483600))
	if r := e.State().Energy; !r.Waiting || r.Plan.PerLapUsed != 0 || r.PerLap != 0.038 {
		t.Errorf("formation lap: waiting %v plan %+v per lap %v", r.Waiting, r.Plan, r.PerLap)
	}
	// Green: plans.
	e.Process(snap(5, 3680))
	if r := e.State().Energy; r.Waiting || r.Plan.PerLapUsed == 0 {
		t.Errorf("green: waiting %v plan %+v", r.Waiting, r.Plan)
	}
}

// While a teammate drives your car the game has no player car: the plan
// follows the team car named by the REST API.
func TestEngine_TeamCarWhileWatching(t *testing.T) {
	e := New(DefaultSettings())
	e.SetWearables(lmu.Wearables{TeamCar: "GT3 #397", TeamVE: 0.40, TeamFuelMax: 120, EstVEPerLap: 0.04})
	e.Process(&lmu.Snapshot{
		Track: "Test", Session: 10, CurrentET: 600, EndET: 3600, MaxLaps: math.MaxInt32,
		LapLength: 5000, GamePhase: 5, PlayerIdx: -1, LeaderIdx: 0,
		Vehicles: []lmu.Vehicle{
			{ID: 1, Place: 1, TotalLaps: 6, LapDist: 1000, Name: "Hyper #1"},
			{ID: 2, Place: 9, TotalLaps: 5, LapDist: 2500, Name: "GT3 #397", FuelFraction: 0.25},
		},
	})
	st := e.State()
	if !st.Watching || !st.Show || st.Me == nil || st.Me.Place != 9 {
		t.Fatalf("watching %v show %v me %+v", st.Watching, st.Show, st.Me)
	}
	if st.Energy == nil || st.Energy.Current != 0.40 || st.Energy.Plan.PerLapUsed == 0 {
		t.Errorf("energy %+v", st.Energy)
	}
	if st.Damage != nil {
		t.Errorf("damage shown for a car someone else drives: %+v", st.Damage)
	}
	// Your own car while you drive: the player car, not watching.
	e.Process(&lmu.Snapshot{
		Track: "Test", Session: 10, CurrentET: 601, EndET: 3600, MaxLaps: math.MaxInt32,
		LapLength: 5000, GamePhase: 5, PlayerIdx: 1, LeaderIdx: 0, InRealtime: true,
		Vehicles: []lmu.Vehicle{
			{ID: 1, Place: 1, TotalLaps: 6, LapDist: 1010, Name: "Hyper #1"},
			{ID: 2, Place: 9, TotalLaps: 5, LapDist: 2600, Name: "GT3 #397", IsPlayer: true},
		},
		Player: &lmu.PlayerTelemetry{Fuel: 30, FuelCapacity: 120, VirtualEnergy: 0.39},
	})
	if st := e.State(); st.Watching || st.Damage == nil || st.Energy.Current != 0.39 {
		t.Errorf("driving: watching %v damage %v energy %v", st.Watching, st.Damage != nil, st.Energy.Current)
	}
}

// While watching, the coarse levels inflate the spread of the lap samples;
// the plan caps it at 5 % of the average.
func TestEngine_WatchingCapsSpread(t *testing.T) {
	e := New(DefaultSettings())
	st := &stats{n: 5}
	for _, v := range []float64{0.0275, 0.0353, 0.0275, 0.0353, 0.0314} { // 3.14 % in 1/255 steps
		st.add(v)
	}
	race := strategy.Race{Timed: true, TimeLeft: 6000, Leader: strategy.Car{Pace: 100}, Me: strategy.Car{Pace: 100}, MeIsLeader: true}
	var hold int
	driving := e.resource(race, st, 0.835, 1, 100, 0.025, estimate{}, &hold).Plan.PerLapUsed
	e.watching = true
	hold = 0
	watching := e.resource(race, st, 0.835, 1, 100, 0.025, estimate{}, &hold).Plan.PerLapUsed
	if math.Abs(watching-0.0314*1.05) > 1e-4 {
		t.Errorf("watching: plans with %.4f per lap, want %.4f (average + 5 %%)", watching, 0.0314*1.05)
	}
	if driving <= watching {
		t.Errorf("driving: %.4f per lap, want the full spread (more than %.4f)", driving, watching)
	}
}

// The game stops updating a teammate's VE while you are in its replay: the
// level freezes, then jumps. Laps starting or ending on the frozen level are
// skipped instead of counting 0 % and then two laps' worth.
func TestTracker_FrozenVE(t *testing.T) {
	tr := newLapTracker(5)
	const lapTime, perLap = 100.0, 0.03
	frozenFrom, frozenTo := 520.0, 680.0 // frozen from mid lap 6 to mid lap 7
	ve := 0.9
	for et := 0.0; et <= 1000; et += 1 {
		if et < frozenFrom || et >= frozenTo {
			ve = 0.9 - perLap*et/lapTime
		}
		laps := int16(et / lapTime)
		v := &lmu.Vehicle{TotalLaps: laps, LapDist: math.Mod(et, lapTime) * 50}
		tr.update(v, &lmu.Snapshot{CurrentET: et, LapLength: 5000}, &lmu.PlayerTelemetry{VirtualEnergy: ve, Fuel: 50})
	}
	var got []string
	for _, l := range tr.log {
		got = append(got, fmt.Sprintf("L%d:%.3f:%v:%s", l.Lap, l.VE, l.Counted, l.Skipped))
	}
	for _, l := range tr.log {
		if l.Counted && math.Abs(l.VE-perLap) > 0.001 {
			t.Errorf("counted a wrong lap: %v", got)
			break
		}
	}
	// The crossing at 600 s is on the frozen level: the lap ending there
	// (record 6) and the one starting there (record 7) are skipped.
	for _, l := range tr.log {
		if (l.Lap == 6 || l.Lap == 7) != (l.Skipped == "no VE data") {
			t.Errorf("lap %d skipped %q: %v", l.Lap, l.Skipped, got)
		}
	}
}

// In the menus, or after leaving the server, the game keeps the last
// scoring data with the clock standing still: stop watching the team car.
func TestEngine_WatchingStopsWhenClockStands(t *testing.T) {
	e := New(DefaultSettings())
	e.SetWearables(lmu.Wearables{TeamCar: "GT3 #397", TeamVE: 0.40, TeamFuelMax: 120})
	snap := &lmu.Snapshot{
		Track: "Test", Session: 10, CurrentET: 600, EndET: 3600, MaxLaps: math.MaxInt32,
		LapLength: 5000, GamePhase: 5, PlayerIdx: -1, LeaderIdx: 0,
		Vehicles: []lmu.Vehicle{{ID: 2, Place: 9, TotalLaps: 5, LapDist: 2500, Name: "GT3 #397", FuelFraction: 0.25}},
	}
	e.Process(snap)
	if st := e.State(); !st.Watching || !st.Show {
		t.Fatalf("clock running: watching %v show %v", st.Watching, st.Show)
	}
	e.clockMoved = time.Now().Add(-5 * time.Second) // the clock stood still since
	e.Process(snap)
	if st := e.State(); st.Watching || st.Show || st.Energy != nil {
		t.Errorf("clock standing: watching %v show %v energy %v", st.Watching, st.Show, st.Energy != nil)
	}
	snap.CurrentET = 601 // and on again
	e.Process(snap)
	if st := e.State(); !st.Watching || !st.Show {
		t.Errorf("clock running again: watching %v show %v", st.Watching, st.Show)
	}
}

// Every custom livery is called "<model> Custom Team <year> #397": the team
// car is the one a team driver drives, not the first with the name.
func TestFindTeamCar(t *testing.T) {
	vs := []lmu.Vehicle{
		{Name: "Z06GT3R Custom Team 2026 #397", Driver: "Driver A"},
		{Name: "296GT3 Custom Team 2024 #397", Driver: "Driver B"},
		{Name: "296GT3 Custom Team 2024 #397", Driver: "Driver C"},
		{Name: "296GT3 Custom Team 2024 #397", Driver: "Teammate Two"},
	}
	team := []string{"Teammate One", "Teammate Two"}
	cases := []struct {
		name    string
		car     string
		drivers []string
		vs      []lmu.Vehicle
		want    int
	}{
		{"shared name: the team driver's car", "296GT3 Custom Team 2024 #397", team, vs, 3},
		{"driver matches, name differs", "something else", team, vs, 3},
		{"case and spaces in the driver name", "296GT3 Custom Team 2024 #397", []string{" teammate two "}, vs, 3},
		{"no team driver on track, shared name", "296GT3 Custom Team 2024 #397", team, vs[:3], -1},
		{"no drivers known, shared name", "296GT3 Custom Team 2024 #397", nil, vs, -1},
		{"no drivers known, unique name", "Z06GT3R Custom Team 2026 #397", nil, vs, 0},
	}
	for _, c := range cases {
		if got := findTeamCar(c.vs, c.car, c.drivers); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

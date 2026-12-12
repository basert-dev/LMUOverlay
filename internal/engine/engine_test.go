package engine

import (
	"math"
	"testing"

	"lmuoverlay/internal/lmu"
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

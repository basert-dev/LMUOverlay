// Package demo feeds simulated race snapshots, for working on overlays
// without the game running. Time runs 10x faster than real time.
package demo

import (
	"context"
	"math"
	"math/rand/v2"
	"time"

	"lmuoverlay/internal/lmu"
)

// Run simulates a 1 h race: leader laps in ~95 s, the player in ~100 s using
// ~2.9 L and ~3.4 % virtual energy per lap.
func Run(ctx context.Context, onFrame func(*lmu.Snapshot)) {
	const lapLen, speedup, dt = 5400.0, 10.0, 0.1
	tick := time.NewTicker(time.Duration(dt / speedup * float64(time.Second)))
	defer tick.Stop()

	type car struct {
		laps       int16
		dist, pace float64
		lapPace    float64
		last       float64
		lapStartET float64
	}
	leader := &car{pace: 95, lapPace: 95}
	me := &car{pace: 100, lapPace: 100, dist: 0.3 * lapLen}
	fuel, ve := 70.0, 0.95
	dents := [8]uint8{}

	advance := func(c *car, et float64) {
		c.dist += lapLen / c.lapPace * dt
		if c.dist >= lapLen {
			c.dist -= lapLen
			c.laps++
			c.last = et - c.lapStartET
			c.lapStartET = et
			c.lapPace = c.pace + rand.NormFloat64()*0.6
		}
	}

	for et := 0.0; ctx.Err() == nil; et += dt {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		advance(leader, et)
		advance(me, et)
		perLap := 2.9 + rand.NormFloat64()*0.05
		fuel = math.Max(fuel-perLap/me.lapPace*dt, 0)
		ve = math.Max(ve-0.034/me.lapPace*dt, 0)
		if rand.Float64() < 0.0005 {
			dents[rand.IntN(8)] = uint8(1 + rand.IntN(2))
		}

		lift := liftCoast(me.dist / lapLen)
		onFrame(&lmu.Snapshot{
			At: time.Now(), Track: "Demo Circuit", Session: 10,
			CurrentET: et, EndET: 3600, MaxLaps: math.MaxInt32, LapLength: lapLen,
			GamePhase: 5, InRealtime: true, PlayerIdx: 1, LeaderIdx: 0,
			Vehicles: []lmu.Vehicle{
				{ID: 1, Driver: "Leader", Class: "Hypercar", Place: 1, TotalLaps: leader.laps, LapDist: leader.dist, LastLapTime: leader.last, EstLapTime: 95},
				{ID: 2, Driver: "You", Class: "Hypercar", Place: 7, TotalLaps: me.laps, LapDist: me.dist, LastLapTime: me.last, EstLapTime: 100, IsPlayer: true},
			},
			Player: &lmu.PlayerTelemetry{
				Fuel: fuel, FuelCapacity: 90, VirtualEnergy: ve, LapNumber: int32(me.laps) + 1,
				ElapsedTime: et, DentSeverity: dents, LiftCoast: &lift,
				Wheels: [4]lmu.Wheel{{Wear: 0.1}, {Wear: 0.12}, {Wear: 0.08}, {Wear: 0.09}},
			},
		})
	}
}

// liftCoast ramps up before each of four braking points per lap and then
// drops straight to 0, like the game.
func liftCoast(lapFrac float64) float64 {
	_, p := math.Modf(lapFrac * 4)
	if p < 0.5 || p > 0.85 {
		return 0
	}
	return (p - 0.5) / 0.35
}

// RunWear feeds made-up REST damage data: now and then a knock adds some aero
// damage and damages one suspension corner.
func RunWear(ctx context.Context, onWear func(lmu.Wearables)) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	w := lmu.Wearables{Tires: [4]float64{1, 1, 1, 1}, FuelFillRate: 3.4, VEFillRate: 0.025, RefuelFixed: 2, MenuStopTime: 2}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if rand.Float64() < 0.08 {
			w.Aero = min(w.Aero+0.05+rand.Float64()*0.1, 1)
			c := rand.IntN(4)
			w.Suspension[c] = min(w.Suspension[c]+rand.Float64()*0.3, 1)
			w.MenuStopTime = 32 + 60*w.Suspension[c] // like the game: repair body + suspension
		}
		onWear(w)
	}
}

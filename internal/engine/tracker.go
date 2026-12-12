package engine

import (
	"math"

	"lmuoverlay/internal/lmu"
)

// stats is a fixed-size window of recent samples.
type stats struct {
	vals []float64
	n    int
}

func (s *stats) add(v float64) {
	s.vals = append(s.vals, v)
	if len(s.vals) > s.n {
		s.vals = s.vals[1:]
	}
}

// meanSigma returns mean and std dev; with a single sample sigma falls back
// to fallbackFrac * mean.
func (s *stats) meanSigma(fallbackFrac float64) (mean, sigma float64, ok bool) {
	if len(s.vals) == 0 {
		return 0, 0, false
	}
	for _, v := range s.vals {
		mean += v
	}
	mean /= float64(len(s.vals))
	if len(s.vals) == 1 {
		return mean, mean * fallbackFrac, true
	}
	for _, v := range s.vals {
		sigma += (v - mean) * (v - mean)
	}
	return mean, math.Sqrt(sigma / float64(len(s.vals)-1)), true
}

// lapTracker records clean green-flag laps for one car: lap time and,
// for the player, resource use (fuel and virtual energy).
type lapTracker struct {
	lastLaps   int16
	lapStartET float64
	dirty      bool // lap included pits, yellow, refuel, or is the first seen
	startFuel  float64
	startVE    float64

	pace stats
	fuel stats
	ve   stats
}

func newLapTracker(window int) *lapTracker {
	return &lapTracker{
		lastLaps: -1,
		dirty:    true,
		pace:     stats{n: window},
		fuel:     stats{n: window},
		ve:       stats{n: window},
	}
}

// update feeds one snapshot. p may be nil for non-player cars.
func (t *lapTracker) update(v *lmu.Vehicle, s *lmu.Snapshot, p *lmu.PlayerTelemetry) {
	if v.InPits || v.UnderYellow || s.GamePhase != 5 { // anything but green
		t.dirty = true
	}
	if p != nil && (p.Fuel > t.startFuel+0.05 || p.VirtualEnergy > t.startVE+0.002) {
		t.dirty = true // refueled
	}

	if v.TotalLaps == t.lastLaps {
		return
	}
	// Line crossing.
	if t.lastLaps >= 0 && v.TotalLaps == t.lastLaps+1 && !t.dirty {
		lapTime := s.CurrentET - t.lapStartET
		if v.LastLapTime > 0 && math.Abs(v.LastLapTime-lapTime) < 2 {
			lapTime = v.LastLapTime // official time when it already updated
		}
		if lapTime > 0 {
			t.pace.add(lapTime)
		}
		if p != nil {
			if used := t.startFuel - p.Fuel; used > 0 {
				t.fuel.add(used)
			}
			if used := t.startVE - p.VirtualEnergy; used > 0 {
				t.ve.add(used)
			}
		}
	}
	firstSeen := t.lastLaps < 0 // we joined mid-lap: the next lap is partial
	t.lastLaps = v.TotalLaps
	t.lapStartET = s.CurrentET
	t.dirty = v.InPits || firstSeen
	if p != nil {
		t.startFuel, t.startVE = p.Fuel, p.VirtualEnergy
	}
}

// paceOr returns the tracked pace, or a fallback from the game's estimates.
func (t *lapTracker) paceOr(v *lmu.Vehicle) (pace, sigma float64) {
	if m, s, ok := t.pace.meanSigma(0.015); ok {
		return m, s
	}
	switch {
	case v.EstLapTime > 0:
		return v.EstLapTime, v.EstLapTime * 0.02
	case v.BestLapTime > 0:
		return v.BestLapTime * 1.02, v.BestLapTime * 0.02
	}
	return 0, 0
}

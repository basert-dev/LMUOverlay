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

// lapTracker records clean laps for one car: lap time and,
// for the player, resource use (fuel and virtual energy).
type lapTracker struct {
	lastLaps   int16
	lapStartET float64
	dirty      bool   // lap included pits or a refuel, or is the first seen
	why        string // first reason the current lap became dirty
	startFuel  float64
	holdClose  int // last window close shown, for the plan's hysteresis
	startVE    float64
	startFrac  float64 // lap fraction where watching this lap began (0 at the line)
	lastVE     float64 // VE level last seen, and when it last changed: a level
	veChanged  float64 // that stops changing is stale data (see veStaleAfter)

	pace stats
	fuel stats
	ve   stats

	log []LapRecord // recent line crossings, newest last (for /api/debug)
}

// LapRecord is one completed lap as the tracker saw it.
type LapRecord struct {
	Lap     int16   `json:"lap"`               // completed-lap count after the crossing
	AtET    float64 `json:"atET"`              // session time of the crossing
	Time    float64 `json:"time"`              // lap time
	Fuel    float64 `json:"fuel,omitempty"`    // fuel used (player only)
	VE      float64 `json:"ve,omitempty"`      // virtual energy used (player only)
	Counted bool    `json:"counted"`           // went into the averages
	Skipped string  `json:"skipped,omitempty"` // why not: pits, refuel, first lap, no VE data
}

// veStaleAfter: a VE level that hasn't changed for this long while the car
// is on track is stale. A teammate's car is only updated every ~13 s, and
// the game stops updating it altogether while you are in its replay; a lap
// starting or ending on a stale level would count a wrong use.
const veStaleAfter = 30.0

const lapLogLen = 30

// lastUse returns what the last completed lap used (use picks fuel or VE),
// and whether that lap was counted. 0 when there is no lap yet, or the use
// isn't meaningful: a refuel, or a first lap only partly seen.
func (t *lapTracker) lastUse(use func(LapRecord) float64) (float64, bool) {
	if len(t.log) == 0 {
		return 0, false
	}
	l := t.log[len(t.log)-1]
	if l.Skipped == "refuel" || l.Skipped == "first lap" || l.Skipped == "no VE data" || use(l) <= 0 {
		return 0, false
	}
	return use(l), l.Counted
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
	// Yellows and the game phase are deliberately ignored: LMU has no full
	// course yellow, and nobody slows down for a local yellow.
	if v.InPits {
		t.markDirty("pits")
	}
	if p != nil && (p.Fuel > t.startFuel+0.05 || p.VirtualEnergy > t.startVE+0.002) {
		t.markDirty("refuel")
	}
	if p != nil && p.VirtualEnergy != t.lastVE {
		t.lastVE, t.veChanged = p.VirtualEnergy, s.CurrentET
	}

	if v.TotalLaps == t.lastLaps {
		return
	}
	// The VE level at this crossing is stale: the lap ending here and the
	// one starting here would use it.
	veStale := p != nil && p.VirtualEnergy > 0 && s.CurrentET-t.veChanged > veStaleAfter
	if veStale {
		t.markDirty("no VE data")
	}
	// Line crossing.
	if t.lastLaps >= 0 {
		rec := LapRecord{Lap: v.TotalLaps, AtET: s.CurrentET, Time: s.CurrentET - t.lapStartET}
		if v.LastLapTime > 0 && math.Abs(v.LastLapTime-rec.Time) < 2 {
			rec.Time = v.LastLapTime // official time when it already updated
		}
		if p != nil {
			rec.Fuel, rec.VE = t.startFuel-p.Fuel, t.startVE-p.VirtualEnergy
		}
		switch {
		case t.dirty:
			rec.Skipped = t.why
		default:
			rec.Counted = true
			if rec.Time > 0 {
				t.pace.add(rec.Time)
			}
			if p != nil {
				if rec.Fuel > 0 {
					t.fuel.add(rec.Fuel)
				}
				if rec.VE > 0 {
					t.ve.add(rec.VE)
				}
			}
		}
		t.log = append(t.log, rec)
		if len(t.log) > lapLogLen {
			t.log = t.log[1:]
		}
	}
	firstSeen := t.lastLaps < 0 // we joined mid-lap: the next lap is partial
	t.startFrac = 0
	if firstSeen && s.LapLength > 0 {
		t.startFrac = clamp01(v.LapDist / s.LapLength)
	}
	t.lastLaps = v.TotalLaps
	t.lapStartET = s.CurrentET
	t.dirty, t.why = false, ""
	if v.InPits {
		t.markDirty("pits")
	} else if firstSeen {
		t.markDirty("first lap")
	} else if veStale {
		t.markDirty("no VE data")
	}
	if p != nil {
		t.startFuel, t.startVE = p.Fuel, p.VirtualEnergy
	}
}

// minProjected is how much of a lap must be seen before projecting its use.
const minProjected = 0.25

// projectedUse projects the current lap's use (fuel or VE: cur is the level
// now, start the level when watching the lap began) to a whole lap, once at
// least a quarter of it was seen. Not on laps through the pits or with a
// refuel; a lap only partly seen (joined mid-lap) is fine.
func (t *lapTracker) projectedUse(frac, cur, start float64) (float64, bool) {
	if t.dirty && t.why != "first lap" {
		return 0, false
	}
	seen := frac - t.startFrac
	used := start - cur
	if seen < minProjected || used <= 0 {
		return 0, false
	}
	return used / seen, true
}

func (t *lapTracker) markDirty(why string) {
	if !t.dirty {
		t.dirty, t.why = true, why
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

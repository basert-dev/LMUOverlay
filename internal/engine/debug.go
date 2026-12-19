package engine

import (
	"time"

	"lmuoverlay/internal/lmu"
)

// Debug is everything behind the state: the raw game data and what the lap
// trackers collected. Served at /api/debug.
type Debug struct {
	Settings  Settings       `json:"settings"`
	HasVE     bool           `json:"hasVE"`
	Me        *CarDebug      `json:"me,omitempty"`
	Leader    *CarDebug      `json:"leader,omitempty"`
	Wearables *lmu.Wearables `json:"wearables,omitempty"`
	WearAge   float64        `json:"wearAgeSec"` // seconds since the REST API last answered (-1 never)
	Snapshot  *lmu.Snapshot  `json:"snapshot,omitempty"`
}

// CarDebug is one car's lap tracker.
type CarDebug struct {
	ID     int32  `json:"id"`
	Driver string `json:"driver"`
	// The sample windows the averages are computed from (oldest first).
	Pace []float64 `json:"paceWindow"`
	Fuel []float64 `json:"fuelWindow,omitempty"`
	VE   []float64 `json:"veWindow,omitempty"`
	// Recent line crossings, counted or not, and why the current lap won't
	// count (empty if it will).
	Laps            []LapRecord `json:"laps"`
	CurrentLapSkips string      `json:"currentLapSkips,omitempty"`
}

// Debug returns a copy of the engine's internals.
func (e *Engine) Debug() Debug {
	e.mu.Lock()
	defer e.mu.Unlock()
	d := Debug{Settings: e.settings, HasVE: e.hasVE, Snapshot: e.lastSnap, WearAge: -1}
	if !e.wearAt.IsZero() {
		w := e.wear
		d.Wearables = &w
		d.WearAge = time.Since(e.wearAt).Seconds()
	}
	if s := e.lastSnap; s != nil {
		d.Me = e.carDebug(s, e.meIdx) // also the team car while watching
		d.Leader = e.carDebug(s, s.LeaderIdx)
	}
	return d
}

func (e *Engine) carDebug(s *lmu.Snapshot, idx int) *CarDebug {
	if idx < 0 || idx >= len(s.Vehicles) {
		return nil
	}
	v := &s.Vehicles[idx]
	t := e.trackers[v.ID]
	if t == nil {
		return nil
	}
	c := &CarDebug{
		ID:     v.ID,
		Driver: v.Driver,
		Pace:   append([]float64(nil), t.pace.vals...),
		Fuel:   append([]float64(nil), t.fuel.vals...),
		VE:     append([]float64(nil), t.ve.vals...),
		Laps:   append([]LapRecord(nil), t.log...),
	}
	if t.dirty {
		c.CurrentLapSkips = t.why
	}
	return c
}

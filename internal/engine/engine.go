// Package engine turns shared memory snapshots into the state the overlays
// render: it tracks laps, runs the strategy model and collects damage info.
package engine

import (
	"math"
	"strings"
	"sync"
	"time"

	"lmuoverlay/internal/lmu"
	"lmuoverlay/internal/strategy"
)

// Settings are the user-tunable strategy settings (config.json "strategy").
type Settings struct {
	ReserveLaps   float64 `json:"reserveLaps"`   // laps of margin at the flag
	MinLeftPct    float64 `json:"minLeftPct"`    // % of the tank (VE) never to go below, at the box lap and the flag
	SigmaK        float64 `json:"sigmaK"`        // std devs added to consumption + pace scenarios
	PitLoss       float64 `json:"pitLoss"`       // seconds lost in the pit lane, without service
	RefuelRate    float64 `json:"refuelRate"`    // liters per second (0 = ignore service time)
	LeaderPitLoss float64 `json:"leaderPitLoss"` // seconds the leader still loses in the pits (0 if unknown)
	SampleLaps    int     `json:"sampleLaps"`    // laps averaged for pace and consumption
	PlannedLap    int     `json:"plannedLap"`    // lap to pit at the end of (0 = latest possible)
}

// DefaultSettings returns sensible starting values.
func DefaultSettings() Settings {
	return Settings{ReserveLaps: 0.3, MinLeftPct: 0.15, SigmaK: 1, PitLoss: 30, SampleLaps: 5}
}

// State is everything the overlays get, serialized as JSON.
type State struct {
	Connected bool    `json:"connected"`
	Track     string  `json:"track,omitempty"`
	IsRace    bool    `json:"isRace"`
	Timed     bool    `json:"timed"`
	TimeLeft  float64 `json:"timeLeft"`
	GamePhase uint8   `json:"gamePhase"`
	Driving   bool    `json:"driving"` // on track: driving or watching cars (not garage, monitor or menus)
	// Watching is true while a teammate drives your car and the session
	// clock runs: the plan follows it, from coarser data; no damage.
	Watching bool  `json:"watching,omitempty"`
	Show     bool  `json:"show"`            // overlays should be visible: driving and the game is the window in front
	Location uint8 `json:"optionsLocation"` // 0 main UI, 1 loading, 2 monitor, 3 on track

	Me     *CarInfo `json:"me,omitempty"`
	Leader *CarInfo `json:"leader,omitempty"`

	Fuel   *ResourceInfo `json:"fuel,omitempty"`   // liters
	Energy *ResourceInfo `json:"energy,omitempty"` // virtual energy, fraction 0..1 (Hypercar, LMGT3)
	Damage *DamageInfo   `json:"damage,omitempty"`

	// LiftCoast is the game's own lift-and-coast progress, 0..1. Left out
	// when the game gives none (a teammate drives).
	LiftCoast *float64 `json:"liftCoast,omitempty"`
}

// CarInfo is a short summary of one car.
type CarInfo struct {
	Driver    string  `json:"driver"`
	Class     string  `json:"class"`
	Place     uint8   `json:"place"`
	Laps      int16   `json:"laps"`
	LapFrac   float64 `json:"lapFrac"`
	Pace      float64 `json:"pace"`
	PaceSigma float64 `json:"paceSigma"`
	Samples   int     `json:"samples"`
}

// ResourceInfo is the strategy result for one resource.
type ResourceInfo struct {
	Current  float64 `json:"current"`
	Capacity float64 `json:"capacity"`
	PerLap   float64 `json:"perLap"` // average use per lap, without margin (see Source)
	// LastLap is the use on the last completed lap, 0 when it can't be
	// measured (a refuel, or the first lap seen). LastCounted says whether
	// it went into the average (a pit lap doesn't).
	LastLap     float64       `json:"lastLap"`
	LastCounted bool          `json:"lastCounted"`
	Samples     int           `json:"samples"`
	Plan        strategy.Plan `json:"plan"`
	// Waiting is true before the green flag of a race: there is no race
	// length to plan with yet, so Plan is empty.
	Waiting bool `json:"waiting,omitempty"`
	// Source says where PerLap comes from: "laps" (your clean laps),
	// "lap" (projected from the lap you are on), "game" (the game's estimate
	// from its pit menu), or "" (nothing yet). Only "laps" is measured.
	Source string `json:"source"`
	// PitMenuStop is the game's own stop time for what is set in the pit
	// menu right now (refuel, tyres, repairs, driver; without the pit lane),
	// in seconds. 0 when unknown, or while in the pits.
	PitMenuStop float64 `json:"pitMenuStop"`
	// RefuelRate is the service rate the plan used (units per second).
	RefuelRate float64 `json:"refuelRate"`

	// FuelRatio (virtual energy only) is the pit-menu fuel ratio: liters of
	// fuel per 100 % VE (0.68 = 68 L at 100 %). 0 until both fuel and VE use
	// have been measured.
	FuelRatio float64 `json:"fuelRatio,omitempty"`
}

// DamageInfo is the player's damage state.
type DamageInfo struct {
	Dents         [8]uint8     `json:"dents"` // 0 none, 1 some, 2 more; 8 zones around the car
	Detached      bool         `json:"detached"`
	Overheating   bool         `json:"overheating"`
	LastImpactAgo float64      `json:"lastImpactAgo"` // seconds since last impact (-1 if none)
	LastImpactMag float64      `json:"lastImpactMag"`
	Wheels        [4]lmu.Wheel `json:"wheels"`

	// Integrity, 1 = undamaged .. 0 = destroyed. Aero and Susp come from the
	// REST API and are -1 while it has not answered for a few seconds.
	Aero    float64    `json:"aero"`
	Body    float64    `json:"body"`    // from the 8 dent zones
	Susp    float64    `json:"susp"`    // worst corner
	Tyre    float64    `json:"tyre"`    // least tread left; 0 if a tyre is flat or off
	Overall float64    `json:"overall"` // lowest of aero, body, susp; 0 with a flat or lost wheel
	Corners [4]float64 `json:"corners"` // per corner FL FR RL RR: worst of suspension and tyre state (-1 unknown)

	// SuspDamage is the suspension damage per corner (FL FR RL RR), 0 = none
	// .. 1 = destroyed; -1 while the REST API has no recent answer.
	SuspDamage [4]float64 `json:"suspDamage"`
}

// Engine is safe for concurrent use.
type Engine struct {
	mu             sync.Mutex
	settings       Settings
	trackers       map[int32]*lapTracker
	session        sessionKey
	lastET         float64
	hasVE          bool          // the player's car uses virtual energy (seen in this session)
	lastSnap       *lmu.Snapshot // latest frame, for Debug
	wear           lmu.Wearables
	wearAt         time.Time
	fillFuel       float64                       // pit crew refuel rates from the REST API (last known),
	fillVE         float64                       // liters/s and VE/s; 0 until seen
	refuelFixed    float64                       // seconds every refuel adds (nozzle in + out)
	estVE, estFuel float64                       // the game's per-lap estimates (last known)
	planBlocked    bool                          // no race length yet (before green): no plan
	meIdx          int                           // index of the car followed (yours, or the team car while watching), -1 none
	watching       bool                          // following the team car someone else drives
	clockMoved     time.Time                     // when the session clock last moved (watching needs it running)
	inFront        func(gameWindow uintptr) bool // nil: always in front
	state          State
}

type sessionKey struct {
	track   string
	session int32
}

// New creates an engine.
func New(s Settings) *Engine {
	if s.SampleLaps <= 0 {
		s.SampleLaps = 5
	}
	// LMU's fuel nozzle takes 1 s in and 1 s out, until the game says otherwise.
	return &Engine{settings: s, trackers: map[int32]*lapTracker{}, refuelFixed: 2}
}

// Settings returns the current settings.
func (e *Engine) Settings() Settings {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.settings
}

// SetPlannedLap changes the planned stop lap (0 = latest possible).
func (e *Engine) SetPlannedLap(lap int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.settings.PlannedLap = max(lap, 0)
}

// SetConnected records the game connection status.
// SetFocusCheck sets the function that reports whether the game window is in
// front. Without one (demo mode) the game always counts as in front.
func (e *Engine) SetFocusCheck(f func(gameWindow uintptr) bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.inFront = f
}

// SetWearables stores the latest damage block from the REST API.
func (e *Engine) SetWearables(w lmu.Wearables) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.wear, e.wearAt = w, time.Now()
	if w.FuelFillRate > 0 {
		e.fillFuel = w.FuelFillRate
	}
	if w.VEFillRate > 0 {
		e.fillVE = w.VEFillRate
	}
	if w.FuelFillRate > 0 { // a real pit block: take its fixed time, even 0
		e.refuelFixed = w.RefuelFixed
	}
	if w.EstVEPerLap > 0 {
		e.estVE = w.EstVEPerLap
	}
	if w.EstFuelPerLap > 0 {
		e.estFuel = w.EstFuelPerLap
	}
}

// estimate is a per-lap use to plan with until there are measured laps.
type estimate struct {
	perLap float64
	source string // "lap" or "game"
}

// startEstimate picks the estimate before the first clean lap: the current
// lap projected to a whole lap, else the game's own estimate. Use around a lap
// is uneven, so a projection from part of a lap is blended with the game's
// estimate by how much of the lap was seen.
func startEstimate(t *lapTracker, frac, cur, start, game float64) estimate {
	if v, ok := t.projectedUse(frac, cur, start); ok {
		if game > 0 {
			w := min(max(frac-t.startFrac, 0), 1)
			v = w*v + (1-w)*game
		}
		return estimate{v, "lap"}
	}
	if game > 0 {
		return estimate{game, "game"}
	}
	return estimate{}
}

// clockStill is how long the session clock may stand still before watching a
// teammate stops (it moves with every scoring update, several times a second).
const clockStill = 3 * time.Second

// watchSigma caps the spread of the use per lap (as a share of the average)
// while watching a teammate: the same 5 % the plan assumes for estimates.
const watchSigma = 0.05

// defaultVEFillRate is LMU's virtual energy refuel rate: 0.4 s per 1 %.
const defaultVEFillRate = 0.025

// refuelRates returns the service rates for fuel (liters/s) and virtual
// energy (share/s): the game's own when the REST API reported them, else
// the refuelRate setting for fuel (0 = ignore) and 0.4 s per 1 % for VE.
func (e *Engine) refuelRates() (fuel, ve float64) {
	fuel, ve = e.settings.RefuelRate, defaultVEFillRate
	if e.fillFuel > 0 {
		fuel = e.fillFuel
	}
	if e.fillVE > 0 {
		ve = e.fillVE
	}
	return fuel, ve
}

func (e *Engine) SetConnected(c bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !c {
		e.state = State{}
	}
	e.state.Connected = c
}

// State returns a copy of the latest state.
func (e *Engine) State() State {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

// Process feeds a new snapshot.
func (e *Engine) Process(s *lmu.Snapshot) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lastSnap = s

	// New session or track: forget lap history (slot IDs get reused).
	// A session restart shows up as the clock going backwards.
	if k := (sessionKey{s.Track, s.Session}); k != e.session || s.CurrentET < e.lastET-1 {
		e.session = k
		e.trackers = map[int32]*lapTracker{}
		e.hasVE = false
	}
	if s.CurrentET != e.lastET {
		e.clockMoved = time.Now()
	}
	e.lastET = s.CurrentET
	// Before the green flag of a race (grid, formation lap) the game's race
	// clock is meaningless: a countdown, or an invalid end time. Plan only
	// from green; also never without a race length.
	e.planBlocked = (s.IsRace() && s.GamePhase < 5) ||
		(s.EndET <= 0 && (s.MaxLaps <= 0 || s.MaxLaps >= 10000))

	st := State{
		Connected: true,
		Track:     s.Track,
		IsRace:    s.IsRace(),
		Timed:     s.EndET > 0 && (s.MaxLaps <= 0 || s.MaxLaps >= 10000), // timed races carry a huge MaxLaps
		TimeLeft:  s.EndET - s.CurrentET,
		GamePhase: s.GamePhase,
		Driving:   s.InRealtime || s.OptionsLocation == 3,
		Location:  s.OptionsLocation,
	}

	// Your team's car while a teammate drives it: the game has no player car
	// then, so it is found by the name the REST API gives, with its levels
	// from REST (VE) and scoring (fuel), both in coarse 1/255 steps.
	player, playerIdx := s.Player, int(s.PlayerIdx)
	var wear *lmu.Wearables
	if time.Since(e.wearAt) < 5*time.Second {
		wear = &e.wear
	}
	// Only while the session clock runs: in the menus, or after leaving the
	// server, the game keeps the last scoring data, frozen.
	if (playerIdx < 0 || player == nil) && time.Since(e.clockMoved) < clockStill {
		if i, p := teamCar(s, wear); p != nil {
			player, playerIdx, st.Watching = p, i, true
		}
	}
	st.Show = (st.Driving || st.Watching) && (e.inFront == nil || e.inFront(s.AppWindow))
	e.meIdx, e.watching = playerIdx, st.Watching

	var me, leader *lmu.Vehicle
	for i := range s.Vehicles {
		v := &s.Vehicles[i]
		t := e.trackers[v.ID]
		if t == nil {
			t = newLapTracker(e.settings.SampleLaps)
			e.trackers[v.ID] = t
		}
		var p *lmu.PlayerTelemetry
		if i == playerIdx {
			p = player
			me = v
		}
		t.update(v, s, p)
		if i == s.LeaderIdx {
			leader = v
		}
	}
	if me == nil || s.LapLength <= 0 {
		e.state = st
		return
	}

	st.Me = e.carInfo(me, s.LapLength)
	if leader != nil {
		st.Leader = e.carInfo(leader, s.LapLength)
	}

	if p := player; p != nil {
		st.LiftCoast = p.LiftCoast
		if !st.Watching { // no damage data for a car someone else drives
			st.Damage = &DamageInfo{
				Dents:         p.DentSeverity,
				Detached:      p.Detached,
				Overheating:   p.Overheating,
				LastImpactAgo: -1,
				LastImpactMag: p.LastImpactMag,
				Wheels:        p.Wheels,
			}
			if p.LastImpactET > 0 {
				st.Damage.LastImpactAgo = s.CurrentET - p.LastImpactET
			}
			st.Damage.setIntegrity(wear)
		}

		race := e.race(&st, me, leader, int(s.MaxLaps))
		t := e.trackers[me.ID]
		if p.VirtualEnergy > 0 {
			e.hasVE = true
		}
		fuelRate, veRate := e.refuelRates()
		var menuStop float64
		if wear != nil {
			menuStop = max(wear.MenuStopTime, 0)
		}
		if e.hasVE {
			// VE cars: virtual energy (a 0..1 fraction) is the limit and the
			// pit menu sets it; fuel follows through the fuel ratio.
			est := startEstimate(t, st.Me.LapFrac, p.VirtualEnergy, t.startVE, e.estVE)
			st.Energy = e.resource(race, &t.ve, p.VirtualEnergy, 1, int(me.TotalLaps), veRate, est, &t.holdClose)
			st.Energy.FuelRatio = fuelRatio(&t.fuel, &t.ve, e.settings.SigmaK)
			if st.Energy.FuelRatio == 0 {
				// Before the first clean lap: from the lap you are on, with the
				// same 5 % margin on fuel as the plan assumes.
				f, okF := t.projectedUse(st.Me.LapFrac, p.Fuel, t.startFuel)
				v, okV := t.projectedUse(st.Me.LapFrac, p.VirtualEnergy, t.startVE)
				if okF && okV {
					st.Energy.FuelRatio = ratioUp(f*(1+0.05*e.settings.SigmaK), v)
				}
			}
			st.Energy.PitMenuStop = menuStop
			st.Energy.LastLap, st.Energy.LastCounted = t.lastUse(func(l LapRecord) float64 { return l.VE })
		} else {
			est := startEstimate(t, st.Me.LapFrac, p.Fuel, t.startFuel, e.estFuel)
			st.Fuel = e.resource(race, &t.fuel, p.Fuel, p.FuelCapacity, int(me.TotalLaps), fuelRate, est, &t.holdClose)
			st.Fuel.PitMenuStop = menuStop
			st.Fuel.LastLap, st.Fuel.LastCounted = t.lastUse(func(l LapRecord) float64 { return l.Fuel })
		}
	}
	e.state = st
}

// teamCar finds your team's car by the vehicle name the REST API reports and
// makes up its levels: VE from REST, fuel from scoring's fuel fraction.
// It returns -1, nil when the car isn't there or REST data is missing.
func teamCar(s *lmu.Snapshot, w *lmu.Wearables) (int, *lmu.PlayerTelemetry) {
	if w == nil || w.TeamCar == "" {
		return -1, nil
	}
	i := findTeamCar(s.Vehicles, w.TeamCar, w.TeamDrivers)
	if i < 0 {
		return -1, nil
	}
	v := &s.Vehicles[i]
	p := &lmu.PlayerTelemetry{FuelCapacity: w.TeamFuelMax, Fuel: v.FuelFraction * w.TeamFuelMax}
	if w.TeamVE >= 0 {
		p.VirtualEnergy = w.TeamVE
	}
	return i, p
}

// findTeamCar finds your team's car among all cars. The car name alone is
// not enough: every car with a custom livery is called "<model> Custom Team
// <year> #397", so several cars can share it. The car is the one driven by
// one of the team's drivers, preferably also with the team's car name. With
// no team drivers known, only a name that just one car has counts. -1 when
// it is not clear which car it is: better no overlay than another team's.
func findTeamCar(vs []lmu.Vehicle, name string, drivers []string) int {
	team := func(v *lmu.Vehicle) bool {
		for _, d := range drivers {
			if strings.EqualFold(strings.TrimSpace(d), strings.TrimSpace(v.Driver)) {
				return true
			}
		}
		return false
	}
	byDriver, byName, named := -1, -1, 0
	for i := range vs {
		v := &vs[i]
		if v.Name == name {
			named++
			byName = i
			if team(v) {
				return i
			}
		}
		if byDriver < 0 && team(v) {
			byDriver = i
		}
	}
	switch {
	case byDriver >= 0:
		return byDriver
	case len(drivers) == 0 && named == 1:
		return byName
	}
	return -1
}

func (e *Engine) carInfo(v *lmu.Vehicle, lapLen float64) *CarInfo {
	t := e.trackers[v.ID]
	pace, sigma := t.paceOr(v)
	return &CarInfo{
		Driver:    v.Driver,
		Class:     v.Class,
		Place:     v.Place,
		Laps:      v.TotalLaps,
		LapFrac:   clamp01(v.LapDist / lapLen),
		Pace:      pace,
		PaceSigma: sigma,
		Samples:   len(t.pace.vals),
	}
}

func (e *Engine) race(st *State, me, leader *lmu.Vehicle, maxLaps int) strategy.Race {
	r := strategy.Race{
		Timed:         st.Timed,
		TimeLeft:      st.TimeLeft,
		Me:            strategy.Car{LapFrac: st.Me.LapFrac, Pace: st.Me.Pace, PaceSigma: st.Me.PaceSigma, Finished: me.FinishStatus == 1},
		MeIsLeader:    leader == nil || leader.ID == me.ID,
		LeaderPitLoss: e.settings.LeaderPitLoss,
	}
	if leader != nil && st.Leader != nil {
		r.Leader = strategy.Car{LapFrac: st.Leader.LapFrac, Pace: st.Leader.Pace, PaceSigma: st.Leader.PaceSigma, Finished: leader.FinishStatus == 1}
	}
	if !st.Timed {
		ref := me
		if leader != nil {
			ref = leader
		}
		r.LeaderLapsToGo = maxLaps - int(ref.TotalLaps)
	}
	return r
}

// resource runs the plan for one resource. refuelRate is the pit crew's rate
// in this resource's units per second (0 leaves out service time).
// Without measured laps it plans with est, assuming a 5 % spread.
func (e *Engine) resource(r strategy.Race, st *stats, cur, capacity float64, laps int, refuelRate float64, est estimate, hold *int) *ResourceInfo {
	mean, sigma, ok := st.meanSigma(0.03)
	info := &ResourceInfo{Current: cur, Capacity: capacity, PerLap: mean, Samples: len(st.vals), RefuelRate: refuelRate, Source: "laps"}
	if !ok {
		if est.perLap <= 0 {
			info.Source = ""
			return info
		}
		mean, sigma = est.perLap, est.perLap*0.05
		info.PerLap, info.Source = mean, est.source
	}
	if e.watching && sigma > mean*watchSigma {
		// The team car's levels come in 1/255 steps, every few seconds, so
		// each lap's measured use is off by up to about half a percent. The
		// average evens that out; the spread doesn't, so cap it.
		sigma = mean * watchSigma
	}
	if e.planBlocked {
		info.Waiting = true
		*hold = 0
		return info
	}
	info.Plan = strategy.Compute(r, strategy.Resource{
		Current: cur, Capacity: capacity, PerLap: mean, PerLapSigma: sigma,
	}, laps, e.settings.PlannedLap, strategy.Params{
		ReserveLaps: e.settings.ReserveLaps,
		MinLeft:     capacity * e.settings.MinLeftPct / 100,
		SigmaK:      e.settings.SigmaK,
		PitLoss:     e.settings.PitLoss,
		RefuelFixed: e.refuelFixed,
		RefuelRate:  refuelRate,
		HoldClose:   *hold,
	})
	*hold = info.Plan.WindowClose
	return info
}

// fuelRatio returns the pit-menu fuel ratio (liters per 100 % VE) that keeps
// fuel from running out before virtual energy: fuel use per lap (with the
// sigmaK safety margin) divided by average VE use per lap, rounded UP to the
// menu's 0.01 steps. The ratio is independent of when you stop, because fuel
// and VE are both needed for the same laps.
func fuelRatio(fuel, ve *stats, sigmaK float64) float64 {
	fm, fs, okF := fuel.meanSigma(0.03)
	vm, _, okV := ve.meanSigma(0.03)
	if !okF || !okV {
		return 0
	}
	return ratioUp(fm+sigmaK*fs, vm)
}

// ratioUp is liters of fuel per 100 % VE for this use per lap, rounded up
// to the pit menu's 0.01 steps (0 if VE use is unknown).
func ratioUp(fuelPerLap, vePerLap float64) float64 {
	if vePerLap <= 0 || fuelPerLap <= 0 {
		return 0
	}
	return math.Ceil(fuelPerLap/vePerLap/100*100-1e-9) / 100
}

func clamp01(v float64) float64 {
	return min(max(v, 0), 1)
}

// setIntegrity fills the 0..1 integrity values. wear is nil when the REST API
// has no recent answer; aero and suspension are then unknown (-1).
func (d *DamageInfo) setIntegrity(wear *lmu.Wearables) {
	dents := 0
	for _, v := range d.Dents {
		dents += int(v)
	}
	d.Body = 1 - float64(dents)/float64(2*len(d.Dents))

	d.Tyre = 1
	tyres := [4]float64{}
	for i, w := range d.Wheels {
		tyres[i] = clamp01(w.Wear)
		if w.Flat || w.Detached {
			tyres[i] = 0
		}
		d.Tyre = min(d.Tyre, tyres[i])
	}

	d.Aero, d.Susp = -1, -1
	for i := range d.Corners {
		d.Corners[i], d.SuspDamage[i] = -1, -1
	}
	if wear != nil {
		d.Aero = 1 - clamp01(wear.Aero)
		d.Susp = 1
		for i, s := range wear.Suspension {
			d.SuspDamage[i] = clamp01(s)
			d.Corners[i] = 1 - d.SuspDamage[i]
			d.Susp = min(d.Susp, d.Corners[i])
		}
	}
	// A flat or missing wheel makes that corner red even without suspension data.
	for i, w := range d.Wheels {
		if w.Flat || w.Detached {
			d.Corners[i] = 0
		}
	}

	// Overall is damage only: tread wear is normal, but a flat or lost wheel counts.
	d.Overall = d.Body
	if d.Aero >= 0 {
		d.Overall = min(d.Overall, d.Aero, d.Susp)
	}
	for _, w := range d.Wheels {
		if w.Flat || w.Detached {
			d.Overall = 0
		}
	}
}

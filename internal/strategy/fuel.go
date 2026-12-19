package strategy

import "math"

// Resource is something consumed per lap: fuel in liters, or virtual energy
// as a fraction of the maximum (0..1).
type Resource struct {
	Current     float64
	Capacity    float64 // tank size (fuel) or 1.0 (virtual energy)
	PerLap      float64 // average use per clean lap
	PerLapSigma float64 // spread of per-lap use
}

// Params are user settings for the calculation.
type Params struct {
	ReserveLaps float64 // extra laps of resource to arrive at the flag with
	// MinLeft is the least to have left at any time, in resource units: at
	// the box lap and at the flag (on top of ReserveLaps). Running dry in LMU
	// is a stop-and-go penalty.
	MinLeft     float64
	SigmaK      float64 // how many std devs to add to consumption and pace scenarios
	PitLoss     float64 // seconds lost driving through the pit lane (without service)
	RefuelRate  float64 // resource units per second while refueling (0 = ignore service time)
	RefuelFixed float64 // seconds every refuel takes on top (nozzle in and out)
	// HoldClose is the last lap of the window shown before (0 = none). The
	// window only moves to a later lap once what's left reaches past it by a
	// dead band, so a box lap right on the edge does not flicker. The band is
	// half the safety buffer the use per lap carries (SigmaK spread over the
	// laps to the stop), at least CloseMargin. It moves to an earlier lap at
	// once: a box lap is always reachable.
	HoldClose int
}

// CloseMargin is the smallest dead band (in laps) around the window's last lap.
const CloseMargin = 0.1

// Stop describes refueling at the end of a given lap.
type Stop struct {
	AtLap         int     `json:"atLap"`         // pit at the end of this lap (completed-lap count)
	LapsUntilStop float64 `json:"lapsUntilStop"` // distance from now to the stop
	AtStop        float64 `json:"atStop"`        // resource left when arriving at the stop
	Target        float64 `json:"target"`        // PIT MENU VALUE: level to leave the pits with (capped to the tank)
	TargetPct     float64 `json:"targetPct"`     // Target as a fraction of capacity (0..1)
	Add           float64 `json:"add"`           // what the crew actually puts in (Target - AtStop), for service time
	Capped        bool    `json:"capped"`        // the tank is too small to reach the flag from this stop
	Shortfall     float64 `json:"shortfall"`     // what doesn't fit: save this much or stop again
	Reachable     bool    `json:"reachable"`     // enough resource to get to this stop (not running dry)
	Low           bool    `json:"low"`           // gets there, but with less than MinLeft
	// StopTime is the expected time lost to this stop: the pit lane plus
	// refuelling Add (without repairs, tyres or a driver change).
	StopTime float64 `json:"stopTime"`

	// Risky is the pit-menu value for the expected finish, without the extra
	// lap the leader may give you. It differs from Target only when the plan's
	// Finish has ExtraLapRisk; Target then covers that extra lap.
	Risky       float64 `json:"risky"`
	RiskyCapped bool    `json:"riskyCapped"`
}

// Plan is the full fuel/energy recommendation.
type Plan struct {
	Finish       Finish  `json:"finish"`
	PerLapUsed   float64 `json:"perLapUsed"` // consumption used, including the safety margin
	NeedTotal    float64 `json:"needTotal"`  // resource needed from now to the flag (+ reserve)
	NoStopNeeded bool    `json:"noStopNeeded"`
	// TargetPerLap is the most you can use per lap from here and still make
	// the box lap (Planned), or the flag with the reserve when no stop is
	// needed. 0 when unknown.
	TargetPerLap float64 `json:"targetPerLap"`
	Now          Stop    `json:"now"`
	Planned      Stop    `json:"planned"`
	WindowOpen   int     `json:"windowOpen"`  // earliest lap a single stop reaches the flag
	WindowClose  int     `json:"windowClose"` // last lap you can reach on what you have
	TwoStops     bool    `json:"twoStops"`    // a single stop can't make it

	// Extend lists how much to save per lap to stretch the stint (ending at
	// WindowClose) by 1, 2 and 3 laps.
	Extend []Extension `json:"extend,omitempty"`
}

// Extension is the saving needed to pit Laps later than WindowClose.
type Extension struct {
	Laps         int     `json:"laps"`         // extra laps (1..3)
	AtLap        int     `json:"atLap"`        // the stop lap this gets you to
	SavePerLap   float64 `json:"savePerLap"`   // use this much less per lap, from now until the stop
	TargetPerLap float64 `json:"targetPerLap"` // i.e. use at most this per lap
	ReachesFlag  bool    `json:"reachesFlag"`  // this much saving gets you to the flag without a stop
}

// Compute builds the fuel/energy plan.
//
// completedLaps is my completed-lap count; plannedLap is the lap I intend to
// pit at the end of (0 = latest possible lap).
//
// Each Stop's Target is the pit-menu value (level at pit exit); it drops the
// later you stop, because less distance is left after the stop. The pit stop's
// time loss can remove a lap from the race distance, which is why Compute runs
// the finish model again with the stop included.
func Compute(r Race, res Resource, completedLaps, plannedLap int, p Params) Plan {
	perLap := res.PerLap + p.SigmaK*res.PerLapSigma
	plan := Plan{PerLapUsed: perLap}
	if perLap <= 0 || res.Capacity <= 0 {
		return plan
	}

	m := max(p.MinLeft, 0)
	usable := res.Current - m // what can be used before hitting the minimum

	// First pass: no stop.
	fin := LapsToGo(r, 0, p.SigmaK)
	need := (fin.Safe+p.ReserveLaps)*perLap + m
	if math.IsNaN(need) {
		return plan
	}
	if need <= res.Current {
		plan.Finish, plan.NeedTotal, plan.NoStopNeeded = fin, need, true
		plan.TargetPerLap = toFlag(usable, fin.Safe, p.ReserveLaps)
		return plan
	}

	// Second pass: include the time lost to the stop.
	pitTime := p.PitLoss
	if p.RefuelRate > 0 {
		pitTime += p.RefuelFixed + (need-res.Current)/p.RefuelRate
	}
	fin = LapsToGo(r, pitTime, p.SigmaK)
	need = (fin.Safe+p.ReserveLaps)*perLap + m
	plan.Finish, plan.NeedTotal = fin, need
	add := max(need-res.Current, 0)
	if add == 0 {
		plan.NoStopNeeded = true
		plan.TargetPerLap = toFlag(usable, fin.Safe, p.ReserveLaps)
		return plan
	}

	pos := float64(completedLaps) + r.Me.LapFrac // where I am, in laps
	reach := pos + usable/perLap
	plan.WindowClose = int(math.Floor(reach))
	band := max(CloseMargin, (reach-pos)*p.SigmaK*res.PerLapSigma/perLap/2)
	if h := p.HoldClose; h > 0 && plan.WindowClose > h && reach < float64(h+1)+band {
		plan.WindowClose = h
	}
	plan.WindowOpen = max(int(math.Ceil(pos+fin.Safe+p.ReserveLaps-(res.Capacity-m)/perLap)), completedLaps+1)
	plan.TwoStops = plan.WindowOpen > plan.WindowClose

	// LMU's pit menu sets the ABSOLUTE level you leave the pits with, so the
	// value to show is what the remaining distance after the stop needs.
	stopAt := func(lap int) Stop {
		s := Stop{AtLap: lap, LapsUntilStop: float64(lap) - pos}
		s.AtStop = res.Current - s.LapsUntilStop*perLap
		s.Reachable = s.AtStop >= 0
		s.Low = s.Reachable && s.AtStop < m
		s.Target = (fin.Safe-s.LapsUntilStop+p.ReserveLaps)*perLap + m
		if s.Target > res.Capacity {
			s.Capped, s.Shortfall, s.Target = true, s.Target-res.Capacity, res.Capacity
		}
		s.Risky = (fin.Expected-s.LapsUntilStop+p.ReserveLaps)*perLap + m
		if s.Risky > res.Capacity {
			s.RiskyCapped, s.Risky = true, res.Capacity
		}
		s.TargetPct = s.Target / res.Capacity
		s.Add = max(s.Target-max(s.AtStop, 0), 0)
		s.StopTime = p.PitLoss
		if p.RefuelRate > 0 && s.Add > 0 {
			s.StopTime += p.RefuelFixed + s.Add/p.RefuelRate
		}
		return s
	}
	plan.Now = stopAt(completedLaps + 1)
	if plannedLap <= completedLaps {
		plannedLap = max(plan.WindowClose, completedLaps+1)
	}
	plan.Planned = stopAt(plannedLap)
	if plan.Planned.LapsUntilStop > 0 {
		plan.TargetPerLap = usable / plan.Planned.LapsUntilStop
	}
	plan.Extend = extensions(usable, perLap, pos, plan.WindowClose, fin.Safe, p.ReserveLaps)
	return plan
}

// toFlag is the use per lap that gets current to the flag, arriving with the
// reserve (as the "no stop" saving does).
func toFlag(current, lapsToFlag, reserveLaps float64) float64 {
	if d := lapsToFlag + reserveLaps; d > 0 {
		return current / d
	}
	return 0
}

// extensions works out the saving per lap that makes what's left last to the
// end of lap windowClose+n instead of windowClose. The saving is spread over
// every lap from now until that stop, the extra laps included. When an
// extension would reach the flag, it is replaced by the saving needed to
// finish without stopping (arriving with the reserve), and the list ends.
func extensions(current, perLap, pos float64, windowClose int, lapsToFlag, reserveLaps float64) []Extension {
	var out []Extension
	for n := 1; n <= 3; n++ {
		lap := windowClose + n
		dist := float64(lap) - pos // laps from here to that stop
		e := Extension{Laps: n, AtLap: lap}
		if dist >= lapsToFlag {
			dist = lapsToFlag + reserveLaps
			e.ReachesFlag = true
		}
		if dist <= 0 {
			continue
		}
		e.TargetPerLap = current / dist
		e.SavePerLap = max(perLap-e.TargetPerLap, 0)
		out = append(out, e)
		if e.ReachesFlag {
			break
		}
	}
	return out
}

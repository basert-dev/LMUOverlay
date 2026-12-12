// Package strategy holds the race-finish and fuel/energy calculations. It is
// pure (no game access) so it can be unit tested.
package strategy

import "math"

// Car is one car's timing state for the finish model.
type Car struct {
	LapFrac   float64 // progress through the current lap, 0..1
	Pace      float64 // expected lap time in seconds
	PaceSigma float64 // lap time spread (std dev), seconds
	Finished  bool    // already took the chequered flag
}

// Race describes the situation the finish model needs.
type Race struct {
	Timed          bool
	TimeLeft       float64 // timed races: seconds until the clock reaches zero (may be <= 0)
	LeaderLapsToGo int     // lap races: laps the leader still has to complete, including the current one
	Leader         Car     // overall leader (all classes)
	Me             Car
	MeIsLeader     bool
	LeaderPitLoss  float64 // seconds the leader will still lose in the pits before the flag (0 if unknown)
}

// Finish is the result of the finish model.
type Finish struct {
	Expected     float64 `json:"expected"`     // laps (fractional, from my current position) I still drive at expected pace
	Safe         float64 `json:"safe"`         // worst case over the pace scenarios
	ExtraLapRisk bool    `json:"extraLapRisk"` // Safe includes at least one lap more than Expected
}

// LapsToGo estimates how far I still have to drive until I take the flag.
//
// Timed race rule: when the clock hits zero, the overall leader finishes the
// lap they are on and takes the flag; every other car finishes when it next
// crosses the line after that. So if the leader's flag crossing lands just
// after one of my crossings, I drive a whole extra lap.
//
// The model runs the line-crossing schedules for the leader and me under
// pace scenarios (each pace -k·sigma, 0, +k·sigma) and reports the expected
// and the worst (largest) result. myPitTime is the time I will still lose in
// the pits before the flag (0 if no stop is planned).
func LapsToGo(r Race, myPitTime, sigmaK float64) Finish {
	if r.Me.Finished {
		return Finish{}
	}
	if r.MeIsLeader {
		r.Leader = r.Me
	}
	exp := lapsToGo(r, r.Leader.Pace, r.Me.Pace, myPitTime)
	worst := exp
	for _, dl := range []float64{-1, 0, 1} {
		for _, dm := range []float64{-1, 0, 1} {
			pL := r.Leader.Pace + dl*sigmaK*r.Leader.PaceSigma
			pM := r.Me.Pace + dm*sigmaK*r.Me.PaceSigma
			if r.MeIsLeader {
				pL = pM
			}
			if d := lapsToGo(r, pL, pM, myPitTime); d > worst {
				worst = d
			}
		}
	}
	return Finish{Expected: exp, Safe: worst, ExtraLapRisk: worst-exp > 0.5}
}

// lapsToGo is the deterministic model for one pair of paces.
func lapsToGo(r Race, pL, pM, myPit float64) float64 {
	if pL <= 0 || pM <= 0 {
		return math.NaN()
	}
	myRest := 1 - r.Me.LapFrac // distance to my next line crossing

	if r.MeIsLeader {
		k := leaderLapsAfterNext(r, pM, (1-r.Me.LapFrac)*pM+myPit)
		return myRest + float64(k)
	}

	// When does the leader take the flag (seconds from now)?
	var tFlag float64
	if r.Leader.Finished {
		tFlag = 0
	} else {
		tL0 := (1-r.Leader.LapFrac)*pL + r.LeaderPitLoss
		tFlag = tL0 + float64(leaderLapsAfterNext(r, pL, tL0))*pL
	}

	// My crossings: tM0 + j*pM. I finish at the first one strictly after tFlag.
	tM0 := myRest*pM + myPit
	j := 0
	if tM0 <= tFlag {
		j = int(math.Floor((tFlag-tM0)/pM)) + 1
	}
	return myRest + float64(j)
}

// leaderLapsAfterNext returns how many full laps the leader drives after
// their next line crossing (at tL0) before taking the flag.
func leaderLapsAfterNext(r Race, pace, tL0 float64) int {
	if !r.Timed {
		return max(r.LeaderLapsToGo-1, 0)
	}
	if r.TimeLeft <= tL0 {
		return 0 // clock runs out before the next crossing: that crossing is the flag
	}
	return int(math.Ceil((r.TimeLeft - tL0) / pace))
}

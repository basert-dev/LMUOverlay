package lmu

import "time"

// Snapshot is a plain-Go view of one shared memory frame, containing only what
// the app uses. Add fields here as overlays need them.
type Snapshot struct {
	At          time.Time `json:"-"`
	GameVersion int32     `json:"gameVersion"`

	Track       string  `json:"track"`
	Session     int32   `json:"session"` // 10-13 = race
	CurrentET   float64 `json:"currentET"`
	EndET       float64 `json:"endET"`
	MaxLaps     int32   `json:"maxLaps"`
	LapLength   float64 `json:"lapLength"`
	GamePhase   uint8   `json:"gamePhase"` // 5 green, 6 FCY/SC, 8 over, 9 paused
	YellowState int8    `json:"yellowState"`
	InRealtime  bool    `json:"inRealtime"`
	// OptionsLocation: 0 main UI, 1 track loading, 2 monitor, 3 on track.
	OptionsLocation uint8   `json:"optionsLocation"`
	AppWindow       uintptr `json:"-"` // the game's main window (HWND)

	Vehicles  []Vehicle `json:"vehicles"`
	PlayerIdx int       `json:"playerIdx"` // index into Vehicles, -1 if none
	LeaderIdx int       `json:"leaderIdx"` // overall leader (Place==1), -1 if none

	Player *PlayerTelemetry `json:"player,omitempty"`
}

// IsRace reports whether the current session is a race.
func (s *Snapshot) IsRace() bool { return s.Session >= 10 && s.Session <= 13 }

// Vehicle is per-car scoring data.
type Vehicle struct {
	ID           int32   `json:"id"`
	Driver       string  `json:"driver"`
	Name         string  `json:"name"`
	Class        string  `json:"class"`
	Place        uint8   `json:"place"`
	TotalLaps    int16   `json:"totalLaps"`
	LapDist      float64 `json:"lapDist"`
	FinishStatus int8    `json:"finishStatus"`
	InPits       bool    `json:"inPits"`
	PitState     uint8   `json:"pitState"`
	NumPitstops  int16   `json:"numPitstops"`
	LastLapTime  float64 `json:"lastLapTime"`
	BestLapTime  float64 `json:"bestLapTime"`
	TimeIntoLap  float64 `json:"timeIntoLap"`
	EstLapTime   float64 `json:"estLapTime"`
	CountLapFlag uint8   `json:"countLapFlag"`
	UnderYellow  bool    `json:"underYellow"`
	IsPlayer     bool    `json:"isPlayer"`
	FuelFraction float64 `json:"fuelFraction"` // 0..1, available for all cars
}

// PlayerTelemetry is the player's car telemetry.
type PlayerTelemetry struct {
	Fuel          float64 `json:"fuel"`          // liters
	FuelCapacity  float64 `json:"fuelCapacity"`  // liters
	VirtualEnergy float64 `json:"virtualEnergy"` // raw value from mVirtualEnergy (unit to be verified, see lmudump)
	Battery       float64 `json:"battery"`       // 0..1
	LapNumber     int32   `json:"lapNumber"`
	ElapsedTime   float64 `json:"elapsedTime"`
	VehicleClass  uint8   `json:"vehicleClass"`
	VehicleModel  string  `json:"vehicleModel"`
	// LiftCoast is the game's lift-and-coast progress, 0..1: it climbs for
	// 1 to 1.5 s, then drops to 0. Nil when there
	// is none: a teammate's car, or a recording made before it was read.
	LiftCoast *float64 `json:"liftCoast,omitempty"`

	DentSeverity  [8]uint8 `json:"dentSeverity"`
	Detached      bool     `json:"detached"`
	Overheating   bool     `json:"overheating"`
	LastImpactET  float64  `json:"lastImpactET"`
	LastImpactMag float64  `json:"lastImpactMag"`
	Wheels        [4]Wheel `json:"wheels"`
}

// Wheel is per-wheel state (FL, FR, RL, RR).
type Wheel struct {
	Flat     bool    `json:"flat"`
	Detached bool    `json:"detached"`
	Wear     float64 `json:"wear"` // tread left: 1.0 on fresh tyres (despite the header calling it wear)
}

// NewSnapshot builds a Snapshot from a copied shared memory frame.
func NewSnapshot(o *ObjectOut, at time.Time) *Snapshot {
	si := &o.Scoring.ScoringInfo
	s := &Snapshot{
		At:              at,
		GameVersion:     o.Generic.GameVersion,
		Track:           CString(si.TrackName[:]),
		Session:         si.Session,
		CurrentET:       si.CurrentET.V(),
		EndET:           si.EndET.V(),
		MaxLaps:         si.MaxLaps,
		LapLength:       si.LapDist.V(),
		GamePhase:       si.GamePhase,
		YellowState:     si.YellowFlagState,
		InRealtime:      si.InRealtime,
		OptionsLocation: o.Generic.AppInfo.OptionsLocation,
		AppWindow:       uintptr(o.Generic.AppInfo.AppWindow[0]) | uintptr(o.Generic.AppInfo.AppWindow[1])<<32,
		PlayerIdx:       -1,
		LeaderIdx:       -1,
	}

	n := clamp(int(si.NumVehicles), 0, MaxVehicles)
	s.Vehicles = make([]Vehicle, n)
	var playerID int32 = -1
	for i := 0; i < n; i++ {
		v := &o.Scoring.VehScoringInfo[i]
		s.Vehicles[i] = Vehicle{
			ID:           v.ID,
			Driver:       CString(v.DriverName[:]),
			Name:         CString(v.VehicleName[:]),
			Class:        CString(v.VehicleClass[:]),
			Place:        v.Place,
			TotalLaps:    v.TotalLaps,
			LapDist:      v.LapDist.V(),
			FinishStatus: v.FinishStatus,
			InPits:       v.InPits,
			PitState:     v.PitState,
			NumPitstops:  v.NumPitstops,
			LastLapTime:  v.LastLapTime.V(),
			BestLapTime:  v.BestLapTime.V(),
			TimeIntoLap:  v.TimeIntoLap.V(),
			EstLapTime:   v.EstimatedLapTime.V(),
			CountLapFlag: v.CountLapFlag,
			UnderYellow:  v.UnderYellow,
			IsPlayer:     v.IsPlayer,
			FuelFraction: float64(v.FuelFraction) / 255,
		}
		if v.IsPlayer {
			s.PlayerIdx = i
			playerID = v.ID
		}
		if v.Place == 1 {
			s.LeaderIdx = i
		}
	}

	t := &o.Telemetry
	if t.PlayerHasVehicle {
		idx := int(t.PlayerVehicleIdx)
		// Prefer matching by slot ID; fall back to the provided index.
		for i := 0; i < clamp(int(t.ActiveVehicles), 0, MaxVehicles); i++ {
			if t.TelemInfo[i].ID == playerID {
				idx = i
				break
			}
		}
		if idx < MaxVehicles {
			s.Player = newPlayerTelemetry(&t.TelemInfo[idx])
		}
	}
	return s
}

// liftCoastFull is the highest mLiftAndCoastProgress seen in the game (the
// SDK header doesn't give a range).
const liftCoastFull = 254

func liftCoast(raw uint8) float64 { return min(float64(raw)/liftCoastFull, 1) }

func newPlayerTelemetry(ti *TelemInfoV01) *PlayerTelemetry {
	p := &PlayerTelemetry{
		Fuel:          ti.Fuel.V(),
		FuelCapacity:  ti.FuelCapacity.V(),
		VirtualEnergy: float64(ti.VirtualEnergy),
		Battery:       ti.BatteryChargeFraction.V(),
		LapNumber:     ti.LapNumber,
		ElapsedTime:   ti.ElapsedTime.V(),
		VehicleClass:  uint8(ti.VehicleClass),
		VehicleModel:  CString(ti.VehicleModel[:]),
		DentSeverity:  ti.DentSeverity,
		Detached:      ti.Detached,
		Overheating:   ti.Overheating,
		LastImpactET:  ti.LastImpactET.V(),
		LastImpactMag: ti.LastImpactMagnitude.V(),
	}
	for i := range p.Wheels {
		w := &ti.Wheel[i]
		p.Wheels[i] = Wheel{Flat: w.Flat, Detached: w.Detached, Wear: w.Wear.V()}
	}
	lc := liftCoast(ti.LiftAndCoastProgress)
	p.LiftCoast = &lc
	return p
}

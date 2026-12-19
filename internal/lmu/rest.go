package lmu

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// RESTBase is LMU's built-in local web API (the one the game's own UI uses).
const RESTBase = "http://localhost:6397"

// Wearables is what /rest/garage/UIScreen/RepairAndRefuel says about the
// car: damage and wear, plus the pit crew's refuel rates. Damage values are
// 0 (none) .. 1 (destroyed). Corner order: FL, FR, RL, RR.
type Wearables struct {
	Aero       float64    `json:"aero"`
	Suspension [4]float64 `json:"suspension"`
	Tires      [4]float64 `json:"tires"` // tread left, 1 = new

	FuelFillRate float64 `json:"fuelFillRate,omitempty"` // liters per second
	VEFillRate   float64 `json:"veFillRate,omitempty"`   // virtual energy (0..1) per second; 0.025 = 0.4 s per 1 %
	RefuelFixed  float64 `json:"refuelFixed,omitempty"`  // seconds every refuel adds on top: fuel nozzle in + out
	// MenuStopTime is the game's own service-time estimate for what is set
	// in the pit menu right now (without the pit lane).
	MenuStopTime float64 `json:"menuStopTime,omitempty"`

	// The game's own estimate of use per lap, worked out from the pit
	// menu's "23% 6 laps" entries; 0 when the menu doesn't say.
	EstVEPerLap   float64 `json:"estVEPerLap,omitempty"`   // virtual energy (0..1)
	EstFuelPerLap float64 `json:"estFuelPerLap,omitempty"` // liters

	// Your team's car, also while a teammate drives it (then the shared
	// memory has no player car and no telemetry).
	TeamCar     string   `json:"teamCar,omitempty"`     // vehicle name, as in scoring
	TeamDrivers []string `json:"teamDrivers,omitempty"` // the team's drivers
	// TeamVE is the car's virtual energy (0..1), -1 when unknown. For a car
	// someone else drives, the game updates it in 1/255 steps.
	TeamVE      float64 `json:"teamVE"`
	TeamFuelMax float64 `json:"teamFuelMax,omitempty"` // tank size, liters
}

type repairAndRefuel struct {
	Wearables struct {
		Body struct {
			Aero float64 `json:"aero"`
		} `json:"body"`
		Suspension []float64 `json:"suspension"`
		Tires      []float64 `json:"tires"`
	} `json:"wearables"`
	PitStopTimes struct {
		Times struct {
			FuelFillRate          float64 `json:"FuelFillRate"`
			VirtualEnergyFillRate float64 `json:"virtualEnergyFillRate"`
			FuelInsert            float64 `json:"FuelInsert"`
			FuelRemove            float64 `json:"FuelRemove"`
		} `json:"times"`
	} `json:"pitStopTimes"`
	PitMenu struct {
		PitMenu []struct {
			Name     string `json:"name"`
			Settings []struct {
				Text string `json:"text"`
			} `json:"settings"`
		} `json:"pitMenu"`
	} `json:"pitMenu"`
	PitStopLength struct {
		TimeInSeconds float64 `json:"timeInSeconds"`
	} `json:"pitStopLength"`
	TeamInfo struct {
		DriverNames []string `json:"driverNames"`
		VehicleName string   `json:"vehicleName"`
	} `json:"teamInfo"`
	FuelInfo struct {
		CurrentVirtualEnergy float64 `json:"currentVirtualEnergy"`
		MaxVirtualEnergy     float64 `json:"maxVirtualEnergy"`
		MaxFuel              float64 `json:"maxFuel"`
	} `json:"fuelInfo"`
}

// PollWearables fetches the damage state every interval and calls onWear with
// it. While the game isn't answering it keeps retrying quietly.
func PollWearables(ctx context.Context, interval time.Duration, onWear func(Wearables)) {
	client := &http.Client{Timeout: 2 * time.Second}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if w, ok := fetchWearables(ctx, client); ok {
			onWear(w)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func fetchWearables(ctx context.Context, c *http.Client) (Wearables, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, RESTBase+"/rest/garage/UIScreen/RepairAndRefuel", nil)
	if err != nil {
		return Wearables{}, false
	}
	resp, err := c.Do(req)
	if err != nil {
		return Wearables{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Wearables{}, false
	}
	var r repairAndRefuel
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return Wearables{}, false
	}
	return parseWearables(r)
}

func parseWearables(r repairAndRefuel) (Wearables, bool) {
	w := Wearables{
		Aero:         r.Wearables.Body.Aero,
		FuelFillRate: r.PitStopTimes.Times.FuelFillRate,
		VEFillRate:   r.PitStopTimes.Times.VirtualEnergyFillRate,
		RefuelFixed:  r.PitStopTimes.Times.FuelInsert + r.PitStopTimes.Times.FuelRemove,
		MenuStopTime: r.PitStopLength.TimeInSeconds,
		TeamCar:      r.TeamInfo.VehicleName,
		TeamDrivers:  r.TeamInfo.DriverNames,
		TeamVE:       -1,
		TeamFuelMax:  r.FuelInfo.MaxFuel,
	}
	if f := r.FuelInfo; f.MaxVirtualEnergy > 0 {
		w.TeamVE = f.CurrentVirtualEnergy / f.MaxVirtualEnergy
	}
	if len(r.Wearables.Suspension) < 4 {
		return w, false
	}
	for _, m := range r.PitMenu.PitMenu {
		texts := make([]string, len(m.Settings))
		for i, st := range m.Settings {
			texts[i] = st.Text
		}
		switch {
		case m.Name == "VIRTUAL ENERGY:":
			w.EstVEPerLap = perLapFromMenu(texts) / 100 // menu is in %
		case strings.Contains(m.Name, "FUEL") && !strings.Contains(m.Name, "RATIO"):
			w.EstFuelPerLap = perLapFromMenu(texts)
		}
	}
	copy(w.Suspension[:], r.Wearables.Suspension)
	copy(w.Tires[:], r.Wearables.Tires)
	return w, true
}

// menuLaps matches pit menu entries like "23% 6 laps" or "45.0L 12 laps".
var menuLaps = regexp.MustCompile(`^\s*([0-9]+(?:\.[0-9]+)?)\s*(?:%|L)\D*?([0-9]+)\s*laps?\b`)

// perLapFromMenu works out the use per lap the game assumes from its pit
// menu entries: each amount lasts that many whole laps, so "22% 5 laps" and
// "23% 6 laps" put the use per lap between 22/6 and 23/6. It returns the
// middle of the range all entries allow (in the menu's unit), or 0.
func perLapFromMenu(texts []string) float64 {
	lo, hi := 0.0, math.Inf(1)
	for _, t := range texts {
		m := menuLaps.FindStringSubmatch(t)
		if m == nil {
			continue
		}
		amount, err1 := strconv.ParseFloat(m[1], 64)
		laps, err2 := strconv.Atoi(m[2])
		if err1 != nil || err2 != nil || amount <= 0 {
			continue
		}
		// laps <= amount/x < laps+1
		lo = max(lo, amount/float64(laps+1))
		if laps > 0 {
			hi = min(hi, amount/float64(laps))
		}
	}
	switch {
	case math.IsInf(hi, 1):
		return 0
	case lo > hi: // entries don't fit the rule exactly: trust the largest amount
		return hi
	}
	return (lo + hi) / 2
}

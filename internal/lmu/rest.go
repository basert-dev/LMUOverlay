package lmu

import (
	"context"
	"encoding/json"
	"net/http"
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
	FixAllDamage float64 `json:"fixAllDamage,omitempty"` // seconds to repair all damage (not concurrent with refuelling)
	RefuelFixed  float64 `json:"refuelFixed,omitempty"`  // seconds every refuel adds on top: fuel nozzle in + out
	// MenuStopTime is the game's own service-time estimate for what is set
	// in the pit menu right now (without the pit lane).
	MenuStopTime float64 `json:"menuStopTime,omitempty"`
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
			FixAllDamage          float64 `json:"FixAllDamage"`
			FuelInsert            float64 `json:"FuelInsert"`
			FuelRemove            float64 `json:"FuelRemove"`
		} `json:"times"`
	} `json:"pitStopTimes"`
	PitStopLength struct {
		TimeInSeconds float64 `json:"timeInSeconds"`
	} `json:"pitStopLength"`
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
		FixAllDamage: r.PitStopTimes.Times.FixAllDamage,
		RefuelFixed:  r.PitStopTimes.Times.FuelInsert + r.PitStopTimes.Times.FuelRemove,
		MenuStopTime: r.PitStopLength.TimeInSeconds,
	}
	if len(r.Wearables.Suspension) < 4 {
		return w, false
	}
	copy(w.Suspension[:], r.Wearables.Suspension)
	copy(w.Tires[:], r.Wearables.Tires)
	return w, true
}

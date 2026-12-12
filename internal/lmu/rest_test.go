package lmu

import (
	"encoding/json"
	"math"
	"testing"
)

// Shape as returned by a live LMU (GT3) session.
const sampleRepair = `{"fuelInfo":{"currentFuel":82.9},"wearables":{"body":{"aero":0.25,"detachableParts":[true,false]},
"brakes":[0.036,0.036,0.032,0.032],"suspension":[0.0,0.1,0.0,0.3],"tires":[0.99,0.98,0.97,0.96]},
"pitStopLength":{"timeInSeconds":2.303560256958008},
"pitStopTimes":{"times":{"FixAeroDamage":30.0,"FixAllDamage":30.0,"FixRandomDelay":5.0,"FixTimeConcurrent":0.0,
"FuelFillRate":3.4000000953674316,"FuelInsert":1.0,"FuelRemove":1.0,"virtualEnergyFillRate":0.02500000037252903}}}`

func TestParseWearables(t *testing.T) {
	var r repairAndRefuel
	if err := json.Unmarshal([]byte(sampleRepair), &r); err != nil {
		t.Fatal(err)
	}
	w, ok := parseWearables(r)
	if !ok || w.Aero != 0.25 || w.Suspension != [4]float64{0, 0.1, 0, 0.3} || w.Tires[3] != 0.96 {
		t.Errorf("got %+v ok=%v", w, ok)
	}
	if math.Abs(w.FuelFillRate-3.4) > 1e-6 || math.Abs(w.VEFillRate-0.025) > 1e-9 {
		t.Errorf("fill rates = %v L/s, %v VE/s; want 3.4, 0.025", w.FuelFillRate, w.VEFillRate)
	}
	if w.FixAllDamage != 30 || w.RefuelFixed != 2 || math.Abs(w.MenuStopTime-2.3036) > 1e-3 {
		t.Errorf("repair %v s, menu stop %v s; want 30, 2.30", w.FixAllDamage, w.MenuStopTime)
	}
	if _, ok := parseWearables(repairAndRefuel{}); ok {
		t.Error("empty response should not parse")
	}
}

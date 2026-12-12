package lmu

import (
	"encoding/json"
	"testing"
)

// Shape as returned by a live LMU (GT3) session.
const sampleRepair = `{"fuelInfo":{"currentFuel":82.9},"wearables":{"body":{"aero":0.25,"detachableParts":[true,false]},
"brakes":[0.036,0.036,0.032,0.032],"suspension":[0.0,0.1,0.0,0.3],"tires":[0.99,0.98,0.97,0.96]}}`

func TestParseWearables(t *testing.T) {
	var r repairAndRefuel
	if err := json.Unmarshal([]byte(sampleRepair), &r); err != nil {
		t.Fatal(err)
	}
	w, ok := parseWearables(r)
	if !ok || w.Aero != 0.25 || w.Suspension != [4]float64{0, 0.1, 0, 0.3} || w.Tires[3] != 0.96 {
		t.Errorf("got %+v ok=%v", w, ok)
	}
	if _, ok := parseWearables(repairAndRefuel{}); ok {
		t.Error("empty response should not parse")
	}
}

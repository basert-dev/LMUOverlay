package lmu

import (
	"encoding/json"
	"math"
	"strconv"
	"testing"
)

// Shape as returned by a live LMU (GT3) session.
const sampleRepair = `{"fuelInfo":{"currentBattery":0.0,"currentFuel":60.0,"currentVirtualEnergy":112450984.0,"maxBattery":0.0,"maxFuel":120.0,"maxVirtualEnergy":775000000.0},
"teamInfo":{"driverNames":["Driver A","Driver B"],"teamName":"Team","vehicleName":"296GT3 Custom Team 2024 #397"},
"pitMenu":{"pitMenu":[{"name":"DAMAGE:","currentSetting":2,"default":0,"settings":[{"text":"Do Not Repair"},{"text":"Repair Body"},{"text":"Repair All"}]}]},"wearables":{"body":{"aero":0.25,"detachableParts":[true,false]},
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
	if w.RefuelFixed != 2 || math.Abs(w.MenuStopTime-2.3036) > 1e-3 {
		t.Errorf("refuel fixed %v s, menu stop %v s; want 2, 2.30", w.RefuelFixed, w.MenuStopTime)
	}
	if w.TeamCar != "296GT3 Custom Team 2024 #397" || len(w.TeamDrivers) != 2 || math.Abs(w.TeamVE-0.1451) > 1e-4 || w.TeamFuelMax != 120 {
		t.Errorf("team car %q drivers %v VE %v tank %v", w.TeamCar, w.TeamDrivers, w.TeamVE, w.TeamFuelMax)
	}
	if len(w.RepairChoices) != 3 || w.RepairSet != "Repair All" {
		t.Errorf("repair choices %v set %q", w.RepairChoices, w.RepairSet)
	}
	if w, _ := parseWearables(repairAndRefuel{}); w.TeamVE != -1 {
		t.Errorf("no fuelInfo: team VE %v, want -1", w.TeamVE)
	}
	if _, ok := parseWearables(repairAndRefuel{}); ok {
		t.Error("empty response should not parse")
	}
}

func TestPerLapFromMenu(t *testing.T) {
	var texts []string
	// The game's VE menu for a car using 3.76 % per lap: whole laps per amount.
	for p := 0; p <= 100; p++ {
		texts = append(texts, strconv.Itoa(p)+"% "+strconv.Itoa(int(float64(p)/3.76))+" laps")
	}
	if got := perLapFromMenu(texts); math.Abs(got-3.76) > 0.05 {
		t.Errorf("per lap = %v, want ~3.76", got)
	}
	if got := perLapFromMenu([]string{"N/A"}); got != 0 {
		t.Errorf("no estimate: %v", got)
	}
	if got := perLapFromMenu([]string{"45.0L 12 laps", "46.0L 12 laps", "47.0L 13 laps"}); got < 46.0/13 || got > 46.0/12 {
		t.Errorf("fuel liters: %v", got)
	}
}

// From a live LMU session (GT3): the VE menu lists 100 entries.
func TestParseWearables_MenuEstimate(t *testing.T) {
	var r repairAndRefuel
	js := `{"wearables":{"suspension":[0,0,0,0]},"pitMenu":{"pitMenu":[
{"name":"VIRTUAL ENERGY:","settings":[{"text":"22% 5 laps"},{"text":"23% 6 laps"},{"text":"99% 25 laps"},{"text":"100% 26 laps"}]},
{"name":"FUEL RATIO:","settings":[{"text":"0.01"}]}]}}`
	if err := json.Unmarshal([]byte(js), &r); err != nil {
		t.Fatal(err)
	}
	w, _ := parseWearables(r)
	if w.EstVEPerLap < 0.0370 || w.EstVEPerLap > 0.0384 || w.EstFuelPerLap != 0 {
		t.Errorf("estimates: ve %v fuel %v", w.EstVEPerLap, w.EstFuelPerLap)
	}
}

package lmu

import (
	"testing"
	"unsafe"
)

// Expected sizes come from the pack(4) layout of InternalsPlugin.hpp. The
// per-struct sizes are the same as the long-standing rFactor 2 sizes, because
// LMU carved its new fields out of the old mExpansion arrays.
func TestStructSizes(t *testing.T) {
	cases := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"TelemWheelV01", unsafe.Sizeof(TelemWheelV01{}), 260},
		{"TelemInfoV01", unsafe.Sizeof(TelemInfoV01{}), 1888},
		{"VehicleScoringInfoV01", unsafe.Sizeof(VehicleScoringInfoV01{}), 584},
		{"ScoringInfoV01", unsafe.Sizeof(ScoringInfoV01{}), 548},
		{"ApplicationStateV01", unsafe.Sizeof(ApplicationStateV01{}), 260},
		{"Generic", unsafe.Sizeof(Generic{}), 16*4 + 4 + 4 + 260},
		{"Paths", unsafe.Sizeof(Paths{}), 5 * 260},
		{"ScoringData", unsafe.Sizeof(ScoringData{}), 552 + 8 + 104*584 + 65536},
		{"TelemetryData", unsafe.Sizeof(TelemetryData{}), 4 + 104*1888},
		{"ObjectOut", unsafe.Sizeof(ObjectOut{}), 324824},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("sizeof(%s) = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestOffsets(t *testing.T) {
	var o ObjectOut
	var w TelemInfoV01
	var v VehicleScoringInfoV01
	cases := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		// SharedMemoryInterface.hpp wrapper structs (default packing).
		{"ObjectOut.Paths", unsafe.Offsetof(o.Paths), 332},
		{"ObjectOut.Scoring", unsafe.Offsetof(o.Scoring), 1632},
		{"ScoringData.ScoringStreamSize", unsafe.Offsetof(o.Scoring.ScoringStreamSize), 552},
		{"ScoringData.VehScoringInfo", unsafe.Offsetof(o.Scoring.VehScoringInfo), 560},
		{"ObjectOut.Telemetry", unsafe.Offsetof(o.Telemetry), 1632 + 126832},
		{"TelemetryData.TelemInfo", unsafe.Offsetof(o.Telemetry.TelemInfo), 4},
		// Spot checks inside pack(4) structs.
		{"TelemInfoV01.DeltaTime", unsafe.Offsetof(w.DeltaTime), 4},
		{"TelemInfoV01.Fuel", unsafe.Offsetof(w.Fuel), 524},
		{"TelemInfoV01.Wheel", unsafe.Offsetof(w.Wheel), 1888 - 4*260},
		{"VehicleScoringInfoV01.LapDist", unsafe.Offsetof(v.LapDist), 104},
		{"VehicleScoringInfoV01.SteamID", unsafe.Offsetof(v.SteamID), 584 - 4 - 1 - 1 - 2 - 32 - 8},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("offsetof(%s) = %d, want %d", c.name, c.got, c.want)
		}
	}
}

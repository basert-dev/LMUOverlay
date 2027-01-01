package lmu

import "testing"

func TestPlayerTelemetry_LiftCoast(t *testing.T) {
	for raw, want := range map[uint8]float64{0: 0, 127: 0.5, 254: 1, 255: 1} {
		p := newPlayerTelemetry(&TelemInfoV01{LiftAndCoastProgress: raw})
		if p.LiftCoast == nil || *p.LiftCoast != want {
			t.Errorf("raw %d: got %v, want %v", raw, p.LiftCoast, want)
		}
	}
}

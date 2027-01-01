// lmudump prints key values from LMU's shared memory once per second. Use it
// to check that the struct layout matches the running game: values should be
// plausible (track name readable, lap distance within track length, fuel in
// liters) and change as you drive.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"lmuoverlay/internal/lmu"
)

func main() {
	asJSON := flag.Bool("json", false, "print the full snapshot as JSON")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var last time.Time
	fmt.Println("waiting for Le Mans Ultimate (Settings > Gameplay > Enable Plugins must be ON)...")
	lmu.Run(ctx, func(s *lmu.Snapshot) {
		if time.Since(last) < time.Second {
			return
		}
		last = time.Now()
		if *asJSON {
			b, _ := json.MarshalIndent(s, "", "  ")
			fmt.Println(string(b))
			return
		}
		print(s)
	}, func(connected bool) {
		fmt.Println("connected:", connected)
	})
}

func print(s *lmu.Snapshot) {
	fmt.Printf("\n[%s] v%d track=%q session=%d phase=%d ET=%.1f/%.1f maxLaps=%d lapLen=%.0fm cars=%d\n",
		s.At.Format("15:04:05"), s.GameVersion, s.Track, s.Session, s.GamePhase,
		s.CurrentET, s.EndET, s.MaxLaps, s.LapLength, len(s.Vehicles))
	if s.LeaderIdx >= 0 {
		l := s.Vehicles[s.LeaderIdx]
		fmt.Printf("  leader: %-20s %-10s laps=%d dist=%.0f last=%.3f est=%.3f\n",
			l.Driver, l.Class, l.TotalLaps, l.LapDist, l.LastLapTime, l.EstLapTime)
	}
	if s.PlayerIdx >= 0 {
		v := s.Vehicles[s.PlayerIdx]
		fmt.Printf("  me:     %-20s %-10s P%d laps=%d dist=%.0f last=%.3f pits=%v fuelFrac=%.2f\n",
			v.Driver, v.Class, v.Place, v.TotalLaps, v.LapDist, v.LastLapTime, v.InPits, v.FuelFraction)
	}
	if p := s.Player; p != nil {
		fmt.Printf("  telem:  fuel=%.2f/%.1fL virtualEnergy=%.4f battery=%.2f class=%d model=%q dents=%v\n",
			p.Fuel, p.FuelCapacity, p.VirtualEnergy, p.Battery, p.VehicleClass, p.VehicleModel, p.DentSeverity)
		if p.LiftCoast != nil {
			fmt.Printf("  lift and coast: %.2f\n", *p.LiftCoast)
		}
	}
}

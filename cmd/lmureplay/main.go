// lmureplay runs a saved recording (tray menu > Save recording, or
// /api/recording) through the engine and prints what the overlays would have
// shown.
//
//	lmureplay rec.jsonl.gz            state at the end of the recording
//	lmureplay -at 1834 rec.jsonl.gz   state at session time 1834 s
//	lmureplay -debug rec.jsonl.gz     lap samples and raw data instead of the state
//	lmureplay -laps rec.jsonl.gz      one line per lap of your car
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"lmuoverlay/internal/engine"
	"lmuoverlay/internal/lmu"
	"lmuoverlay/internal/record"
)

func main() {
	at := flag.Float64("at", -1, "stop at this session time (seconds); default: the end")
	debug := flag.Bool("debug", false, "print the engine's debug data instead of the state")
	laps := flag.Bool("laps", false, "print one line per lap of your car")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: lmureplay [-at seconds] [-debug | -laps] recording.jsonl.gz")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}

	f, err := os.Open(flag.Arg(0))
	if err != nil {
		fail(err)
	}
	defer f.Close()
	h, frames, err := record.Read(f)
	if err != nil {
		fail(err)
	}
	fmt.Fprintf(os.Stderr, "recording saved %s, %d frames\n", h.SavedAt.Format("2006-01-02 15:04:05"), len(frames))

	eng := record.Replay(h, frames, func(_ *engine.Engine, s *lmu.Snapshot) bool {
		return *at < 0 || s.CurrentET < *at
	})

	switch {
	case *laps:
		printLaps(eng.Debug())
	case *debug:
		printJSON(eng.Debug())
	default:
		printJSON(eng.State())
	}
}

func printLaps(d engine.Debug) {
	if d.Me == nil {
		fail(fmt.Errorf("no player car in the recording"))
	}
	fmt.Printf("%5s %9s %9s %8s %8s  %s\n", "lap", "at (s)", "time", "fuel", "VE %", "")
	for _, l := range d.Me.Laps {
		note := "counted"
		if !l.Counted {
			note = "skipped: " + l.Skipped
		}
		fmt.Printf("%5d %9.1f %9.3f %8.2f %8.2f  %s\n", l.Lap, l.AtET, l.Time, l.Fuel, l.VE*100, note)
	}
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "lmureplay:", err)
	os.Exit(1)
}

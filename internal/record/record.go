// Package record keeps a rolling recording of the game data the engine saw,
// so a race moment can be saved and replayed through the engine later
// (cmd/lmureplay, or a test).
//
// Recording every frame (~50 Hz with a full field) would be large, so a frame
// is kept once per second plus every frame where something the lap trackers
// react to changes: a lap count, pits, yellow, the game phase, the session,
// or a refuel. Replaying those frames gives the same lap samples as live.
package record

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"lmuoverlay/internal/engine"
	"lmuoverlay/internal/lmu"
)

// Frame is one line of a recording: a snapshot or a REST damage update.
type Frame struct {
	At         time.Time      `json:"at"`
	Snap       *lmu.Snapshot  `json:"snap,omitempty"`
	PlannedLap int            `json:"plannedLap,omitempty"` // engine setting at this snapshot
	Wear       *lmu.Wearables `json:"wear,omitempty"`
}

// Header is the first line of a saved recording.
type Header struct {
	SavedAt  time.Time       `json:"savedAt"`
	Settings engine.Settings `json:"settings"`
	Frames   int             `json:"frames"`
}

// Recorder is safe for concurrent use. It starts switched off.
type Recorder struct {
	mu      sync.Mutex
	on      bool
	window  time.Duration
	planned func() int
	frames  []Frame
	last    *lmu.Snapshot // last recorded snapshot
	latest  Frame         // newest snapshot offered, saved last even if not kept
}

// New creates a recorder that keeps the last window of data. planned returns
// the engine's current planned lap (recorded with each snapshot).
func New(window time.Duration, planned func() int) *Recorder {
	return &Recorder{window: window, planned: planned}
}

// SetOn switches recording on or off. Switching on starts a fresh recording;
// switching off keeps what was recorded, so it can still be saved.
func (r *Recorder) SetOn(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if on && !r.on {
		r.frames, r.last, r.latest = nil, nil, Frame{}
	}
	r.on = on
}

// Status reports whether recording is on and how much is kept.
func (r *Recorder) Status() (on bool, frames int, span time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n := len(r.frames); n > 1 {
		span = r.frames[n-1].At.Sub(r.frames[0].At)
	}
	return r.on, len(r.frames), span
}

// Snapshot offers a game frame.
func (r *Recorder) Snapshot(s *lmu.Snapshot) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.on {
		return
	}
	f := Frame{At: s.At, Snap: s}
	if r.planned != nil {
		f.PlannedLap = r.planned()
	}
	r.latest = f
	if !r.worthKeeping(s) {
		return
	}
	r.add(f)
	r.last = s
}

// Wearables offers a REST damage update.
func (r *Recorder) Wearables(w lmu.Wearables) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.on {
		r.add(Frame{At: time.Now(), Wear: &w})
	}
}

func (r *Recorder) add(f Frame) {
	r.frames = append(r.frames, f)
	cut := 0
	for cut < len(r.frames) && f.At.Sub(r.frames[cut].At) > r.window {
		cut++
	}
	if cut > 0 {
		r.frames = append([]Frame(nil), r.frames[cut:]...)
	}
}

// worthKeeping: once a second, or when something the lap trackers react to changed.
func (r *Recorder) worthKeeping(s *lmu.Snapshot) bool {
	p := r.last
	if p == nil || s.At.Sub(p.At) >= time.Second {
		return true
	}
	if s.Session != p.Session || s.Track != p.Track || s.GamePhase != p.GamePhase ||
		s.InRealtime != p.InRealtime || len(s.Vehicles) != len(p.Vehicles) {
		return true
	}
	if s.Player != nil && p.Player != nil &&
		(s.Player.Fuel > p.Player.Fuel+0.05 || s.Player.VirtualEnergy > p.Player.VirtualEnergy+0.002) {
		return true
	}
	prev := make(map[int32]*lmu.Vehicle, len(p.Vehicles))
	for i := range p.Vehicles {
		prev[p.Vehicles[i].ID] = &p.Vehicles[i]
	}
	for i := range s.Vehicles {
		v, o := &s.Vehicles[i], prev[s.Vehicles[i].ID]
		if o == nil || v.TotalLaps != o.TotalLaps || v.InPits != o.InPits || v.UnderYellow != o.UnderYellow {
			return true
		}
	}
	return false
}

// WriteTo writes the recording as gzipped JSON lines: the header, then one
// frame per line.
func (r *Recorder) WriteTo(w io.Writer, settings engine.Settings) error {
	r.mu.Lock()
	frames := append([]Frame(nil), r.frames...)
	if r.latest.Snap != nil && r.latest.Snap != r.last {
		frames = append(frames, r.latest) // the moment of saving
	}
	r.mu.Unlock()
	if len(frames) == 0 {
		return errors.New("nothing recorded (switch recording on in the tray menu)")
	}
	zw := gzip.NewWriter(w)
	enc := json.NewEncoder(zw)
	if err := enc.Encode(Header{SavedAt: time.Now(), Settings: settings, Frames: len(frames)}); err != nil {
		return err
	}
	for i := range frames {
		if err := enc.Encode(&frames[i]); err != nil {
			return err
		}
	}
	return zw.Close()
}

// Read loads a recording written by WriteTo.
func Read(rd io.Reader) (Header, []Frame, error) {
	zr, err := gzip.NewReader(rd)
	if err != nil {
		return Header{}, nil, err
	}
	defer zr.Close()
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var h Header
	if !sc.Scan() {
		return h, nil, errors.New("empty recording")
	}
	if err := json.Unmarshal(sc.Bytes(), &h); err != nil {
		return h, nil, err
	}
	var frames []Frame
	for sc.Scan() {
		var f Frame
		if err := json.Unmarshal(sc.Bytes(), &f); err != nil {
			return h, frames, err
		}
		frames = append(frames, f)
	}
	return h, frames, sc.Err()
}

// Replay feeds frames into a new engine with the recorded settings. onFrame,
// if set, is called after each snapshot (to inspect the state along the way);
// returning false stops the replay.
func Replay(h Header, frames []Frame, onFrame func(*engine.Engine, *lmu.Snapshot) bool) *engine.Engine {
	eng := engine.New(h.Settings)
	eng.SetConnected(true)
	for _, f := range frames {
		switch {
		case f.Wear != nil:
			eng.SetWearables(*f.Wear)
		case f.Snap != nil:
			eng.SetPlannedLap(f.PlannedLap)
			eng.Process(f.Snap)
			if onFrame != nil && !onFrame(eng, f.Snap) {
				return eng
			}
		}
	}
	return eng
}

// SaveFile writes the recording to dir/rec-YYYYMMDD-HHMMSS.jsonl.gz and
// returns the file's path.
func (r *Recorder) SaveFile(dir string, settings engine.Settings) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "rec-"+time.Now().Format("20060102-150405")+".jsonl.gz")
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	if err := r.WriteTo(f, settings); err != nil {
		f.Close()
		os.Remove(path)
		return "", err
	}
	return path, f.Close()
}

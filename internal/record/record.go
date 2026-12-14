// Package record records the game data the engine sees to a file, so a race
// can be replayed through the engine later (cmd/lmureplay, or a test).
//
// Recording is switched on by hand (tray menu) and streams to
// recordings/rec-<date>-<time>.jsonl.gz until it is switched off, or until a
// few minutes after a race session ends. The file is flushed every second, so
// it can be read while recording (a partial file reads fine) and survives a
// crash.
//
// Recording every frame (~50 Hz with a full field) would be large, so a frame
// is kept once per second plus every frame where something the lap trackers
// react to changes: a lap count, pits, the session or a refuel (and the game
// phase, which shows when a race is over). Replaying those frames gives the
// same lap samples as live.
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

// AfterRace is how long recording continues after a race session ends.
const AfterRace = 5 * time.Minute

// Frame is one line of a recording: a snapshot or a REST damage update.
type Frame struct {
	At         time.Time      `json:"at"`
	Snap       *lmu.Snapshot  `json:"snap,omitempty"`
	PlannedLap int            `json:"plannedLap,omitempty"` // engine setting at this snapshot
	Wear       *lmu.Wearables `json:"wear,omitempty"`
}

// Header is the first line of a recording.
type Header struct {
	StartedAt time.Time       `json:"startedAt"`
	Settings  engine.Settings `json:"settings"`
}

// Status describes the current (or last) recording.
type Status struct {
	On        bool      `json:"on"`
	File      string    `json:"file,omitempty"`
	Frames    int       `json:"frames"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	// RaceEndedAt is set once the recorded race is over; recording then stops
	// AfterRace later.
	RaceEndedAt time.Time `json:"raceEndedAt,omitzero"`
}

// Recorder is safe for concurrent use. It starts switched off.
type Recorder struct {
	dir      string
	settings func() engine.Settings
	afterEnd time.Duration
	onStop   func(path string)

	mu        sync.Mutex
	file      *os.File
	zw        *gzip.Writer
	enc       *json.Encoder
	status    Status
	last      *lmu.Snapshot // last written snapshot
	latest    *Frame        // newest snapshot offered, written on stop if it wasn't kept
	lastFlush time.Time
}

// New creates a recorder writing to dir. settings returns the engine's
// current settings (written at the start, the planned lap with each frame).
func New(dir string, settings func() engine.Settings) *Recorder {
	return &Recorder{dir: dir, settings: settings, afterEnd: AfterRace}
}

// OnStop sets a function called (with the file's path) when recording stops
// by itself after a race.
func (r *Recorder) OnStop(f func(path string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onStop = f
}

// Start begins a new recording file. It does nothing if already recording.
func (r *Recorder) Start() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		return r.status.File, nil
	}
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return "", err
	}
	now := time.Now()
	path := filepath.Join(r.dir, "rec-"+now.Format("20060102-150405")+".jsonl.gz")
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	r.file, r.zw = f, gzip.NewWriter(f)
	r.enc = json.NewEncoder(r.zw)
	r.status = Status{On: true, File: path, StartedAt: now}
	r.last, r.latest = nil, nil
	var s engine.Settings
	if r.settings != nil {
		s = r.settings()
	}
	if err := r.enc.Encode(Header{StartedAt: now, Settings: s}); err != nil {
		r.closeLocked()
		return "", err
	}
	r.flushLocked(now)
	return path, nil
}

// Stop ends the recording and closes the file.
func (r *Recorder) Stop() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status.File, r.closeLocked()
}

// SetOn starts or stops recording.
func (r *Recorder) SetOn(on bool) error {
	var err error
	if on {
		_, err = r.Start()
	} else {
		_, err = r.Stop()
	}
	return err
}

// Status reports the current (or last) recording.
func (r *Recorder) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

// Snapshot offers a game frame.
func (r *Recorder) Snapshot(s *lmu.Snapshot) {
	r.mu.Lock()
	if r.file == nil {
		r.mu.Unlock()
		return
	}
	f := &Frame{At: s.At, Snap: s}
	if r.settings != nil {
		f.PlannedLap = r.settings().PlannedLap
	}
	r.latest = f
	if r.worthKeeping(s) {
		r.writeLocked(f)
		r.last = s
	}
	r.trackRaceEnd(s)
	stop := r.dueToStop(s.At)
	r.mu.Unlock()
	if stop {
		r.autoStop()
	}
}

// Wearables offers a REST damage update.
func (r *Recorder) Wearables(w lmu.Wearables) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		r.writeLocked(&Frame{At: time.Now(), Wear: &w})
	}
}

// Tick stops a recording whose race ended AfterRace ago, also when the game
// no longer sends frames. Call it now and then (e.g. every 10 s).
func (r *Recorder) Tick(now time.Time) {
	r.mu.Lock()
	stop := r.dueToStop(now)
	if r.file != nil && now.Sub(r.lastFlush) >= time.Second {
		r.flushLocked(now)
	}
	r.mu.Unlock()
	if stop {
		r.autoStop()
	}
}

// trackRaceEnd notes when a race session is over (and forgets it if the
// session goes on, e.g. a restart).
func (r *Recorder) trackRaceEnd(s *lmu.Snapshot) {
	over := s.IsRace() && s.GamePhase == 8
	switch {
	case over && r.status.RaceEndedAt.IsZero():
		r.status.RaceEndedAt = s.At
	case !over && s.GamePhase != 0:
		r.status.RaceEndedAt = time.Time{}
	}
}

func (r *Recorder) dueToStop(now time.Time) bool {
	return r.file != nil && !r.status.RaceEndedAt.IsZero() && now.Sub(r.status.RaceEndedAt) >= r.afterEnd
}

func (r *Recorder) autoStop() {
	path, _ := r.Stop()
	r.mu.Lock()
	cb := r.onStop
	r.mu.Unlock()
	if cb != nil {
		cb(path)
	}
}

func (r *Recorder) writeLocked(f *Frame) {
	if err := r.enc.Encode(f); err != nil {
		return
	}
	r.status.Frames++
	if f.At.Sub(r.lastFlush) >= time.Second {
		r.flushLocked(f.At)
	}
}

func (r *Recorder) flushLocked(now time.Time) {
	r.zw.Flush()
	r.lastFlush = now
}

func (r *Recorder) closeLocked() error {
	if r.file == nil {
		return nil
	}
	if r.latest != nil && r.latest.Snap != r.last {
		r.writeLocked(r.latest) // the moment recording stopped
	}
	err := errors.Join(r.zw.Close(), r.file.Close())
	r.file, r.zw, r.enc = nil, nil, nil
	r.status.On = false
	return err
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
		if o == nil || v.TotalLaps != o.TotalLaps || v.InPits != o.InPits {
			return true
		}
	}
	return false
}

// Read loads a recording. A file that is still being written (or was cut
// off by a crash) reads up to its last complete frame without an error.
func Read(rd io.Reader) (Header, []Frame, error) {
	zr, err := gzip.NewReader(rd)
	if err != nil {
		return Header{}, nil, err
	}
	defer zr.Close()
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	// Settings added after the recording was made keep their defaults.
	h := Header{Settings: engine.DefaultSettings()}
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
			break // a half-written last line
		}
		frames = append(frames, f)
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return h, frames, err
	}
	return h, frames, nil
}

// ReadFile loads a recording from a file.
func ReadFile(path string) (Header, []Frame, error) {
	f, err := os.Open(path)
	if err != nil {
		return Header{}, nil, err
	}
	defer f.Close()
	return Read(f)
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

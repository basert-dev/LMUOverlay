// Package server serves the overlay files and streams state to them with
// Server-Sent Events. Overlays are plain HTML/JS files read from disk, so
// editing one reloads it live without rebuilding the Go binary.
package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"lmuoverlay/internal/engine"
	"lmuoverlay/internal/record"
)

// Server is the HTTP side of the app.
type Server struct {
	eng        *engine.Engine
	overlayDir string
	rate       time.Duration

	mu      sync.Mutex
	subs    map[chan string]struct{} // per-SSE-client channel for "reload" / "edit" events
	editing bool
	windows WindowControl

	rec    *record.Recorder
	recDir string
}

// WindowControl moves and resizes overlay windows by name. Deltas are in
// logical (DPI-scaled) pixels, the same unit as CSS pixels.
type WindowControl interface {
	Move(name string, dx, dy int)
	Resize(name string, dw, dh int)
}

// SetWindowControl lets overlays drag their own windows in edit mode.
func (s *Server) SetWindowControl(wc WindowControl) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.windows = wc
}

// SetEditing switches overlays into (or out of) layout edit mode.
func (s *Server) SetEditing(on bool) {
	s.mu.Lock()
	s.editing = on
	s.mu.Unlock()
	s.broadcast(editEvent(on))
}

func editEvent(on bool) string {
	return fmt.Sprintf("event: edit\ndata: {\"on\":%t}\n\n", on)
}

func (s *Server) broadcast(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- msg:
		default:
		}
	}
}

// New creates a server for overlays in overlayDir, pushing state at hz.
func New(eng *engine.Engine, overlayDir string, hz int) *Server {
	if hz <= 0 {
		hz = 20
	}
	return &Server{
		eng:        eng,
		overlayDir: overlayDir,
		rate:       time.Second / time.Duration(hz),
		subs:       map[chan string]struct{}{},
	}
}

// Handler returns the HTTP routes.
//
//	/overlays/...      overlay files (from disk)
//	/events            SSE: "state" (JSON), "reload" when files change, "edit" {on} for layout mode
//	/api/state         current state as JSON
//	/api/planned-lap   POST ?lap=N (0 = latest possible) or ?delta=+1/-1
//	/api/window/move   POST ?name=&dx=&dy=   (edit mode only)
//	/api/window/resize POST ?name=&dw=&dh=   (edit mode only)
//	/api/debug         GET  raw game data, lap samples and recording status
//	/api/recording     GET  download the recording (gzipped JSON lines)
//	/api/recording/save POST write the recording to the recordings folder
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/overlays/", http.StripPrefix("/overlays/", noCache(http.FileServer(http.Dir(s.overlayDir)))))
	mux.HandleFunc("/events", s.events)
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, s.eng.State())
	})
	mux.HandleFunc("POST /api/planned-lap", s.plannedLap)
	mux.HandleFunc("GET /api/debug", s.debug)
	mux.HandleFunc("GET /api/recording", s.downloadRecording)
	mux.HandleFunc("POST /api/recording/save", s.saveRecording)
	mux.HandleFunc("POST /api/window/move", s.windowOp(func(wc WindowControl, name string, a, b int) { wc.Move(name, a, b) }, "dx", "dy"))
	mux.HandleFunc("POST /api/window/resize", s.windowOp(func(wc WindowControl, name string, a, b int) { wc.Resize(name, a, b) }, "dw", "dh"))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/overlays/", http.StatusFound)
	})
	return mux
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	sub := make(chan string, 4)
	s.mu.Lock()
	s.subs[sub] = struct{}{}
	editing := s.editing
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, sub)
		s.mu.Unlock()
	}()
	w.Write([]byte(editEvent(editing))) // current layout mode for new clients
	flusher.Flush()

	tick := time.NewTicker(s.rate)
	defer tick.Stop()
	var last []byte
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-sub:
			w.Write([]byte(msg))
			flusher.Flush()
		case <-tick.C:
			b, err := json.Marshal(s.eng.State())
			if err != nil || string(b) == string(last) {
				continue // skip unchanged frames
			}
			last = b
			w.Write([]byte("event: state\ndata: "))
			w.Write(b)
			w.Write([]byte("\n\n"))
			flusher.Flush()
		}
	}
}

func (s *Server) plannedLap(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lap := s.eng.Settings().PlannedLap
	if v := q.Get("lap"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			http.Error(w, "bad lap", http.StatusBadRequest)
			return
		}
		lap = n
	} else if v := q.Get("delta"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			http.Error(w, "bad delta", http.StatusBadRequest)
			return
		}
		if lap == 0 { // "latest" -> start from the currently shown planned lap
			if st := s.eng.State(); st.Fuel != nil {
				lap = st.Fuel.Plan.Planned.AtLap
			}
		}
		lap += n
	}
	s.eng.SetPlannedLap(lap)
	writeJSON(w, map[string]int{"plannedLap": s.eng.Settings().PlannedLap})
}

// WatchOverlays polls the overlay folder and tells connected overlays to
// reload when a file changes. Polling keeps this dependency-free.
func (s *Server) WatchOverlays(stop <-chan struct{}) {
	sig := func() string {
		var b []byte
		filepath.WalkDir(s.overlayDir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if fi, err := d.Info(); err == nil {
					b = append(b, p...)
					b = strconv.AppendInt(b, fi.ModTime().UnixNano(), 10)
				}
			}
			return nil
		})
		return string(b)
	}
	if _, err := os.Stat(s.overlayDir); err != nil {
		slog.Warn("overlay folder not found", "dir", s.overlayDir)
	}
	last := sig()
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if cur := sig(); cur != last {
				last = cur
				slog.Info("overlay files changed, reloading overlays")
				s.broadcast("event: reload\ndata: {}\n\n")
			}
		}
	}
}

// windowOp handles /api/window/* requests: two integer query params, edit mode only.
func (s *Server) windowOp(op func(WindowControl, string, int, int), pa, pb string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		wc, editing := s.windows, s.editing
		s.mu.Unlock()
		if wc == nil || !editing {
			http.Error(w, "not in edit mode", http.StatusConflict)
			return
		}
		q := r.URL.Query()
		a, errA := strconv.Atoi(q.Get(pa))
		b, errB := strconv.Atoi(q.Get(pb))
		if q.Get("name") == "" || errA != nil || errB != nil {
			http.Error(w, "need name, "+pa+", "+pb, http.StatusBadRequest)
			return
		}
		op(wc, q.Get("name"), a, b)
		w.WriteHeader(http.StatusNoContent)
	}
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// SetRecorder enables the recording endpoints; saved files go to dir.
func (s *Server) SetRecorder(rec *record.Recorder, dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rec, s.recDir = rec, dir
}

func (s *Server) recorder() (*record.Recorder, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec, s.recDir
}

// RecordingStatus is the recording part of /api/debug.
type RecordingStatus struct {
	On      bool    `json:"on"`
	Frames  int     `json:"frames"`
	SpanSec float64 `json:"spanSec"`
}

func (s *Server) debug(w http.ResponseWriter, r *http.Request) {
	out := struct {
		engine.Debug
		Recording *RecordingStatus `json:"recording,omitempty"`
	}{Debug: s.eng.Debug()}
	if rec, _ := s.recorder(); rec != nil {
		on, frames, span := rec.Status()
		out.Recording = &RecordingStatus{On: on, Frames: frames, SpanSec: span.Seconds()}
	}
	writeJSON(w, out)
}

func (s *Server) downloadRecording(w http.ResponseWriter, r *http.Request) {
	rec, _ := s.recorder()
	if rec == nil {
		http.Error(w, "recording not available", http.StatusNotFound)
		return
	}
	var buf bytes.Buffer
	if err := rec.WriteTo(&buf, s.eng.Settings()); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="recording.jsonl.gz"`)
	w.Write(buf.Bytes())
}

func (s *Server) saveRecording(w http.ResponseWriter, r *http.Request) {
	rec, dir := s.recorder()
	if rec == nil {
		http.Error(w, "recording not available", http.StatusNotFound)
		return
	}
	path, err := rec.SaveFile(dir, s.eng.Settings())
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, map[string]string{"file": path})
}

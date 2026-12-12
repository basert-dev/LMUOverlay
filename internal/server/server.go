// Package server serves the overlay files and streams state to them with
// Server-Sent Events. Overlays are plain HTML/JS files read from disk, so
// editing one reloads it live without rebuilding the Go binary.
package server

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"lmuoverlay/internal/engine"
)

// Server is the HTTP side of the app.
type Server struct {
	eng        *engine.Engine
	overlayDir string
	rate       time.Duration

	mu      sync.Mutex
	reloads map[chan struct{}]struct{}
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
		reloads:    map[chan struct{}]struct{}{},
	}
}

// Handler returns the HTTP routes.
//
//	/overlays/...      overlay files (from disk)
//	/events            SSE: "state" events (JSON) and "reload" when files change
//	/api/state         current state as JSON
//	/api/planned-lap   POST ?lap=N (0 = latest possible) or ?delta=+1/-1
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/overlays/", http.StripPrefix("/overlays/", noCache(http.FileServer(http.Dir(s.overlayDir)))))
	mux.HandleFunc("/events", s.events)
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, s.eng.State())
	})
	mux.HandleFunc("POST /api/planned-lap", s.plannedLap)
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

	reload := make(chan struct{}, 1)
	s.mu.Lock()
	s.reloads[reload] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.reloads, reload)
		s.mu.Unlock()
	}()

	tick := time.NewTicker(s.rate)
	defer tick.Stop()
	var last []byte
	for {
		select {
		case <-r.Context().Done():
			return
		case <-reload:
			w.Write([]byte("event: reload\ndata: {}\n\n"))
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
				s.mu.Lock()
				for ch := range s.reloads {
					select {
					case ch <- struct{}{}:
					default:
					}
				}
				s.mu.Unlock()
			}
		}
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

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lmuoverlay/internal/engine"
	"lmuoverlay/internal/lmu"
	"lmuoverlay/internal/record"
)

type fakeWindows struct {
	mu  sync.Mutex
	ops []string
}

func (f *fakeWindows) Move(name string, dx, dy int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "move "+name+" "+strconv.Itoa(dx)+" "+strconv.Itoa(dy))
}

func (f *fakeWindows) Resize(name string, dw, dh int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "resize "+name+" "+strconv.Itoa(dw)+" "+strconv.Itoa(dh))
}

func TestWindowOps_OnlyInEditMode(t *testing.T) {
	s := New(engine.New(engine.DefaultSettings()), t.TempDir(), 20)
	fw := &fakeWindows{}
	s.SetWindowControl(fw)
	h := s.Handler()

	post := func(url string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, url, nil))
		return rec.Code
	}

	if code := post("/api/window/move?name=fuel&dx=5&dy=-3"); code != http.StatusConflict {
		t.Fatalf("outside edit mode: got %d, want 409", code)
	}
	s.SetEditing(true)
	if code := post("/api/window/move?name=fuel&dx=5&dy=-3"); code != http.StatusNoContent {
		t.Fatalf("move: got %d", code)
	}
	if code := post("/api/window/resize?name=fuel&dw=10&dh=20"); code != http.StatusNoContent {
		t.Fatalf("resize: got %d", code)
	}
	if code := post("/api/window/move?name=fuel&dx=x&dy=1"); code != http.StatusBadRequest {
		t.Fatalf("bad input: got %d", code)
	}
	want := []string{"move fuel 5 -3", "resize fuel 10 20"}
	if strings.Join(fw.ops, "|") != strings.Join(want, "|") {
		t.Fatalf("ops = %v, want %v", fw.ops, want)
	}
}

func TestEvents_SendsEditState(t *testing.T) {
	s := New(engine.New(engine.DefaultSettings()), t.TempDir(), 20)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)

	next := func(event string) string {
		for sc.Scan() {
			if sc.Text() == "event: "+event && sc.Scan() {
				return sc.Text()
			}
		}
		t.Fatalf("no %q event", event)
		return ""
	}
	if got := next("edit"); got != `data: {"on":false}` {
		t.Fatalf("initial edit event = %q", got)
	}
	s.SetEditing(true)
	if got := next("edit"); got != `data: {"on":true}` {
		t.Fatalf("edit event after SetEditing(true) = %q", got)
	}
}

func TestRecordingEndpoints(t *testing.T) {
	eng := engine.New(engine.DefaultSettings())
	s := New(eng, t.TempDir(), 20)
	rec := record.New(time.Hour, nil)
	dir := t.TempDir()
	s.SetRecorder(rec, dir)
	h := s.Handler()
	do := func(method, url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, url, nil))
		return w
	}

	// Off by default: debug says so, nothing to download or save.
	var d struct {
		Recording RecordingStatus `json:"recording"`
	}
	if err := json.Unmarshal(do("GET", "/api/debug").Body.Bytes(), &d); err != nil || d.Recording.On {
		t.Fatalf("debug recording = %+v, err %v", d.Recording, err)
	}
	if c := do("GET", "/api/recording").Code; c != http.StatusConflict {
		t.Errorf("download while empty: %d, want 409", c)
	}

	rec.SetOn(true)
	snap := &lmu.Snapshot{At: time.Now(), Track: "T", PlayerIdx: -1, LeaderIdx: -1}
	rec.Snapshot(snap)
	eng.Process(snap)
	if w := do("GET", "/api/recording"); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/gzip" {
		t.Errorf("download: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	w := do("POST", "/api/recording/save")
	var saved map[string]string
	json.Unmarshal(w.Body.Bytes(), &saved)
	if w.Code != http.StatusOK || !strings.HasPrefix(saved["file"], dir) {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	f, err := os.Open(saved["file"])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, frames, err := record.Read(f); err != nil || len(frames) != 1 {
		t.Errorf("saved file: %d frames, err %v", len(frames), err)
	}
}

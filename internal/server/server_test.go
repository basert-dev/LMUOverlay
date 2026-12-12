package server

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"lmuoverlay/internal/engine"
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

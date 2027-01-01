package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Without a console, writing to stderr fails; the log file must still be written.
func TestLogFileWithoutConsole(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "overlays"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	broken, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	broken.Close()
	oldErr, oldLog := os.Stderr, slog.Default()
	os.Stderr = broken
	defer func() { os.Stderr = oldErr; slog.SetDefault(oldLog) }()

	f := setupLog()
	if f == nil {
		t.Fatal("no log file")
	}
	slog.Info("hello")
	f.Close()
	b, err := os.ReadFile(filepath.Join(dir, "lmuoverlay.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "hello") {
		t.Fatalf("log file is missing the message: %q", b)
	}
}

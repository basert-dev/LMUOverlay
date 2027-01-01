package config

import (
	"os"
	"path/filepath"
	"testing"
)

func enabled(c Config) map[string]bool {
	m := map[string]bool{}
	for _, w := range c.Windows {
		m[w.Name] = w.Enabled
	}
	return m
}

func TestLoad_NewFileEnablesFuelAndDamageOnly(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := enabled(c)
	if len(m) != 3 || !m["fuel"] || !m["damage"] || m["lift"] {
		t.Errorf("windows = %v", m)
	}
}

// A file from an older version keeps its windows and gets the new overlay,
// switched off; choices made in the file stay.
func TestLoad_OldFileGetsMissingOverlaysOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	old := `{"windows":[{"name":"mine","page":"mine.html","enabled":true,"x":7},{"name":"fuel","page":"fuel.html","enabled":true,"x":1843,"y":5,"width":393}]}`
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	m := enabled(c)
	if len(m) != 4 || !m["mine"] || !m["fuel"] || m["damage"] || m["lift"] {
		t.Errorf("windows = %v", m)
	}
	if w := c.Windows[1]; w.X != 1843 || w.Width != 393 || w.Height != 0 {
		t.Errorf("fuel window changed: %+v", w)
	}

	c.Windows[3].Enabled = true // switched on in the tray menu
	if err := Save(path, c); err != nil {
		t.Fatal(err)
	}
	if c, err = Load(path); err != nil || len(c.Windows) != 4 || !c.Windows[3].Enabled {
		t.Errorf("after saving: %+v, %v", c.Windows, err)
	}
}

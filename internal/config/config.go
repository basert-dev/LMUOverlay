// Package config loads and saves config.json.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"slices"

	"lmuoverlay/internal/engine"
)

// Window is one overlay window.
type Window struct {
	Name    string `json:"name"`
	Page    string `json:"page"` // file in the overlay folder, e.g. "fuel.html"
	Enabled bool   `json:"enabled"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
}

// Config is the whole app configuration.
type Config struct {
	Listen     string          `json:"listen"`
	OverlayDir string          `json:"overlayDir"`
	Hz         int             `json:"hz"`
	Strategy   engine.Settings `json:"strategy"`
	Windows    []Window        `json:"windows"`
}

// Default returns the default configuration.
func Default() Config {
	return Config{
		Listen:     "127.0.0.1:0", // any free port: the windows get the address
		OverlayDir: "overlays",
		Hz:         20,
		Strategy:   engine.DefaultSettings(),
		Windows: []Window{
			{Name: "fuel", Page: "fuel.html", Enabled: true, X: 40, Y: 400, Width: 340, Height: 225},
			{Name: "damage", Page: "damage.html", Enabled: true, X: 40, Y: 640, Width: 220, Height: 200},
			{Name: "lift", Page: "lift.html", Enabled: false, X: 40, Y: 300, Width: 340, Height: 44},
		},
	}
}

// Load reads path, creating it with defaults if it doesn't exist.
func Load(path string) (Config, error) {
	c := Default()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, Save(path, c)
	}
	if err != nil {
		return c, err
	}
	c.Windows = nil // the file's list, not merged into the default entries
	if err := json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	c.addMissingWindows()
	return c, nil
}

// addMissingWindows adds the built-in overlays a config file doesn't have
// (it was written by an older version), switched off, so that they can be
// enabled in the tray menu.
func (c *Config) addMissingWindows() {
	for _, d := range Default().Windows {
		if !slices.ContainsFunc(c.Windows, func(w Window) bool { return w.Page == d.Page || w.Name == d.Name }) {
			d.Enabled = false
			c.Windows = append(c.Windows, d)
		}
	}
}

// Save writes the config as indented JSON.
func Save(path string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

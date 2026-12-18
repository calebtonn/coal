package fold

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Marker settings (ADR-013).
const (
	MarkersProject = "project"
	MarkersNone    = "none"
)

// Config is the part of config.json that capture reads. The summarizer
// setting belongs to internal/summarize.
type Config struct {
	// Markers is "project" (write .coal) or "none" (never write one).
	Markers string
	// CaptureExtensions lists lowercase extensions with a leading dot.
	// Nil means config.json did not set captureExtensions: capture every
	// file in the project root except the denylist (ADR-022). A non-nil
	// slice, even an empty one, is an explicit allowlist.
	CaptureExtensions []string
}

// LoadConfig reads capture settings from home/config.json. A missing or
// unreadable file, or a missing key, gives the defaults.
func LoadConfig(home string) Config {
	var raw struct {
		Markers           string   `json:"markers"`
		CaptureExtensions []string `json:"captureExtensions"`
	}
	if b, err := os.ReadFile(filepath.Join(home, "config.json")); err == nil {
		_ = json.Unmarshal(b, &raw)
	}
	c := Config{Markers: MarkersProject}
	if strings.EqualFold(raw.Markers, MarkersNone) {
		c.Markers = MarkersNone
	}
	if raw.CaptureExtensions != nil {
		c.CaptureExtensions = []string{}
		for _, e := range raw.CaptureExtensions {
			if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
				if !strings.HasPrefix(e, ".") {
					e = "." + e
				}
				c.CaptureExtensions = append(c.CaptureExtensions, e)
			}
		}
	}
	return c
}

// Captures reports whether the configured extensions allow this path. With
// no captureExtensions setting every extension is allowed and the denylist
// decides.
func (c Config) Captures(path string) bool {
	if c.CaptureExtensions == nil {
		return true
	}
	ext := strings.ToLower(filepath.Ext(path))
	for _, e := range c.CaptureExtensions {
		if e == ext {
			return true
		}
	}
	return false
}

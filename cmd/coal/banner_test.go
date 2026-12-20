package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestBannerNotOnPipes(t *testing.T) {
	var buf bytes.Buffer
	showBanner(&buf)
	if buf.Len() != 0 {
		t.Fatalf("banner written to a non-terminal: %q", buf.String())
	}
}

func TestBareCoalPrintsHelpWithoutBanner(t *testing.T) {
	var buf bytes.Buffer
	root := rootCmd()
	root.SetOut(&buf)
	root.SetArgs(nil)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "A local record of the work you make with AI tools") {
		t.Errorf("bare coal off a terminal should print plain help, got %q", out)
	}
	if strings.ContainsAny(out, "▀▄█\x1b") {
		t.Errorf("logo or escape codes in piped help: %q", out)
	}
}

func TestRenderBanner(t *testing.T) {
	for _, color := range []bool{true, false} {
		out := renderBanner("9.9.9", "coal find budget", color)
		lines := strings.Split(strings.Trim(out, "\n"), "\n")
		if len(lines) != (len(logoPixels)+1)/2 {
			t.Errorf("color=%v: %d lines, want %d", color, len(lines), (len(logoPixels)+1)/2)
		}
		for _, want := range []string{"COAL", "9.9.9", "Tip: coal find budget", "▀"} {
			if !strings.Contains(out, want) {
				t.Errorf("color=%v: missing %q in\n%s", color, want, out)
			}
		}
		if hasEsc := strings.Contains(out, "\x1b"); hasEsc != color {
			t.Errorf("color=%v: escape codes present = %v", color, hasEsc)
		}
		if strings.Contains(strings.ToLower(out), "memory") {
			t.Errorf("banner copy must not say memory (ADR-008)")
		}
	}
}

func TestLogoPixelsRectangular(t *testing.T) {
	for i, r := range logoPixels {
		if len(r) != len(logoPixels[0]) {
			t.Errorf("row %d is %d wide, want %d", i, len(r), len(logoPixels[0]))
		}
		for _, c := range []byte(r) {
			if _, ok := logoColors[c]; !ok && c != '.' {
				t.Errorf("row %d: unknown pixel %q", i, c)
			}
		}
	}
}

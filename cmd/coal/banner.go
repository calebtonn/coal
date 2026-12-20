package main

import (
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strings"
)

// The COAL logo, a lump of coal cracked open with a diamond inside, as a
// pixel map. Each text line of the banner draws two pixel rows with the
// half-block characters, so the pixels come out roughly square.
//
//	.  empty         1  coal          2  coal, lit facet
//	3  diamond       4  diamond glint 5  ember (the orange rim)
//	6  diamond edge
var logoPixels = []string{
	".....1111111.......",
	"...11122221111.....",
	"..1122263336111....",
	".112226344436111...",
	"11122263333361111..",
	"111222563336511111.",
	"1111222553551111111",
	".111111225211111111",
	"..11111111111111111",
	"...111111111111111.",
	".....1111111111....",
}

// logoColors are 256-colour ANSI codes for each pixel kind.
var logoColors = map[byte]int{
	'1': 239, // coal
	'2': 243, // lit facet
	'3': 43,  // diamond
	'4': 195, // glint
	'5': 214, // ember
	'6': 37,  // diamond edge
}

// bannerTips are commands that work as typed, one shown under the logo.
var bannerTips = []string{
	"coal find budget",
	"coal find, with no words, lists everything newest first",
	"coal resume picks up where your last session stopped",
	"coal log <id> shows how a record changed",
	"coal open <id> opens a copy of what you made",
	"coal rename <id> \"...\" puts it in your own words",
	"coal stats counts your own use, and none of it leaves this machine",
}

// showBanner writes the logo banner to w when w is a terminal a person is
// looking at. Piped or redirected output, hook output and the MCP server
// never get it, so nothing that reads coal's output has to skip it.
// NO_COLOR keeps the shape and drops the colour; COAL_NO_BANNER turns it off.
func showBanner(w io.Writer) {
	if !isTTY(w) || os.Getenv("COAL_NO_BANNER") != "" || os.Getenv("TERM") == "dumb" {
		return
	}
	color := os.Getenv("NO_COLOR") == ""
	tip := bannerTips[rand.IntN(len(bannerTips))]
	fmt.Fprint(w, renderBanner(appVersion, tip, color))
}

// renderBanner draws the logo with the name, version, tagline and a tip to
// its right. Without colour the diamond is left as a gap in the coal, so
// the crack still reads.
func renderBanner(version, tip string, color bool) string {
	rows := logoPixels
	if len(rows)%2 == 1 {
		rows = append(append([]string{}, rows...), strings.Repeat(".", len(rows[0])))
	}
	bold, dim, reset := "", "", ""
	if color {
		bold, dim, reset = "\x1b[1m", "\x1b[2m", "\x1b[0m"
	}
	text := []string{
		"",
		bold + "COAL" + reset + " " + version,
		"a record of the work you make with AI",
		"",
		dim + "Tip: " + tip + reset,
		"",
	}
	var b strings.Builder
	b.WriteString("\n")
	for i := 0; i < len(rows); i += 2 {
		b.WriteString("  ")
		top, bot := rows[i], rows[i+1]
		for j := 0; j < len(top); j++ {
			b.WriteString(logoCell(top[j], bot[j], color))
		}
		if t := text[i/2]; t != "" {
			b.WriteString("    " + t)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	return b.String()
}

// logoCell draws one character cell holding a top and a bottom pixel.
func logoCell(top, bot byte, color bool) string {
	if !color {
		// Only coal is drawn; the diamond and ember show as the crack.
		top, bot = plainPixel(top), plainPixel(bot)
		switch {
		case top == '.' && bot == '.':
			return " "
		case top == '.':
			return "▄"
		case bot == '.':
			return "▀"
		default:
			return "█"
		}
	}
	switch {
	case top == '.' && bot == '.':
		return " "
	case top == bot:
		return fmt.Sprintf("\x1b[38;5;%dm█\x1b[0m", logoColors[top])
	case bot == '.':
		return fmt.Sprintf("\x1b[38;5;%dm▀\x1b[0m", logoColors[top])
	case top == '.':
		return fmt.Sprintf("\x1b[38;5;%dm▄\x1b[0m", logoColors[bot])
	default:
		return fmt.Sprintf("\x1b[38;5;%d;48;5;%dm▀\x1b[0m", logoColors[top], logoColors[bot])
	}
}

func plainPixel(p byte) byte {
	if p == '1' || p == '2' {
		return p
	}
	return '.'
}

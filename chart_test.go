package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestChartSize(t *testing.T) {
	sizes := [][2]int{{24, 6}, {40, 10}, {81, 15}, {200, 50}}
	statSets := [][]Stat{
		nil,
		{{Kind: "GpuUsage"}},
		{
			{Kind: "Temperature", Name: "GPU"},
			{Kind: "Temperature", Name: "GPU Hotspot"},
			{Kind: "Temperature", Name: "VRAM"},
			{Kind: "GpuClock"},
			{Kind: "GpuTargetClock"},
			{Kind: "VramClock"},
			{Kind: "FanRpm"},
			{Kind: "FanPwm"},
			{Kind: "PowerCurrent"},
			{Kind: "PowerCap"},
			{Kind: "GpuUsage"},
			{Kind: "VramUsed"},
		},
	}
	const from = int64(1_700_000_000_000)
	const to = from + 120_000

	for _, glyphStyle := range []glyphStyle{glyphSextant, glyphBraille, glyphQuadrant, glyphHalfBlock} {
		for _, size := range sizes {
			for _, stats := range statSets {
				for _, withData := range []bool{false, true} {
					for _, details := range []bool{false, true} {
						h := NewHistory()
						if withData {
							for ts := from; ts <= to; ts += 1000 {
								values := make(map[Stat]float64, len(stats))
								for i, s := range stats {
									values[s] = float64(i)*100 + 10
								}
								h.Add(Sample{Time: time.UnixMilli(ts), Values: values})
							}
						}
						out := renderChart(h, stats, ChartOptions{
							Width: size[0], Height: size[1], From: from, To: to, Details: details,
							Glyphs: glyphStyle,
						})
						lines := strings.Split(out, "\n")
						if len(lines) != size[1] {
							t.Errorf("glyphs=%v size %dx%d, %d stats, data=%v, details=%v: got %d lines, want %d",
								glyphStyle, size[0], size[1], len(stats), withData, details, len(lines), size[1])
							continue
						}
						for i, line := range lines {
							if w := ansi.StringWidth(line); w != size[0] {
								t.Errorf("glyphs=%v size %dx%d, %d stats, data=%v, details=%v: line %d is %d cells wide, want %d",
									glyphStyle, size[0], size[1], len(stats), withData, details, i, w, size[0])
							}
						}
					}
				}
			}
		}
	}
}

func TestChartGap(t *testing.T) {
	stat := Stat{Kind: "GpuUsage"}
	const from = int64(1_700_000_000_000)
	const to = from + 120_000

	h := NewHistory()
	// Two runs of points at value 50 with a 60 s gap between them.
	for i := 0; i <= 30; i++ {
		h.Add(Sample{Time: time.UnixMilli(from + int64(i)*1000), Values: map[Stat]float64{stat: 50}})
	}
	for i := 0; i <= 30; i++ {
		h.Add(Sample{Time: time.UnixMilli(to - int64(i)*1000), Values: map[Stat]float64{stat: 50}})
	}

	out := renderChart(h, []Stat{stat}, ChartOptions{Width: 81, Height: 15, From: from, To: to})
	lines := strings.Split(ansi.Strip(out), "\n")
	if len(lines) != 15 {
		t.Fatalf("got %d lines, want 15", len(lines))
	}
	// Find the columns that hold a plot glyph (sextant) in at least one row; a
	// column between the first and last glyph column without a glyph separates
	// the runs.
	isPlotGlyph := func(r rune) bool {
		return (r >= 0x1FB00 && r <= 0x1FB3B) || r == '▌' || r == '▐' || r == '█'
	}
	hasGlyph := make([]bool, len([]rune(lines[0])))
	for _, line := range lines {
		for i, r := range []rune(line) {
			if isPlotGlyph(r) {
				hasGlyph[i] = true
			}
		}
	}
	first, last := -1, -1
	for i, ok := range hasGlyph {
		if ok {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 || last-first < 2 {
		t.Fatalf("the plot shows no glyphs between columns %d and %d", first, last)
	}
	for i := first + 1; i < last; i++ {
		if !hasGlyph[i] {
			return // a plot column between the two runs has no glyph
		}
	}
	t.Fatal("no plot column between the two runs is free of glyphs")
}

func TestSextant(t *testing.T) {
	cases := []struct {
		bits byte
		want rune
	}{
		{0, ' '},
		{1, 0x1FB00},
		{20, 0x1FB13},
		{21, '▌'},
		{22, 0x1FB14},
		{41, 0x1FB27},
		{42, '▐'},
		{43, 0x1FB28},
		{62, 0x1FB3B},
		{63, '█'},
	}
	for _, c := range cases {
		if got := sextant(c.bits); got != c.want {
			t.Errorf("sextant(%d) = U+%04X, want U+%04X", c.bits, got, c.want)
		}
	}
}

func TestNiceMax(t *testing.T) {
	cases := []struct{ in, want float64 }{
		{0, 10},
		{36, 40},
		{72, 80},
		{100, 100},
		{300, 300},
		{876, 1000},
		{9501, 10000},
		{18368, 20000},
	}
	for _, c := range cases {
		if got := niceMax(c.in); got != c.want {
			t.Errorf("niceMax(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestGlyph(t *testing.T) {
	// Braille glyphs
	if got := glyphBraille.glyph(0x47); got != '⡇' {
		t.Errorf("braille.glyph(0x47) = %c, want ⡇", got)
	}
	if got := glyphBraille.glyph(0xFF); got != '⣿' {
		t.Errorf("braille.glyph(0xFF) = %c, want ⣿", got)
	}
	if got := glyphBraille.glyph(0); got != ' ' {
		t.Errorf("braille.glyph(0) = %c, want ' '", got)
	}

	// Quadrant glyphs
	if got := glyphQuadrant.glyph(6); got != '▞' {
		t.Errorf("quadrant.glyph(6) = %c, want ▞", got)
	}
	if got := glyphQuadrant.glyph(15); got != '█' {
		t.Errorf("quadrant.glyph(15) = %c, want █", got)
	}

	// Half-block glyphs
	if got := glyphHalfBlock.glyph(1); got != '▀' {
		t.Errorf("halfblock.glyph(1) = %c, want ▀", got)
	}
	if got := glyphHalfBlock.glyph(2); got != '▄' {
		t.Errorf("halfblock.glyph(2) = %c, want ▄", got)
	}

	// Braille bit(0,3) should be 0x40
	if got := glyphBraille.bit(0, 3); got != 0x40 {
		t.Errorf("braille.bit(0,3) = 0x%02X, want 0x40", got)
	}
}

func TestParseGlyphStyle(t *testing.T) {
	// Every name should round-trip through String()
	for _, name := range glyphNames {
		style, err := parseGlyphStyle(name)
		if err != nil {
			t.Errorf("parseGlyphStyle(%q) returned error: %v", name, err)
			continue
		}
		if got := style.String(); got != name {
			t.Errorf("parseGlyphStyle(%q).String() = %q, want %q", name, got, name)
		}
	}

	// Empty string should error
	if _, err := parseGlyphStyle(""); err == nil {
		t.Errorf("parseGlyphStyle(\"\") = no error, want error")
	}

	// Case sensitivity: "Braille" should error (only lowercase names)
	if _, err := parseGlyphStyle("Braille"); err == nil {
		t.Errorf("parseGlyphStyle(\"Braille\") = no error, want error")
	}
}

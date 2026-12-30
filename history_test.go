package main

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseLog(t *testing.T) {
	const header = "timestamp,temp_hotspot,fan_pwm,throttle,vram_C0_front,vram_F1_back\n"
	columns := []string{"timestamp", "temp_hotspot", "fan_pwm", "throttle", "vram_C0_front", "vram_F1_back"}
	from := time.Date(2026, 12, 29, 17, 0, 0, 0, time.Local)
	to := from.Add(time.Hour)

	// The last line has no newline and is therefore incomplete.
	log := header +
		"2026/12/29 17:10:00.000,55.0,51,SW_POWER_CAP|THERMAL,,44.5\n" +
		"2026/12/29 16:59:59.000,50.0,51,,-,50.0\n" + // before from
		header + // a repeated header
		"2026/12/29 17:11:00.000,50.0\n" + // too few fields
		"2026/12/29 17:12:00.000,50.0,51,,-,44.0"

	got, err := parseLog(strings.NewReader(log), columns, 1.0, from, to)
	if err != nil {
		t.Fatalf("parseLog: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("parseLog returned %d samples, want 1: %#v", len(got), got)
	}
	s := got[0]
	if want := from.Add(10 * time.Minute); !s.Time.Equal(want) {
		t.Errorf("sample time = %v, want %v", s.Time, want)
	}
	want := map[Stat]float64{
		{Kind: "Temperature", Name: "GPU Hotspot"}: 55,
		{Kind: "FanPwm"}: 20, // 51 of 255
		{Kind: "Temperature", Name: "VRAM Chip F1 (Back)"}: 44.5,
	}
	if !reflect.DeepEqual(s.Values, want) {
		t.Errorf("sample values = %#v, want %#v", s.Values, want)
	}
	if wantThrottle := []string{"SW_POWER_CAP", "THERMAL"}; !slices.Equal(s.Throttles, wantThrottle) {
		t.Errorf("sample throttles = %#v, want %#v", s.Throttles, wantThrottle)
	}
}

func TestHistoryTrim(t *testing.T) {
	stat := Stat{Kind: "Temperature", Name: "GPU"}
	h := NewHistory()
	span := maxHistory + 10*time.Minute
	start := time.Now().Add(-span)
	for elapsed := time.Duration(0); elapsed < span; elapsed += time.Second {
		h.Add(Sample{Time: start.Add(elapsed), Values: map[Stat]float64{stat: 42}})
	}

	last := h.Last()
	points := h.Points(stat, math.MinInt64, math.MaxInt64)
	if len(points) == 0 {
		t.Fatal("Points returned nothing")
	}
	if got, want := points[len(points)-1].T, last; got != want {
		t.Errorf("newest point = %d, want %d", got, want)
	}
	oldest := last - maxHistory.Milliseconds() - trimSlack.Milliseconds() - 1000
	if points[0].T < oldest {
		t.Errorf("oldest point %d is older than %d", points[0].T, oldest)
	}

	h.Add(Sample{Time: start, Values: map[Stat]float64{stat: 1}})
	if h.Last() != last {
		t.Errorf("last = %d after adding an older sample, want %d", h.Last(), last)
	}
	if got := h.Points(stat, math.MinInt64, math.MaxInt64); len(got) != len(points) {
		t.Errorf("an older sample changed the series: %d points, want %d", len(got), len(points))
	}
}

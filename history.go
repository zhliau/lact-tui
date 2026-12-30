package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// maxHistory is how far back the graphs reach.
const maxHistory = 3 * time.Hour

// trimSlack is how far past the limit points may stay before a series is trimmed, so
// that trimming happens rarely instead of on every sample.
const trimSlack = time.Minute

// tailBytes is how much of a log file prefill reads: 512 bytes per row for maxHistory
// worth of one-row-per-second rows.
const tailBytes = 512 * 10800

const logTimeLayout = "2006/01/02 15:04:05.000"

var vramChipColumnRe = regexp.MustCompile(`^vram_([A-Za-z0-9]{2})_(front|back)$`)

type Point struct {
	T int64 // unix milliseconds
	V float64
}

type Throttle struct {
	T       int64 // unix milliseconds
	Reasons []string
}

// History keeps the samples of the last maxHistory. It is not safe for concurrent use.
type History struct {
	series    map[Stat][]Point // each ascending by T
	throttles []Throttle       // ascending by T, only moments with at least one reason
	last      int64            // newest sample time, 0 when empty
}

func NewHistory() *History {
	return &History{series: make(map[Stat][]Point)}
}

// Add stores one sample. Samples that are not newer than the newest one are dropped.
func (h *History) Add(s Sample) {
	t := s.Time.UnixMilli()
	if t <= h.last {
		return
	}
	stats := make([]Stat, 0, len(s.Values))
	for stat, v := range s.Values {
		h.series[stat] = append(h.series[stat], Point{T: t, V: v})
		stats = append(stats, stat)
	}
	if len(s.Throttles) > 0 {
		h.throttles = append(h.throttles, Throttle{T: t, Reasons: slices.Clone(s.Throttles)})
	}
	h.last = t
	h.trim(t-maxHistory.Milliseconds(), stats)
}

// trim drops the entries older than cutoff from the given series and from throttles,
// but only once the oldest of them is more than trimSlack past the limit. The remainder
// is copied into a new slice so the dropped entries do not keep the old arrays alive.
func (h *History) trim(cutoff int64, stats []Stat) {
	keep := cutoff - trimSlack.Milliseconds()
	for _, stat := range stats {
		p := h.series[stat]
		if len(p) == 0 || p[0].T >= keep {
			continue
		}
		h.series[stat] = pointsFrom(p, cutoff)
	}
	if len(h.throttles) > 0 && h.throttles[0].T < keep {
		h.throttles = throttlesFrom(h.throttles, cutoff)
	}
}

// Points returns the samples of one stat with from <= T <= to.
func (h *History) Points(s Stat, from, to int64) []Point {
	return pointsAfter(h.series[s], from, to)
}

// Throttles returns the throttle moments with from <= T <= to.
func (h *History) Throttles(from, to int64) []Throttle {
	return throttlesAfter(h.throttles, from, to)
}

func (h *History) Last() int64 { return h.last }

func pointsAfter(p []Point, from, to int64) []Point {
	lo := sort.Search(len(p), func(i int) bool { return p[i].T >= from })
	hi := sort.Search(len(p), func(i int) bool { return p[i].T > to })
	if lo >= hi {
		return nil
	}
	return p[lo:hi]
}

func throttlesAfter(t []Throttle, from, to int64) []Throttle {
	lo := sort.Search(len(t), func(i int) bool { return t[i].T >= from })
	hi := sort.Search(len(t), func(i int) bool { return t[i].T > to })
	if lo >= hi {
		return nil
	}
	return t[lo:hi]
}

func pointsFrom(p []Point, cutoff int64) []Point {
	i := sort.Search(len(p), func(i int) bool { return p[i].T >= cutoff })
	rest := make([]Point, len(p)-i)
	copy(rest, p[i:])
	return rest
}

func throttlesFrom(t []Throttle, cutoff int64) []Throttle {
	i := sort.Search(len(t), func(i int) bool { return t[i].T >= cutoff })
	rest := make([]Throttle, len(t)-i)
	copy(rest, t[i:])
	return rest
}

// logDir is where gpu-log-lact writes its CSV files.
func logDir() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "gpu-log"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determining home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", "gpu-log"), nil
}

// prefill loads the log files that still cover the last maxHistory into h. A file that
// fails does not stop the others; all failures are returned joined.
func prefill(h *History, dir string, vramRatio float64, now time.Time) error {
	paths, err := filepath.Glob(filepath.Join(dir, "lact-*.csv"))
	if err != nil {
		return fmt.Errorf("searching %s for logs: %w", dir, err)
	}
	// The file name starts with the log's start time, so the names are in time order.
	slices.Sort(paths)

	from := now.Add(-maxHistory)
	var errs []error
	for _, path := range paths {
		fi, err := os.Stat(path)
		if err != nil {
			errs = append(errs, fmt.Errorf("reading %s: %w", path, err))
			continue
		}
		// A file the logger has not touched for maxHistory cannot hold anything we need.
		if fi.ModTime().Before(from) {
			continue
		}
		if err := prefillLog(h, path, fi, vramRatio, from, now); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func prefillLog(h *History, path string, fi os.FileInfo, vramRatio float64, from, to time.Time) (err error) {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("opening %s: %w", path, err)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing %s: %w", path, closeErr))
		}
	}()

	// The logger appends while we read, so only the size Stat found is read.
	size := fi.Size()
	r := bufio.NewReader(io.LimitReader(f, size))
	header, err := r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("reading the header of %s: %w", path, err)
	}
	if header == "" {
		return nil // An empty file has no rows at all.
	}
	columns := splitLogLine(header)

	// Only the tail of a big file can hold the last maxHistory. Seeking drops whatever r
	// had buffered, so start a new reader and skip the row the seek landed in.
	if start := size - tailBytes; start > int64(len(header)) {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return fmt.Errorf("seeking in %s: %w", path, err)
		}
		r = bufio.NewReader(io.LimitReader(f, size-start))
		if _, err := r.ReadString('\n'); err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("skipping to the last rows of %s: %w", path, err)
		}
	}

	samples, err := parseLog(r, columns, vramRatio, from, to)
	if err != nil {
		return fmt.Errorf("parsing %s: %w", path, err)
	}
	for _, s := range samples {
		h.Add(s)
	}
	return nil
}

// parseLog reads the rows of one log file. Rows it cannot use are skipped, not errors.
func parseLog(r io.Reader, columns []string, vramRatio float64, from, to time.Time) ([]Sample, error) {
	fields := make([]*logField, len(columns))
	for i, name := range columns {
		if f, ok := logFieldFor(name, vramRatio); ok {
			fields[i] = &f
		}
	}

	var samples []Sample
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("reading a row: %w", err)
		}
		if err != nil {
			break // Without a trailing newline the row is still being written.
		}
		if s, ok := parseLogLine(strings.TrimRight(line, "\r\n"), fields, from, to); ok {
			samples = append(samples, s)
		}
	}
	return samples, nil
}

// logField describes what one CSV column contributes to a sample. convert is nil when
// the logged value is the value to record.
type logField struct {
	stat       Stat
	isThrottle bool
	convert    func(float64) float64
}

func logFieldFor(name string, vramRatio float64) (logField, bool) {
	switch name {
	case "throttle":
		return logField{isThrottle: true}, true
	case "temp_gpu":
		return logField{stat: Stat{Kind: "Temperature", Name: "GPU"}}, true
	case "temp_hotspot":
		return logField{stat: Stat{Kind: "Temperature", Name: "GPU Hotspot"}}, true
	case "temp_vram":
		return logField{stat: Stat{Kind: "Temperature", Name: "VRAM"}}, true
	case "voltage_mv":
		return logField{stat: Stat{Kind: "GpuVoltage"}}, true
	case "power_w":
		return logField{stat: Stat{Kind: "PowerCurrent"}}, true
	case "power_cap_w":
		return logField{stat: Stat{Kind: "PowerCap"}}, true
	case "clk_gpu":
		return logField{stat: Stat{Kind: "GpuClock"}}, true
	case "clk_vram":
		return logField{stat: Stat{Kind: "VramClock"}, convert: func(v float64) float64 { return v * vramRatio }}, true
	case "fan_rpm":
		return logField{stat: Stat{Kind: "FanRpm"}}, true
	case "fan_pwm":
		return logField{stat: Stat{Kind: "FanPwm"}, convert: func(v float64) float64 { return v / 255 * 100 }}, true
	case "busy_pct":
		return logField{stat: Stat{Kind: "GpuUsage"}}, true
	case "vram_used_mib":
		return logField{stat: Stat{Kind: "VramUsed"}}, true
	}
	if m := vramChipColumnRe.FindStringSubmatch(name); m != nil {
		side := "Front"
		if m[2] == "back" {
			side = "Back"
		}
		return logField{stat: Stat{Kind: "Temperature", Name: "VRAM Chip " + m[1] + " (" + side + ")"}}, true
	}
	return logField{}, false
}

func parseLogLine(line string, fields []*logField, from, to time.Time) (Sample, bool) {
	cells := strings.Split(line, ",")
	if len(cells) != len(fields) {
		return Sample{}, false
	}
	ts, err := time.ParseInLocation(logTimeLayout, cells[0], time.Local)
	if err != nil {
		return Sample{}, false // A repeated header line.
	}
	if ts.Before(from) || ts.After(to) {
		return Sample{}, false
	}

	s := Sample{Time: ts, Values: make(map[Stat]float64)}
	for i, f := range fields[1:] {
		if f == nil {
			continue // An ignored column.
		}
		cell := cells[i+1]
		if f.isThrottle {
			for _, reason := range strings.Split(cell, "|") {
				if reason != "" {
					s.Throttles = append(s.Throttles, reason)
				}
			}
			slices.Sort(s.Throttles)
			continue
		}
		if cell == "" {
			continue // No value: never record 0.
		}
		v, err := strconv.ParseFloat(cell, 64)
		if err != nil {
			continue
		}
		if f.convert != nil {
			v = f.convert(v)
		}
		s.Values[f.stat] = v
	}
	return s, true
}

// splitLogLine splits a plain CSV line; the format never quotes.
func splitLogLine(line string) []string {
	return strings.Split(strings.TrimRight(line, "\r\n"), ",")
}

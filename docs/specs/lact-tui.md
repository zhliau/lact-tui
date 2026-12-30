# lact-tui

A read-only terminal UI (Go, Bubble Tea v2) that reproduces the user's LACT "historical graphs" window.
It reads the graph layout from LACT's `~/.config/lact/ui.yaml`, polls the LACT daemon over
`/run/lactd.sock`, and prefills the graphs from the CSV logs written by the user's `gpu-log-lact` service.

Rules for every task:

- One flat `package main`. Only these modules may be imported besides the standard library:
  `charm.land/bubbletea/v2` (as `tea`), `charm.land/lipgloss/v2`, `go.yaml.in/yaml/v3`,
  `github.com/charmbracelet/x/ansi`. Do not edit go.mod or go.sum.
- Only ever send the daemon requests `list_devices`, `device_info` and `device_stats`. Never a `set_*` request.
- Never write to ui.yaml or to the logs.
- Wrap errors with context (`fmt.Errorf("...: %w", err)`). Never discard an error silently.
- `./verify.sh` runs `gofmt -w` itself, so do not spend time on formatting or trailing newlines. Comments only where the logic is not self-evident.
- Write only the tests a task lists.
- Verify command for every task: `./verify.sh`

## Task 1: Stats and ui.yaml

Files: create `stat.go`, `config.go`, `config_test.go`.

`stat.go`:

```go
// Stat identifies one graphable value. Name is only set for kinds that have several sensors.
type Stat struct{ Kind, Name string }
func (s Stat) Unit() string     // see table; unknown kind: ""
func (s Stat) Precision() int   // decimals; unknown kind: 0
func (s Stat) Label() string
func (s Stat) ShowPeak() bool   // false for VramSize and PowerCap, else true
```

| Kind | Label | Unit | Precision |
|---|---|---|---|
| GpuClock | GPU | MHz | 0 |
| GpuTargetClock | GPU target | MHz | 0 |
| VramClock | VRAM | MHz | 0 |
| Clockspeed | the Name | MHz | 0 |
| GpuUsage | Usage | % | 0 |
| Temperature | the Name | °C | 0 |
| FanRpm | Fan | RPM | 0 |
| FanPwm | Fan | % | 0 |
| PowerCurrent | Draw | W | 1 |
| PowerAverage | Draw (avg) | W | 1 |
| PowerCap | Cap | W | 0 |
| Power | the Name | W | 1 |
| VramSize | VRAM size | MiB | 0 |
| VramUsed | VRAM used | MiB | 0 |
| GttSize | GTT size | MiB | 0 |
| GttUsed | GTT used | MiB | 0 |
| GpuVoltage | GPU | mV | 0 |
| Voltage | the Name | mV | 0 |

Unknown kinds: Label is the Kind, plus " " + Name if Name is set.

`func plotLabels(stats []Stat) (title string, labels []string)`:
- If there are at least 2 stats and all are Temperature with names of the form `VRAM Chip <id> (<side>)` with the
  same side (e.g. `VRAM Chip A0 (Front)`), title is `VRAM chips (Front)` and the labels are just the ids (`A0`).
- Otherwise labels are each stat's Label(), and title is the distinct group names in order of first
  appearance, joined with " / ". Groups: clocks -> "Clocks", Temperature -> "Temperature", FanRpm/FanPwm -> "Fan",
  power kinds -> "Power", VramSize/VramUsed/GttSize/GttUsed -> "Memory", voltage kinds -> "Voltage",
  GpuUsage -> "Usage", unknown -> the Kind.
- Empty input: title "Empty graph", labels nil.

`config.go`:

```go
type Config struct {
	SelectedGPU string
	Period      time.Duration // plots_time_period, seconds
	PerRow      int           // plots_per_row
	Poll        time.Duration // stats_poll_interval_ms
	Plots       map[string][][]Stat // gpu id -> plots
}
func configPath() (string, error)          // $XDG_CONFIG_HOME/lact/ui.yaml, else os.UserHomeDir()/.config/lact/ui.yaml
func loadConfig(path string) (Config, error)
func parseConfig(raw []byte) (Config, error)
func (c Config) PlotsFor(gpuID string) [][]Stat // defaultPlots() if the gpu has no entry or no plots
func defaultPlots() [][]Stat
```

The YAML looks like this. Named stats are custom-tagged scalars, the others plain strings:

```yaml
selected_gpu: 10DE:2204-10DE:1454-0000:2b:00.0
plots_time_period: 1200
plots_per_row: 2
stats_poll_interval_ms: 500
gpus:
  10DE:2204-10DE:1454-0000:2b:00.0:
    plots:
    - - !Temperature GPU
      - !Temperature GPU Hotspot
    - - PowerCurrent
      - PowerCap
```

Implement `UnmarshalYAML(node *yaml.Node) error` on `*Stat`: the node must be a scalar, else return an error with
`node.Line`. A tag starting with "!" but not "!!" gives Kind = tag without the "!", Name = node.Value.
Otherwise Kind = node.Value.

defaultPlots (same as LACT; charts hide stats the GPU does not have): [Temperature GPU, Temperature GPU Hotspot,
Temperature VRAM, Temperature edge, Temperature junction, Temperature mem], [GpuClock, GpuTargetClock, VramClock],
[FanPwm, FanRpm], [PowerAverage, PowerCurrent, PowerCap].

Edge cases:
- ui.yaml does not exist (`errors.Is(err, fs.ErrNotExist)`): loadConfig returns the defaults and no error.
  Any other read error, or invalid YAML: return the error, wrapped with the path.
- Empty file: defaults.
- Defaults: Period 60 s, PerRow 2, Poll 500 ms. Clamp Period to 10 s..3 h, PerRow to 1..8, Poll to 250 ms..5 s.
  A missing or zero value means the default, not the clamp minimum.
- Unknown stat kinds are kept, not an error (a newer LACT may add some).

Tests (config_test.go), exactly these:
1. `TestParseConfig`: the YAML above gives the exact Config, including Stat{"Temperature", "GPU Hotspot"} and Stat{"PowerCurrent", ""}.

Verify: `./verify.sh`

## Task 2: Daemon client

File: create `lactd.go`. Uses `Stat` from stat.go.

Protocol: newline-delimited JSON over a unix stream socket, one response line per request line.
Request `{"command":"list_devices"}` or `{"command":"device_stats","args":{"id":"<gpu id>"}}`.
`device_info` must be sent as `{"command":"device_info","args":{"id":"<gpu id>","include_api_info":false}}`: without that field the
daemon also probes Vulkan and OpenCL, which takes about 5 seconds. `include_api_info` belongs to device_info only.
The data of list_devices is an array: `[{"id":"...","name":"...","device_type":"Dedicated"}]`. No other shape exists.
Success `{"status":"ok","data":...}`. Failure `{"status":"error","data":{"description":"Controller 'x' not found","source":null}}`.

```go
const socketPath = "/run/lactd.sock"

type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Sample is every stat read at one moment.
type Sample struct {
	Time      time.Time
	Values    map[Stat]float64
	Throttles []string // sorted throttle reasons, empty when not throttling
}

// Client is not safe for concurrent use.
type Client struct { path string; conn net.Conn; r *bufio.Reader }
func NewClient(path string) *Client
func (c *Client) Close() error                       // nil when not connected
func (c *Client) Devices() ([]Device, error)
func (c *Client) VramClockRatio(id string) (float64, error) // device_info -> data.drm_info.vram_clock_ratio
func (c *Client) Stats(id string, vramRatio float64) (Sample, error)
```

A private `request(command, id string, out any) error` connects lazily (`net.DialTimeout("unix", ..., 5s)`), sets a
5 s deadline on the connection for each request, writes, reads one line and decodes it.

device_stats `data` fields to decode (all numbers can be null or missing: use `*float64`; use float64 for all numbers):
`temps` map name -> {`current`}; `voltage` {`gpu`, `sensors` map}; `clockspeed` {`gpu_clockspeed`,
`target_gpu_clockspeed`, `vram_clockspeed`, `sensors` map}; `power` {`current`, `average`, `cap_current`, `sensors` map};
`fan` {`pwm_current`, `speed_current`}; `vram` {`total`, `used`, `gtt_total_usable`, `gtt_used`} in bytes;
`busy_percent`; `throttle_info` map reason -> list of strings (can be null).

Mapping: temps -> Temperature(name); sensors -> Voltage(name), Clockspeed(name), Power(name);
gpu_clockspeed -> GpuClock; target_gpu_clockspeed -> GpuTargetClock; vram_clockspeed * vramRatio -> VramClock;
voltage.gpu -> GpuVoltage; current -> PowerCurrent; average -> PowerAverage; cap_current -> PowerCap;
pwm_current / 255 * 100 -> FanPwm; speed_current -> FanRpm; busy_percent -> GpuUsage; vram and gtt bytes / 1048576 ->
VramSize, VramUsed, GttSize, GttUsed. Throttles = the sorted keys of throttle_info. Time = time.Now() after the reply.

Edge cases:
- Null or missing value: leave the stat out of Values. Never record 0 for it.
- Any dial, write, read, timeout or JSON decode failure: close the connection and set conn and r to nil, so the next
  request reconnects and can never read a stale reply. Return the original error (joined with a close error, if any, via errors.Join).
- `status` is "error": return an error containing the description; keep the connection open.
- Any other status: an error, and drop the connection.
- `drm_info` or `vram_clock_ratio` null or missing: ratio 1.0, no error.

Tests: none.

Verify: `./verify.sh`

## Task 3: History and log prefill

Files: create `history.go`, `history_test.go`. Uses `Stat` and `Sample`.

```go
const maxHistory = 3 * time.Hour

type Point struct { T int64; V float64 }        // T is unix milliseconds
type Throttle struct { T int64; Reasons []string }

type History struct {
	series    map[Stat][]Point // each ascending by T
	throttles []Throttle       // ascending by T, only moments with at least one reason
	last      int64            // newest sample time, 0 when empty
}
func NewHistory() *History
func (h *History) Add(s Sample)
func (h *History) Points(s Stat, from, to int64) []Point   // sub-slice with from <= T <= to, by binary search
func (h *History) Throttles(from, to int64) []Throttle     // same
func (h *History) Last() int64

func logDir() (string, error)  // $XDG_STATE_HOME/gpu-log, else os.UserHomeDir()/.local/state/gpu-log
func prefill(h *History, dir string, vramRatio float64, now time.Time) error
func parseLog(r io.Reader, columns []string, vramRatio float64, from, to time.Time) ([]Sample, error)
```

Add ignores a sample whose time is not later than `last`. After adding, drop points older than `last - maxHistory`
from that sample's series and from throttles; only trim once the oldest entry is more than 1 minute past the limit, and
copy the remainder into a new slice, so memory does not grow and trimming is not done on every sample.
Series that got no value in this sample are left alone (Points filters by time).

The logs are `lact-YYYYMMDD-HHMMSS.csv`, 1 row per second, up to hundreds of MB. The name is the start time, so
sorting by name sorts by time. The first line of each file is the header:

```
timestamp,temp_gpu,temp_hotspot,temp_vram,vram_chip_max,vram_chip_max_id,voltage_mv,power_w,power_cap_w,clk_gpu,clk_vram,fan_rpm,fan_pwm,busy_pct,vram_used_mib,pstate_core,pstate_mem,throttle,vram_A0_front,vram_A0_back,...
2026/12/29 17:40:58.080,44.0,55.0,50.0,62.0,F1_front,975,245.376,300.0,1920,9501,869,86,100,18308,2,2,SW_POWER_CAP,52.0,54.0,...
```

Timestamps are local time: `time.ParseInLocation("2006/01/02 15:04:05.000", v, time.Local)`.
Columns map by name, not position: temp_gpu, temp_hotspot, temp_vram -> Temperature "GPU", "GPU Hotspot", "VRAM";
voltage_mv -> GpuVoltage; power_w -> PowerCurrent; power_cap_w -> PowerCap; clk_gpu -> GpuClock;
clk_vram * vramRatio -> VramClock; fan_rpm -> FanRpm; fan_pwm / 255 * 100 -> FanPwm; busy_pct -> GpuUsage;
vram_used_mib -> VramUsed; `vram_<id>_front` / `vram_<id>_back` with a two-character id (such as A0) ->
Temperature "VRAM Chip <id> (Front)" / "(Back)"; throttle: reasons separated by "|", sorted. All other columns are ignored.

prefill: glob `lact-*.csv` in dir, sort by name, and use the files whose modification time is not before
`now - maxHistory`. Process them oldest first. For each: read the header line, then seek to
`max(end of header line, size - 512 bytes * 10800)` so that only the tail of a big file is read; when that lands beyond the
header, discard up to the next newline. Feed the rest to parseLog with from = now - maxHistory, to = now, and Add every sample.
Split plain lines on "," (the format never quotes). Close every file.

Edge cases:
- No log directory or no files: return nil, history stays empty.
- Read only up to the size found by Stat (io.LimitReader); the logger appends while we read. A last line without a
  trailing newline is incomplete: ignore it.
- Rows with a wrong number of fields, an unparsable timestamp (a repeated header is one), or a time outside from..to: skip the row.
- Empty or unparsable cell: leave that stat out of the sample. Never record 0.
- An empty file (no header line): skip the file.
- One file failing with an I/O error: continue with the others and return all errors joined with errors.Join.

Tests (history_test.go), exactly these:
1. `TestParseLog`: a header with timestamp, temp_hotspot, fan_pwm, throttle, vram_C0_front, vram_F1_back, and rows: a good one
   (fan_pwm 51 gives 20 %, two throttle reasons, vram_C0_front empty and therefore absent), one before `from`, one repeated header,
   one with too few fields, and a last line without newline. Expect exactly the one good sample.
2. `TestHistoryTrim`: add samples one second apart spanning maxHistory + 10 minutes; Points over everything holds nothing older than
   maxHistory + 1 minute (+ 1 second) before the last, and an older sample passed to Add afterwards is ignored.

Verify: `./verify.sh`

## Task 4: Chart

Task 6 replaces this task's braille glyphs, y scale, cell colour rule and throttle colours.

Files: create `chart.go`, `chart_test.go`. Uses `Stat`, `plotLabels`, `History`.

```go
type ChartOptions struct {
	Width, Height int   // outer size in cells, including the border
	From, To      int64 // unix ms, the visible time range
	Details       bool  // legend also shows peak and average
	Focused       bool
}
func renderChart(h *History, stats []Stat, o ChartOptions) string
```

Returns exactly Height lines, each exactly Width cells wide (measure with `ansi.StringWidth`). If Width < 24 or
Height < 6, return a block of that size filled with spaces (empty string if either is <= 0).

Layout from top to bottom:
1. Border top `╭─ <title> ───╮`; sides `│`; bottom `╰───╯`. Border colour #5f5f87, or #87d7ff when Focused.
   A title that does not fit is cut with `ansi.Truncate(..., "…")`.
2. Legend: per stat `● <label> <value><unit>`, "●" in the series colour, value = last visible point, with Precision() decimals.
   A space comes before the unit except for "%" and "°C". With Details, append ` ↑<peak>` (only if ShowPeak()) and ` ø<average>`
   over the visible points. Stats without visible points are left out before anything else, as in LACT (title, legend and colour indexes only count the rest). If any throttle entry is visible, add an item
   `■ <distinct reasons joined with ", ">` with "■" in #d75f5f. Items are separated by two spaces and wrapped onto new lines when the
   next one does not fit; an item wider than the line is truncated. The legend takes at most (Height - 5) lines and always leaves at
   least 2 plot rows; extra lines are dropped, and then the last shown line ends in "…".
3. Plot rows, with a y-axis label column on the left.
4. One row of time labels: From on the left, the middle, To on the right, as local `15:04:05`, placed under the plot area.
   Skip the middle one when plot width < 30, and the right one when plot width < 18.

Scale: y runs from 0 to max(100, highest visible value of any stat in this chart). (LACT does the same.) Labels are right-aligned
integers at the top plot row (max), the bottom row (0), and the middle row (max/2) if there are at least 5 plot rows; one space
separates them from the plot. Axis labels are #8a8a8a.

Plot: a braille grid, each cell 2 dots wide and 4 high (U+2800 plus bits; left column top to bottom 0x01 0x02 0x04 0x40,
right column 0x08 0x10 0x20 0x80). Map a point to dot x = round((T-From)/(To-From)*(dotsW-1)), y = round((1-V/max)*(dotsH-1)), clamped.
Join consecutive points of a series with a straight (Bresenham) line, unless they are more than 10 seconds apart: then leave the gap.
A lone point draws one dot. A cell shared by several series combines the dots and takes the colour of the series drawn last.
Draw stats in order. Empty cells are spaces.

Throttle shading: plot columns containing a throttle entry get background #3a1c1c over the full plot height.

Series colours, by index (wrap around): #e6194b #3cb44b #ffe119 #0082c8 #f58230 #911eb4 #46f0f0 #f032e6 #d2f53c #fabebe #008080
#e6beff #aa6e28 #fffac8 #800000 #aaffc3 #808000 #ffd7b4 #000080 #808080.

Use `lipgloss.NewStyle().Foreground(lipgloss.Color("#e6194b")).Background(...).Render(s)`; group neighbouring cells with the same colours
into one Render call. Create the styles once, not for each cell.

Edge cases:
- No visible data at all: same frame and axes, with `no data` centred in the plot, and the title of the full stats list. Empty `stats` likewise.
- To <= From: treat as no data; never divide by zero.
- NaN, infinite or negative values: skip NaN and infinite points; clamp negative ones to the bottom.

Tests (chart_test.go), exactly these:
1. `TestChartSize`: for sizes 24x6, 40x10, 81x15 and 200x50, with 0, 1 and 12 stats, with and without data, Details on and off: the
   line count is Height and every line's ansi.StringWidth is Width.
2. `TestChartGap`: one series at value 50 with two runs of points separated by a 60 s gap in a 120 s range; in the
   stripped output (`ansi.Strip`) at least one plot column between the two runs has no braille.

Verify: `./verify.sh`

## Task 5: UI and main

Files: create `ui.go`; replace `main.go`. Uses everything above.

`main.go`:
- Flags: `-gpu <id>`, `-config <path>` (default configPath()), `-no-history`. Unexpected positional arguments: usage, exit 2.
- Load the config, list devices, pick the GPU: `-gpu` if given (error listing the available ids if unknown), else
  config SelectedGPU if present in the list, else the first. No devices: error.
- Get the VRAM clock ratio, then prefill unless `-no-history`. Prefill only when the daemon lists exactly one device, because the logs do
  not say which GPU they belong to. A prefill error is not fatal: pass its text to the model as a notice.
- Run `tea.NewProgram(model).Run()`. Every fatal error: `lact-tui: <error>` on stderr, exit 1. A failure to reach the daemon also
  adds the hint `is lactd running? (systemctl status lactd)`. Do not close the client: a poll may still be using it when the
  UI quits, and the process exit closes the socket.

`ui.go`: `type model struct` with a pointer receiver, implementing `Init() tea.Cmd`, `Update(tea.Msg) (tea.Model, tea.Cmd)`, `View() tea.View`.

Polling: Init polls at once. The poll command calls `client.Stats(id, ratio)` and returns `statsMsg{sample Sample; err error}`.
Only when that message arrives, schedule the next poll with `tea.Tick(poll, ...)`, so there is never more than one request in flight.
Success: history.Add, clear the error. Failure: keep the graphs, store the error, keep polling (the client reconnects itself).

Visible range: To = history.Last() (time.Now() if it is 0), From = To - period. Pausing stores To; samples are still collected.

Screen: one header line, the grid, one footer line.
- Header: `<gpu name>  ·  last <period>`, then `  ·  PAUSED` when paused, then `  ·  disconnected: <error>` in #ff5f5f when polling
  fails, then the notice in #ffaf5f if there is one. Period text: `10s`, `5m`, `1h`, `1h30m` (drop zero parts). Replace newlines in errors by spaces.
- Footer in #8a8a8a: `←↑↓→ select  enter zoom  +/- time  space pause  i details  q quit`.
- Both are cut to the window width with ansi.Truncate.
- Grid: columns = min(PerRow, max(1, width/40)), rows = ceil(plots/columns). The height available is H = window height - 2.
  Visible rows = H / 12, at least 1 and at most rows. They share H completely: each is H / visible high, and the first
  H % visible rows on screen are one line higher. Column widths split the window width,
  with the remainder going to the first columns. Show the visible rows from a scroll offset; the row of
  the focused chart is always visible. Fill the remaining lines with blanks, so the output is always exactly the window size.
  Join a row with `lipgloss.JoinHorizontal(lipgloss.Top, ...)`. A missing chart in the last row is left blank.
- Zoomed: only the focused chart, width x H.
- The view sets `AltScreen = true`, `MouseMode = tea.MouseModeCellMotion`, `WindowTitle = "lact-tui"`.

Keys (`tea.KeyPressMsg`, use `msg.String()`): `q`, `ctrl+c` quit; `esc` leaves zoom, otherwise nothing; `enter` or `f` toggles zoom;
arrows or `h` `j` `k` `l` move the focus (left/right by one chart, up/down by one row, never out of range);
`space` toggles pause; `i` toggles details; `+` or `=` lengthens and `-` shortens the time range.
`tea.MouseWheelMsg`: `msg.Button == tea.MouseWheelUp` / `tea.MouseWheelDown` moves like up/down.
Time steps: 1m, 5m, 10m, 20m, 1h, 3h; from a value in between, go to the next larger or smaller step. Stop at the ends.

Edge cases:
- Before the first tea.WindowSizeMsg, or when width or height is < 1: empty content, no panic.
- Height below 3 or a tiny width: no panic, no negative sizes.
- Zero plots: show `no graphs configured in LACT` in the grid area; focus keys and zoom do nothing.

Tests: none (checked by running it).

Verify: `./verify.sh`

## Task 6: Solid glyphs, automatic scale, throttle colours

Files: change `chart.go` and `chart_test.go`. Create `throttle.go` and `throttle_test.go`. Nothing else.

**Glyphs.** Replace the braille cells with sextants: each cell is 2 dots wide and 3 high, so dotsH = plotRows*3. Reason: Alacritty
draws sextants itself, without gaps, but takes braille from a font. Bits: top-left 1, top-right 2, middle-left 4,
middle-right 8, bottom-left 16, bottom-right 32.

`func sextant(bits byte) rune`: 0 -> ' ', 21 -> '▌' (U+258C), 42 -> '▐' (U+2590), 63 -> '█' (U+2588); any other v in 1..62 ->
0x1FB00 + v - 1, minus 1 if v > 21, and minus 1 more if v > 42. So 1 -> U+1FB00 and 62 -> U+1FB3B.

**Cell colour.** Keep one owner per dot in a flat slice of dotsW*dotsH ints (-1 = empty): the series that drew the dot last. No maps per cell. For
each cell, count the dots of each owner among its six dots (a small loop; no map). "First" is the owner with the most dots, "second" the
next one; on a tie the later series ranks higher.
- All six dots set, by two or more owners: the glyph is the dots of the first owner in its colour, and the background is the colour of the second
  owner. (The cell is full, so no throttle shading would be visible anyway.) Dots of a third owner show the second's colour.
- Otherwise: the glyph is all set dots in the first owner's colour, on the column's throttle shading.

**Scale.** The y axis runs from 0 to `niceMax(highest visible value)`; the fixed minimum of 100 goes away.
`func niceMax(v float64) float64`: the smallest of 1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10 times a power of ten that is >= v. For v <= 0, NaN or
infinite: 10. Compare with a relative tolerance of 1e-9, so that 300 gives 300 and not 400.
Axis labels: format with `strconv.FormatFloat(math.Round(x*100)/100, 'f', -1, 64)`, so 25 has the middle label 12.5. The label column is as wide as the
widest of the labels shown. The middle label must sit at the dot row of max/2: use plot row `plotRows/2`, as now.

**Throttle colours** (`throttle.go`):

```go
type throttleKind uint8 // bit set
const (
	throttlePower throttleKind = 1 << iota
	throttleThermal
	throttleOther
)
func throttleKinds(reasons []string) throttleKind
func shadeColorFor(k throttleKind) string // "#rrggbb", "" for 0
```

Classify each reason case-insensitively: contains "power", or equals pl1, pl2 or pl4 -> power; contains "therm" or "temp", or equals
prochot -> thermal; anything else -> other. `HW_SLOWDOWN` is an umbrella flag that NVIDIA sets together with the specific reason: ignore it when the
same moment also has a thermal or power reason other than SW_POWER_CAP; else it counts as other.
Examples: SW_POWER_CAP -> power. HW_SLOWDOWN + HW_THERMAL_SLOWDOWN -> thermal. HW_SLOWDOWN + HW_THERMAL_SLOWDOWN + SW_POWER_CAP -> power|thermal.
HW_SLOWDOWN + HW_POWER_BRAKE_SLOWDOWN -> power. HW_SLOWDOWN + SW_POWER_CAP -> power|other. HW_SLOWDOWN -> other.

Background colours: power #14305c, thermal #6a1a1a, other #3c3c3c. For several kinds, blend: average each RGB channel over the kinds
present (integer division), so power|thermal is #3f253b.

A plot column's kind is the OR of all throttle entries that fall in it, and its background is shadeColorFor(kind).

Legend: replace the single throttle item by one item for each kind visible anywhere in the range, in the order power, thermal, other:
`■ Power limit` with "■" in #5f87d7, `■ Thermal limit` in #d75f5f, `■ Other limit` in #a8a8a8. With Details, append the distinct
reasons of that kind in parentheses, e.g. `■ Power limit (SW_POWER_CAP)`; an ignored HW_SLOWDOWN is not listed. If at least one plot column has
more than one kind, add `■ Overlap` in #af5fd7 at the end.

Delete code that is no longer used (brailleBits, shadeColor, throttleColor, distinctReasons).

Edge cases:
- Empty reasons: kind 0, no shading.
- All values 0: scale 0..10, line on the bottom.
- Everything Task 4 says about exact chart size, NaN, gaps and no data still holds.

Tests, exactly these:
1. chart_test.go `TestChartGap`: adapt so that it looks for plot glyphs (U+1FB00..U+1FB3B, ▌, ▐, █) instead of braille.
2. chart_test.go `TestSextant`: 0, 1, 20, 21, 22, 41, 42, 43, 62, 63 -> ' ', U+1FB00, U+1FB13, ▌, U+1FB14, U+1FB27, ▐, U+1FB28, U+1FB3B, █.
3. chart_test.go `TestNiceMax`: 0->10, 36->40, 72->80, 100->100, 300->300, 876->1000, 9501->10000, 18368->20000.
4. throttle_test.go `TestThrottleKinds`: the six examples above, and shadeColorFor(power|thermal) == "#3f253b".

Verify: `./verify.sh`

## Task 7: Selectable glyph style

Files: change `chart.go`, `chart_test.go`, `ui.go`, `main.go`, `throttle.go`. Nothing else. `throttleColumnKinds` takes plotW and uses the cell width of `o.Glyphs`.

The plot can be drawn with one of four glyph styles, chosen with a flag and cycled with a key. Reason: sextants need a
terminal or font that has them; quadrants and half blocks are in every font, and braille has the finest grid.

In `chart.go`:

```go
type glyphStyle int

const (
	glyphSextant glyphStyle = iota // the zero value, the default
	glyphBraille
	glyphQuadrant
	glyphHalfBlock
)

var glyphNames = [...]string{"sextant", "braille", "quadrant", "halfblock"}

func parseGlyphStyle(s string) (glyphStyle, error)   // exact name from glyphNames; else error listing the four names
func (g glyphStyle) String() string                  // its name
func (g glyphStyle) cellDots() (w, h int)            // dots per cell
func (g glyphStyle) bit(dx, dy int) uint8            // bit of the dot at column dx, row dy (0 = top) of a cell
func (g glyphStyle) glyph(bits uint8) rune           // 0 -> ' ' for every style
```

| Style | Dots w×h | Bits (dx,dy) | Glyph |
|---|---|---|---|
| sextant | 2×3 | as now (sextantBits) | `sextant(bits)` as now |
| braille | 2×4 | (0,0) 0x01, (0,1) 0x02, (0,2) 0x04, (1,0) 0x08, (1,1) 0x10, (1,2) 0x20, (0,3) 0x40, (1,3) 0x80 | U+2800 + bits |
| quadrant | 2×2 | (0,0) 1, (1,0) 2, (0,1) 4, (1,1) 8 | index into `" ▘▝▀▖▌▞▛▗▚▐▜▄▙▟█"` (as runes) |
| halfblock | 1×2 | (0,0) 1, (0,1) 2 | `' ', '▀', '▄', '█'` |

Add `Glyphs glyphStyle` to `ChartOptions`. `renderChart` uses its cell size everywhere it now assumes 2×3 (dotsW, dotsH,
the per-cell loop) and `bit`/`glyph` instead of `sextantBits`/`sextant`. The "all dots set" test of the two-colour cell
becomes "all bits of the style set" ((1 << (w*h)) - 1). `cellBits` becomes `[]uint8`; `cellOwners` takes `[]uint8`.
Everything else Task 6 says about cell colours, scale and throttle shading stays.

In `ui.go`: add a `glyphs glyphStyle` field to the model, set from a new last parameter of the model constructor, and pass it in
`ChartOptions`. Key `g` cycles sextant -> braille -> quadrant -> halfblock -> sextant. Footer text becomes
`"←↑↓→ select  enter zoom  +/- time  space pause  i details  g glyphs  q quit"`.

In `main.go`: flag `-glyphs` (string, default "sextant", help "plot glyphs: sextant, braille, quadrant or halfblock"). Parse it
with `parseGlyphStyle` before anything talks to the daemon; on error print `lact-tui: <error>` to stderr and exit 2. Add
`[-glyphs style]` to the usage line.

Edge cases:
- An unknown `-glyphs` value: the error above, exit 2, no connection to the daemon.
- Every size rule of Task 4 (exact Width × Height output, small sizes) holds for every style.
- A full braille or quadrant cell with two owners uses the same two-colour rule as sextants.

Tests, exactly these:
1. chart_test.go `TestChartSize`: run its existing cases once for each of the four styles.
2. chart_test.go `TestGlyph`: braille 0x47 -> '⡇', braille 0xFF -> '⣿', braille 0 -> ' ', quadrant 6 -> '▞', quadrant 15 -> '█',
   halfblock 1 -> '▀', halfblock 2 -> '▄', and braille bit(0,3) == 0x40.
3. chart_test.go `TestParseGlyphStyle`: every name in glyphNames round-trips through String(); "" and "Braille" return an error.

Verify: `./verify.sh`

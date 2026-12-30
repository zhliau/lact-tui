package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	errorColor  = "#ff5f5f"
	noticeColor = "#ffaf5f"
	footerColor = "#8a8a8a"
)

const (
	// minChartHeight keeps a chart readable; below it the plot area would fit in
	// no more than a couple of text rows.
	minChartHeight = 12
	// minColumnWidth is the window width a chart column needs before another
	// column is added.
	minColumnWidth = 40

	noPlotsText = "no graphs configured in LACT"
	footerText  = "←↑↓→ select  enter zoom  +/- time  space pause  i details  g glyphs  q quit"
)

// timeSteps are the lengths of the time range the +/- keys step through.
var timeSteps = []time.Duration{
	time.Minute, 5 * time.Minute, 10 * time.Minute, 20 * time.Minute, time.Hour, 3 * time.Hour,
}

// statsMsg carries the result of one device_stats request.
type statsMsg struct {
	sample Sample
	err    error
}

// model is the whole application state.
type model struct {
	client  *Client
	gpuID   string
	gpuName string
	cfg     Config
	plots   [][]Stat
	hist    *History
	ratio   float64
	period  time.Duration
	glyphs  glyphStyle

	err      error
	notice   string
	paused   bool
	pausedTo int64 // the end of the range frozen when pausing
	details  bool
	zoomed   bool
	focus    int // index of the focused chart
	scroll   int // index of the first visible grid row

	width, height int
	sized         bool // a WindowSizeMsg has arrived
}

func newModel(c *Client, dev Device, cfg Config, h *History, ratio float64, notice string, glyphs glyphStyle) *model {
	if cfg.Period <= 0 {
		cfg.Period = defaultConfig().Period
	}
	if cfg.PerRow < 1 {
		cfg.PerRow = 1
	}
	if cfg.Poll <= 0 {
		cfg.Poll = defaultConfig().Poll
	}
	return &model{
		client:  c,
		gpuID:   dev.ID,
		gpuName: dev.Name,
		cfg:     cfg,
		plots:   cfg.PlotsFor(dev.ID),
		hist:    h,
		ratio:   ratio,
		period:  cfg.Period,
		glyphs:  glyphs,
		notice:  notice,
	}
}

// Init starts the polling: the first request goes out immediately.
func (m *model) Init() tea.Cmd {
	return m.poll()
}

// poll asks for one sample right away.
func (m *model) poll() tea.Cmd {
	c, id, ratio := m.client, m.gpuID, m.ratio
	return func() tea.Msg {
		s, err := c.Stats(id, ratio)
		return statsMsg{sample: s, err: err}
	}
}

// pollAfter asks for one sample after d. Scheduling the next poll from the
// statsMsg branch keeps at most one request in flight.
func (m *model) pollAfter(d time.Duration) tea.Cmd {
	c, id, ratio := m.client, m.gpuID, m.ratio
	return tea.Tick(d, func(time.Time) tea.Msg {
		s, err := c.Stats(id, ratio)
		return statsMsg{sample: s, err: err}
	})
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height, m.sized = msg.Width, msg.Height, true
		m.showFocus() // a smaller window must not push the focus out of sight
		return m, nil
	case statsMsg:
		if msg.err != nil {
			// The graphs stay as they are; the client reconnects by itself.
			m.err = msg.err
		} else {
			m.hist.Add(msg.sample)
			m.err = nil
		}
		return m, m.pollAfter(m.cfg.Poll)
	case tea.KeyPressMsg:
		return m, m.key(msg.String())
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			m.moveFocus(0, -1)
		case tea.MouseWheelDown:
			m.moveFocus(0, 1)
		}
		return m, nil
	}
	return m, nil
}

func (m *model) key(s string) tea.Cmd {
	switch s {
	case "q", "ctrl+c":
		return tea.Quit
	case "esc":
		m.zoomed = false
	case "enter", "f":
		if len(m.plots) > 0 {
			m.zoomed = !m.zoomed
		}
	case "left", "h":
		m.moveFocus(-1, 0)
	case "right", "l":
		m.moveFocus(1, 0)
	case "up", "k":
		m.moveFocus(0, -1)
	case "down", "j":
		m.moveFocus(0, 1)
	case "space":
		m.togglePause()
	case "i":
		m.details = !m.details
	case "g":
		m.glyphs = (m.glyphs + 1) % glyphStyle(len(glyphNames))
	case "+", "=":
		m.shiftPeriod(1)
	case "-":
		m.shiftPeriod(-1)
	}
	return nil
}

func (m *model) togglePause() {
	if m.paused {
		m.paused = false
		return
	}
	m.pausedTo = m.rangeEnd() // samples keep arriving while paused
	m.paused = true
}

// shiftPeriod moves the time range one step in dir, stopping at the ends of the
// step list. A range between two steps goes to the next larger or smaller one.
func (m *model) shiftPeriod(dir int) {
	if dir > 0 {
		for _, s := range timeSteps {
			if s > m.period {
				m.period = s
				return
			}
		}
		return
	}
	for i := len(timeSteps) - 1; i >= 0; i-- {
		if timeSteps[i] < m.period {
			m.period = timeSteps[i]
			return
		}
	}
}

// rangeEnd is the end of the visible time range in unix ms.
func (m *model) rangeEnd() int64 {
	if m.paused {
		return m.pausedTo
	}
	if t := m.hist.Last(); t != 0 {
		return t
	}
	return time.Now().UnixMilli()
}

// columns is the number of chart columns of the grid at the current window width.
func (m *model) columns() int {
	c := m.width / minColumnWidth
	if c < 1 {
		c = 1
	}
	return min(m.cfg.PerRow, c)
}

func (m *model) moveFocus(dx, dy int) {
	if len(m.plots) == 0 {
		return
	}
	next := m.focus + dx + dy*m.columns()
	next = max(0, min(next, len(m.plots)-1))
	m.focus = next
	m.showFocus()
}

// showFocus scrolls so that the row of the focused chart is visible.
func (m *model) showFocus() {
	g := m.grid()
	if g.rows == 0 || g.visible == 0 {
		return
	}
	row := m.focus / g.columns
	switch {
	case row < m.scroll:
		m.scroll = row
	case row >= m.scroll+g.visible:
		m.scroll = row - g.visible + 1
	}
	m.scroll = max(0, min(m.scroll, max(0, g.rows-g.visible)))
}

// gridLayout describes the grid of charts for the current window.
type gridLayout struct {
	columns, rows int
	heights       []int // height of every visible screen row, in cells
	visible       int   // number of rows shown at once
}

// grid computes the grid geometry. The height available is the window height
// less the header and the footer.
func (m *model) grid() gridLayout {
	cols := m.columns()
	g := gridLayout{columns: cols}
	if cols > 0 && len(m.plots) > 0 {
		g.rows = (len(m.plots) + cols - 1) / cols
	}
	available := m.height - 2
	if g.rows == 0 || available < 1 {
		return g
	}
	// At most available/minChartHeight rows are shown, and they share the whole
	// available height between them.
	g.visible = clamp(available/minChartHeight, 1, g.rows)
	base := available / g.visible
	remainder := available % g.visible
	g.heights = make([]int, g.visible)
	for i := range g.heights {
		g.heights[i] = base
		if i < remainder {
			g.heights[i]++ // The leftover lines go to the first rows on screen.
		}
	}
	return g
}

func (m *model) View() tea.View {
	v := tea.NewView(m.content())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "lact-tui"
	return v
}

// content renders the whole screen: one header line, the grid, one footer line.
func (m *model) content() string {
	if !m.sized || m.width < 1 || m.height < 1 {
		return ""
	}
	to := m.rangeEnd()
	lines := []string{m.header()}
	lines = append(lines, m.gridLines(to-m.period.Milliseconds(), to)...)
	lines = append(lines, m.footer())

	blank := strings.Repeat(" ", m.width)
	for len(lines) < m.height {
		lines = append(lines, blank)
	}
	return strings.Join(lines[:m.height], "\n")
}

func (m *model) header() string {
	s := m.gpuName + "  ·  last " + formatPeriod(m.period)
	if m.paused {
		s += "  ·  PAUSED"
	}
	if m.err != nil {
		s += lipgloss.NewStyle().Foreground(lipgloss.Color(errorColor)).
			Render("  ·  disconnected: " + oneLine(m.err.Error()))
	}
	if m.notice != "" {
		s += lipgloss.NewStyle().Foreground(lipgloss.Color(noticeColor)).
			Render("  ·  " + oneLine(m.notice))
	}
	return ansi.Truncate(s, m.width, "")
}

func (m *model) footer() string {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(footerColor)).
		Render(ansi.Truncate(footerText, m.width, ""))
}

// gridLines renders the grid, always exactly height-2 lines of width cells.
func (m *model) gridLines(from, to int64) []string {
	available := m.height - 2
	if available < 1 {
		return nil
	}
	blank := strings.Repeat(" ", m.width)
	g := m.grid()

	if len(m.plots) == 0 {
		lines := []string{padRight(ansi.Truncate(noPlotsText, m.width, ""), m.width)}
		for len(lines) < available {
			lines = append(lines, blank)
		}
		return lines[:available]
	}

	base := m.width / g.columns
	remainder := m.width % g.columns
	colWidth := func(c int) int {
		if c < remainder {
			return base + 1 // the remainder goes to the first columns
		}
		return base
	}

	out := make([]string, 0, available)
	if m.zoomed {
		out = append(out, strings.Split(m.chart(m.focus, m.width, available, from, to, true), "\n")...)
	} else {
		start := max(0, min(m.scroll, max(0, g.rows-g.visible)))
		for pos := 0; pos < g.visible; pos++ {
			r := start + pos
			if r >= g.rows {
				break
			}
			block := make([]string, 0, g.columns)
			for c := 0; c < g.columns; c++ {
				idx := r*g.columns + c
				w := colWidth(c)
				if idx >= len(m.plots) {
					// A missing chart of the last row is left blank.
					line := strings.Repeat(" ", w)
					block = append(block, strings.Repeat(line+"\n", g.heights[pos]-1)+line)
					continue
				}
				block = append(block, m.chart(idx, w, g.heights[pos], from, to, idx == m.focus))
			}
			out = append(out, strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, block...), "\n")...)
		}
	}

	lines := make([]string, 0, available)
	for _, line := range out {
		lines = append(lines, padRight(line, m.width))
	}
	for len(lines) < available {
		lines = append(lines, blank)
	}
	return lines[:available]
}

func (m *model) chart(idx, w, h int, from, to int64, focused bool) string {
	idx = max(0, min(idx, len(m.plots)-1))
	return renderChart(m.hist, m.plots[idx], ChartOptions{
		Width: w, Height: h, From: from, To: to,
		Details: m.details, Focused: focused, Glyphs: m.glyphs,
	})
}

// formatPeriod writes a duration without zero parts, as 10s, 5m, 1h or 1h30m.
func formatPeriod(d time.Duration) string {
	var b strings.Builder
	if h := int(d.Hours()); h > 0 {
		fmt.Fprintf(&b, "%dh", h)
	}
	if mi := int(d.Minutes()) % 60; mi > 0 {
		fmt.Fprintf(&b, "%dm", mi)
	}
	if s := int(d.Seconds()) % 60; s > 0 {
		fmt.Fprintf(&b, "%ds", s)
	}
	if b.Len() == 0 {
		return "0s"
	}
	return b.String()
}

// oneLine flattens an error or notice onto a single header line.
func oneLine(s string) string {
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
}

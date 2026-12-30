package main

import (
	"fmt"
	"math"
	mathbits "math/bits"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// seriesColors are the line and marker colours of the series, cycled through by
// index.
var seriesColors = [...]string{
	"#e6194b", "#3cb44b", "#ffe119", "#0082c8", "#f58230",
	"#911eb4", "#46f0f0", "#f032e6", "#d2f53c", "#fabebe",
	"#008080", "#e6beff", "#aa6e28", "#fffac8", "#800000",
	"#aaffc3", "#808000", "#ffd7b4", "#000080", "#808080",
}

const (
	borderColor        = "#5f5f87"
	focusedBorderColor = "#87d7ff"
	axisColor          = "#8a8a8a"
)

// gapLimit is the largest time between two consecutive points of a series that
// still gets a line drawn between them; a larger gap is left empty.
const gapLimit = 10 * time.Second

// sextantBits maps a dot column within a cell (0 left, 1 right) and a dot row
// within the cell (0 top to 2 bottom) to its bit in the sextant code point.
var sextantBits = [2][3]byte{
	{0x01, 0x04, 0x10},
	{0x02, 0x08, 0x20},
}

// sextant returns the sextant glyph for the given dot bits.
func sextant(bits byte) rune {
	switch bits {
	case 0:
		return ' '
	case 21:
		return '▌'
	case 42:
		return '▐'
	case 63:
		return '█'
	}
	// U+1FB00..U+1FB3B are the sextants in code point order, skipping the four
	// glyphs above.
	r := 0x1FB00 + rune(bits) - 1
	if bits > 21 {
		r--
	}
	if bits > 42 {
		r--
	}
	return r
}

type glyphStyle int

const (
	glyphSextant glyphStyle = iota // the zero value, the default
	glyphBraille
	glyphQuadrant
	glyphHalfBlock
)

var glyphNames = [...]string{"sextant", "braille", "quadrant", "halfblock"}

// parseGlyphStyle returns the glyph style with the given name.
func parseGlyphStyle(s string) (glyphStyle, error) {
	for i, name := range glyphNames {
		if name == s {
			return glyphStyle(i), nil
		}
	}
	return 0, fmt.Errorf("unknown glyph style %q, available: %s", s, strings.Join(glyphNames[:], ", "))
}

// String returns the name of the glyph style.
func (g glyphStyle) String() string {
	return glyphNames[g]
}

// cellDots returns the number of dots per cell (width, height).
func (g glyphStyle) cellDots() (w, h int) {
	switch g {
	case glyphBraille:
		return 2, 4
	case glyphQuadrant:
		return 2, 2
	case glyphHalfBlock:
		return 1, 2
	default:
		return 2, 3
	}
}

// bit returns the bit of the dot at column dx, row dy (0 = top) of a cell.
func (g glyphStyle) bit(dx, dy int) uint8 {
	switch g {
	case glyphBraille:
		brailleBits := [2][4]uint8{
			{0x01, 0x02, 0x04, 0x40},
			{0x08, 0x10, 0x20, 0x80},
		}
		return brailleBits[dx][dy]
	case glyphQuadrant:
		quadBits := [2][2]uint8{{1, 4}, {2, 8}}
		return quadBits[dx][dy]
	case glyphHalfBlock:
		// A half-block cell is one dot wide, so dx is always 0.
		halfBits := [2]uint8{1, 2}
		return halfBits[dy]
	default:
		return sextantBits[dx][dy]
	}
}

// glyph returns the glyph for the given dot bits. 0 always returns ' '.
func (g glyphStyle) glyph(bits uint8) rune {
	if bits == 0 {
		return ' '
	}
	switch g {
	case glyphBraille:
		return rune(0x2800) + rune(bits)
	case glyphQuadrant:
		quadrants := []rune(" ▘▝▀▖▌▞▛▗▚▐▜▄▙▟█")
		return quadrants[bits]
	case glyphHalfBlock:
		halfs := []rune{' ', '▀', '▄', '█'}
		return halfs[bits]
	default:
		return sextant(bits)
	}
}

// niceMax returns the smallest of 1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10 times
// a power of ten that is >= v. Values <= 0, NaN or infinite give 10.
func niceMax(v float64) float64 {
	if !(v > 0) || math.IsInf(v, 0) {
		return 10
	}
	var candidates []float64
	for _, m := range []float64{1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10} {
		candidates = append(candidates, m*math.Pow(10, math.Floor(math.Log10(v))))
	}
	candidates = append(candidates, 10*math.Pow(10, math.Floor(math.Log10(v))+1))
	best := math.Inf(1)
	for _, c := range candidates {
		if c >= v*(1-1e-9) && c < best {
			best = c
		}
	}
	if math.IsInf(best, 1) {
		return 10
	}
	return best
}

// ChartOptions describes one chart frame.
type ChartOptions struct {
	Width, Height int   // outer size in cells, including the border
	From, To      int64 // unix ms, the visible time range
	Details       bool  // legend also shows peak and average
	Focused       bool
	Glyphs        glyphStyle
}

// renderChart draws one graph. It returns exactly Height lines, each exactly
// Width cells wide. Width < 24 or Height < 6 yields a block of spaces of that
// size instead; either dimension <= 0 yields the empty string.
func renderChart(h *History, stats []Stat, o ChartOptions) string {
	if o.Width <= 0 || o.Height <= 0 {
		return ""
	}
	if o.Width < 24 || o.Height < 6 {
		line := strings.Repeat(" ", o.Width)
		return strings.Repeat(line+"\n", o.Height-1) + line
	}

	// Styles are created once per colour combination, not per cell.
	styles := map[string]lipgloss.Style{}
	styleFor := func(fg, bg string) lipgloss.Style {
		key := fg + "|" + bg
		if s, ok := styles[key]; ok {
			return s
		}
		s := lipgloss.NewStyle()
		if fg != "" {
			s = s.Foreground(lipgloss.Color(fg))
		}
		if bg != "" {
			s = s.Background(lipgloss.Color(bg))
		}
		styles[key] = s
		return s
	}

	// Stats without a visible point drop out before anything else, as in LACT:
	// the title, the legend and the colour indexes only count the rest. A range
	// that does not span time (To <= From) is treated as no data at all.
	var vis []Stat
	var points [][]Point
	if o.To > o.From {
		for _, s := range stats {
			if pts := h.Points(s, o.From, o.To); len(pts) > 0 {
				vis = append(vis, s)
				points = append(points, pts)
			}
		}
	}
	throttles := h.Throttles(o.From, o.To)
	if o.To <= o.From {
		throttles = nil
	}
	noData := len(vis) == 0

	title, labels := "", []string(nil)
	if noData {
		title, _ = plotLabels(stats) // the full stats list
	} else {
		title, labels = plotLabels(vis)
	}

	highest := 0.0
	for _, pts := range points {
		for _, p := range pts {
			if !math.IsNaN(p.V) && !math.IsInf(p.V, 0) && p.V > highest {
				highest = p.V
			}
		}
	}
	scaleMax := niceMax(highest)

	// The axis labels; the label column is as wide as the widest of them.
	topLabel := formatAxisLabel(scaleMax)
	midLabel := formatAxisLabel(scaleMax / 2)
	labelW := max(ansi.StringWidth(topLabel), ansi.StringWidth(midLabel), 1)

	inner := o.Width - 2
	if labelW > inner-2 {
		labelW = inner - 2 // an absurdly large value must not squeeze the plot out of the frame
	}
	plotW := inner - labelW - 1
	cellW, cellH := o.Glyphs.cellDots()
	dotsW := plotW * cellW

	// The legend lists one item per throttle kind visible in any plot column.
	colKinds := throttleColumnKinds(throttles, o, plotW)

	items := make([]string, 0, len(vis)+len(throttleKindInfo)+1)
	for i, s := range vis {
		item := styleFor(seriesColors[i%len(seriesColors)], "").Render("●") +
			" " + labels[i] + " " + legendValue(s, points[i], o.Details)
		items = append(items, item)
	}
	items = append(items, throttleLegend(throttles, colKinds, styleFor, o.Details)...)

	lines := wrapLegend(items, inner)
	if maxLines := o.Height - 5; len(lines) > maxLines {
		lines = lines[:maxLines]
		// The dropped lines are marked by ending the last shown line in "…".
		last := lines[len(lines)-1]
		switch w := ansi.StringWidth(last); {
		case w < inner:
			last += "…"
		case w == inner:
			last = ansi.Truncate(last, inner-1, "") + "…"
		default:
			last = ansi.Truncate(last, inner, "…")
		}
		lines[len(lines)-1] = last
	}
	legendLines := len(lines)

	plotRows := o.Height - 3 - legendLines // top border, legend, plot, time row, bottom border
	dotsH := plotRows * cellH

	// Throttle shading covers the full plot height of every column that holds a
	// throttle entry; the shade is the blend of the kinds in that column.
	shadeBg := make([]string, plotW)
	for c := range shadeBg {
		shadeBg[c] = shadeColorFor(colKinds[c])
	}

	cells := make([][]plotCell, plotRows)
	for r := range cells {
		cells[r] = make([]plotCell, plotW)
		for c := range cells[r] {
			cells[r][c] = plotCell{bg: shadeBg[c]}
		}
	}

	// owners holds, per dot of the plot area in row-major order, the series that
	// drew the dot last, or -1 while no series drew it.
	owners := make([]int, dotsW*dotsH)
	for i := range owners {
		owners[i] = -1
	}

	// setDot marks one dot of one series.
	setDot := func(x, y, seriesIdx int) {
		if x < 0 || y < 0 || x >= dotsW || y >= dotsH {
			return
		}
		owners[y*dotsW+x] = seriesIdx
	}

	for i, pts := range points {
		prev, px, py := -1, 0, 0
		for j, p := range pts {
			if math.IsNaN(p.V) || math.IsInf(p.V, 0) {
				continue // NaN and infinite points are skipped
			}
			x := int(math.Round(float64(p.T-o.From) / float64(o.To-o.From) * float64(dotsW-1)))
			x = max(0, min(x, dotsW-1))
			y := int(math.Round((1 - p.V/scaleMax) * float64(dotsH-1)))
			y = max(0, min(y, dotsH-1)) // negative values clamp to the bottom
			if prev >= 0 && p.T-pts[prev].T <= gapLimit.Milliseconds() {
				drawLine(px, py, x, y, i, setDot)
			}
			setDot(x, y, i)
			prev, px, py = j, x, y
		}
	}

	if noData {
		text := "no data"
		if ansi.StringWidth(text) > plotW {
			text = ansi.Truncate(text, plotW, "…")
		}
		r, at := plotRows/2, (plotW-ansi.StringWidth(text))/2
		for i, ch := range text {
			cells[r][at+i] = plotCell{r: ch, bg: shadeBg[at+i]}
		}
	}

	// cellBits holds, per series, the glyph bits it drew in the cell being
	// filled; it is reused for every cell.
	cellBits := make([]uint8, len(vis))
	allBits := uint8((1 << (cellW * cellH)) - 1)
	for r := range cells {
		for c := range cells[r] {
			for i := range cellBits {
				cellBits[i] = 0
			}
			total := uint8(0)
			for dy := 0; dy < cellH; dy++ {
				for dx := 0; dx < cellW; dx++ {
					owner := owners[(cellH*r+dy)*dotsW+cellW*c+dx]
					if owner < 0 {
						continue
					}
					bit := o.Glyphs.bit(dx, dy)
					total |= bit
					cellBits[owner] |= bit
				}
			}
			if total == 0 {
				continue // the cell keeps its empty form with the throttle shade
			}
			first, second := cellOwners(cellBits)
			// A cell whose dots are all set by two or more series shows the
			// first series' dots in its colour over the second series' colour as
			// background; the cell is full, so a throttle shade would not show.
			if total == allBits && second >= 0 {
				cells[r][c] = plotCell{
					r:     o.Glyphs.glyph(cellBits[first]),
					color: seriesColors[first%len(seriesColors)],
					bg:    seriesColors[second%len(seriesColors)],
				}
				continue
			}
			cells[r][c] = plotCell{
				r:     o.Glyphs.glyph(total),
				color: seriesColors[first%len(seriesColors)],
				bg:    shadeBg[c],
			}
		}
	}

	borderColorUsed := borderColor
	if o.Focused {
		borderColorUsed = focusedBorderColor
	}
	border := styleFor(borderColorUsed, "")
	row := func(content string) string {
		return border.Render("│") + content + border.Render("│")
	}

	out := make([]string, 0, o.Height)
	titleFit := ansi.Truncate(title, o.Width-8, "…")
	out = append(out, border.Render("╭─ "+titleFit+" "+strings.Repeat("─", o.Width-5-ansi.StringWidth(titleFit))+"╮"))
	for _, line := range lines {
		out = append(out, row(padRight(line, inner)))
	}
	axis := styleFor(axisColor, "")
	for r := 0; r < plotRows; r++ {
		label := strings.Repeat(" ", labelW)
		switch {
		case r == 0:
			label = rightLabel(axis, topLabel, labelW)
		case r == plotRows-1:
			label = rightLabel(axis, "0", labelW)
		case plotRows >= 5 && r == plotRows/2:
			label = rightLabel(axis, midLabel, labelW)
		}
		out = append(out, row(label+" "+renderPlotRow(cells[r], styleFor)))
	}
	out = append(out, row(strings.Repeat(" ", labelW+1)+timeRow(plotW, o)))
	out = append(out, border.Render("╰"+strings.Repeat("─", o.Width-2)+"╯"))
	return strings.Join(out, "\n")
}

// cellOwners returns the first and second owner of the dots of one cell: the
// series with the most dots, then the next one. On a tie the later series ranks
// higher, so a rising index replaces the owner it equals. A rank without any
// dot is -1.
func cellOwners(bits []uint8) (first, second int) {
	first, second = -1, -1
	best, next := 0, 0
	for i, m := range bits {
		if m == 0 {
			continue
		}
		switch n := mathbits.OnesCount(uint(m)); {
		case n >= best:
			second, next = first, best
			first, best = i, n
		case n >= next:
			second, next = i, n
		}
	}
	return first, second
}

// plotCell is one cell of the plot area.
type plotCell struct {
	r     rune   // sextant or text rune, 0 or ' ' for an empty cell
	color string // foreground colour, "" for the terminal default
	bg    string // throttle shading colour, "" for none
}

// renderPlotRow renders one row of plot cells, grouping neighbouring cells with
// the same appearance into a single Render call.
func renderPlotRow(cells []plotCell, styleFor func(fg, bg string) lipgloss.Style) string {
	var b strings.Builder
	for c := 0; c < len(cells); {
		cell := cells[c]
		n := 1
		for c+n < len(cells) && cells[c+n] == cell {
			n++
		}
		switch {
		case cell.r == 0 && cell.bg == "":
			b.WriteString(strings.Repeat(" ", n))
		case cell.r == 0:
			b.WriteString(styleFor("", cell.bg).Render(strings.Repeat(" ", n)))
		default:
			b.WriteString(styleFor(cell.color, cell.bg).Render(strings.Repeat(string(cell.r), n)))
		}
		c += n
	}
	return b.String()
}

// formatAxisLabel renders an axis value without trailing zeros, so a scale of
// 25 shows its middle label as 12.5.
func formatAxisLabel(v float64) string {
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
}

// drawLine sets the dots of the straight line from (x0,y0) to (x1,y1) in dot
// coordinates (Bresenham).
func drawLine(x0, y0, x1, y1, colorIdx int, setDot func(x, y, colorIdx int)) {
	dx := max(x1-x0, x0-x1)
	dy := max(y1-y0, y0-y1)
	sx, sy := 1, 1
	if x1 < x0 {
		sx = -1
	}
	if y1 < y0 {
		sy = -1
	}
	err := dx - dy
	for {
		setDot(x0, y0, colorIdx)
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

// legendValue formats the legend value of one series: the last visible point,
// and with details the peak and the average over the visible points. A point
// that is not finite cannot be shown, so the last finite one is used instead.
func legendValue(s Stat, pts []Point, details bool) string {
	prec := s.Precision()
	value, peak, sum := math.NaN(), math.NaN(), 0.0
	count := 0
	for _, p := range pts {
		if math.IsNaN(p.V) || math.IsInf(p.V, 0) {
			continue
		}
		value = p.V
		if count == 0 || p.V > peak {
			peak = p.V
		}
		sum += p.V
		count++
	}
	out := strconv.FormatFloat(value, 'f', prec, 64)
	if unit := s.Unit(); unit != "" {
		if unit != "%" && unit != "°C" {
			out += " "
		}
		out += unit
	}
	if details && count > 0 {
		if s.ShowPeak() {
			out += " ↑" + strconv.FormatFloat(peak, 'f', prec, 64)
		}
		out += " ø" + strconv.FormatFloat(sum/float64(count), 'f', prec, 64)
	}
	return out
}

// wrapLegend lays the legend items out on lines of at most width cells,
// separated by two spaces. An item wider than a line is truncated to fit it.
func wrapLegend(items []string, width int) []string {
	var lines []string
	cur := ""
	curW := 0
	for _, item := range items {
		if w := ansi.StringWidth(item); w > width {
			item = ansi.Truncate(item, width, "…")
		}
		iw := ansi.StringWidth(item)
		if cur == "" {
			cur, curW = item, iw
			continue
		}
		if curW+2+iw <= width {
			cur += "  " + item
			curW += 2 + iw
			continue
		}
		lines = append(lines, cur)
		cur, curW = item, iw
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// timeRow lays out the time labels under the plot area: From on the left, the
// middle and To on the right, as local 15:04:05. The middle label is skipped
// when plotW < 30 and the right one when plotW < 18.
func timeRow(plotW int, o ChartOptions) string {
	const layout = "15:04:05"
	buf := []rune(strings.Repeat(" ", plotW))
	copyRunes(buf, 0, time.UnixMilli(o.From).Format(layout))
	if plotW >= 18 {
		copyRunes(buf, plotW-8, time.UnixMilli(o.To).Format(layout))
	}
	if plotW >= 30 {
		copyRunes(buf, (plotW-8)/2, time.UnixMilli(o.From+(o.To-o.From)/2).Format(layout))
	}
	return string(buf)
}

func copyRunes(buf []rune, at int, s string) {
	for i, r := range s {
		if at+i < len(buf) {
			buf[at+i] = r
		}
	}
}

// rightLabel right-aligns an axis label in labelW cells.
func rightLabel(s lipgloss.Style, text string, labelW int) string {
	if ansi.StringWidth(text) > labelW {
		text = ansi.Truncate(text, labelW, "…")
	}
	return s.Render(strings.Repeat(" ", labelW-ansi.StringWidth(text)) + text)
}

func padRight(s string, w int) string {
	if n := w - ansi.StringWidth(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

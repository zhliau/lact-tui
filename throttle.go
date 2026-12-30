package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
)

// throttleKind marks the throttle categories; it is a bit set.
type throttleKind uint8

const (
	throttlePower throttleKind = 1 << iota
	throttleThermal
	throttleOther
)

// throttleKindInfo lists the kinds in legend order, with the legend colour and
// text and the plot background shade of each.
var throttleKindInfo = []struct {
	kind      throttleKind
	legend    string
	legendClr string
	bg        string
}{
	{throttlePower, "Power limit", "#5f87d7", "#14305c"},
	{throttleThermal, "Thermal limit", "#d75f5f", "#6a1a1a"},
	{throttleOther, "Other limit", "#a8a8a8", "#3c3c3c"},
}

// overlapLegendColor is the legend colour of the overlap item.
const overlapLegendColor = "#af5fd7"

// isHWSlowdown reports whether the reason is NVIDIA's umbrella flag.
func isHWSlowdown(reason string) bool {
	return strings.EqualFold(strings.TrimSpace(reason), "HW_SLOWDOWN")
}

// classifyThrottleReason returns the kind of one reason, matched
// case-insensitively.
func classifyThrottleReason(reason string) throttleKind {
	l := strings.ToLower(strings.TrimSpace(reason))
	switch {
	case strings.Contains(l, "power") || l == "pl1" || l == "pl2" || l == "pl4":
		return throttlePower
	case strings.Contains(l, "therm") || strings.Contains(l, "temp") || l == "prochot":
		return throttleThermal
	default:
		return throttleOther
	}
}

// throttleKinds returns the kinds of one throttle moment. HW_SLOWDOWN is an
// umbrella flag set together with the specific reason, so it is ignored when
// the same moment has a thermal or power reason other than SW_POWER_CAP;
// otherwise it counts as other.
func throttleKinds(reasons []string) throttleKind {
	kinds := throttleKind(0)
	umbrella := false
	specific := throttleKind(0) // kinds of the reasons that are not umbrella or SW_POWER_CAP
	for _, reason := range reasons {
		if isHWSlowdown(reason) {
			umbrella = true
			continue
		}
		k := classifyThrottleReason(reason)
		kinds |= k
		if !strings.EqualFold(strings.TrimSpace(reason), "SW_POWER_CAP") {
			specific |= k
		}
	}
	if umbrella && specific&(throttlePower|throttleThermal) == 0 {
		kinds |= throttleOther
	}
	return kinds
}

// shadeColorFor returns the "#rrggbb" plot background of the given kinds: the
// shade of the kind, or the per-channel average of the shades of the kinds
// present (integer division). Kind 0 has no shading and yields "".
func shadeColorFor(k throttleKind) string {
	var shades []string
	for _, info := range throttleKindInfo {
		if k&info.kind != 0 {
			shades = append(shades, info.bg)
		}
	}
	switch len(shades) {
	case 0:
		return ""
	case 1:
		return shades[0]
	}
	rs, gs, bs := 0, 0, 0
	for _, s := range shades {
		r, g, b, err := parseHexRGB(s)
		if err != nil {
			return ""
		}
		rs += r
		gs += g
		bs += b
	}
	n := len(shades)
	return fmt.Sprintf("#%02x%02x%02x", rs/n, gs/n, bs/n)
}

// parseHexRGB reads a "#rrggbb" colour into its channels.
func parseHexRGB(s string) (r, g, b int, err error) {
	if len(s) != 7 || s[0] != '#' {
		return 0, 0, 0, fmt.Errorf("colour %q is not #rrggbb", s)
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("colour %q: %w", s, err)
	}
	return int(v >> 16), int(v >> 8 & 0xff), int(v & 0xff), nil
}

// throttleColumnKinds returns the kind of every plot column: the OR of the
// kinds of all throttle entries that fall in it.
func throttleColumnKinds(throttles []Throttle, o ChartOptions, plotW int) []throttleKind {
	cellW, _ := o.Glyphs.cellDots()
	dotsW := plotW * cellW
	kinds := make([]throttleKind, plotW)
	for _, t := range throttles {
		x := int(math.Round(float64(t.T-o.From) / float64(o.To-o.From) * float64(dotsW-1)))
		kinds[max(0, min(x, dotsW-1))/cellW] |= throttleKinds(t.Reasons)
	}
	return kinds
}

// throttleLegend returns the legend items of the throttle shading: one item
// per kind visible in any plot column, in the kinds order, with the distinct
// reasons of that kind in parentheses when details are shown (an ignored
// HW_SLOWDOWN is not listed), and an overlap item when at least one plot
// column holds more than one kind.
func throttleLegend(throttles []Throttle, colKinds []throttleKind, styleFor func(fg, bg string) lipgloss.Style, details bool) []string {
	visible := throttleKind(0)
	overlap := false
	for _, k := range colKinds {
		visible |= k
		if k != 0 && k&(k-1) != 0 {
			overlap = true
		}
	}
	if visible == 0 {
		return nil
	}

	// Collect the distinct reasons per kind, skipping the ignored HW_SLOWDOWN.
	reasons := map[throttleKind][]string{}
	add := func(k throttleKind, reason string) {
		if !slices.Contains(reasons[k], reason) {
			reasons[k] = append(reasons[k], reason)
		}
	}
	for _, t := range throttles {
		// HW_SLOWDOWN is ignored when the moment has a thermal or power reason
		// other than SW_POWER_CAP; see throttleKinds.
		specific := throttleKind(0)
		for _, reason := range t.Reasons {
			if !isHWSlowdown(reason) && !strings.EqualFold(strings.TrimSpace(reason), "SW_POWER_CAP") {
				specific |= classifyThrottleReason(reason)
			}
		}
		ignoreUmbrella := specific&(throttlePower|throttleThermal) != 0
		for _, reason := range t.Reasons {
			if isHWSlowdown(reason) && ignoreUmbrella {
				continue
			}
			add(classifyThrottleReason(reason), reason)
		}
	}

	var items []string
	for _, info := range throttleKindInfo {
		if visible&info.kind == 0 {
			continue
		}
		item := styleFor(info.legendClr, "").Render("■") + " " + info.legend
		if details {
			if rs := reasons[info.kind]; len(rs) > 0 {
				item += " (" + strings.Join(rs, ", ") + ")"
			}
		}
		items = append(items, item)
	}
	if overlap {
		items = append(items, styleFor(overlapLegendColor, "").Render("■")+" Overlap")
	}
	return items
}

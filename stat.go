package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Stat identifies one graphable value. Name is only set for kinds that have several sensors.
type Stat struct {
	Kind string
	Name string
}

// UnmarshalYAML decodes a custom-tagged scalar (!Temperature GPU) or a plain string (PowerCap).
func (s *Stat) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("stat at line %d: expected a scalar", node.Line)
	}
	tag := node.Tag
	if strings.HasPrefix(tag, "!") && !strings.HasPrefix(tag, "!!") {
		s.Kind = strings.TrimPrefix(tag, "!")
		s.Name = node.Value
		return nil
	}
	s.Kind = node.Value
	return nil
}

func (s Stat) Unit() string {
	switch s.Kind {
	case "GpuClock", "GpuTargetClock", "VramClock", "Clockspeed":
		return "MHz"
	case "Temperature":
		return "°C"
	case "FanRpm":
		return "RPM"
	case "GpuUsage", "FanPwm":
		return "%"
	case "PowerCurrent", "PowerAverage", "PowerCap", "Power":
		return "W"
	case "VramSize", "VramUsed", "GttSize", "GttUsed":
		return "MiB"
	case "GpuVoltage", "Voltage":
		return "mV"
	default:
		return ""
	}
}

func (s Stat) Precision() int {
	switch s.Kind {
	case "PowerCurrent", "PowerAverage", "Power":
		return 1
	default:
		return 0
	}
}

func (s Stat) Label() string {
	switch s.Kind {
	case "GpuClock":
		return "GPU"
	case "GpuTargetClock":
		return "GPU target"
	case "VramClock":
		return "VRAM"
	case "Clockspeed":
		return s.Name
	case "GpuUsage":
		return "Usage"
	case "Temperature":
		return s.Name
	case "FanRpm":
		return "Fan"
	case "FanPwm":
		return "Fan"
	case "PowerCurrent":
		return "Draw"
	case "PowerAverage":
		return "Draw (avg)"
	case "PowerCap":
		return "Cap"
	case "Power":
		return s.Name
	case "VramSize":
		return "VRAM size"
	case "VramUsed":
		return "VRAM used"
	case "GttSize":
		return "GTT size"
	case "GttUsed":
		return "GTT used"
	case "GpuVoltage":
		return "GPU"
	case "Voltage":
		return s.Name
	default:
		if s.Name != "" {
			return s.Kind + " " + s.Name
		}
		return s.Kind
	}
}

func (s Stat) ShowPeak() bool {
	return s.Kind != "VramSize" && s.Kind != "PowerCap"
}

var vramChipRe = regexp.MustCompile(`^VRAM Chip (.+) \((.+)\)$`)

// plotLabels turns the stats of one plot into the chart title and the series labels.
func plotLabels(stats []Stat) (title string, labels []string) {
	if len(stats) == 0 {
		return "Empty graph", nil
	}

	ids, side, ok := vramChips(stats)
	if ok {
		return "VRAM chips (" + side + ")", ids
	}

	groups := make([]string, 0, len(stats))
	for _, s := range stats {
		g := statGroup(s)
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}

	labels = make([]string, len(stats))
	for i, s := range stats {
		labels[i] = s.Label()
	}
	return strings.Join(groups, " / "), labels
}

// vramChips reports whether stats are all VRAM chip temperatures of the same side.
func vramChips(stats []Stat) (ids []string, side string, ok bool) {
	if len(stats) < 2 {
		return nil, "", false
	}
	for _, s := range stats {
		if s.Kind != "Temperature" {
			return nil, "", false
		}
		m := vramChipRe.FindStringSubmatch(s.Name)
		if m == nil {
			return nil, "", false
		}
		if ok {
			if side != m[2] {
				return nil, "", false
			}
		} else {
			side = m[2]
			ok = true
		}
		ids = append(ids, m[1])
	}
	return ids, side, true
}

func statGroup(s Stat) string {
	switch s.Kind {
	case "GpuClock", "GpuTargetClock", "VramClock", "Clockspeed":
		return "Clocks"
	case "Temperature":
		return "Temperature"
	case "FanRpm", "FanPwm":
		return "Fan"
	case "PowerCurrent", "PowerAverage", "PowerCap", "Power":
		return "Power"
	case "VramSize", "VramUsed", "GttSize", "GttUsed":
		return "Memory"
	case "GpuVoltage", "Voltage":
		return "Voltage"
	case "GpuUsage":
		return "Usage"
	default:
		return s.Kind
	}
}

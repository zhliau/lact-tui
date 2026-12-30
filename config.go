package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.yaml.in/yaml/v3"
)

type Config struct {
	SelectedGPU string
	Period      time.Duration       // plots_time_period, seconds
	PerRow      int                 // plots_per_row
	Poll        time.Duration       // stats_poll_interval_ms
	Plots       map[string][][]Stat // gpu id -> plots
}

// rawConfig mirrors the YAML layout of LACT's ui.yaml.
type rawConfig struct {
	SelectedGPU         string                `yaml:"selected_gpu"`
	PlotsTimePeriod     int                   `yaml:"plots_time_period"`
	PlotsPerRow         int                   `yaml:"plots_per_row"`
	StatsPollIntervalMs int                   `yaml:"stats_poll_interval_ms"`
	GPUs                map[string]rawGpuYAML `yaml:"gpus"`
}

type rawGpuYAML struct {
	Plots [][]Stat `yaml:"plots"`
}

func configPath() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "lact", "ui.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determining home directory: %w", err)
	}
	return filepath.Join(home, ".config", "lact", "ui.yaml"), nil
}

func loadConfig(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultConfig(), nil
		}
		return Config{}, fmt.Errorf("reading %s: %w", path, err)
	}
	cfg, err := parseConfig(raw)
	if err != nil {
		return Config{}, fmt.Errorf("parsing %s: %w", path, err)
	}
	return cfg, nil
}

func parseConfig(raw []byte) (Config, error) {
	var rc rawConfig
	if err := yaml.Unmarshal(raw, &rc); err != nil {
		return Config{}, fmt.Errorf("decoding ui.yaml: %w", err)
	}

	cfg := defaultConfig()
	if rc.SelectedGPU != "" {
		cfg.SelectedGPU = rc.SelectedGPU
	}
	if rc.PlotsTimePeriod > 0 {
		cfg.Period = clamp(time.Duration(rc.PlotsTimePeriod)*time.Second, 10*time.Second, 3*time.Hour)
	}
	if rc.PlotsPerRow > 0 {
		cfg.PerRow = clamp(rc.PlotsPerRow, 1, 8)
	}
	if rc.StatsPollIntervalMs > 0 {
		cfg.Poll = clamp(time.Duration(rc.StatsPollIntervalMs)*time.Millisecond, 250*time.Millisecond, 5*time.Second)
	}

	if len(rc.GPUs) > 0 {
		cfg.Plots = make(map[string][][]Stat, len(rc.GPUs))
		for gpuID, g := range rc.GPUs {
			if len(g.Plots) > 0 {
				cfg.Plots[gpuID] = g.Plots
			}
		}
	}
	return cfg, nil
}

func clamp[T ~int | ~int64](v, min, max T) T {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func (c Config) PlotsFor(gpuID string) [][]Stat {
	if plots, ok := c.Plots[gpuID]; ok && len(plots) > 0 {
		return plots
	}
	return defaultPlots()
}

func defaultConfig() Config {
	return Config{
		Period: 60 * time.Second,
		PerRow: 2,
		Poll:   500 * time.Millisecond,
	}
}

func defaultPlots() [][]Stat {
	return [][]Stat{
		{
			{Kind: "Temperature", Name: "GPU"},
			{Kind: "Temperature", Name: "GPU Hotspot"},
			{Kind: "Temperature", Name: "VRAM"},
			{Kind: "Temperature", Name: "edge"},
			{Kind: "Temperature", Name: "junction"},
			{Kind: "Temperature", Name: "mem"},
		},
		{
			{Kind: "GpuClock"},
			{Kind: "GpuTargetClock"},
			{Kind: "VramClock"},
		},
		{
			{Kind: "FanPwm"},
			{Kind: "FanRpm"},
		},
		{
			{Kind: "PowerAverage"},
			{Kind: "PowerCurrent"},
			{Kind: "PowerCap"},
		},
	}
}

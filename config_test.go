package main

import (
	"reflect"
	"testing"
	"time"
)

func TestParseConfig(t *testing.T) {
	raw := []byte(`selected_gpu: 10DE:2204-10DE:1454-0000:2b:00.0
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
`)
	got, err := parseConfig(raw)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	want := Config{
		SelectedGPU: "10DE:2204-10DE:1454-0000:2b:00.0",
		Period:      1200 * time.Second,
		PerRow:      2,
		Poll:        500 * time.Millisecond,
		Plots: map[string][][]Stat{
			"10DE:2204-10DE:1454-0000:2b:00.0": {
				{
					{Kind: "Temperature", Name: "GPU"},
					{Kind: "Temperature", Name: "GPU Hotspot"},
				},
				{
					{Kind: "PowerCurrent"},
					{Kind: "PowerCap"},
				},
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseConfig = %#v, want %#v", got, want)
	}
}

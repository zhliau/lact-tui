package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

func main() {
	gpu := flag.String("gpu", "", "id of the GPU to show")
	config := flag.String("config", "", "path of LACT's ui.yaml")
	noHistory := flag.Bool("no-history", false, "do not prefill the graphs from the log files")
	glyphs := flag.String("glyphs", "sextant", "plot glyphs: sextant, braille, quadrant or halfblock")
	flag.Usage = usage
	flag.Parse()

	if flag.NArg() > 0 {
		usage()
		os.Exit(2)
	}

	style, err := parseGlyphStyle(*glyphs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "lact-tui: %v\n", err)
		os.Exit(2)
	}

	if err := run(*gpu, *config, *noHistory, style); err != nil {
		fmt.Fprintf(os.Stderr, "lact-tui: %v\n", err)
		if isDaemonError(err) {
			fmt.Fprintln(os.Stderr, "hint: is lactd running? (systemctl status lactd)")
		}
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: lact-tui [-gpu id] [-config path] [-no-history] [-glyphs style]")
	flag.PrintDefaults()
}

func run(gpuFlag, cfgPath string, noHistory bool, glyphs glyphStyle) error {
	if cfgPath == "" {
		p, err := configPath()
		if err != nil {
			return err
		}
		cfgPath = p
	}
	cfg, err := loadConfig(cfgPath)
	if err != nil {
		return err
	}

	// The client is not closed: a poll may still be using it when the program quits,
	// and the process exit closes the socket.
	client := NewClient(socketPath)

	devices, err := client.Devices()
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		return errors.New("the daemon listed no devices")
	}
	dev, err := pickDevice(devices, cfg.SelectedGPU, gpuFlag)
	if err != nil {
		return err
	}

	ratio, err := client.VramClockRatio(dev.ID)
	if err != nil {
		return err
	}

	// The log files do not say which GPU they belong to, so they are only used
	// when there is nothing else to choose from. A prefill problem is not
	// fatal, it is shown as a notice.
	hist := NewHistory()
	notice := ""
	if !noHistory && len(devices) == 1 {
		notice = prefillNotice(hist, ratio)
	}

	m := newModel(client, dev, cfg, hist, ratio, notice, glyphs)
	if _, err := tea.NewProgram(m).Run(); err != nil {
		return fmt.Errorf("running the interface: %w", err)
	}
	return nil
}

func pickDevice(devices []Device, selected, wanted string) (Device, error) {
	byID := func(id string) (Device, bool) {
		for _, d := range devices {
			if d.ID == id {
				return d, true
			}
		}
		return Device{}, false
	}

	if wanted != "" {
		if d, ok := byID(wanted); ok {
			return d, nil
		}
		ids := make([]string, len(devices))
		for i, d := range devices {
			ids[i] = d.ID
		}
		return Device{}, fmt.Errorf("unknown gpu %q, available: %s", wanted, strings.Join(ids, ", "))
	}
	if selected != "" {
		if d, ok := byID(selected); ok {
			return d, nil
		}
	}
	return devices[0], nil
}

// prefillNotice fills the history from the log files and returns the notice to
// show when that does not fully work.
func prefillNotice(h *History, ratio float64) string {
	dir, err := logDir()
	if err != nil {
		return oneLine(err.Error())
	}
	if err := prefill(h, dir, ratio, time.Now()); err != nil {
		return oneLine(err.Error())
	}
	return ""
}

// isDaemonError reports whether err came from talking to the daemon, in which
// case the user is told to check lactd.
func isDaemonError(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr)
}

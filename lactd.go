package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"
)

const socketPath = "/run/lactd.sock"

const (
	dialTimeout    = 5 * time.Second
	requestTimeout = 5 * time.Second
)

const mib = 1048576.0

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
type Client struct {
	path string
	conn net.Conn
	r    *bufio.Reader
}

func NewClient(path string) *Client {
	return &Client{path: path}
}

// Close drops the connection. It returns nil when the client is not connected.
func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}
	conn := c.conn
	c.conn = nil
	c.r = nil
	return conn.Close()
}

func (c *Client) Devices() ([]Device, error) {
	var devices []Device
	if err := c.request("list_devices", "", &devices); err != nil {
		return nil, err
	}
	return devices, nil
}

func (c *Client) VramClockRatio(id string) (float64, error) {
	var info struct {
		DrmInfo *struct {
			VramClockRatio *float64 `json:"vram_clock_ratio"`
		} `json:"drm_info"`
	}
	if err := c.request("device_info", id, &info); err != nil {
		return 0, err
	}
	if info.DrmInfo == nil || info.DrmInfo.VramClockRatio == nil {
		return 1.0, nil
	}
	return *info.DrmInfo.VramClockRatio, nil
}

func (c *Client) Stats(id string, vramRatio float64) (Sample, error) {
	var data statsData
	if err := c.request("device_stats", id, &data); err != nil {
		return Sample{}, err
	}
	return Sample{Time: time.Now(), Values: data.values(vramRatio), Throttles: data.throttles()}, nil
}

type statsData struct {
	Temps map[string]*struct {
		Current *float64 `json:"current"`
	} `json:"temps"`
	Voltage *struct {
		Gpu     *float64            `json:"gpu"`
		Sensors map[string]*float64 `json:"sensors"`
	} `json:"voltage"`
	Clockspeed *struct {
		GpuClockspeed  *float64            `json:"gpu_clockspeed"`
		TargetGpuClock *float64            `json:"target_gpu_clockspeed"`
		VramClockspeed *float64            `json:"vram_clockspeed"`
		Sensors        map[string]*float64 `json:"sensors"`
	} `json:"clockspeed"`
	Power *struct {
		Current    *float64            `json:"current"`
		Average    *float64            `json:"average"`
		CapCurrent *float64            `json:"cap_current"`
		Sensors    map[string]*float64 `json:"sensors"`
	} `json:"power"`
	Fan *struct {
		PwmCurrent   *float64 `json:"pwm_current"`
		SpeedCurrent *float64 `json:"speed_current"`
	} `json:"fan"`
	Vram *struct {
		Total          *float64 `json:"total"`
		Used           *float64 `json:"used"`
		GttTotalUsable *float64 `json:"gtt_total_usable"`
		GttUsed        *float64 `json:"gtt_used"`
	} `json:"vram"`
	BusyPercent  *float64            `json:"busy_percent"`
	ThrottleInfo map[string][]string `json:"throttle_info"`
}

// values maps the daemon fields onto stats, leaving out everything the daemon did not report.
func (d *statsData) values(vramRatio float64) map[Stat]float64 {
	values := make(map[Stat]float64)

	set := func(kind, name string, v *float64) {
		if v != nil {
			values[Stat{Kind: kind, Name: name}] = *v
		}
	}
	sensors := func(kind string, m map[string]*float64) {
		if m == nil {
			return
		}
		for name, v := range m {
			set(kind, name, v)
		}
	}

	for name, t := range d.Temps {
		if t != nil {
			set("Temperature", name, t.Current)
		}
	}
	if d.Voltage != nil {
		sensors("Voltage", d.Voltage.Sensors)
		set("GpuVoltage", "", d.Voltage.Gpu)
	}
	if d.Clockspeed != nil {
		sensors("Clockspeed", d.Clockspeed.Sensors)
		set("GpuClock", "", d.Clockspeed.GpuClockspeed)
		set("GpuTargetClock", "", d.Clockspeed.TargetGpuClock)
		if d.Clockspeed.VramClockspeed != nil {
			values[Stat{Kind: "VramClock"}] = *d.Clockspeed.VramClockspeed * vramRatio
		}
	}
	if d.Power != nil {
		sensors("Power", d.Power.Sensors)
		set("PowerCurrent", "", d.Power.Current)
		set("PowerAverage", "", d.Power.Average)
		set("PowerCap", "", d.Power.CapCurrent)
	}
	if d.Fan != nil {
		if d.Fan.PwmCurrent != nil {
			values[Stat{Kind: "FanPwm"}] = *d.Fan.PwmCurrent / 255 * 100
		}
		set("FanRpm", "", d.Fan.SpeedCurrent)
	}
	if d.Vram != nil {
		if d.Vram.Total != nil {
			values[Stat{Kind: "VramSize"}] = *d.Vram.Total / mib
		}
		if d.Vram.Used != nil {
			values[Stat{Kind: "VramUsed"}] = *d.Vram.Used / mib
		}
		if d.Vram.GttTotalUsable != nil {
			values[Stat{Kind: "GttSize"}] = *d.Vram.GttTotalUsable / mib
		}
		if d.Vram.GttUsed != nil {
			values[Stat{Kind: "GttUsed"}] = *d.Vram.GttUsed / mib
		}
	}
	set("GpuUsage", "", d.BusyPercent)

	return values
}

func (d *statsData) throttles() []string {
	if len(d.ThrottleInfo) == 0 {
		return nil
	}
	reasons := make([]string, 0, len(d.ThrottleInfo))
	for reason := range d.ThrottleInfo {
		reasons = append(reasons, reason)
	}
	slices.Sort(reasons)
	return reasons
}

type requestLine struct {
	Command string       `json:"command"`
	Args    *requestArgs `json:"args,omitempty"`
}

type requestArgs struct {
	ID             string `json:"id,omitempty"`
	IncludeAPIInfo *bool  `json:"include_api_info,omitempty"`
}

type replyLine struct {
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data"`
}

// request writes one command and decodes the single reply line into out.
// Every failure that leaves the connection in an unknown state drops it, so the next
// request reconnects instead of reading a stale reply.
func (c *Client) request(command, id string, out any) error {
	conn, r, err := c.ensureConn()
	if err != nil {
		return err
	}

	req := requestLine{Command: command}
	if id != "" {
		args := &requestArgs{ID: id}
		if command == "device_info" {
			// Without this the daemon also probes Vulkan and OpenCL (~5 s).
			no := false
			args.IncludeAPIInfo = &no
		}
		req.Args = args
	}
	line, err := json.Marshal(req)
	if err != nil {
		return c.drop(fmt.Errorf("encoding %s request: %w", command, err))
	}
	line = append(line, '\n')

	deadline := time.Now().Add(requestTimeout)
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return c.drop(fmt.Errorf("setting write deadline for %s: %w", command, err))
	}
	if _, err := conn.Write(line); err != nil {
		return c.drop(fmt.Errorf("writing %s request: %w", command, err))
	}
	if err := conn.SetReadDeadline(deadline); err != nil {
		return c.drop(fmt.Errorf("setting read deadline for %s: %w", command, err))
	}

	reply, err := r.ReadBytes('\n')
	if err != nil {
		return c.drop(fmt.Errorf("reading %s reply: %w", command, err))
	}

	var replyLine replyLine
	if err := json.Unmarshal(reply, &replyLine); err != nil {
		return c.drop(fmt.Errorf("decoding %s reply: %w", command, err))
	}

	switch replyLine.Status {
	case "ok":
		if err := json.Unmarshal(replyLine.Data, out); err != nil {
			return c.drop(fmt.Errorf("decoding %s data: %w", command, err))
		}
		return nil
	case "error":
		// The daemon answered, so the connection is still usable.
		var data struct {
			Description string `json:"description"`
		}
		if err := json.Unmarshal(replyLine.Data, &data); err != nil {
			return fmt.Errorf("%s: decoding error reply: %w", command, err)
		}
		if data.Description == "" {
			return fmt.Errorf("%s: daemon reported an error", command)
		}
		return fmt.Errorf("%s: %s", command, data.Description)
	default:
		return c.drop(fmt.Errorf("%s: unknown status %q", command, replyLine.Status))
	}
}

func (c *Client) ensureConn() (net.Conn, *bufio.Reader, error) {
	if c.conn != nil {
		return c.conn, c.r, nil
	}
	conn, err := net.DialTimeout("unix", c.path, dialTimeout)
	if err != nil {
		return nil, nil, fmt.Errorf("connecting to %s: %w", c.path, err)
	}
	c.conn = conn
	c.r = bufio.NewReader(conn)
	return conn, c.r, nil
}

// drop closes the connection and joins a close error with err.
func (c *Client) drop(err error) error {
	if closeErr := c.Close(); closeErr != nil {
		return errors.Join(err, fmt.Errorf("closing %s: %w", c.path, closeErr))
	}
	return err
}

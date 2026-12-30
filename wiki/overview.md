---
title: Overview
type: overview
tags: [architecture]
created: 2026-12-29
updated: 2026-12-29
related_files: [main.go, ui.go, config.go, stat.go]
---

# Overview

A Go program in one `main` package, using Bubble Tea v2 and Lip Gloss v2.

```mermaid
flowchart LR
    yaml[LACT ui.yaml] --> config.go --> ui.go
    csv[gpu-log CSV] --> history.go
    sock[/run/lactd.sock/] --> lactd.go --> history.go
    history.go --> chart.go --> ui.go
```

`Stat` (`stat.go`) is the shared key: LACT's `StatType` as a kind plus an optional sensor name. YAML, CSV and daemon values all map to it.

## Decisions

- **Go, outside the LACT repo**: the owner writes Go, and the LACT clone stays clean.
- **The layout is read from LACT's `ui.yaml`**, so graphs are configured in one place. Unknown stat kinds are accepted because a newer LACT may add some.
- **Read-only**: the socket also accepts commands that change clocks and fans. Only `list_devices`, `device_info` and `device_stats` are sent.
- **One request in flight**: the next poll is scheduled when the last one returned, so `Client` needs no lock. For the same
  reason it is not closed on quit: a poll may still be running.

See [[lactd-client]], [[history-prefill]] and [[chart-rendering]].

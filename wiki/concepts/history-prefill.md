---
title: History and log prefill
type: concept
tags: [history, csv]
created: 2026-12-29
updated: 2026-12-29
related_files: [history.go]
---

# History and log prefill

`History` keeps up to 3 hours of points per stat, ascending in time. Older samples than the newest are ignored, which also removes the
overlap between logs and live data.

At startup `prefill` reads `~/.local/state/gpu-log/lact-*.csv`, written at 1 Hz by the `gpu-log-lact` user service:

- Only files modified in the last 3 hours, and only the last 5.5 MB (512 bytes for each of 10800 rows) of each. The logs reach hundreds of MB.
- Columns are matched by header name. Timestamps are local time, `2026/12/29 17:40:58.080`.
- An unfinished last line is skipped, because the logger may be writing it.
- `fan_pwm` is 0–255 in the log and shown in percent.

Drawn by [[chart-rendering]].

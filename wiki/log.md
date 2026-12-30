---
title: Log
type: overview
tags: [log]
created: 2026-12-29
updated: 2026-12-29
related_files: []
---

# Log

## 2026-12-29: first version

All files. Terminal version of the LACT graphs window, because the LACT window needs a desktop session and starts empty each time,
while `gpu-log-lact` already records the same values. Spec: `docs/specs/lact-tui.md`.

## 2026-12-29: solid glyphs, automatic scale, throttle colours

`chart.go`, `throttle.go`. Braille looked dotted and depends on the font. The fixed minimum of 100 flattened low values. One shade for all
throttling hid the rare thermal events among the constant power cap.

## 2026-12-30: selectable glyph style

`chart.go`, `throttle.go`, `ui.go`, `main.go`. Sextants need a terminal or font that has them; quadrants and half blocks work everywhere,
and braille gives the finest grid where its font looks right. The `g` key makes it easy to compare them on live data.

---
title: Chart rendering
type: concept
tags: [sextant, glyphs, chart, throttling]
created: 2026-12-29
updated: 2026-12-30
related_files: [chart.go, throttle.go]
---

# Chart rendering

`renderChart` (`chart.go`) returns a block of exactly the requested size. Lines are drawn on a grid of dots; `ChartOptions.Glyphs`
(a `glyphStyle`) sets how many dots a cell holds and which glyph shows them:

| Style | Dots | Glyphs |
|---|---|---|
| `sextant` (default) | 2×3 | U+1FB00..U+1FB3B plus ▌ ▐ █ |
| `braille` | 2×4 | U+2800..U+28FF |
| `quadrant` | 2×2 | ▘▝▀▖▌▞▛▗▚▐▜▄▙▟█ |
| `halfblock` | 1×2 | ▀ ▄ █ |

- Why sextants by default: Alacritty draws them itself, without gaps. Braille and octants (2×4, solid) come from a font there, as of 0.17.
  Quadrants and half blocks are the fallback for terminals with neither; braille is for the finest grid.
- `-glyphs` picks the style at startup, `g` cycles it. Throttle columns map through the same cell width (`throttleColumnKinds`, `throttle.go`).
- The y axis runs from 0 to `niceMax` of the highest visible value: 1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8 or 10 times a power of ten. LACT never
  goes below 100. The round steps keep the scale from moving with every sample.
- As in LACT: the colours are plotters' `Palette99`, and stats without data are hidden.
- Unlike LACT: straight lines instead of splines, and shorter labels. A graph of only front or back VRAM chips puts the side in
  the title and shows `A0`, `A1`, and so on.
- Points more than 10 s apart are not joined, so logger or daemon outages show as gaps.
- A cell has one foreground and one background colour. The series with the most dots in it sets the foreground. If all its dots
  are set, the background shows a second series; otherwise it shows the throttle shading.

## Throttle shading

`throttleKinds` (`throttle.go`) sorts reasons into power (blue), thermal (red) and other (grey). A column gets the average colour of all kinds
that occur in it, so power plus thermal is purple even when they are seconds apart. `HW_SLOWDOWN` is ignored next to a specific
hardware reason, because NVIDIA always sets both.

Data comes from [[history-prefill]].

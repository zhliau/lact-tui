# lact-tui

Terminal version of [LACT](https://github.com/ilya-zlobintsev/LACT)'s historical graphs window. It shows the graphs you
configured in LACT, starts with recent history from the `gpu-log-lact` logs, and then follows the live values. It only reads:
it never changes a GPU setting, LACT's config or the logs.

![lact-tui showing six graphs of an RTX 3090](docs/screenshot.png)

    go build -o lact-tui . && ./lact-tui

| Flag | |
|---|---|
| `-gpu <id>` | GPU to show (default: the one selected in LACT) |
| `-config <path>` | LACT's `ui.yaml` (default `~/.config/lact/ui.yaml`) |
| `-no-history` | start with empty graphs |
| `-glyphs <style>` | `sextant` (default), `braille`, `quadrant` or `halfblock` |

| Key | |
|---|---|
| arrows, `hjkl`, wheel | select a graph |
| `enter` / `f`, `esc` | zoom, leave zoom |
| `+` / `-` | time range, 1 minute to 3 hours |
| `space` | pause the view (samples are still collected) |
| `i` | peak (↑) and average (ø) |
| `g` | next glyph style |
| `q` | quit |

Graphs, graphs per row, time range and poll interval come from `ui.yaml`, read at startup.
The background marks throttling: blue for a power limit, red for a thermal limit, grey for anything else, and a blend where they overlap.
The default glyphs are Unicode sextants (2×3 dots per cell), so the terminal or its font must support them (Alacritty does since 0.13.2).
Otherwise use `-glyphs quadrant` (2×2) or `halfblock` (1×2), which every font has. `braille` has the finest grid (2×4) but looks dotted, and its look depends on the font.
History is only loaded when LACT lists a single GPU, because the logs don't say which GPU they belong to.

Run `./verify.sh` after a change. See `wiki/index.md` for how it works.

---
title: Daemon client
type: entity
tags: [lactd, socket]
created: 2026-12-29
updated: 2026-12-29
related_files: [lactd.go]
---

# Daemon client

`Client` (`lactd.go`) sends one JSON line per request over a unix socket and reads one line back, with a 5 s deadline.

- It connects on first use. After any I/O or decode failure it drops the connection, so the next poll reconnects and cannot
  read a stale reply. An error reported by the daemon keeps the connection.
- `device_info` is sent with `include_api_info: false`. Otherwise the daemon also probes Vulkan and OpenCL, which took about 5 s here.
- Values the daemon leaves out stay absent and are never stored as 0.

Used by [[overview]]; samples go to [[history-prefill]].

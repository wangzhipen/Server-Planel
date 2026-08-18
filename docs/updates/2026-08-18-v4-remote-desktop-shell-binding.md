# V4 Remote Desktop shell binding fix

The unified production shell removes the outer page `main` element while
extracting page content. Remote Desktop had placed its `data-v4-desktop` and
`data-host-id` bindings on that removed element, so the browser runtime never
started and capability detection remained stuck at `正在检测`.

The bindings now live on a preserved inner wrapper. The rendered page keeps the
selected Host identity, and the browser runtime reaches the Go capability API.

Verification:

- Real local browser: capability changed to `已就绪` and rendered
  `RDP: unavailable / VNC: ready` for the Windows Home Host.
- Real local browser console: no page-originated errors.
- Targeted Go Remote Desktop and shell tests passed.

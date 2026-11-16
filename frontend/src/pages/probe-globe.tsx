// The probe map's globe: a lit, turning earth with nodes, targets and the
// arcs between them lifted off the surface. Drag to turn it, Ctrl / Cmd +
// wheel (or pinch) to zoom; it flies to a region or a chosen marker.
import "@/i18n/pages/probe-globe";
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { geoDistance, geoGraticule10, geoInterpolate, geoOrthographic, geoPath, type GeoPermissibleObjects } from "d3-geo";
import { Locate, Minus, Pause, Play, Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/utils";

export type Tone = "ok" | "fail" | "slow" | "skip" | "idle";
export type GlobePoint = { lat: number; lon: number };
export type GlobeNode = { id: string; name: string; geo: GlobePoint; color: string; title: string; selected: boolean };
export type GlobeTarget = { id: string; name: string; geo: GlobePoint; tone: Tone; title: string; selected: boolean };
export type GlobeLink = { id: string; from: GlobePoint; to: GlobePoint; tone: Tone; active: boolean; title: string };

// The globe is a lit scene with its own fixed palette (like the terminal's):
// bright marks read on the dark earth in either theme.
export const GLOBE_TONE: Record<Tone, string> = { ok: "hsl(158 64% 52%)", fail: "hsl(0 91% 71%)", slow: "hsl(43 96% 56%)", skip: "hsl(215 20% 65%)", idle: "hsl(215 20% 65%)" };
export const NODE_COLOR = "hsl(213 94% 68%)";

const W = 960;
const H = 520;
const R = H / 2 - 30;
const REGIONS: Array<{ id: "world" | "china" | "asia" | "europe" | "america"; at?: [number, number, number] }> = [
  { id: "world" },
  { id: "china", at: [104, 34, 2.3] },
  { id: "asia", at: [115, 18, 1.5] },
  { id: "europe", at: [14, 50, 2.6] },
  { id: "america", at: [-98, 40, 1.9] },
];

// A fixed scatter of stars behind the globe.
const STARS = (() => {
  let seed = 7;
  const next = () => (seed = (seed * 16807) % 2147483647) / 2147483647;
  return Array.from({ length: 90 }, () => ({ x: next() * W, y: next() * H, r: 0.3 + next() * 1.1, o: 0.25 + next() * 0.6 }));
})();

const ease = (t: number) => (t < 0.5 ? 2 * t * t : 1 - (-2 * t + 2) ** 2 / 2);
const clampLat = (value: number) => Math.max(-85, Math.min(85, value));

/** The centre of a set of places (on the sphere) and how far they spread from it, in radians. */
export function spread(points: GlobePoint[]): { lon: number; lat: number; reach: number } | null {
  if (!points.length) return null;
  let x = 0, y = 0, z = 0;
  for (const point of points) {
    const lat = (point.lat * Math.PI) / 180, lon = (point.lon * Math.PI) / 180;
    x += Math.cos(lat) * Math.cos(lon);
    y += Math.cos(lat) * Math.sin(lon);
    z += Math.sin(lat);
  }
  const lon = (Math.atan2(y, x) * 180) / Math.PI;
  const lat = (Math.atan2(z, Math.hypot(x, y)) * 180) / Math.PI;
  const reach = Math.max(...points.map((point) => geoDistance([point.lon, point.lat], [lon, lat])));
  return { lon, lat, reach };
}

/** How close to zoom so places this far apart all show. */
export function zoomFor(reach: number) {
  return reach < 0.12 ? 3 : reach < 0.3 ? 2.2 : reach < 0.6 ? 1.5 : 1;
}

export function ProbeGlobe({ world, nodes, targets, links, placing, onSelect, onPlace, overlay }: {
  world: GeoPermissibleObjects | null;
  nodes: GlobeNode[];
  targets: GlobeTarget[];
  links: GlobeLink[];
  placing: boolean;
  onSelect: (type: "node" | "target", id: string) => void;
  onPlace: (lon: number, lat: number) => void;
  overlay?: ReactNode;
}) {
  const { t } = useI18n();
  const id = useId().replace(/:/g, "");
  const reduced = typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
  const [rotate, setRotate] = useState<[number, number]>([-104, -28]);
  const [zoom, setZoom] = useState(1);
  const [spinning, setSpinning] = useState(!reduced);
  const svgRef = useRef<SVGSVGElement | null>(null);
  const now = useRef({ rotate, zoom });
  now.current = { rotate, zoom };
  const flight = useRef(0);
  const drag = useRef<{ x: number; y: number; rotate: [number, number]; moved: boolean } | null>(null);

  // Markers keep a readable on-screen size when the map is drawn narrow.
  const [screenRatio, setScreenRatio] = useState(1);
  useEffect(() => {
    const svg = svgRef.current;
    if (!svg || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => { const width = svg.getBoundingClientRect().width; if (width > 0) setScreenRatio(Math.min(2.2, Math.max(1, W / width))); });
    observer.observe(svg);
    return () => observer.disconnect();
  }, []);

  // Slow turn while nobody is looking at anything in particular.
  useEffect(() => {
    if (!spinning) return;
    let frame = 0;
    let last = performance.now();
    const step = (time: number) => {
      const elapsed = Math.min(64, time - last);
      last = time;
      setRotate(([lambda, phi]) => [lambda + elapsed * 0.005, phi]);
      frame = requestAnimationFrame(step);
    };
    frame = requestAnimationFrame(step);
    return () => cancelAnimationFrame(frame);
  }, [spinning]);
  useEffect(() => () => cancelAnimationFrame(flight.current), []);

  const flyTo = (lon: number, lat: number, toZoom: number) => {
    setSpinning(false);
    cancelAnimationFrame(flight.current);
    const from: [number, number] = [-now.current.rotate[0], -now.current.rotate[1]];
    const startZoom = now.current.zoom;
    const route = geoInterpolate(from, [lon, clampLat(lat)]);
    if (reduced) { setRotate([-lon, -clampLat(lat)]); setZoom(toZoom); return; }
    const start = performance.now();
    const step = (time: number) => {
      const t = Math.min(1, (time - start) / 900);
      const [l, p] = route(ease(t));
      setRotate([-l, -p]);
      setZoom(startZoom + (toZoom - startZoom) * ease(t));
      if (t < 1) flight.current = requestAnimationFrame(step);
    };
    flight.current = requestAnimationFrame(step);
  };

  // Fly to where the markers are, once they first arrive.
  const fitted = useRef(false);
  useEffect(() => {
    if (fitted.current) return;
    const area = spread([...nodes.map((node) => node.geo), ...targets.map((target) => target.geo)]);
    if (!area) return;
    fitted.current = true;
    flyTo(area.lon, area.lat, zoomFor(area.reach));
  }, [nodes, targets]); // eslint-disable-line react-hooks/exhaustive-deps

  const radius = R * zoom;
  const projection = useMemo(() => geoOrthographic().translate([W / 2, H / 2]).scale(radius).rotate([rotate[0], rotate[1], 0]).clipAngle(90).precision(0.6), [rotate, radius]);
  const path = useMemo(() => geoPath(projection), [projection]);
  const centre: [number, number] = [-rotate[0], -rotate[1]];
  const place = (point: GlobePoint) => (geoDistance([point.lon, point.lat], centre) < Math.PI / 2 - 0.03 ? projection([point.lon, point.lat]) : null);
  // An arc lifted off the surface in the middle, drawn only where it faces us.
  const arc = (from: GlobePoint, to: GlobePoint) => {
    const route = geoInterpolate([from.lon, from.lat], [to.lon, to.lat]);
    const lift = Math.min(0.24, 0.05 + geoDistance([from.lon, from.lat], [to.lon, to.lat]) * 0.13);
    let d = "";
    let pen = false;
    for (let i = 0; i <= 48; i++) {
      const t = i / 48;
      const point = route(t);
      const xy = geoDistance(point, centre) < Math.PI / 2 - 0.01 ? projection(point) : null;
      if (!xy) { pen = false; continue; }
      const k = 1 + lift * Math.sin(Math.PI * t);
      d += `${pen ? "L" : "M"}${(W / 2 + (xy[0] - W / 2) * k).toFixed(1)},${(H / 2 + (xy[1] - H / 2) * k).toFixed(1)}`;
      pen = true;
    }
    return d;
  };

  const svgPoint = (event: { clientX: number; clientY: number }) => {
    const rect = svgRef.current!.getBoundingClientRect();
    return [((event.clientX - rect.left) / rect.width) * W, ((event.clientY - rect.top) / rect.height) * H] as const;
  };
  const zoomBy = (factor: number) => setZoom((current) => Math.max(0.8, Math.min(9, current * factor)));
  useEffect(() => {
    const svg = svgRef.current;
    if (!svg) return;
    const wheel = (event: WheelEvent) => {
      if (!event.ctrlKey && !event.metaKey) return; // the plain wheel scrolls the page
      event.preventDefault();
      setSpinning(false);
      zoomBy(event.deltaY < 0 ? 1.2 : 1 / 1.2);
    };
    svg.addEventListener("wheel", wheel, { passive: false });
    return () => svg.removeEventListener("wheel", wheel);
  }, []);
  const onPointerDown = (event: React.PointerEvent) => {
    cancelAnimationFrame(flight.current);
    drag.current = { x: event.clientX, y: event.clientY, rotate, moved: false };
  };
  const onPointerMove = (event: React.PointerEvent) => {
    const state = drag.current;
    if (!state) return;
    const rect = svgRef.current!.getBoundingClientRect();
    const dx = ((event.clientX - state.x) / rect.width) * W, dy = ((event.clientY - state.y) / rect.height) * H;
    if (!state.moved && Math.abs(dx) + Math.abs(dy) > 3) { state.moved = true; setSpinning(false); }
    if (state.moved) {
      const k = 0.28 / zoom;
      setRotate([state.rotate[0] + dx * k, clampLat(state.rotate[1] - dy * k)]);
    }
  };
  const onPointerUp = (event: React.PointerEvent) => {
    const state = drag.current;
    drag.current = null;
    if (state?.moved || !placing) return;
    const [x, y] = svgPoint(event);
    const lonLat = projection.invert?.([x, y]);
    if (!lonLat || Number.isNaN(lonLat[0]) || Math.hypot(x - W / 2, y - H / 2) > radius) return;
    onPlace(lonLat[0], lonLat[1]);
  };
  const pick = (type: "node" | "target", point: GlobePoint, itemId: string) => (event: React.PointerEvent) => {
    if (placing || drag.current?.moved) return;
    event.stopPropagation();
    drag.current = null;
    onSelect(type, itemId);
    flyTo(point.lon, point.lat, Math.max(zoom, 1.4));
  };
  const scale = screenRatio;
  const showTargetNames = zoom >= 1.8;

  return (
    <div className={cn("relative overflow-hidden rounded-xl border bg-[hsl(222_70%_5%)]", placing && "ring-2 ring-primary")}>
      {overlay}
      <div className="absolute left-3 top-3 z-10 inline-flex gap-0.5 rounded-lg bg-black/45 p-0.5 backdrop-blur">
        {REGIONS.map((region) => <PlainButton key={region.id} type="button" onClick={() => { if (region.at) flyTo(region.at[0], region.at[1], region.at[2]); else { setZoom(1); setSpinning(!reduced); } }} className="h-7 rounded-md px-2.5 text-xs text-white/75 hover:bg-white/15 hover:text-white">{t(`probeGlobe.${region.id}`)}</PlainButton>)}
      </div>
      <svg
        ref={svgRef}
        viewBox={`0 0 ${W} ${H}`}
        className={cn("block h-auto w-full touch-none select-none", placing ? "cursor-crosshair" : "cursor-grab active:cursor-grabbing")}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerLeave={() => { drag.current = null; }}
        role="img"
        aria-label={t("probeGlobe.label")}
      >
        <defs>
          <radialGradient id={`${id}-space`} cx="50%" cy="50%" r="75%"><stop offset="0" stopColor="hsl(219 63% 14%)" /><stop offset="1" stopColor="hsl(224 71% 4%)" /></radialGradient>
          <radialGradient id={`${id}-ocean`} cx="38%" cy="30%" r="78%"><stop offset="0" stopColor="hsl(207 67% 54%)" /><stop offset="0.5" stopColor="hsl(210 74% 32%)" /><stop offset="1" stopColor="hsl(214 82% 13%)" /></radialGradient>
          <radialGradient id={`${id}-air`} gradientUnits="userSpaceOnUse" cx={W / 2} cy={H / 2} r={radius + 34}>
            <stop offset={radius / (radius + 34)} stopColor="hsl(207 100% 74%)" stopOpacity="0.55" />
            <stop offset="1" stopColor="hsl(207 100% 74%)" stopOpacity="0" />
          </radialGradient>
          <radialGradient id={`${id}-night`} cx="70%" cy="74%" r="72%"><stop offset="0.35" stopColor="hsl(0 0% 0%)" stopOpacity="0" /><stop offset="1" stopColor="hsl(0 0% 0%)" stopOpacity="0.55" /></radialGradient>
          <radialGradient id={`${id}-shine`} cx="34%" cy="26%" r="40%"><stop offset="0" stopColor="hsl(0 0% 100%)" stopOpacity="0.22" /><stop offset="1" stopColor="hsl(0 0% 100%)" stopOpacity="0" /></radialGradient>
        </defs>
        <style>{`@keyframes gldash{to{stroke-dashoffset:-28}}@keyframes glpulse{0%{opacity:.75;transform:scale(1)}100%{opacity:0;transform:scale(2.8)}}.gl-flow{animation:gldash 1.6s linear infinite}.gl-fail{animation:gldash .9s linear infinite}.gl-pulse{transform-box:fill-box;transform-origin:center;animation:glpulse 1.8s ease-out infinite}@media (prefers-reduced-motion:reduce){.gl-flow,.gl-fail,.gl-pulse{animation:none}}`}</style>
        <rect width={W} height={H} fill={`url(#${id}-space)`} />
        {STARS.map((star, index) => <circle key={index} cx={star.x} cy={star.y} r={star.r} fill="hsl(0 0% 100%)" opacity={star.o} />)}
        <circle cx={W / 2} cy={H / 2} r={radius + 34} fill={`url(#${id}-air)`} />
        <path d={path({ type: "Sphere" }) || ""} fill={`url(#${id}-ocean)`} />
        <path d={path(geoGraticule10()) || ""} fill="none" stroke="hsl(213 100% 81%)" strokeWidth={0.4} strokeOpacity={0.22} />
        {world && <path d={path(world) || ""} fill="hsl(137 23% 40%)" stroke="hsl(135 33% 79%)" strokeWidth={0.45} strokeOpacity={0.55} />}
        <path d={path({ type: "Sphere" }) || ""} fill={`url(#${id}-night)`} pointerEvents="none" />
        <path d={path({ type: "Sphere" }) || ""} fill={`url(#${id}-shine)`} pointerEvents="none" />
        {links.map((link) => {
          const d = arc(link.from, link.to);
          if (!d) return null;
          const color = GLOBE_TONE[link.tone];
          return (
            <g key={link.id} opacity={link.active ? 1 : 0.3}>
              <path d={d} fill="none" stroke={color} strokeWidth={(link.active ? 4 : 2) * scale} strokeOpacity={0.18} strokeLinecap="round" />
              <path d={d} fill="none" stroke={color} strokeWidth={(link.active ? 1.8 : 1.1) * scale} strokeLinecap="round"
                strokeDasharray={link.tone === "fail" ? `${6 * scale} ${6 * scale}` : link.tone === "skip" ? `${2 * scale} ${5 * scale}` : `${12 * scale} ${2 * scale}`}
                className={link.tone === "fail" ? "gl-fail" : link.tone === "ok" ? "gl-flow" : undefined}>
                <title>{link.title}</title>
              </path>
            </g>
          );
        })}
        {targets.map((target) => {
          const point = place(target.geo);
          if (!point) return null;
          const color = GLOBE_TONE[target.tone];
          return (
            <g key={target.id} transform={`translate(${point[0]},${point[1]}) scale(${scale})`} className="cursor-pointer" onPointerUp={pick("target", target.geo, target.id)}>
              {target.tone === "fail" && <circle r={7} fill={color} className="gl-pulse" />}
              <circle r={target.selected ? 7.5 : 6} fill={color} stroke="hsl(213 77% 7%)" strokeWidth={2} />
              {target.tone === "ok" && <path d="M-2.6 0.2 L-0.6 2.2 L2.8 -1.8" fill="none" stroke="hsl(213 77% 7%)" strokeWidth={1.6} strokeLinecap="round" strokeLinejoin="round" />}
              {target.tone === "fail" && <path d="M-2.2 -2.2 L2.2 2.2 M2.2 -2.2 L-2.2 2.2" stroke="hsl(213 77% 7%)" strokeWidth={1.6} strokeLinecap="round" />}
              {(target.selected || showTargetNames) && <text x={9} y={3.5} fontSize={10.5} fill="hsl(210 40% 98%)" stroke="hsl(221 70% 5%)" strokeWidth={3} paintOrder="stroke">{target.name}</text>}
              <title>{target.title}</title>
            </g>
          );
        })}
        {nodes.map((node, index) => {
          const point = place(node.geo);
          if (!point) return null;
          // Nodes in one place keep their true spot; only their names stack.
          const stacked = nodes.slice(0, index).filter((other) => Math.abs(other.geo.lat - node.geo.lat) < 0.3 && Math.abs(other.geo.lon - node.geo.lon) < 0.3).length;
          return (
            <g key={node.id} transform={`translate(${point[0]},${point[1]}) scale(${scale})`} className="cursor-pointer" onPointerUp={pick("node", node.geo, node.id)}>
              <circle r={11} fill={node.color} opacity={0.18} className={stacked ? undefined : "gl-pulse"} />
              <rect x={-6.5} y={-6.5} width={13} height={13} rx={3} fill="hsl(213 77% 7%)" stroke={node.color} strokeWidth={node.selected ? 3 : 2} />
              <rect x={-3} y={-3} width={6} height={6} rx={1.2} fill={node.color} />
              <text x={10} y={4 + stacked * 14} fontSize={11} fontWeight={600} fill="hsl(210 40% 98%)" stroke="hsl(221 70% 5%)" strokeWidth={3} paintOrder="stroke">{node.name}</text>
              <title>{node.title}</title>
            </g>
          );
        })}
      </svg>
      <div className="absolute bottom-3 right-3 flex flex-col gap-1">
        <Button variant="outline" size="icon" className="h-7 w-7 border-white/20 bg-black/45 text-white hover:bg-white/15 hover:text-white" onClick={() => setSpinning((value) => !value)} aria-label={t(spinning ? "probeGlobe.stopTurning" : "probeGlobe.turn")} title={t(spinning ? "probeGlobe.stopTurning" : "probeGlobe.turn")}>{spinning ? <Pause className="h-3.5 w-3.5" /> : <Play className="h-3.5 w-3.5" />}</Button>
        <Button variant="outline" size="icon" className="h-7 w-7 border-white/20 bg-black/45 text-white hover:bg-white/15 hover:text-white" onClick={() => zoomBy(1.4)} aria-label={t("probeGlobe.zoomIn")}><Plus className="h-3.5 w-3.5" /></Button>
        <Button variant="outline" size="icon" className="h-7 w-7 border-white/20 bg-black/45 text-white hover:bg-white/15 hover:text-white" onClick={() => zoomBy(1 / 1.4)} aria-label={t("probeGlobe.zoomOut")}><Minus className="h-3.5 w-3.5" /></Button>
        <Button variant="outline" size="icon" className="h-7 w-7 border-white/20 bg-black/45 text-white hover:bg-white/15 hover:text-white" onClick={() => { const area = spread([...nodes.map((node) => node.geo), ...targets.map((target) => target.geo)]); if (area) flyTo(area.lon, area.lat, zoomFor(area.reach)); else setZoom(1); }} aria-label={t("probeGlobe.showAll")}><Locate className="h-3.5 w-3.5" /></Button>
      </div>
    </div>
  );
}

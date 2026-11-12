// Saving a chart: its numbers as CSV, or the picture as PNG. The picture's
import { paperColors } from "@/lib/color-values";
// colors come from CSS variables, which a standalone image cannot read, so
// they are written into a copy of the drawing first.

export type ExportSeries = { name: string; points: number[][] };

const csvCell = (value: string) => (/[",\n]/.test(value) ? `"${value.replace(/"/g, '""')}"` : value);

/** One row per moment, one column per series; a series without a value there is left empty. */
export function seriesToCsv(series: ExportSeries[]): string {
  const times = Array.from(new Set(series.flatMap((item) => item.points.map((point) => point[0])))).sort((a, b) => a - b);
  const lookup = series.map((item) => new Map(item.points.map((point) => [point[0], point[1]])));
  const header = ["time", ...series.map((item) => csvCell(item.name))].join(",");
  const rows = times.map((time) => [new Date(time * 1000).toISOString(), ...lookup.map((values) => {
    const value = values.get(time);
    return value === undefined ? "" : String(value);
  })].join(","));
  return [header, ...rows].join("\n") + "\n";
}

export function fileSafe(name: string): string {
  return name.replace(/[\\/:*?"<>|\s]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 80) || "chart";
}

export function save(blob: Blob, name: string) {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(blob);
  link.download = name;
  link.click();
  window.setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}

export function downloadCsv(series: ExportSeries[], name: string) {
  // A byte-order mark lets Excel read Chinese names correctly.
  save(new Blob(["﻿" + seriesToCsv(series)], { type: "text/csv;charset=utf-8" }), `${fileSafe(name)}.csv`);
}

const PAINTED = ["fill", "stroke", "stop-color"] as const;

/** A copy of an SVG with every color resolved, ready to draw as an image. */
function resolvedCopy(svg: SVGSVGElement): SVGSVGElement {
  const copy = svg.cloneNode(true) as SVGSVGElement;
  const originals = [svg, ...Array.from(svg.querySelectorAll("*"))];
  const copies = [copy, ...Array.from(copy.querySelectorAll("*"))];
  originals.forEach((element, index) => {
    const target = copies[index];
    if (!target) return;
    const style = getComputedStyle(element);
    for (const property of PAINTED) {
      const value = style.getPropertyValue(property);
      if (value && value !== "none") target.setAttribute(property, value);
    }
    if (element instanceof SVGTextElement) target.setAttribute("font-family", style.fontFamily);
  });
  copy.setAttribute("xmlns", "http://www.w3.org/2000/svg");
  return copy;
}

export async function downloadPng(svg: SVGSVGElement, name: string, title?: string) {
  const box = svg.getBoundingClientRect();
  const width = Math.ceil(box.width);
  const titleHeight = title ? 28 : 0;
  const height = Math.ceil(box.height) + titleHeight;
  const scale = Math.max(2, window.devicePixelRatio || 1);
  const markup = new XMLSerializer().serializeToString(resolvedCopy(svg));
  const image = new Image();
  const url = URL.createObjectURL(new Blob([markup], { type: "image/svg+xml;charset=utf-8" }));
  try {
    await new Promise<void>((resolve, reject) => {
      image.onload = () => resolve();
      image.onerror = () => reject(new Error("the chart could not be drawn"));
      image.src = url;
    });
    const canvas = document.createElement("canvas");
    canvas.width = width * scale;
    canvas.height = height * scale;
    const context = canvas.getContext("2d");
    if (!context) throw new Error("the chart could not be drawn");
    context.scale(scale, scale);
    const page = getComputedStyle(document.body);
    context.fillStyle = page.backgroundColor || paperColors.paper;
    context.fillRect(0, 0, width, height);
    if (title) {
      context.fillStyle = page.color || paperColors.ink;
      context.font = `600 13px ${page.fontFamily}`;
      context.fillText(title, 8, 18);
    }
    context.drawImage(image, 0, titleHeight, width, height - titleHeight);
    const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, "image/png"));
    if (!blob) throw new Error("the chart could not be drawn");
    save(blob, `${fileSafe(name)}.png`);
  } finally {
    URL.revokeObjectURL(url);
  }
}

/**
 * Stretches where a series is outside its usual range: more than `sigmas`
 * standard deviations from the mean of the week before.
 */
export function unusualStretches(points: number[][], mean: number, stddev: number, sigmas = 3): Array<{ from: number; to: number }> {
  if (!(stddev > 0)) return [];
  const low = mean - sigmas * stddev;
  const high = mean + sigmas * stddev;
  const out: Array<{ from: number; to: number }> = [];
  let start: number | null = null;
  let last = 0;
  for (const [time, value] of points) {
    const outside = value < low || value > high;
    if (outside && start === null) start = time;
    if (!outside && start !== null) {
      out.push({ from: start, to: last });
      start = null;
    }
    last = time;
  }
  if (start !== null) out.push({ from: start, to: last });
  return out;
}

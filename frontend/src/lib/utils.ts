import { clsx, type ClassValue } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";
import { formatBytes as formatByteValue, formatTimestamp } from "./formatters";

// The type scale's names (tailwind.config.ts) are font sizes, not colours:
// without this, text-caption and text-muted-foreground would cancel out.
const twMerge = extendTailwindMerge({
  extend: { classGroups: { "font-size": [{ text: ["micro", "caption", "body-sm", "body", "title", "heading"] }] } },
});

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

export function formatDate(value?: string) {
  return formatTimestamp(value);
}

export function formatBytes(value?: number | string) {
  return formatByteValue(value);
}

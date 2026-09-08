import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";
import { formatBytes as formatByteValue, formatTimestamp } from "./formatters";

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

export function formatDate(value?: string) {
  return formatTimestamp(value);
}

export function formatBytes(value?: number | string) {
  return formatByteValue(value);
}

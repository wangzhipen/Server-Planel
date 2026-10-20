import { cn } from "@/lib/utils";

const palette = ["bg-sky-500/15 text-sky-600 dark:text-sky-300", "bg-emerald-500/15 text-emerald-600 dark:text-emerald-300", "bg-violet-500/15 text-violet-600 dark:text-violet-300", "bg-amber-500/15 text-amber-700 dark:text-amber-300", "bg-rose-500/15 text-rose-600 dark:text-rose-300", "bg-cyan-500/15 text-cyan-700 dark:text-cyan-300", "bg-indigo-500/15 text-indigo-600 dark:text-indigo-300", "bg-lime-500/15 text-lime-700 dark:text-lime-300"];

export function appTone(id: string) {
  let hash = 0;
  for (const char of id) hash = (hash * 31 + char.charCodeAt(0)) >>> 0;
  return palette[hash % palette.length];
}

export function appInitials(name: string) {
  const words = name.replace(/[()]/g, " ").split(/[\s.-]+/).filter(Boolean);
  if (words.length > 1 && /^[A-Z]/.test(words[1])) return (words[0][0] + words[1][0]).toUpperCase();
  return name.replace(/[^A-Za-z0-9]/g, "").slice(0, 2).replace(/^./, (c) => c.toUpperCase());
}


export function AppAvatar({ id, name, small }: { id: string; name: string; small?: boolean }) {
  return <span aria-hidden className={cn("grid shrink-0 place-items-center rounded-xl font-semibold", small ? "h-8 w-8 text-[11px]" : "h-11 w-11 text-sm", appTone(id))}>{appInitials(name)}</span>;
}

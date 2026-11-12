import { useRef, useState } from "react";
import { Check, ChevronDown } from "lucide-react";
import { Popover } from "@/components/ui/popover";
import { PlainButton } from "@/components/ui/plain-button";

/** Database-local picker using the panel's existing card surface and theme. */
export function DatabaseSelect({ label, value, options, disabled, onChange }: {
  label: string; value: string; options: { value: string; label: string }[];
  disabled?: boolean; onChange: (value: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [side, setSide] = useState<"top" | "bottom">("bottom");
  const trigger = useRef<HTMLButtonElement>(null);
  const selected = options.find(option => option.value === value);
  function expand() {
    const rect = trigger.current?.getBoundingClientRect();
    let edge = window.innerHeight;
    for (let parent = trigger.current?.parentElement; parent; parent = parent.parentElement) {
      if (/(auto|scroll)/.test(getComputedStyle(parent).overflowY)) edge = Math.min(edge, parent.getBoundingClientRect().bottom);
    }
    setSide(rect && edge - rect.bottom < 200 && rect.top > 250 ? "top" : "bottom");
    setOpen(true);
  }
  return <Popover open={open && !disabled} onOpenChange={setOpen} align="start" side={side}
    trigger={<PlainButton ref={trigger} type="button" aria-label={label} aria-haspopup="menu" aria-expanded={open && !disabled} disabled={disabled}
      className="flex h-9 max-w-full items-center gap-2 rounded-lg border bg-card px-3 text-sm text-foreground hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
      onClick={() => open ? setOpen(false) : expand()} onKeyDown={event => { if (event.key === "ArrowDown") { event.preventDefault(); expand(); requestAnimationFrame(() => trigger.current?.parentElement?.querySelector<HTMLButtonElement>('[role="menuitemradio"]')?.focus()); } }}>
      <span className="min-w-0 truncate">{selected?.label ?? value}</span><ChevronDown className="h-4 w-4 shrink-0 text-muted-foreground" /></PlainButton>}
    className="max-h-60 max-w-[calc(100vw-3rem)] overflow-auto">
    {options.map(option => <PlainButton key={option.value} type="button" role="menuitemradio" aria-checked={value === option.value}
      className={`flex min-h-9 w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm text-foreground hover:bg-muted focus:bg-muted focus:outline-none ${value === option.value ? "bg-primary/10" : ""}`}
      onKeyDown={event => { const items = Array.from(event.currentTarget.parentElement!.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]')); const index = items.indexOf(event.currentTarget); if (event.key === "ArrowDown" || event.key === "ArrowUp") { event.preventDefault(); items[(index + (event.key === "ArrowDown" ? 1 : items.length - 1)) % items.length]?.focus(); } if (event.key === "Escape") trigger.current?.focus(); }}
      onClick={() => { onChange(option.value); setOpen(false); trigger.current?.focus(); }}>
      <span className="min-w-0 flex-1 break-all">{option.label}</span>{value === option.value && <Check className="h-4 w-4 shrink-0 text-primary" />}</PlainButton>)}
  </Popover>;
}

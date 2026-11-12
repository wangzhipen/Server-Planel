import { forwardRef, useEffect, useId, useMemo, useRef, useState, type InputHTMLAttributes } from "react";
import { Check, ChevronsUpDown } from "lucide-react";
import { cn } from "@/lib/utils";
import { moveIndex } from "./keyboard";

export interface ComboboxOption {
  value: string;
  label: string;
  /** Shown under the label, and searched too. */
  description?: string;
  disabled?: boolean;
}

/** The options that match what was typed: every word must appear in the
 * label, the value or the description, in any order, ignoring case. */
export function filterOptions(options: ComboboxOption[], query: string): ComboboxOption[] {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return options;
  return options.filter((option) => {
    const text = `${option.label} ${option.value} ${option.description ?? ""}`.toLowerCase();
    return words.every((word) => text.includes(word));
  });
}

/** A text field with a list of suggestions to pick from: for a choice out of
 * many (hosts, images, time zones). Typing filters the list, arrows move,
 * Enter picks, Escape closes. With allowCustom, what was typed is also a
 * valid value. */
export const Combobox = forwardRef<HTMLInputElement, Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "onChange"> & {
  value: string;
  onValueChange: (value: string) => void;
  options: ComboboxOption[];
  allowCustom?: boolean;
  emptyText?: string;
}>(({ value, onValueChange, options, allowCustom = false, emptyText = "—", className, disabled, placeholder, ...props }, ref) => {
  const listId = useId();
  const [open, setOpen] = useState(false);
  const selected = options.find((option) => option.value === value);
  const [query, setQuery] = useState(selected?.label ?? value);
  const [active, setActive] = useState(-1);
  const list = useRef<HTMLUListElement>(null);
  useEffect(() => { if (!open) setQuery(selected?.label ?? value); }, [open, selected?.label, value]);
  const shown = useMemo(() => (open && query !== (selected?.label ?? value) ? filterOptions(options, query) : options), [open, options, query, selected?.label, value]);
  useEffect(() => { list.current?.querySelector<HTMLElement>(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" }); }, [active]);
  const pick = (option: ComboboxOption) => {
    if (option.disabled) return;
    onValueChange(option.value);
    setQuery(option.label);
    setOpen(false);
  };
  const commitTyped = () => {
    const exact = options.find((option) => option.label.toLowerCase() === query.trim().toLowerCase() || option.value === query.trim());
    if (exact) onValueChange(exact.value);
    else if (allowCustom) onValueChange(query.trim());
    setOpen(false);
  };
  return (
    <div className="relative">
      <input
        ref={ref}
        role="combobox"
        aria-expanded={open}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={open && active >= 0 ? `${listId}-${active}` : undefined}
        autoComplete="off"
        disabled={disabled}
        placeholder={placeholder}
        value={query}
        onChange={(event) => { setQuery(event.target.value); setOpen(true); setActive(0); }}
        onFocus={() => setOpen(true)}
        onClick={() => setOpen(true)}
        onBlur={() => commitTyped()}
        onKeyDown={(event) => {
          if (event.key === "Escape" && open) { event.preventDefault(); event.stopPropagation(); setOpen(false); return; }
          if (event.key === "Enter" && open) {
            event.preventDefault();
            if (active >= 0 && shown[active]) pick(shown[active]); else commitTyped();
            return;
          }
          if (event.key === "Home" || event.key === "End") return;
          const next = moveIndex(event.key, active, shown.map((option) => !option.disabled));
          if (next === null) return;
          event.preventDefault();
          setOpen(true);
          setActive(next);
        }}
        className={cn("flex h-9 w-full rounded-md border bg-background py-1 pl-3 pr-8 text-sm outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50 aria-[invalid=true]:border-destructive aria-[invalid=true]:focus-visible:ring-destructive/40", className)}
        {...props}
      />
      <ChevronsUpDown aria-hidden className="pointer-events-none absolute right-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
      {open && !disabled && (
        <ul ref={list} id={listId} role="listbox" className="absolute left-0 right-0 top-[calc(100%+0.25rem)] z-50 max-h-64 overflow-y-auto rounded-lg border bg-card p-1 shadow-elev3">
          {shown.length === 0 ? (
            <li className="px-2.5 py-2 text-sm text-muted-foreground">{allowCustom && query.trim() ? query.trim() : emptyText}</li>
          ) : shown.map((option, index) => (
            <li
              key={option.value}
              id={`${listId}-${index}`}
              data-index={index}
              role="option"
              aria-selected={option.value === value}
              aria-disabled={option.disabled || undefined}
              onMouseDown={(event) => { event.preventDefault(); pick(option); }}
              onMouseEnter={() => setActive(index)}
              className={cn(
                "flex cursor-pointer items-start gap-2 rounded-md px-2.5 py-1.5 text-sm",
                index === active && "bg-muted",
                option.disabled && "cursor-not-allowed opacity-50",
              )}
            >
              <Check aria-hidden className={cn("mt-0.5 h-4 w-4 shrink-0", option.value === value ? "text-primary" : "invisible")} />
              <span className="min-w-0">
                <span className="block truncate">{option.label}</span>
                {option.description && <span className="block truncate text-xs text-muted-foreground">{option.description}</span>}
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
});
Combobox.displayName = "Combobox";

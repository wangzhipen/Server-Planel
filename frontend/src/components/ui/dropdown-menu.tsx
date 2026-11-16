import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { MenuItem, MenuLabel, MenuSeparator, Popover } from "./popover";
import { moveIndex, typeAhead } from "./keyboard";

export type DropdownItem =
  | { label: ReactNode; onSelect?: () => void; href?: string; icon?: ReactNode; hint?: ReactNode; destructive?: boolean; disabled?: boolean }
  | { separator: true }
  | { heading: string };

/** A button that opens a list of actions. Opening moves focus to the first
 * action; arrows, Home, End and the first letter move between actions; Enter
 * runs one; Escape closes and returns focus to the button. */
export function DropdownMenu({ trigger, label, items, align = "end", side = "bottom", className }: {
  /** The button's content (an icon, or text and a chevron). */
  trigger: ReactNode;
  /** The button's accessible name, needed when the trigger is only an icon. */
  label: string;
  items: DropdownItem[];
  align?: "start" | "end";
  side?: "top" | "bottom";
  className?: string;
}) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const menuItems = () => Array.from(panel.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? []);
  useEffect(() => {
    if (open) menuItems().find((item) => !item.hasAttribute("disabled"))?.focus();
  }, [open]);
  const close = (refocus: boolean) => {
    setOpen(false);
    if (refocus) button.current?.focus();
  };
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const elements = menuItems();
    const enabled = elements.map((item) => !item.hasAttribute("disabled"));
    const current = elements.indexOf(document.activeElement as HTMLElement);
    if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); close(true); return; }
    if (event.key === "Tab") { close(false); return; }
    const next = moveIndex(event.key, current, enabled) ?? typeAhead(event.key, current, elements.map((item) => item.textContent || ""), enabled);
    if (next === null) return;
    event.preventDefault();
    elements[next]?.focus();
  };
  return (
    <Popover
      open={open}
      onOpenChange={(value) => (value ? setOpen(true) : close(true))}
      align={align}
      side={side}
      className={className}
      trigger={
        <button
          ref={button}
          type="button"
          aria-label={label}
          aria-haspopup="menu"
          aria-expanded={open}
          onClick={() => setOpen((value) => !value)}
          onKeyDown={(event) => { if (event.key === "ArrowDown" && !open) { event.preventDefault(); setOpen(true); } }}
          className="inline-flex h-9 min-w-9 items-center justify-center gap-1.5 rounded-md px-2 text-sm transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          {trigger}
        </button>
      }
    >
      <div ref={panel} onKeyDown={onKeyDown}>
        {items.map((item, index) => {
          if ("separator" in item) return <MenuSeparator key={index} />;
          if ("heading" in item) return <MenuLabel key={index}>{item.heading}</MenuLabel>;
          return (
            <MenuItem key={index} icon={item.icon} hint={item.hint} href={item.href} destructive={item.destructive} disabled={item.disabled} onSelect={() => { close(true); item.onSelect?.(); }}>
              {item.label}
            </MenuItem>
          );
        })}
      </div>
    </Popover>
  );
}

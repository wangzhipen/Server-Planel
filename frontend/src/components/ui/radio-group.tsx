import { forwardRef, useRef, type InputHTMLAttributes, type ReactNode } from "react";
import { cn } from "@/lib/utils";
import { moveIndex } from "./keyboard";

export interface RadioOption<T extends string> {
  value: T;
  label: ReactNode;
  description?: ReactNode;
  disabled?: boolean;
}

/** One choice out of a few, all visible. Tab enters the group at the chosen
 * option; arrow keys move and choose, like native radio buttons. */
export function RadioGroup<T extends string>({ value, onValueChange, options, label, orientation = "vertical", disabled, className }: {
  value: T;
  onValueChange: (value: T) => void;
  options: Array<RadioOption<T>>;
  /** The group's accessible name. */
  label: string;
  orientation?: "vertical" | "horizontal";
  disabled?: boolean;
  className?: string;
}) {
  const refs = useRef<Array<HTMLButtonElement | null>>([]);
  const enabled = options.map((option) => !disabled && !option.disabled);
  const selected = options.findIndex((option) => option.value === value);
  const focusable = selected >= 0 && enabled[selected] ? selected : enabled.indexOf(true);
  return (
    <div role="radiogroup" aria-label={label} aria-orientation={orientation} className={cn(orientation === "horizontal" ? "flex flex-wrap gap-2" : "grid gap-2", className)}>
      {options.map((option, index) => {
        const checked = option.value === value;
        return (
          <button
            key={option.value}
            ref={(node) => { refs.current[index] = node; }}
            type="button"
            role="radio"
            aria-checked={checked}
            disabled={!enabled[index]}
            tabIndex={index === focusable ? 0 : -1}
            onClick={() => onValueChange(option.value)}
            onKeyDown={(event) => {
              const next = moveIndex(event.key, index, enabled, "both");
              if (next === null) return;
              event.preventDefault();
              refs.current[next]?.focus();
              onValueChange(options[next].value);
            }}
            className={cn(
              "flex min-h-0 items-start gap-2.5 rounded-lg border px-3 py-2 text-left text-sm transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50",
              checked ? "border-primary/60 bg-primary/5" : "hover:bg-muted/60",
            )}
          >
            <span aria-hidden className={cn("mt-0.5 grid h-4 w-4 shrink-0 place-items-center rounded-full border", checked ? "border-primary" : "border-input")}>
              {checked && <span className="h-2 w-2 rounded-full bg-primary" />}
            </span>
            <span className="min-w-0">
              <span className="block font-medium">{option.label}</span>
              {option.description && <span className="mt-0.5 block text-xs text-muted-foreground">{option.description}</span>}
            </span>
          </button>
        );
      })}
    </div>
  );
}

/** One radio button, for a choice whose options are laid out by the page
 * (a table row, a card). Group them with the same name; prefer RadioGroup. */
export const Radio = forwardRef<HTMLInputElement, Omit<InputHTMLAttributes<HTMLInputElement>, "type">>(({ className, ...props }, ref) => (
  <input ref={ref} type="radio" className={cn("h-4 w-4 shrink-0 accent-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50", className)} {...props} />
));
Radio.displayName = "Radio";

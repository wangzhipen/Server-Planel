import { cn } from "@/lib/utils";

/** A few mutually exclusive views or ranges side by side ("1 h · 24 h ·
 * 7 d"). Each is a toggle button, so Tab moves between them and the chosen
 * one is announced as pressed. For a form choice, use RadioGroup. */
export function Segmented<T extends string>({ value, onValueChange, options, label, size = "sm", className }: {
  value: T;
  onValueChange: (value: T) => void;
  options: Array<{ value: T; label: string; disabled?: boolean }>;
  label: string;
  size?: "sm" | "md";
  className?: string;
}) {
  return (
    <div role="group" aria-label={label} className={cn("inline-flex gap-0.5 rounded-lg bg-muted p-0.5", className)}>
      {options.map((option) => {
        const active = option.value === value;
        return (
          <button
            key={option.value}
            type="button"
            aria-pressed={active}
            disabled={option.disabled}
            onClick={() => onValueChange(option.value)}
            className={cn(
              "min-h-0 rounded-md px-3 transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50",
              size === "sm" ? "h-8 text-xs" : "h-9 text-sm",
              active ? "bg-card font-medium text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground",
            )}
          >
            {option.label}
          </button>
        );
      })}
    </div>
  );
}

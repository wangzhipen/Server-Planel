import { forwardRef, type ButtonHTMLAttributes } from "react";
import { cn } from "@/lib/utils";

/** An on/off switch for settings that take effect at once. Space and Enter
 * toggle it (it is a button); screen readers hear "switch, on/off". */
export const Switch = forwardRef<HTMLButtonElement, Omit<ButtonHTMLAttributes<HTMLButtonElement>, "onChange" | "value"> & {
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
  size?: "sm" | "md";
}>(({ checked, onCheckedChange, size = "md", className, disabled, onClick, ...props }, ref) => (
  <button
    ref={ref}
    type="button"
    role="switch"
    aria-checked={checked}
    data-state={checked ? "on" : "off"}
    disabled={disabled}
    onClick={(event) => { onClick?.(event); if (!event.defaultPrevented) onCheckedChange(!checked); }}
    className={cn(
      "relative inline-flex shrink-0 items-center rounded-full border border-transparent transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 disabled:cursor-not-allowed disabled:opacity-50",
      size === "sm" ? "h-4 w-7 min-h-0" : "h-5 w-9 min-h-0",
      checked ? "bg-primary" : "bg-input",
      className,
    )}
    {...props}
  >
    <span
      aria-hidden
      className={cn(
        "pointer-events-none block rounded-full bg-background shadow-elev1 transition-transform",
        size === "sm" ? "h-3 w-3" : "h-4 w-4",
        checked ? (size === "sm" ? "translate-x-3" : "translate-x-4") : "translate-x-0.5",
      )}
    />
  </button>
));
Switch.displayName = "Switch";

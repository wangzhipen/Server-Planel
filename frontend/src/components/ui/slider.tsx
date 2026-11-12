import { forwardRef, type InputHTMLAttributes } from "react";
import { cn } from "@/lib/utils";

/** A range slider in the theme's colour; arrow keys, Home and End work as usual. */
export const Slider = forwardRef<HTMLInputElement, Omit<InputHTMLAttributes<HTMLInputElement>, "type">>(({ className, ...props }, ref) => (
  <input ref={ref} type="range" className={cn("h-2 w-full cursor-pointer rounded-full accent-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50", className)} {...props} />
));
Slider.displayName = "Slider";

/** A colour well: the browser's own colour picker behind a bordered swatch. */
export const ColorInput = forwardRef<HTMLInputElement, Omit<InputHTMLAttributes<HTMLInputElement>, "type">>(({ className, ...props }, ref) => (
  <input ref={ref} type="color" className={cn("h-9 w-10 cursor-pointer rounded-md border bg-background p-1 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50", className)} {...props} />
));
ColorInput.displayName = "ColorInput";

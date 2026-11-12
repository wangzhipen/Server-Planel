import { forwardRef, type ButtonHTMLAttributes } from "react";
import { cn } from "@/lib/utils";

/**
 * A button that brings no look of its own, for rows, chips and tiles that are
 * styled where they are used. It is type="button" unless told otherwise, shows
 * the focus ring on the keyboard and dims when disabled. Use Button for actions.
 */
export const PlainButton = forwardRef<HTMLButtonElement, ButtonHTMLAttributes<HTMLButtonElement>>(({ className, type = "button", ...props }, ref) => (
  <button ref={ref} type={type} data-slot="plain-button" className={cn("focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed", className)} {...props} />
));
PlainButton.displayName = "PlainButton";

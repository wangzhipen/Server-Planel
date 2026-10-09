import { cva, type VariantProps } from "class-variance-authority";
import { forwardRef, useId, type ButtonHTMLAttributes } from "react";
import { cn } from "@/lib/utils";

const buttonVariants = cva(
  "inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-md text-sm font-medium transition-colors motion-reduce:transition-none active:brightness-95 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground shadow-sm hover:bg-primary/90 active:bg-primary/80",
        secondary: "bg-muted text-foreground hover:bg-muted/75",
        outline: "border bg-background hover:bg-accent hover:text-accent-foreground",
        ghost: "hover:bg-accent hover:text-accent-foreground",
        destructive: "bg-destructive text-destructive-foreground hover:bg-destructive/90",
      },
      size: {
        default: "h-10 px-4 py-2",
        sm: "h-9 rounded-md px-3",
        lg: "h-11 rounded-lg px-7",
        icon: "h-10 w-10",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
);

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement>, VariantProps<typeof buttonVariants> { loading?: boolean; loadingLabel?: string; disabledReason?: string; }

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(({ className, variant, size, loading = false, loadingLabel, disabledReason, disabled, children, ...props }, ref) => {
  const reasonId = useId();
  const blocked = disabled || loading;
  const control = <button ref={ref} className={cn(buttonVariants({ variant, size, className }))} {...props} disabled={blocked} aria-busy={loading || undefined} aria-describedby={blocked && disabledReason ? reasonId : props["aria-describedby"]}>{loading && <span aria-hidden="true" className="h-3.5 w-3.5 shrink-0 animate-spin rounded-full border-2 border-current border-r-transparent motion-reduce:animate-none" />}{loading && loadingLabel ? loadingLabel : children}</button>;
  return blocked && disabledReason ? <span className="inline-flex max-w-full" title={disabledReason} tabIndex={0}>{control}<span id={reasonId} className="sr-only">{disabledReason}</span></span> : control;
});
Button.displayName = "Button";

import { cva, type VariantProps } from "class-variance-authority";
import { forwardRef, useId, type ButtonHTMLAttributes } from "react";
import { cn } from "@/lib/utils";

const buttonVariants = cva(
  "inline-flex select-none items-center justify-center gap-2 whitespace-nowrap rounded-lg text-sm font-medium transition-all duration-150 motion-reduce:transition-none active:scale-[0.98] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-50 [&_svg]:shrink-0 [&[aria-busy=true]>svg:first-of-type]:hidden",
  {
    variants: {
      variant: {
        default: "bg-primary text-primary-foreground shadow-[0_6px_14px_-8px_hsl(var(--primary)/0.7)] hover:bg-primary/90",
        secondary: "bg-muted text-foreground hover:bg-accent hover:text-accent-foreground",
        outline: "border border-input bg-card shadow-elev1 hover:border-primary/40 hover:bg-accent/60 hover:text-accent-foreground",
        ghost: "text-muted-foreground hover:bg-accent hover:text-accent-foreground",
        destructive: "bg-destructive text-destructive-foreground shadow-[0_6px_16px_-8px_hsl(var(--destructive)/0.7)] hover:brightness-110",
        // Text that acts: inside a sentence, a table cell or a message.
        link: "font-normal text-primary underline-offset-4 hover:underline active:scale-100 disabled:text-muted-foreground disabled:no-underline",
      },
      size: {
        default: "h-10 px-4 py-2",
        sm: "h-9 rounded-md px-3",
        lg: "h-11 rounded-lg px-7",
        icon: "h-10 w-10",
        // No box of its own: sized by the text around it.
        inline: "h-auto min-h-0 rounded-sm p-0",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
);

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement>, VariantProps<typeof buttonVariants> { loading?: boolean; loadingLabel?: string; disabledReason?: string; }

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(({ className, variant, size, loading = false, loadingLabel, disabledReason, disabled, children, ...props }, ref) => {
  const reasonId = useId();
  const blocked = disabled || loading;
  const control = <button ref={ref} data-slot="button" className={cn(buttonVariants({ variant, size, className }))} {...props} disabled={blocked} aria-busy={loading || undefined} aria-describedby={blocked && disabledReason ? reasonId : props["aria-describedby"]}>{loading && <span aria-hidden="true" className="h-3.5 w-3.5 shrink-0 animate-spin rounded-full border-2 border-current border-r-transparent motion-reduce:animate-none" />}{loading && loadingLabel ? loadingLabel : children}</button>;
  return blocked && disabledReason ? <span className="inline-flex max-w-full" title={disabledReason} tabIndex={0}>{control}<span id={reasonId} className="sr-only">{disabledReason}</span></span> : control;
});
Button.displayName = "Button";

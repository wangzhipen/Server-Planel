import * as ToastPrimitive from "@radix-ui/react-toast";
import { createContext, useContext, useMemo, useState, type HTMLAttributes, type ReactNode } from "react";
import { cn } from "@/lib/utils";

interface ToastContextValue {
  toast: (title: string, description?: string) => void;
}
const ToastContext = createContext<ToastContextValue | null>(null);

export function ToastProvider({ children }: { children: ReactNode }) {
  const [message, setMessage] = useState<{ title: string; description?: string } | null>(null);
  const value = useMemo(() => ({ toast: (title: string, description?: string) => setMessage({ title, description }) }), []);
  return (
    <ToastContext.Provider value={value}>
      <ToastPrimitive.Provider swipeDirection="right">
        {children}
        <ToastPrimitive.Root open={Boolean(message)} onOpenChange={(open) => !open && setMessage(null)} className="grid gap-1 rounded-xl border bg-card p-4 shadow-2xl">
          <ToastPrimitive.Title className="font-medium">{message?.title}</ToastPrimitive.Title>
          {message?.description && <ToastPrimitive.Description className="text-sm text-muted-foreground">{message.description}</ToastPrimitive.Description>}
        </ToastPrimitive.Root>
        <ToastPrimitive.Viewport className="fixed right-4 top-4 z-[100] flex w-[min(24rem,calc(100%-2rem))] flex-col gap-2 outline-none" />
      </ToastPrimitive.Provider>
    </ToastContext.Provider>
  );
}

export function useToast() {
  const value = useContext(ToastContext);
  if (!value) throw new Error("useToast must be used inside ToastProvider");
  return value;
}

export function ToastNote({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn("rounded-lg border bg-card p-4", className)} {...props} />;
}

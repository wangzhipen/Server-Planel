// What these panels share: running a lab action and small helpers.
import { useState } from "react";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { labErrorText } from "@/pages/vmlab-desktop-shared";

// The client lab's E2 parts: templates, data disks, files, the recycle bin,
// the start order and the resource overview.

export type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

export const messageOf = (failure: unknown) => (failure instanceof Error ? failure.message : String(failure));

export const field = "h-8 rounded-lg border border-input bg-background px-2 text-sm";

export function bytes(size: number) {
  if (size >= 1 << 30) return `${(size / (1 << 30)).toFixed(1)} GB`;
  if (size >= 1 << 20) return `${(size / (1 << 20)).toFixed(1)} MB`;
  if (size >= 1 << 10) return `${(size / (1 << 10)).toFixed(0)} KB`;
  return `${size} B`;
}

// useAct runs one change at a time and says when it failed.
export function useAct(failedTitle: string, after?: () => void) {
  const { tx } = useI18n();
  const { toast } = useToast();
  const [working, setWorking] = useState("");
  const act = async (key: string, work: () => Promise<unknown>, done?: string) => {
    setWorking(key);
    try {
      await work();
      if (done) toast(done, "");
      return true;
    } catch (failure) {
      toast(failedTitle, labErrorText(messageOf(failure), tx));
      return false;
    } finally {
      setWorking("");
      after?.();
    }
  };
  return { working, act };
}

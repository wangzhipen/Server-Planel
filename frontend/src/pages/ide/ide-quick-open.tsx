// Ctrl+P: find a file by part of its name and open it.
import { useEffect, useMemo, useState } from "react";
import { File } from "lucide-react";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { useI18n } from "@/i18n";
import { quickOpen } from "@/lib/ide";
import { cn } from "@/lib/utils";

export function QuickOpen({ open, onOpenChange, files, truncated, onPick }: { open: boolean; onOpenChange: (open: boolean) => void; files: string[] | null; truncated: boolean; onPick: (path: string) => void }) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [index, setIndex] = useState(0);
  const found = useMemo(() => quickOpen(files || [], query), [files, query]);
  useEffect(() => { if (open) { setQuery(""); setIndex(0); } }, [open]);
  useEffect(() => setIndex(0), [query]);
  const pick = (path: string | undefined) => {
    if (!path) return;
    onOpenChange(false);
    onPick(path);
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-xl gap-2 p-3 sm:p-3" aria-describedby={undefined} data-testid="ide-quick-open">
        <DialogHeader><DialogTitle className="text-sm">{t("ide.quickOpen")}</DialogTitle></DialogHeader>
        <Input
          autoFocus
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder={t("ide.quickOpenPlaceholder")}
          aria-label={t("ide.quickOpenPlaceholder")}
          spellCheck={false}
          className="font-mono"
          onKeyDown={(event) => {
            if (event.key === "ArrowDown") { event.preventDefault(); setIndex((value) => Math.min(value + 1, found.length - 1)); }
            else if (event.key === "ArrowUp") { event.preventDefault(); setIndex((value) => Math.max(value - 1, 0)); }
            else if (event.key === "Enter") { event.preventDefault(); pick(found[index]); }
          }}
        />
        <ul className="max-h-[50vh] overflow-y-auto text-xs">
          {files === null ? (
            <li className="px-2 py-1 text-muted-foreground">{t("ide.loading")}</li>
          ) : found.length === 0 ? (
            <li className="px-2 py-1 text-muted-foreground">{t("ide.quickOpenNone")}</li>
          ) : found.map((path, at) => {
            const slash = path.lastIndexOf("/");
            return (
              <li key={path}>
                <PlainButton type="button" className={cn("flex w-full items-center gap-2 rounded px-2 py-1 text-left md:min-h-0", at === index ? "bg-muted" : "hover:bg-muted/60")} onMouseEnter={() => setIndex(at)} onClick={() => pick(path)}>
                  <File className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  <span className="shrink-0 font-medium">{path.slice(slash + 1)}</span>
                  <span className="min-w-0 truncate font-mono text-muted-foreground">{slash > 0 ? path.slice(0, slash) : ""}</span>
                </PlainButton>
              </li>
            );
          })}
        </ul>
        {truncated && <p className="text-micro text-muted-foreground">{t("ide.quickOpenMore")}</p>}
      </DialogContent>
    </Dialog>
  );
}

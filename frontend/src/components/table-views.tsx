import "@/i18n/pages/table-views";
import { useState } from "react";
import { Bookmark, Check, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Popover } from "@/components/ui/popover";
import { useI18n } from "@/i18n";
import { MAX_TABLE_VIEWS, MAX_VIEW_NAME, loadViews, putView, sameView, saveViews, type TablePrefs, type TableView } from "@/lib/data-table";
import { cn } from "@/lib/utils";

/** The views a user saved for one table: click one to show it, or save what
 * the table shows now under a name. */
export function TableViews({ id, columnKeys, fallback, current, onApply }: { id: string; columnKeys: readonly string[]; fallback: TablePrefs; current: Omit<TableView, "name">; onApply: (view: TableView) => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [views, setViews] = useState<TableView[]>([]);
  const [name, setName] = useState("");
  const [failed, setFailed] = useState(false);
  const show = (next: boolean) => {
    // Read on opening: another table of the same name may have saved one.
    if (next) { setViews(loadViews(id, columnKeys, fallback)); setFailed(false); }
    setOpen(next);
  };
  const store = (next: TableView[]) => {
    const kept = saveViews(id, next);
    setFailed(!kept);
    if (kept) setViews(next);
    return kept;
  };
  const trimmed = name.trim();
  const replacing = views.some((view) => view.name === trimmed);
  const full = !replacing && views.length >= MAX_TABLE_VIEWS;
  const save = () => {
    if (!trimmed || full) return;
    if (store(putView(views, { ...current, name: trimmed }))) setName("");
  };
  return (
    <Popover
      open={open}
      onOpenChange={show}
      trigger={<Button type="button" size="sm" variant="outline" aria-label={t("tableViews.title")} title={t("tableViews.title")} onClick={() => show(!open)}><Bookmark className="h-4 w-4" /></Button>}
      className="w-64 p-2"
    >
      <p className="px-2 text-xs font-medium text-muted-foreground">{t("tableViews.title")}</p>
      {views.length > 0 && (
        <ul className="mt-1">
          {views.map((view) => {
            const active = sameView(view, { ...current, name: view.name });
            return (
              <li key={view.name} className={cn("flex items-center rounded-md hover:bg-accent", active && "bg-primary/5")}>
                <PlainButton type="button" aria-pressed={active} className="flex min-w-0 flex-1 items-center gap-2 px-2 py-1.5 text-left text-sm" onClick={() => { onApply(view); setOpen(false); }}>
                  <Check className={cn("h-3.5 w-3.5 shrink-0 text-primary", !active && "invisible")} /><span className="truncate" title={view.name}>{view.name}</span>
                </PlainButton>
                <PlainButton type="button" aria-label={t("tableViews.remove", { name: view.name })} title={t("tableViews.remove", { name: view.name })} className="mr-1 rounded p-1 text-muted-foreground hover:text-foreground" onClick={() => store(views.filter((item) => item !== view))}><X className="h-3.5 w-3.5" /></PlainButton>
              </li>
            );
          })}
        </ul>
      )}
      <p className="px-2 py-1 text-xs text-muted-foreground">{full ? t("tableViews.full") : t("tableViews.hint")}</p>
      <div className="flex gap-2 px-2 pb-1">
        <Input value={name} maxLength={MAX_VIEW_NAME} aria-label={t("tableViews.name")} placeholder={t("tableViews.name")} className="h-8" onChange={(event) => setName(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); save(); } }} />
        <Button type="button" size="sm" disabled={!trimmed || full} onClick={save}>{t(replacing ? "tableViews.replace" : "tableViews.save")}</Button>
      </div>
      {failed && <p role="alert" className="px-2 text-xs text-destructive">{t("tableViews.failed")}</p>}
    </Popover>
  );
}

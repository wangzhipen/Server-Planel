// The note above the file editor for a read-only preview of a large file or
// text in another encoding, with what can be done about it.
import "@/i18n/pages/file-editor";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { formatBytes } from "@/lib/formatters";
import type { FileEditor } from "@/pages/file-manager/shared";

export function EditorNotice({ editor, busy, onPart, onDownload, onConvert }: { editor: FileEditor; busy: boolean; onPart: (part: "head" | "tail") => void; onDownload: () => void; onConvert: () => void }) {
  const { t } = useI18n();
  const [confirm, confirmDialog] = useConfirm();
  const encoding = editor.encoding && editor.encoding !== "utf-8" ? editor.encoding.toUpperCase() : "";
  if (!editor.readOnly && !editor.converted && !encoding) return null;
  return (
    <div className="mb-2 flex shrink-0 flex-wrap items-center gap-2 rounded-md border border-warning/40 bg-warning/5 px-3 py-2 text-xs" role="note">
      {encoding && <Badge variant="secondary">{t("fileEditor.encodingLabel", { encoding })}</Badge>}
      {editor.readOnly === "large" && editor.preview && (
        <>
          <span className="min-w-0 flex-1">{t("fileEditor.largeNote", { size: formatBytes(editor.preview.size), part: t(editor.preview.part === "tail" ? "fileEditor.tail" : "fileEditor.head") })}</span>
          <Button size="sm" variant="outline" disabled={busy || editor.preview.part === "head"} onClick={() => onPart("head")}>{t("fileEditor.showHead")}</Button>
          <Button size="sm" variant="outline" disabled={busy || editor.preview.part === "tail"} onClick={() => onPart("tail")}>{t("fileEditor.showTail")}</Button>
          <Button size="sm" variant="outline" disabled={busy} onClick={onDownload}>{t("fileEditor.download")}</Button>
        </>
      )}
      {editor.readOnly === "encoding" && (
        <>
          <span className="min-w-0 flex-1">{t("fileEditor.encodingNote", { encoding })}</span>
          <Button size="sm" variant="outline" disabled={busy} onClick={async () => { if (await confirm(t("fileEditor.convertConfirm", { name: editor.name, encoding }), { title: t("fileEditor.convert"), confirmLabel: t("fileEditor.convert") })) onConvert(); }}>{t("fileEditor.convert")}</Button>
        </>
      )}
      {editor.converted && <span className="min-w-0 flex-1">{t("fileEditor.converted")}</span>}
      {confirmDialog}
    </div>
  );
}

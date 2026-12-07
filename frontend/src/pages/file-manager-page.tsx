// The file manager of one host: a chain of hooks holds its state and actions
// (pages/file-manager/use-*.ts), and three views draw it.
import { localize } from "@/i18n";
import { cn } from "@/lib/utils";
import { LOCAL_DRAG, parseLocalDrag } from "@/lib/local-files";
import { useFileManagerState } from "@/pages/file-manager/use-file-manager-state";
import { useFileSession } from "@/pages/file-manager/use-file-session";
import { useFileActions } from "@/pages/file-manager/use-file-actions";
import { useFileTransfers } from "@/pages/file-manager/use-file-transfers";
import { useFileCommands } from "@/pages/file-manager/use-file-commands";
import { FileManagerHeader } from "@/pages/file-manager/file-manager-header";
import { FileListPane } from "@/pages/file-manager/file-list-pane";
import { FileManagerFooter } from "@/pages/file-manager/file-manager-footer";
import "@/i18n/pages/file-manager-page";
import { translate } from "@/i18n";
export { successfulFileResponse, FileManagerHostSummary } from "@/pages/file-manager/shared";

export type FileManagerProps = { hostId?: string; hostReady?: boolean; hostReadyMessage?: string; compact?: boolean; clipboardFiles?: File[]; onClipboardFilesConsumed?: () => void; desktopClipboard?: boolean };

/** Everything the views read: the state and actions of one file manager. */
export type FileManagerController = ReturnType<typeof useFileManagerState> & ReturnType<typeof useFileSession> & ReturnType<typeof useFileActions> & ReturnType<typeof useFileTransfers> & ReturnType<typeof useFileCommands>;

export function FileManagerPage(props: FileManagerProps = {}) {
  const part0 = useFileManagerState(props);
  const part1 = useFileSession({ ...part0 });
  const part2 = useFileActions({ ...part0, ...part1 });
  const part3 = useFileTransfers({ ...part0, ...part1, ...part2 });
  const part4 = useFileCommands({ ...part0, ...part1, ...part2, ...part3 });
  const fm: FileManagerController = { ...part0, ...part1, ...part2, ...part3, ...part4 };
  const { dropEnabled, dropFiles, dropping, setDropping, setError, startUpload, uploadLocal } = fm;
  return (
    <div
      className={cn("flex h-full min-h-0 flex-col gap-3", dropping && "rounded-lg outline-dashed outline-2 outline-offset-4 outline-primary")}
      data-testid="file-manager"
      onDragOver={(event) => { if (event.dataTransfer.types.includes("Files") || event.dataTransfer.types.includes(LOCAL_DRAG)) { event.preventDefault(); event.dataTransfer.dropEffect = dropEnabled ? "copy" : "none"; setDropping(true); } }}
      onDragLeave={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDropping(false); }}
      onDrop={(event) => {
        const local = event.dataTransfer.types.includes(LOCAL_DRAG) ? parseLocalDrag(event.dataTransfer.getData(LOCAL_DRAG)) : null;
        if (!local) { if (event.dataTransfer.types.includes("Files")) dropFiles(event); return; }
        event.preventDefault();
        setDropping(false);
        void uploadLocal(local.root, local.entry);
      }}
      onPaste={(event) => {
        if ((event.target as HTMLElement).closest("input,textarea,[contenteditable=true]")) return;
        const files = Array.from(event.clipboardData.files);
        if (!files.length) return;
        event.preventDefault();
        if (dropEnabled) startUpload(files);
        else setError(translate("fileManagerPage.selectADirectoryAnd"));
      }}
    >
      <FileManagerHeader fm={fm} />
      <FileListPane fm={fm} />
      <FileManagerFooter fm={fm} />
    </div>
  );
}

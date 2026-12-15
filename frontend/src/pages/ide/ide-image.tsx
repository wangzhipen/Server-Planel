// A picture in the code editor: an image file opens as the image (fit to
// the pane, or at its real size), with its pixel size and file size; any
// other binary file offers a download instead of only saying it cannot be
// edited.
import { useEffect, useState } from "react";
import { Download, Loader2, Maximize2, Minimize2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { ideBase } from "@/lib/ide";
import { base64ToBytes, formatBytes, imageType, saveBytes } from "@/lib/ide-transfer";
import { cn } from "@/lib/utils";

type Loaded = { url: string; size: number; bytes: Uint8Array; name: string };

export function IDEBinaryView({ workspaceId, path, revision }: { workspaceId: string; path: string; revision: number }) {
  const { t } = useI18n();
  const type = imageType(path);
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [failed, setFailed] = useState("");
  const [actual, setActual] = useState(false);
  const [pixels, setPixels] = useState("");
  const [natural, setNatural] = useState(0);
  useEffect(() => {
    if (!type) return;
    let cancelled = false;
    let url = "";
    setLoaded(null);
    setFailed("");
    setPixels("");
    setNatural(0);
    v8Api.call<{ result: { name: string; content: string; size: number } }>("POST", `${ideBase(workspaceId)}/fs`, { op: "download", path })
      .then(({ result }) => {
        if (cancelled) return;
        const bytes = base64ToBytes(result.content);
        url = URL.createObjectURL(new Blob([bytes as BlobPart], { type }));
        setLoaded({ url, size: result.size, bytes, name: result.name });
      })
      .catch((error) => { if (!cancelled) setFailed(errorMessage(error, t)); });
    return () => {
      cancelled = true;
      if (url) URL.revokeObjectURL(url);
    };
  }, [workspaceId, path, type, revision, t]);

  const download = async () => {
    try {
      if (loaded) return saveBytes(loaded.name, loaded.bytes, type || undefined);
      const { result } = await v8Api.call<{ result: { name: string; content: string } }>("POST", `${ideBase(workspaceId)}/fs`, { op: "download", path });
      saveBytes(result.name, base64ToBytes(result.content));
    } catch (error) {
      setFailed(errorMessage(error, t));
    }
  };

  if (!type) {
    return (
      <div className="grid justify-items-start gap-3 p-6 text-sm text-muted-foreground" data-testid="ide-binary">
        <p>{t("ide.binary")}</p>
        <Button type="button" size="sm" variant="outline" onClick={() => void download()}><Download className="h-3.5 w-3.5" />{t("ideMore.download")}</Button>
        {failed && <p className="text-destructive">{failed}</p>}
      </div>
    );
  }
  return (
    <div className="flex h-full min-h-0 flex-col" data-testid="ide-image">
      <div className="flex shrink-0 items-center gap-2 border-b px-2 py-1 text-xs text-muted-foreground">
        <span className="min-w-0 flex-1 truncate">{[pixels, loaded ? formatBytes(loaded.size) : ""].filter(Boolean).join(" · ")}</span>
        <Button type="button" size="sm" variant="ghost" className="h-6 px-2" disabled={!loaded} onClick={() => setActual((value) => !value)} data-testid="ide-image-zoom">
          {actual ? <Minimize2 className="h-3.5 w-3.5" /> : <Maximize2 className="h-3.5 w-3.5" />}{actual ? t("ideMore.imageFit") : t("ideMore.imageActual")}
        </Button>
        <Button type="button" size="sm" variant="ghost" className="h-6 px-2" onClick={() => void download()}><Download className="h-3.5 w-3.5" />{t("ideMore.download")}</Button>
      </div>
      <div className={cn("min-h-0 flex-1 overflow-auto p-4", !actual && "flex items-center justify-center")} style={{ backgroundImage: "conic-gradient(hsl(var(--muted)) 25%, transparent 0 50%, hsl(var(--muted)) 0 75%, transparent 0)", backgroundSize: "16px 16px" }}>
        {failed ? <p className="text-sm text-destructive">{failed}</p>
          : !loaded ? <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
            // A small icon is drawn four times larger (sharp pixels) when fitting.
            : <img src={loaded.url} alt={path} className={cn(!actual && "max-h-full max-w-full object-contain")} style={!actual && natural > 0 && natural <= 64 ? { zoom: 4, imageRendering: "pixelated" } : undefined} onLoad={(event) => { const image = event.currentTarget; if (image.naturalWidth) { setPixels(`${image.naturalWidth} × ${image.naturalHeight}`); setNatural(Math.max(image.naturalWidth, image.naturalHeight)); } }} onError={() => setFailed(t("ideMore.imageBroken"))} />}
      </div>
    </div>
  );
}

/** An SVG being edited, drawn as it is now. */
export function SvgPreview({ text }: { text: string }) {
  const { t } = useI18n();
  const [url, setUrl] = useState("");
  useEffect(() => {
    const next = URL.createObjectURL(new Blob([text], { type: "image/svg+xml" }));
    setUrl(next);
    return () => URL.revokeObjectURL(next);
  }, [text]);
  if (!text.trim()) return <p className="text-muted-foreground">{t("ideMore.markdownEmpty")}</p>;
  // An <img> runs no scripts inside the SVG.
  return url ? <img src={url} alt="" className="mx-auto max-h-full max-w-full" data-testid="ide-svg-preview" /> : null;
}

import { Download, Eye, FileCode2, FolderOpen, Globe, Loader2, RefreshCw, Rocket } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { cn } from "@/lib/utils";
import { buildPreview, formatSize, previewEntry, resolvePath, type PreviewFile } from "@/lib/project-preview";
import { v8Api } from "@/api/v8";
import { localize as tx } from "@/i18n";
import { PlainButton } from "@/components/ui/plain-button";

type Project = { id: string; name: string; title: string; size: number; files: (PreviewFile & { size: number })[] };

// PreviewFrame shows model-written code with no access to the panel: without
// allow-same-origin the frame gets an origin of its own, so it can't read the
// session or call the panel's API. The frame is the panel's /preview-frame
// page rather than srcdoc, because a srcdoc frame would inherit the panel's
// content security policy and the preview's own scripts would not run. The
// page says when it is ready and then gets the HTML; a new HTML reloads it.
export function PreviewFrame({ html, title, onNavigate }: { html: string; title: string; onNavigate?: (href: string) => void }) {
  const frame = useRef<HTMLIFrameElement>(null);
  const [load, setLoad] = useState(0);
  useEffect(() => setLoad((value) => value + 1), [html]);
  useEffect(() => {
    const listen = (event: MessageEvent) => {
      const target = frame.current?.contentWindow;
      if (!target || event.source !== target) return;
      const data = event.data as { spPreview?: unknown; spPreviewReady?: unknown } | null;
      if (data?.spPreviewReady === true) target.postMessage({ spPreviewHTML: html }, "*");
      else if (typeof data?.spPreview === "string") onNavigate?.(data.spPreview);
    };
    window.addEventListener("message", listen);
    return () => window.removeEventListener("message", listen);
  }, [html, onNavigate]);
  return <iframe key={load} ref={frame} title={title} src="/preview-frame" sandbox="allow-scripts allow-forms allow-modals allow-popups" className="h-full w-full border-0 bg-white" />;
}

// HtmlPreview is one page from a chat answer in a large window.
export function HtmlPreview({ html, open, onClose }: { html: string; open: boolean; onClose: () => void }) {
  return (
    <Dialog open={open} onOpenChange={(value) => !value && onClose()}>
      <DialogContent className="h-[calc(var(--panel-viewport-height,100dvh)-3rem)] w-[calc(100%-2rem)] max-w-6xl gap-2 p-3">
        <DialogTitle className="pr-8 text-sm">{tx("预览", "Preview")}</DialogTitle>
        <div className="min-h-0 flex-1 overflow-hidden rounded-lg border">{open && <PreviewFrame html={html} title={tx("预览", "Preview")} />}</div>
      </DialogContent>
    </Dialog>
  );
}

function ProjectWindow({ id, open, onClose, onDeploy }: { id: string; open: boolean; onClose: () => void; onDeploy?: (project: Project) => void }) {
  const [project, setProject] = useState<Project | null>(null);
  const [error, setError] = useState("");
  const [file, setFile] = useState("");
  const [view, setView] = useState<"preview" | "code">("preview");
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    if (!open) return;
    let live = true;
    setError("");
    v8Api
      .call<{ project: Project }>("GET", `/api/v8/ai/projects/${encodeURIComponent(id)}`)
      .then((response) => {
        if (!live) return;
        setProject(response.project);
        setFile((current) => (response.project.files.some((item) => item.path === current) ? current : previewEntry(response.project.files) || response.project.files[0]?.path || ""));
      })
      .catch((reason: unknown) => live && setError(reason instanceof Error ? reason.message : String(reason)));
    return () => {
      live = false;
    };
  }, [id, open, revision]);

  const entry = project ? previewEntry(project.files) : "";
  const isPage = /\.html?$/i.test(file);
  const page = isPage ? file : entry;
  const files = project?.files;
  const html = useMemo(() => (files && page ? buildPreview(files, page) : ""), [files, page]);
  const current = project?.files.find((item) => item.path === file);
  const navigate = (href: string) => {
    const target = resolvePath(page, href);
    if (project?.files.some((item) => item.path === target)) setFile(target);
  };
  const showPreview = view === "preview" && !!html;

  return (
    <Dialog open={open} onOpenChange={(value) => !value && onClose()}>
      <DialogContent className="h-[calc(var(--panel-viewport-height,100dvh)-2rem)] w-[calc(100%-2rem)] max-w-7xl gap-2 p-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2 pr-8">
          <DialogTitle className="min-w-0 truncate text-sm">{project?.title || tx("项目", "Project")}</DialogTitle>
          {project && <span className="shrink-0 text-xs text-muted-foreground">{tx(`${project.files.length} 个文件`, `${project.files.length} files`)} · {formatSize(project.size)}</span>}
          <span className="ml-auto flex shrink-0 items-center gap-1.5">
            {!!html && (
              <span className="inline-flex rounded-md border p-0.5">
                <Button size="sm" variant={view === "preview" ? "secondary" : "ghost"} className="h-7 px-2 text-xs" onClick={() => setView("preview")}><Eye className="h-3.5 w-3.5" />{tx("预览", "Preview")}</Button>
                <Button size="sm" variant={view === "code" ? "secondary" : "ghost"} className="h-7 px-2 text-xs" onClick={() => setView("code")}><FileCode2 className="h-3.5 w-3.5" />{tx("代码", "Code")}</Button>
              </span>
            )}
            <Button size="sm" variant="outline" className="h-8 px-2 text-xs" title={tx("重新载入", "Reload")} aria-label={tx("重新载入", "Reload")} onClick={() => setRevision((value) => value + 1)}><RefreshCw className="h-3.5 w-3.5" /></Button>
            <a href={`/api/v8/ai/projects/${encodeURIComponent(id)}/download`} download className="inline-flex h-8 items-center gap-1.5 rounded-md border px-2 text-xs font-medium hover:bg-muted"><Download className="h-3.5 w-3.5" />{tx("下载", "Download")}</a>
            {onDeploy && project && <Button size="sm" className="h-8 px-2 text-xs" onClick={() => onDeploy(project)}><Rocket className="h-3.5 w-3.5" />{tx("部署到网站", "Deploy to a website")}</Button>}
          </span>
        </div>
        {error ? (
          <p className="rounded-lg border border-destructive/40 p-3 text-sm text-destructive">{error}</p>
        ) : !project ? (
          <div className="flex flex-1 items-center justify-center text-muted-foreground"><Loader2 className="h-5 w-5 animate-spin" /></div>
        ) : (
          <div className="flex min-h-0 flex-1 gap-2">
            <nav className="hidden w-52 shrink-0 overflow-auto rounded-lg border p-1 sm:block" aria-label={tx("文件", "Files")}>
              {project.files.map((item) => (
                <PlainButton key={item.path} type="button" title={item.path} onClick={() => { setFile(item.path); if (!/\.html?$/i.test(item.path)) setView("code"); }} className={cn("block w-full truncate rounded px-2 py-1 text-left font-mono text-xs hover:bg-muted", item.path === file && "bg-muted font-medium")}>{item.path}</PlainButton>
              ))}
            </nav>
            <div className="min-h-0 min-w-0 flex-1 overflow-hidden rounded-lg border">
              {showPreview ? <PreviewFrame html={html} title={project.title} onNavigate={navigate} /> : <pre className="h-full overflow-auto bg-slate-950 p-4 text-xs leading-6 text-slate-100"><code>{current?.content}</code></pre>}
            </div>
          </div>
        )}
        {showPreview && <p className="text-micro text-muted-foreground">{tx("预览运行在隔离环境里，只显示页面本身；需要后端接口的功能要部署后才能用。", "The preview runs in isolation and shows the pages only. Anything that needs a backend works once deployed.")}</p>}
      </DialogContent>
    </Dialog>
  );
}

// ProjectActions sits under a tool card that made or deployed a project.
export function ProjectActions({ result, onAsk, busy }: { result: Record<string, unknown>; onAsk?: (text: string) => void; busy?: boolean }) {
  const [open, setOpen] = useState(false);
  const id = typeof result.projectId === "string" ? result.projectId : "";
  if (!id) return null;
  const rawAddress = typeof result.url === "string" ? result.url.trim() : "";
  const address = /^https?:\/\//i.test(rawAddress) ? rawAddress : "";
  const title = String(result.title || result.project || "");
  const count = Array.isArray(result.files) ? result.files.length : Number(result.files) || 0;
  const deploy = onAsk ? (project: { title: string; name: string }) => {
    setOpen(false);
    onAsk(tx(`把项目「${project.name}」部署到网站`, `Deploy the project "${project.name}" to a website`));
  } : undefined;
  return (
    <div className="flex flex-wrap items-center gap-2 border-t border-border/60 px-3 py-1.5">
      {address ? (
        <a href={address} target="_blank" rel="noreferrer noopener" className="inline-flex min-w-0 items-center gap-1.5 truncate font-medium text-primary hover:underline"><Globe className="h-3.5 w-3.5 shrink-0" />{address}</a>
      ) : (
        <span className="min-w-0 flex-1 truncate text-muted-foreground" title={title}>{title}{count > 0 && ` · ${tx(`${count} 个文件`, `${count} files`)}`}{typeof result.size === "number" && ` · ${formatSize(result.size)}`}</span>
      )}
      <Button size="sm" variant="outline" className="ml-auto h-7 px-2 text-xs" onClick={() => setOpen(true)}><FolderOpen className="h-3.5 w-3.5" />{tx("打开预览", "Open preview")}</Button>
      {!address && deploy && <Button size="sm" variant="outline" className="h-7 px-2 text-xs" disabled={busy} onClick={() => deploy({ title, name: String(result.project || title) })}><Rocket className="h-3.5 w-3.5" />{tx("部署", "Deploy")}</Button>}
      {open && <ProjectWindow id={id} open={open} onClose={() => setOpen(false)} onDeploy={deploy && !busy ? deploy : undefined} />}
    </div>
  );
}

// Docker work that runs as a job on the host (internal/web/docker_jobs.go):
// building an image from a Dockerfile, exporting an image to a file and
// importing images from one.
import { useEffect, useRef, useState } from "react";
import { Loader2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { englishServerMessage } from "@/errors/server-messages";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import "@/i18n/pages/docker-jobs";

export type DockerJobKind = { kind: "build" } | { kind: "load" } | { kind: "save"; image: string };
type JobStatus = { state: "running" | "done" | "failed"; log: string; next?: number; partial?: boolean };

// The dialog keeps at most this much of the log on screen.
const keepLog = 400_000;

export function DockerJobDialog({ hostId, job: kind, onClose, onDone }: { hostId: string; job: DockerJobKind; onClose: () => void; onDone: () => void }) {
  const { t, language } = useI18n();
  const [context, setContext] = useState("/srv/");
  const [dockerfile, setDockerfile] = useState("Dockerfile");
  const [tag, setTag] = useState("");
  const [noCache, setNoCache] = useState(false);
  const [pull, setPull] = useState(false);
  const [file, setFile] = useState("");
  const [directory, setDirectory] = useState("/root");
  const [name, setName] = useState("");
  const [job, setJob] = useState<{ id: string; target?: string } | null>(null);
  const [status, setStatus] = useState<JobStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const endpoint = `/api/v8/hosts/${encodeURIComponent(hostId)}/docker/jobs`;
  const said = (text: string) => (language === "en-US" ? englishServerMessage(text) || text : text);
  const finished = useRef(onDone);
  finished.current = onDone;
  const logRef = useRef<HTMLPreElement>(null);

  useEffect(() => {
    if (!job || status?.state === "done" || status?.state === "failed") return;
    const timer = window.setTimeout(() => {
      v8Api.call<{ status: JobStatus }>("POST", endpoint, { action: "status", id: job.id, from: status?.next ?? 0 })
        .then((result) => {
          const piece = result.status;
          // Hosts on an older panel answer with the log's end instead of
          // the new part.
          setStatus((previous) => {
            if (!piece.partial) return piece;
            const log = ((previous?.log || "") + piece.log).slice(-keepLog);
            return { ...piece, log, next: piece.next ?? previous?.next ?? 0 };
          });
          if (piece.state === "done") finished.current();
        })
        .catch((error) => setProblem(errorMessage(error, t)));
    }, status ? 2000 : 700);
    return () => window.clearTimeout(timer);
  }, [job, status, endpoint, t]);

  useEffect(() => {
    if (logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight;
  }, [status?.log]);

  async function start() {
    setBusy(true); setProblem("");
    const body = kind.kind === "build" ? { action: "build", context: context.trim(), dockerfile: dockerfile.trim(), tag: tag.trim(), noCache, pull }
      : kind.kind === "load" ? { action: "load", file: file.trim() }
        : { action: "save", image: kind.image, directory: directory.trim(), name: name.trim() };
    try {
      setJob(await v8Api.call<{ id: string; target?: string }>("POST", endpoint, body));
    } catch (error) {
      setProblem(errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }

  const title = kind.kind === "build" ? t("dockerJobs.buildTitle") : kind.kind === "load" ? t("dockerJobs.loadTitle") : t("dockerJobs.saveTitle", { image: kind.image });
  const description = kind.kind === "build" ? t("dockerJobs.buildDescription") : kind.kind === "load" ? t("dockerJobs.loadDescription") : t("dockerJobs.saveDescription");
  const ready = kind.kind === "build" ? context.trim().startsWith("/") && tag.trim() !== "" : kind.kind === "load" ? file.trim().startsWith("/") : directory.trim().startsWith("/");
  const label = (text: string, input: React.ReactNode) => <label className="block space-y-1"><span className="text-muted-foreground">{text}</span>{input}</label>;
  return <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent className="max-w-2xl">
      <DialogHeader><DialogTitle className="break-all">{title}</DialogTitle><DialogDescription>{description}</DialogDescription></DialogHeader>
      <DialogBody className="space-y-3 text-sm">
        {!job ? <>
          {kind.kind === "build" && <>
            {label(t("dockerJobs.context"), <Input className="h-9 font-mono" value={context} onChange={(event) => setContext(event.target.value)} />)}
            <div className="grid gap-3 sm:grid-cols-2">
              {label(t("dockerJobs.dockerfile"), <Input className="h-9 font-mono" value={dockerfile} onChange={(event) => setDockerfile(event.target.value)} />)}
              {label(t("dockerJobs.tag"), <Input className="h-9 font-mono" value={tag} placeholder="myapp:1.0" onChange={(event) => setTag(event.target.value)} />)}
            </div>
            <div className="flex flex-wrap gap-4">
              <label className="flex items-center gap-2"><Checkbox checked={noCache} onChange={(event) => setNoCache(event.target.checked)} />{t("dockerJobs.noCache")}</label>
              <label className="flex items-center gap-2"><Checkbox checked={pull} onChange={(event) => setPull(event.target.checked)} />{t("dockerJobs.pull")}</label>
            </div>
          </>}
          {kind.kind === "load" && label(t("dockerJobs.file"), <Input className="h-9 font-mono" value={file} placeholder="/root/image.tar.gz" onChange={(event) => setFile(event.target.value)} />)}
          {kind.kind === "save" && <div className="grid gap-3 sm:grid-cols-2">
            {label(t("dockerJobs.directory"), <Input className="h-9 font-mono" value={directory} onChange={(event) => setDirectory(event.target.value)} />)}
            {label(t("dockerJobs.name"), <Input className="h-9 font-mono" value={name} onChange={(event) => setName(event.target.value)} />)}
          </div>}
        </> : <>
          {(!status || status.state === "running") && <p className="flex items-center gap-2"><Loader2 className="h-4 w-4 animate-spin" />{t("dockerJobs.running")}</p>}
          {status?.state === "done" && <p className="rounded-lg bg-success/10 p-2">{job.target ? t("dockerJobs.saved", { path: job.target }) : t("dockerJobs.done")}</p>}
          {status?.state === "failed" && <p className="rounded-lg bg-destructive/10 p-2 text-destructive">{t("dockerJobs.failed")}</p>}
          {status?.log && <pre ref={logRef} className="max-h-72 overflow-auto whitespace-pre-wrap rounded-lg bg-muted p-2 font-mono text-xs">{said(status.log)}</pre>}
        </>}
        {problem && <p className="text-destructive">{problem}</p>}
      </DialogBody>
      <DialogFooter>
        <Button variant="outline" disabled={busy} onClick={onClose}>{t("dockerJobs.close")}</Button>
        {!job && <Button disabled={busy || !ready} onClick={() => void start()}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{t("dockerJobs.start")}</Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

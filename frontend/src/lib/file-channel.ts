import { v8FileURL } from "@/api/v8";
import { v8WebSocketURL } from "@/lib/network";

// A small connection to one host's file service, for work done outside the
// file manager (a dropped upload, a file edited in a local program). The
// protocol answers in order with no request ids, so requests go one at a time.

export type FileFrame = { type?: string; payload?: unknown; error?: unknown };
type Pending = { resolve: (frame: FileFrame) => void; reject: (error: Error) => void; timer: number };

function payloadOf(frame: FileFrame) {
  return (frame.payload && typeof frame.payload === "object" ? frame.payload : {}) as Record<string, unknown>;
}

function failureOf(frame: FileFrame) {
  const payload = payloadOf(frame);
  if (frame.type !== "error" && payload.error === undefined && payload.success !== false) return "";
  const text = typeof frame.error === "string" ? frame.error : typeof payload.error === "string" ? payload.error : "";
  return text || "file operation failed";
}

export function toBase64(bytes: ArrayBuffer | Uint8Array) {
  const data = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  let binary = "";
  for (let index = 0; index < data.length; index += 0x8000) binary += String.fromCharCode(...data.subarray(index, index + 0x8000));
  return btoa(binary);
}

export class FileChannel {
  private socket: WebSocket | null = null;
  private opening: Promise<void> | null = null;
  private pending: Pending[] = [];
  private queue: Promise<unknown> = Promise.resolve();
  private keepalive = 0;

  constructor(readonly hostId: string) {}

  private open() {
    if (this.socket?.readyState === WebSocket.OPEN) return Promise.resolve();
    if (this.opening) return this.opening;
    this.opening = new Promise<void>((resolve, reject) => {
      const socket = new WebSocket(v8WebSocketURL(v8FileURL(this.hostId)));
      this.socket = socket;
      let socketKeepalive: number | undefined;
      const timer = window.setTimeout(() => { socket.close(); reject(new Error("timed out connecting")); }, 15_000);
      socket.onopen = () => {
        window.clearTimeout(timer);
        socketKeepalive = window.setInterval(() => { if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: "ping" })); }, 30_000);
        if (this.socket === socket) this.keepalive = socketKeepalive;
        resolve();
      };
      socket.onmessage = (event) => {
        let frame: FileFrame;
        try { frame = JSON.parse(String(event.data)) as FileFrame; } catch { return; }
        if (frame.type !== "data" && frame.type !== "error") return;
        const next = this.pending.shift();
        if (!next) return;
        window.clearTimeout(next.timer);
        const failure = failureOf(frame);
        if (failure) next.reject(new Error(failure));
        else next.resolve(frame);
      };
      socket.onclose = () => {
        window.clearTimeout(timer);
        if (socketKeepalive !== undefined) window.clearInterval(socketKeepalive);
        if (this.socket === socket) {
          this.keepalive = 0;
          this.socket = null;
          this.fail(new Error("the connection closed"));
        }
        reject(new Error("the connection closed"));
      };
    }).finally(() => { this.opening = null; });
    return this.opening;
  }

  private fail(error: Error) {
    for (const item of this.pending.splice(0)) {
      window.clearTimeout(item.timer);
      item.reject(error);
    }
  }

  /** One request; its answer's payload. */
  request(request: Record<string, unknown>, timeout = 30_000): Promise<Record<string, unknown>> {
    const run = async () => {
      await this.open();
      const frame = await new Promise<FileFrame>((resolve, reject) => {
        const item: Pending = { resolve, reject, timer: 0 };
        // Without ids a late answer can't be told apart: give up on the connection.
        item.timer = window.setTimeout(() => { this.fail(new Error("request timed out")); this.socket?.close(); }, timeout);
        this.pending.push(item);
        this.socket!.send(JSON.stringify({ type: "file", request }));
      });
      return payloadOf(frame);
    };
    const result = this.queue.then(run, run);
    this.queue = result.catch(() => undefined);
    return result;
  }

  /** Sends a local file to directory/name in chunks; progress gets 0..1. */
  async upload(file: File, directory: string, progress?: (done: number) => void, cancelled?: () => boolean) {
    const target = `${directory.replace(/[\\/]+$/, "")}/${file.name}`;
    await this.request({ action: "upload.begin", path: target, size: file.size, offset: 0 });
    const chunkSize = 64 * 1024;
    let sequence = 0;
    for (let offset = 0; offset < file.size; offset += chunkSize) {
      if (cancelled?.()) {
        await this.request({ action: "upload.cancel", path: target }).catch(() => undefined);
        return false;
      }
      const chunk = await file.slice(offset, Math.min(offset + chunkSize, file.size)).arrayBuffer();
      await this.request({ action: "upload.chunk", path: target, offset, sequence, data: toBase64(chunk) });
      sequence += 1;
      progress?.(Math.min(offset + chunk.byteLength, file.size) / Math.max(file.size, 1));
    }
    await this.request({ action: "upload.finalize", path: target, size: file.size, sequence });
    progress?.(1);
    return true;
  }

  close() {
    window.clearInterval(this.keepalive);
    this.fail(new Error("closed"));
    this.socket?.close();
    this.socket = null;
  }
}

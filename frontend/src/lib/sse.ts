export interface SSEEvent {
  event: string;
  data: string;
  id?: string;
  retry?: number;
}

export type SSEMessage = SSEEvent & { type: "event" | "done" };

/** Standards-compatible SSE decoder: multiline data, comments, empty events and CRLF. */
export class SSEDecoder {
  private buffer = "";
  private trailingCR = false;
  private event = "";
  private data: string[] = [];
  private id: string | undefined;
  private retry: number | undefined;

  feed(chunk: string): SSEEvent[] {
    if (this.trailingCR && chunk) {
      if (chunk.startsWith("\n")) chunk = chunk.slice(1);
      this.trailingCR = false;
    }
    if (chunk) this.trailingCR = chunk.endsWith("\r");
    this.buffer += chunk.replace(/\r\n/g, "\n").replace(/\r/g, "\n");
    const lines = this.buffer.split("\n");
    this.buffer = lines.pop() || "";
    const events: SSEEvent[] = [];
    for (const line of lines) {
      const event = this.consumeLine(line);
      if (event) events.push(event);
    }
    return events;
  }

  finish(): SSEEvent[] {
    const events: SSEEvent[] = [];
    if (this.buffer) {
      const event = this.consumeLine(this.buffer);
      if (event) events.push(event);
      this.buffer = "";
    }
    const event = this.dispatch();
    if (event) events.push(event);
    return events;
  }

  private consumeLine(line: string) {
    if (line === "") return this.dispatch();
    if (line.startsWith(":")) return undefined;
    const separator = line.indexOf(":");
    const field = separator < 0 ? line : line.slice(0, separator);
    let value = separator < 0 ? "" : line.slice(separator + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    if (field === "event") this.event = value;
    else if (field === "data") this.data.push(value);
    else if (field === "id" && !value.includes("\0")) this.id = value;
    else if (field === "retry" && /^\d+$/.test(value)) this.retry = Number(value);
    return undefined;
  }

  private dispatch(): SSEEvent | undefined {
    if (!this.data.length) {
      this.event = "";
      this.id = undefined;
      this.retry = undefined;
      return undefined;
    }
    const result: SSEEvent = { event: this.event || "message", data: this.data.join("\n") };
    if (this.id !== undefined) result.id = this.id;
    if (this.retry !== undefined) result.retry = this.retry;
    this.event = "";
    this.data = [];
    this.id = undefined;
    this.retry = undefined;
    return result;
  }
}

export function parseSSEText(value: string): SSEEvent[] {
  const decoder = new SSEDecoder();
  return [...decoder.feed(value), ...decoder.finish()];
}

export async function readSSEStream(response: Response, onEvent: (event: SSEMessage) => void, options?: { requireTerminator?: boolean }) {
  if (!response.body) {
    const text = await response.text();
    if (text === "[DONE]") onEvent({ type: "done", event: "done", data: text });
    else if (text) onEvent({ type: "event", event: "message", data: text });
    return { text: text === "[DONE]" ? "" : text, done: text === "[DONE]" };
  }
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  const parser = new SSEDecoder();
  let output = "";
  let done = false;
  const consume = (event: SSEEvent) => {
    if (done) return;
    if (event.data === "[DONE]") {
      done = true;
      onEvent({ type: "done", ...event, event: "done" });
      return;
    }
    output += event.data;
    onEvent({ type: "event", ...event });
  };
  try {
    while (true) {
      const chunk = await reader.read();
      if (chunk.done) break;
      for (const event of parser.feed(decoder.decode(chunk.value, { stream: true }))) consume(event);
      if (done) break;
    }
    if (!done) {
      for (const event of parser.feed(decoder.decode())) consume(event);
      if (!options?.requireTerminator) {
        for (const event of parser.finish()) consume(event);
      }
    }
    return { text: output, done };
  } finally {
    // Callback errors (including a provider error event) must not leave the
    // response body locked or the network stream draining in the background.
    try {
      await reader.cancel();
    } catch {
      // Preserve the original stream/callback error if the stream is already aborted.
    }
    reader.releaseLock();
  }
}

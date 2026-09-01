/**
 * Form submissions represent one interactive shell command. The existing
 * WebShell protocol forwards the payload verbatim to the Agent PTY, so the
 * UI must provide the line terminator that an interactive shell needs.
 */
export function normalizeTerminalInput(value: string): string {
  if (value.endsWith("\n") || value.endsWith("\r")) return value;
  return value + "\n";
}

/**
 * The Agent-backed WebShell returns TunnelFrame data payloads, while the
 * direct terminal may return an output/data envelope. Accept both so the
 * V8 UI remains compatible with both session implementations.
 */
export function terminalOutputFromFrame(value: unknown): string | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value))
    return undefined;
  const frame = value as Record<string, unknown>;
  if (frame.type === "output" && typeof frame.data === "string")
    return frame.data;
  if (frame.type !== "data" || typeof frame.payload !== "string")
    return undefined;
  try {
    const payload = JSON.parse(frame.payload) as unknown;
    return typeof payload === "string" ? payload : undefined;
  } catch {
    // json.RawMessage is embedded directly in the Agent envelope. Once the
    // browser decodes that envelope, ordinary PTY text is already a string.
    return frame.payload;
  }
}

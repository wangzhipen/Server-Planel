// The English for server messages written in Chinese is only needed by
// English readers, so its table (server-messages.ts, about 30 KB) loads with
// the English dictionary instead of with the first page. Until it has, a
// message has no known English and callers keep the server's words.
let lookup: ((message: string) => string) | null = null;
let loading: Promise<void> | null = null;

export function loadServerMessages(): Promise<void> {
  loading ??= import("./server-messages").then((module) => { lookup = module.englishServerMessage; });
  return loading;
}

/** The English for a known server message, or "" (also while the table loads). */
export function englishServerMessage(message: string): string {
  return lookup ? lookup(message) : "";
}

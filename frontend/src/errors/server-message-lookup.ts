// The English translations for Chinese server messages live in their own lazy
// chunk (~137 KB built) so neither zh-CN nor en-US blocks first paint on it.
// en-US warms it after loading the main dictionary, and callers also trigger
// loading on demand. Until loaded, callers keep the server's text.
let lookup: ((message: string) => string) | null = null;
let loading: Promise<void> | null = null;

export function loadServerMessages(): Promise<void> {
  loading ??= import("./server-messages").then((module) => { lookup = module.englishServerMessage; }).catch(() => { loading = null; });
  return loading;
}

/** The English for a known server message, or "" (also while the table loads). */
export function englishServerMessage(message: string): string {
  if (!lookup && !loading) void loadServerMessages();
  return lookup ? lookup(message) : "";
}

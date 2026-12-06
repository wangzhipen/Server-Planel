// "Insert into the editor": the file open in the code editor (IDE), for a
// code block the assistant wrote. Inserting puts the code at the cursor (or
// over the selection); nothing is saved until the person saves the file.
import { useSyncExternalStore } from "react";

export type EditorTarget = { id: string; label: string; insert(text: string): boolean };

const listeners = new Set<() => void>();
let current: EditorTarget | null = null;

/** The editor the person is working in now; the returned function removes it. */
export function registerEditorTarget(target: EditorTarget) {
  current = target;
  listeners.forEach((listener) => listener());
  return () => {
    if (current !== target) return;
    current = null;
    listeners.forEach((listener) => listener());
  };
}

export function editorTarget() {
  return current;
}

export function useEditorTarget() {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => current,
  );
}

/** The code as it goes into the editor: without the block's last newline. */
export function insertableCode(text: string) {
  return text.replace(/\n$/, "");
}

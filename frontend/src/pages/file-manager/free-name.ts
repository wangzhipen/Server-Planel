/**
 * A name not taken in the folder: the name itself, else name-1, name-2…
 * Extracting hello.txt.tar.gz suggested "hello.txt" next to hello.txt, so the
 * first try always failed (found in acceptance, r390).
 */
export function freeName(name: string, taken: readonly string[]) {
  const names = new Set(taken);
  if (!names.has(name)) return name;
  for (let index = 1; index < 1000; index += 1) {
    const candidate = `${name}-${index}`;
    if (!names.has(candidate)) return candidate;
  }
  return `${name}-${Date.now()}`;
}

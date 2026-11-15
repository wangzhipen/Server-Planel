// Orders global search matches by how well the name fits: an entry named
// exactly what was typed comes before one that only mentions it in its
// description. Entries stay together under their group heading; groups are
// ordered by their best entry, and ties keep the original order.

type Rankable = { label: string; group: string };

function nameRank(label: string, words: string[], query: string) {
  const name = label.toLowerCase();
  if (name === query) return 0;
  if (name.startsWith(words[0])) return 1;
  if (words.every((word) => name.includes(word))) return 2;
  return 3;
}

/** Sorts entries that already match every word, best name match first. */
export function rankPaletteMatches<T extends Rankable>(items: T[], words: string[]): T[] {
  if (!words.length) return items;
  const query = words.join(" ");
  const ranked = items.map((item, position) => ({ item, position, rank: nameRank(item.label, words, query) }));
  const best = new Map<string, number>();
  for (const entry of ranked) best.set(entry.item.group, Math.min(best.get(entry.item.group) ?? 3, entry.rank));
  const firstSeen = new Map<string, number>();
  ranked.forEach((entry) => { if (!firstSeen.has(entry.item.group)) firstSeen.set(entry.item.group, entry.position); });
  return ranked
    .sort((a, b) => (best.get(a.item.group)! - best.get(b.item.group)!)
      || (firstSeen.get(a.item.group)! - firstSeen.get(b.item.group)!)
      || (a.rank - b.rank)
      || (a.position - b.position))
    .map((entry) => entry.item);
}

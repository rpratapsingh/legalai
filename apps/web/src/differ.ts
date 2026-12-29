export type Piece = { text: string; differs: boolean };

const bare = (w: string) =>
  w
    .normalize("NFKC")
    .toLowerCase()
    .replace(/^[^\p{L}\p{M}\p{N}]+|[^\p{L}\p{M}\p{N}]+$/gu, "");
const MOST = 400; // words; two quotes are far shorter

/** The words of a, with the ones that b does not have in the same order marked.
 *  Case, spaces and punctuation around a word do not count as a difference. */
export function differing(a: string, b: string): Piece[] {
  const parts = a.split(/(\s+)/).filter((p) => p !== "");
  return mark(
    a,
    parts,
    parts.flatMap((p, i) => (p.trim() ? [{ i, w: bare(p) }] : [])),
    b.split(/\s+/).map(bare).filter(Boolean),
  );
}

const FIGURE = /(\d[\d,./:-]*\d|\d)/;

/** As differing, but only for the figures. A second reading of a bad scan often
 *  runs its words together, which would mark the whole line. */
export function figuresDiffering(a: string, b: string): Piece[] {
  const parts = a.split(FIGURE); // every second one is a figure
  return mark(
    a,
    parts,
    parts.flatMap((w, i) => (i % 2 ? [{ i, w }] : [])),
    b.split(FIGURE).filter((_, i) => i % 2),
  );
}

function mark(a: string, parts: string[], mine: { i: number; w: string }[], theirs: string[]): Piece[] {
  if (mine.length > MOST || theirs.length > MOST) return [{ text: a, differs: false }];
  // The longest run of words both have, in order.
  const long = Array.from({ length: mine.length + 1 }, () => new Uint16Array(theirs.length + 1));
  for (let x = mine.length - 1; x >= 0; x--)
    for (let y = theirs.length - 1; y >= 0; y--)
      long[x]![y] = mine[x]!.w === theirs[y] ? long[x + 1]![y + 1]! + 1 : Math.max(long[x + 1]![y]!, long[x]![y + 1]!);
  const other = new Set<number>();
  for (let x = 0, y = 0; x < mine.length; ) {
    const m = mine[x]!;
    if (!m.w) x++;
    else if (y < theirs.length && m.w === theirs[y]) {
      x++;
      y++;
    } else if (y < theirs.length && long[x]![y + 1]! >= long[x + 1]![y]!) y++;
    else {
      other.add(m.i);
      x++;
    }
  }
  const out: Piece[] = [];
  parts.forEach((text, i) => {
    if (!text) return;
    // A space between two marked words is marked with them.
    const differs = other.has(i) || (!text.trim() && other.has(i - 1) && other.has(i + 1));
    const last = out.at(-1);
    if (last?.differs === differs) last.text += text;
    else out.push({ text, differs });
  });
  return out;
}

/** The text of a page with the lines a lawyer corrected, and how many there are.
 *  A line that is not there exactly once stays as it was read. */
export function withCorrections(text: string, all: { readAs: string; corrected: string }[]): [string, number] {
  let n = 0;
  for (const c of all) {
    const at = text.indexOf(c.readAs);
    if (at < 0 || text.indexOf(c.readAs, at + 1) >= 0) continue;
    text = text.slice(0, at) + c.corrected + text.slice(at + c.readAs.length);
    n++;
  }
  return [text, n];
}

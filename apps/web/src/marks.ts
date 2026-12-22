/** Finds cited words in a page. The server and the browser read a PDF with
 *  different programs, which disagree about spaces, hyphens and line ends, so only
 *  letters and digits are compared. */
const counts = /[\p{L}\p{M}\p{N}]/u;

function squash(text: string): { text: string; at: number[] } {
  let out = "",
    i = 0;
  const at: number[] = []; // where each kept character came from
  for (const c of text) {
    for (const x of c.normalize("NFKD").toLowerCase())
      if (counts.test(x)) {
        out += x;
        for (let k = 0; k < x.length; k++) at.push(i);
      }
    i += c.length;
  }
  return { text: out, at };
}

const ANCHOR = 32;

/** Start and end of the cited words, or nothing when they cannot be placed with
 *  confidence. A wrong mark is worse than none. */
export function findCited(page: string, cited: string): [number, number] | undefined {
  const p = squash(page),
    c = squash(cited);
  if (!c.text) return undefined;
  const span = (from: number, to: number): [number, number] => {
    const last = p.at[to - 1]!;
    return [p.at[from]!, last + String.fromCodePoint(page.codePointAt(last)!).length];
  };
  // Words that stand on the page twice cannot be placed: which one was cited?
  const twice = (words: string) => {
    const i = p.text.indexOf(words);
    return i >= 0 && p.text.indexOf(words, i + 1) >= 0;
  };
  const whole = p.text.indexOf(c.text);
  if (whole >= 0) return twice(c.text) ? undefined : span(whole, whole + c.text.length);
  if (c.text.length < ANCHOR * 3) return undefined;
  // Something in the middle was read differently. Both ends must still agree, about as far apart.
  if (twice(c.text.slice(0, ANCHOR)) || twice(c.text.slice(-ANCHOR))) return undefined;
  const from = p.text.indexOf(c.text.slice(0, ANCHOR)),
    end = c.text.slice(-ANCHOR);
  const to = from < 0 ? -1 : p.text.indexOf(end, from + ANCHOR);
  const length = to + ANCHOR - from;
  return to >= 0 && Math.abs(length - c.text.length) < c.text.length * 0.15 ? span(from, to + ANCHOR) : undefined;
}

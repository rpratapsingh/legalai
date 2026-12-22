// Decides where edits belong in the open document. Plain functions, no Word here.
import type { EditForWord } from "@legalai/api-client";

/** One paragraph of the open document: as it was before all tracked changes, and as it reads now. */
export type Para = { before: string; now: string };
export type State = "open" | "in" | "changed" | "twice" | "overlaps" | "lines" | "problem";
export type Placed = { state: State; at: number }; // at is the paragraph, or -1

/** One space for any run of spaces, and nothing for what Word keeps in place of a picture. Says where each letter came from. */
export function squash(s: string): { text: string; from: number[] } {
  let text = "";
  const from: number[] = [];
  for (let i = 0; i < s.length; i++) {
    const c = s[i]!;
    if (/\s/.test(c)) {
      if (text && !text.endsWith(" ")) {
        text += " ";
        from.push(i);
      }
      continue;
    }
    // biome-ignore lint/suspicious/noControlCharactersInRegex: Word keeps marks such as these that are not text
    if (/[\u0000-\u001f\u00ad\ufffc]/.test(c)) continue;
    text += c === "\u2011" ? "-" : c;
    from.push(i);
  }
  if (text.endsWith(" ")) {
    text = text.slice(0, -1);
    from.pop();
  }
  return { text, from };
}
const flat = (s: string) => squash(s).text;
const once = (text: string, words: string) => {
  const i = text.indexOf(words);
  return i >= 0 && text.indexOf(words, i + 1) < 0 ? i : -1;
};

/** The text with the old words replaced, or nothing when they do not stand there exactly once. */
export function change(text: string, e: Pick<EditForWord, "old" | "new">): string | undefined {
  const old = flat(e.old),
    i = once(text, old);
  return i < 0 ? undefined : flat(text.slice(0, i) + flat(e.new) + text.slice(i + old.length));
}

/** Every text the reviewed paragraph can have with some of the edits made, and which those are. */
function variants(paragraph: string, edits: EditForWord[]): Map<string, Set<EditForWord>> {
  const out = new Map<string, Set<EditForWord>>([[flat(paragraph), new Set()]]);
  for (const e of edits.slice(0, 10))
    for (const [text, made] of [...out]) {
      const next = change(text, e);
      if (next !== undefined && !out.has(next)) out.set(next, new Set([...made, e]));
    }
  return out;
}

/** What each edit's state is. All of it is read from the document, so nothing is
 *  remembered that a person may have undone, accepted or rejected in Word. */
export function place(doc: Para[], edits: EditForWord[]): Map<string, Placed> {
  const out = new Map<string, Placed>();
  const paras = doc.map((p) => ({ before: flat(p.before), now: flat(p.now) }));
  const usable = edits.filter((e) => !e.problem);
  for (const e of edits) if (e.problem) out.set(e.ruleId, { state: "problem", at: -1 });
  for (const paragraph of new Set(usable.map((e) => e.paragraph))) {
    const group = usable.filter((e) => e.paragraph === paragraph),
      replaced = group.filter((e) => e.old);
    const known = variants(paragraph, replaced);
    // Any other text means that someone changed the paragraph since the review.
    const hits = paras.flatMap((p, i) => (known.has(p.before) && known.has(p.now) ? [i] : []));
    const at = hits.length === 1 ? hits[0]! : -1,
      lost: State = hits.length ? "twice" : "changed";
    // New clauses go straight after the paragraph, so the same words elsewhere in
    // the document do not count: only the stretch its own clauses take up.
    const lines = (e: EditForWord) => e.new.split("\n").map(flat).filter(Boolean);
    const room = group.filter((e) => !e.old).reduce((n, e) => n + lines(e).length, 0);
    for (const e of group) {
      if (!e.old) {
        const mine = lines(e);
        if (!mine.length) out.set(e.ruleId, { state: "problem", at: -1 });
        else if (at < 0) out.set(e.ruleId, { state: lost, at });
        else {
          const there = Array.from({ length: room - mine.length + 1 }, (_, k) => at + 1 + k).some((start) =>
            mine.every((l, n) => paras[start + n]?.now === l),
          );
          out.set(e.ruleId, { state: there ? "in" : "open", at });
        }
      } else if (e.new.includes("\n")) out.set(e.ruleId, { state: "lines", at });
      else if (at < 0) out.set(e.ruleId, { state: lost, at });
      else {
        const now = paras[at]!.now;
        out.set(e.ruleId, {
          at,
          state: known.get(now)!.has(e) ? "in" : change(now, e) === undefined ? "overlaps" : "open",
        });
      }
    }
  }
  return out;
}

/** The smallest stretch of the paragraph to replace, so that Word marks only what is
 *  new. It is never empty, because Word needs words to hold on to. */
export function stretch(
  raw: string,
  e: Pick<EditForWord, "old" | "new">,
): { start: number; end: number; words: string } | undefined {
  const { text, from } = squash(raw),
    old = flat(e.old),
    i = once(text, old);
  if (i < 0) return undefined;
  const next = flat(e.new),
    a = old.split(" "),
    b = next ? next.split(" ") : [];
  let head = 0,
    tail = 0;
  while (head < a.length && head < b.length && a[head] === b[head]) head++;
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;
  if (head + tail === a.length) {
    if (head) head--;
    else tail--;
  } // only new words: take one old word along
  const letters = (words: string[]) => words.join(" ").length;
  const first = i + (head ? letters(a.slice(0, head)) + 1 : 0),
    last = i + old.length - (tail ? letters(a.slice(a.length - tail)) + 1 : 0);
  return { start: from[first]!, end: from[last - 1]! + 1, words: b.slice(head, b.length - tail).join(" ") };
}

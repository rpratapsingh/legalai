// Talks to Word. Every change is a tracked change, and is checked after it is made.
import type { EditForWord } from "@legalai/api-client";
import { change, place, type Para, type Placed, squash, stretch } from "./place";

const CHUNK = 200; // Word finds at most 255 letters at a time
const BATCH = 400; // paragraphs asked for in one go

/** Word from version 2208 on, and Word on the web. */
export const canTrack = () => Office.context.requirements.isSetSupported("WordApi", "1.4");

async function paragraphs(context: Word.RequestContext) {
  const all = context.document.body.paragraphs;
  all.load("items");
  await context.sync();
  const text: Para[] = [];
  for (let i = 0; i < all.items.length; i += BATCH) {
    const asked = all.items
      .slice(i, i + BATCH)
      .map((p) => ({ before: p.getReviewedText("Original"), now: p.getReviewedText("Current") }));
    await context.sync();
    text.push(...asked.map((a) => ({ before: a.before.value, now: a.now.value })));
  }
  return { items: all.items, text };
}

export const look = (edits: EditForWord[]): Promise<Map<string, Placed>> =>
  Word.run(async (context) => place((await paragraphs(context)).text, edits));

export const show = (edits: EditForWord[], id: string): Promise<void> =>
  Word.run(async (context) => {
    const { items, text } = await paragraphs(context),
      at = place(text, edits).get(id)?.at ?? -1;
    items[at]?.select();
    await context.sync();
  });

// In a search ^ is a sign of its own, and tabs and line breaks need one.
const asSearch = (s: string) =>
  s
    .replace(/\^/g, "^^")
    .replace(/\t/g, "^t")
    .replace(/[\n\v]/g, "^l");
const fold = (s: string) => s.replace(/[\u2018\u2019]/g, "'").replace(/[\u201c\u201d]/g, '"'); // to Word these are the same

/** Which of Word's hits are the letters that start here, and how many there must be. */
function hit(raw: string, start: number, words: string): { which: number; all: number } {
  const text = fold(raw),
    w = fold(words);
  let all = 0,
    which = -1;
  for (let i = text.indexOf(w); i >= 0; i = text.indexOf(w, i + w.length)) {
    if (i === start) which = all;
    all++;
  }
  return { which, all };
}

async function range(
  context: Word.RequestContext,
  p: Word.Paragraph,
  raw: string,
  start: number,
  end: number,
): Promise<Word.Range | undefined> {
  const pieces =
    end - start <= CHUNK
      ? [[start, end]]
      : [
          [start, start + CHUNK],
          [end - CHUNK, end],
        ];
  const found = pieces.map(([a, b]) => {
    const words = raw.slice(a, b),
      hits = p.search(asSearch(words), { matchCase: true });
    hits.load("items");
    return { hits, ...hit(raw, a!, words) };
  });
  await context.sync();
  // Another number of hits means that Word sees something here that we do not.
  if (found.some((f) => f.which < 0 || f.hits.items.length !== f.all)) return undefined;
  const [first, last] = [found[0]!, found[found.length - 1]!].map((f) => f.hits.items[f.which]!);
  const whole = first === last ? first! : first!.expandTo(last!);
  whole.load("text");
  await context.sync();
  return fold(whole.text) === fold(raw.slice(start, end)) ? whole : undefined;
}

export type Outcome = "in" | "not_open" | "by_hand" | "look";

/** Makes the edits one after the other. The document is read again before each one,
 *  so an edit is never made to words that have changed in the meantime. */
export const put = (edits: EditForWord[], ids: string[]): Promise<Map<string, Outcome>> =>
  Word.run(async (context) => {
    const done = new Map<string, Outcome>(),
      doc = context.document;
    doc.load("changeTrackingMode");
    await context.sync();
    const mode = doc.changeTrackingMode;
    try {
      doc.changeTrackingMode = "TrackAll";
      doc.load("changeTrackingMode");
      await context.sync();
      if (doc.changeTrackingMode !== "TrackAll") throw new Error("tracked changes cannot be switched on");
      // New clauses follow the same paragraph, so the last goes in first.
      const chosen = edits.filter((e) => ids.includes(e.ruleId));
      for (const e of [...chosen.filter((x) => x.old), ...chosen.filter((x) => !x.old).reverse()]) {
        try {
          done.set(e.ruleId, await one(context, edits, e));
        } catch {
          // What is already in stays reported. This one and the rest wait for a person.
          done.set(e.ruleId, "look");
          break;
        }
      }
    } finally {
      doc.changeTrackingMode = mode;
      await context.sync();
    }
    return done;
  });

async function one(context: Word.RequestContext, edits: EditForWord[], e: EditForWord): Promise<Outcome> {
  const { items, text } = await paragraphs(context),
    found = place(text, edits).get(e.ruleId);
  if (found?.state === "in") return "in";
  if (found?.state !== "open") return "not_open";
  const p = items[found.at]!,
    raw = text[found.at]!.now;
  if (!e.old) {
    let after = p;
    for (const line of e.new.split("\n").filter((l) => l.trim())) after = after.insertParagraph(line.trim(), "After");
  } else {
    const s = stretch(raw, e),
      target = s && (await range(context, p, raw, s.start, s.end));
    if (!s || !target) return "by_hand";
    target.insertText(s.words, "Replace");
  }
  await context.sync();
  const after = await paragraphs(context);
  if (place(after.text, edits).get(e.ruleId)?.state !== "in") return "look";
  // Nothing else may have moved.
  const rest = (doc: Para[]) => doc.map((x) => squash(x.now).text);
  const want = rest(text),
    got = rest(after.text);
  if (e.old) want[found.at] = change(want[found.at]!, e)!;
  else
    want.splice(
      found.at + 1,
      0,
      ...e.new
        .split("\n")
        .map((l) => squash(l).text)
        .filter(Boolean),
    );
  return want.join("\n") === got.join("\n") ? "in" : "look";
}

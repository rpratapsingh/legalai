import type { WrittenBlock, WrittenBlockEdit, WrittenRun } from "@legalai/api-client";
import type { JSONContent } from "@tiptap/core";

/** A document is a flat list of blocks, on the server and in the editor: a point of a
 *  list is a block with a level, not a list inside a list. So one block is one node. */

export type Standing = Pick<WrittenBlock, "state" | "note" | "confirmed" | "sources">;
const own: Standing = { state: "lawyer", note: "", confirmed: false, sources: [] };
const gapNote = "Fill in what stands between the brackets.";
const noSource = "No source was found for this.";

const squash = (text: string) => text.split(/\s+/).filter(Boolean).join(" ");
export const plain = (runs: WrittenRun[]) => runs.map((r) => r.text).join("");
export const hasGap = (text: string) => text.includes("[[") || text.includes("]]");
export const isOpen = (s: Standing) => s.state === "check" && !s.confirmed;
const bare = (text: string) => text.replace(/\s+/g, "");
const holds = (whole: string, part: string) => squash(part).split(" ").length >= 3 && bare(whole).includes(bare(part));
const withGap = (note: string) => (!note || note === noSource ? gapNote : `${gapNote} ${note}`);

/** The lawyer's "That's right" counts for the words it was said about, and no others. */
export const saidRight = (about: unknown, words: string) => typeof about === "string" && about === squash(words);
export const rightAbout = squash;

/** What a block will be once it is saved. The server decides that, by the same rules
 *  (package written, func Apply); this only shows it while the lawyer types. */
export function standings(first: WrittenBlock[], before: WrittenBlock[]) {
  const words = (all: WrittenBlock[]) => all.map((b) => ({ ...b, text: squash(plain(b.runs)) }));
  const [was, began] = [words(before), words(first)];
  const same = (all: typeof was, id: string | null, text: string) => {
    const twins = text ? all.filter((b) => b.text === text) : [];
    return twins.find((b) => b.id === id) ?? twins[0];
  };
  const settled = (text: string) => was.some((b) => !isOpen(b) && holds(b.text, text));
  const marked = (all: typeof was, text: string, later: boolean) => {
    for (const b of all) {
      if (!isOpen(b) || (later && (settled(text) || settled(b.text)))) continue;
      if (!b.note.startsWith(gapNote)) {
        if (holds(text, b.text) || holds(b.text, text)) return b.note;
      } else if (holds(b.text, text) || (hasGap(text) && holds(text, b.text)))
        return b.note.slice(gapNote.length).trim() || noSource;
    }
    return "";
  };
  return (id: string | null, typed: string, right: boolean): Standing => {
    const text = squash(typed);
    const old = same(was, id, text);
    const older = old ? undefined : same(began, id, text);
    const note = old || older ? "" : marked(was, text, false) || marked(began, text, true);
    const from = old ?? older;
    let s: Standing = from
      ? { state: from.state, note: from.note, sources: from.sources, confirmed: from.confirmed }
      : note
        ? { ...own, state: "check", note }
        : own;
    if (older) s = { ...s, confirmed: s.state === "check" && settled(text) };
    if (hasGap(text))
      return {
        ...s,
        state: "check",
        note: s.note.startsWith(gapNote) ? s.note : withGap(s.note),
        confirmed: false,
      };
    return s.state === "check" && right ? { ...s, confirmed: true } : s;
  };
}

const look = (r: WrittenRun) =>
  (["bold", "italic", "underline"] as const).filter((m) => r[m]).map((type) => ({ type }));

/** The blocks as the editor holds them. */
export function toDoc(blocks: WrittenBlock[]): JSONContent {
  const content = blocks.map(
    (b): JSONContent => ({
      type: b.kind === "paragraph" ? "paragraph" : b.kind === "heading" ? "heading" : "point",
      attrs: {
        blockId: b.id,
        ...(b.kind === "heading" ? { level: b.level } : b.kind === "paragraph" ? {} : { kind: b.kind, level: b.level }),
      },
      content: b.runs.flatMap((r) =>
        r.text
          .split("\n")
          .flatMap((text, i): JSONContent[] => [
            ...(i > 0 ? [{ type: "hardBreak" }] : []),
            ...(text ? [{ type: "text", text, marks: look(r) }] : []),
          ]),
      ),
    }),
  );
  return { type: "doc", content: content.length ? content : [{ type: "paragraph" }] };
}

const wordsOf = (n: JSONContent) =>
  (n.content ?? []).map((c) => (c.type === "hardBreak" ? "\n" : (c.text ?? ""))).join("");

/** What is sent to be saved. */
export const fromDoc = (doc: JSONContent): WrittenBlockEdit[] =>
  (doc.content ?? []).map((n): WrittenBlockEdit => {
    const kind = n.type === "heading" ? "heading" : n.type === "point" ? n.attrs?.kind : "paragraph";
    return {
      ...(n.attrs?.blockId ? { id: n.attrs.blockId as string } : {}),
      kind,
      ...(kind === "paragraph" ? {} : { level: n.attrs?.level as number }),
      runs: (n.content ?? []).map((c) => {
        const has = (m: string) => c.marks?.some((x) => x.type === m) || undefined;
        return {
          text: c.type === "hardBreak" ? "\n" : (c.text ?? ""),
          bold: has("bold"),
          italic: has("italic"),
          underline: has("underline"),
        };
      }),
      ...(saidRight(n.attrs?.right, wordsOf(n)) ? { confirmed: true } : {}),
    };
  });

/** Lists that are pasted from Word or a page become points, however deep they are. The
 *  words are read in a document that runs nothing and loads nothing. */
export function flatLists(html: string): string {
  const doc = new DOMParser().parseFromString(html, "text/html");
  const lists = "ul, ol";
  for (const list of [...doc.querySelectorAll(lists)].filter((l) => !l.parentElement?.closest(lists))) {
    const points = [...list.querySelectorAll("li")].map((li) => {
      const point = doc.createElement("p");
      let level = 0;
      for (let up = li.parentElement?.closest(lists); up && list.contains(up); up = up.parentElement?.closest(lists))
        level++;
      point.dataset.list = li.parentElement?.tagName === "OL" ? "numbered" : "bullet";
      point.dataset.level = String(Math.min(Math.max(level, 1), 3));
      const copy = li.cloneNode(true) as HTMLElement;
      for (const inner of copy.querySelectorAll(lists)) inner.remove();
      for (const p of copy.querySelectorAll("p, div")) p.replaceWith(...p.childNodes);
      point.append(...copy.childNodes);
      return point;
    });
    list.replaceWith(...points);
  }
  return doc.body.innerHTML;
}

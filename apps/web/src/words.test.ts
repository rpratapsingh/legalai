import type { WrittenBlock } from "@legalai/api-client";
import { expect, test } from "vitest";
import { flatLists, fromDoc, standings, toDoc } from "./words";

const source = {
  kind: "file" as const,
  passageId: "x",
  title: "memo.pdf",
  citations: [],
  decided: "",
  paragraph: 0,
  page: 2,
  quote: "returned unpaid",
};
const block = (id: string, text: string, over: Partial<WrittenBlock> = {}): WrittenBlock => ({
  id,
  kind: "paragraph",
  level: 0,
  runs: [{ text }],
  state: "sourced",
  note: "",
  confirmed: false,
  sources: [source],
  ...over,
});

const judgeOf = (blocks: WrittenBlock[]) => standings(blocks, blocks);

test("what the editor holds goes back as it came", () => {
  const blocks = [
    block("1", "Notice", { kind: "heading", level: 2 }),
    block("2", "", {
      runs: [{ text: "The " }, { text: "cheque", bold: true, underline: true }, { text: "\nwas returned." }],
    }),
    block("3", "Pay.", { kind: "numbered", level: 2 }),
  ];
  const back = fromDoc(toDoc(blocks));
  expect(back.map(({ id, kind, level }) => [id, kind, level])).toEqual([
    ["1", "heading", 2],
    ["2", "paragraph", undefined],
    ["3", "numbered", 2],
  ]);
  expect(back[1]!.runs.map((r) => r.text).join("")).toBe("The cheque\nwas returned.");
  expect(back[1]!.runs[1]).toMatchObject({ bold: true, underline: true });
});

test("a source stands only under the words it was found for, and a mark stays with its words", () => {
  const judge = judgeOf([
    block("1", "The cheque was returned unpaid."),
    block("2", "The drawer meant to cheat.", { state: "check", note: "No source was found for this.", sources: [] }),
  ]);
  expect(judge("1", "The cheque was returned unpaid.", false)).toMatchObject({ state: "sourced", sources: [source] });
  expect(judge("1", "The cheque was returned twice.", false)).toMatchObject({ state: "lawyer", sources: [] });
  expect(judge(null, "We say that The drawer meant to cheat. That is plain.", false).state).toBe("check");
  expect(judge("2", "The drawer meant to cheat.", true)).toMatchObject({ state: "check", confirmed: true });
  expect(judge("1", "Pay [[amount]].", true)).toMatchObject({ state: "check", confirmed: false });
});

test("marks and sources survive a join without a space, and words that come back", () => {
  const doubted = block("2", "The drawer meant to cheat.", { state: "check", note: "Doubted.", sources: [] });
  const first = [block("1", "The cheque was returned unpaid."), doubted];
  const later = standings(first, [block("3", "Mine.", { state: "lawyer", sources: [] })]);
  expect(judgeOf(first)("1", "The cheque was returned unpaid.The drawer meant to cheat.", false).state).toBe("check");
  expect(later(null, "The drawer meant to cheat.", false)).toMatchObject({ state: "check", confirmed: false });
  expect(later(null, "The cheque was returned unpaid.", false).sources).toEqual([source]);
  const settled = standings(first, [{ ...doubted, confirmed: true }]);
  expect(settled("2", "The drawer meant to cheat. We can show it.", false).state).toBe("lawyer");
});

test("pasted lists become points, and nothing in them runs", () => {
  const html = flatLists(
    '<p>First</p><ol><li><p>One</p><ul><li>Inner <b>bold</b></li></ul></li><li>Two</li></ol><img src="x" onerror="window.bad=1">',
  );
  const doc = new DOMParser().parseFromString(html, "text/html");
  expect([...doc.querySelectorAll("p")].map((p) => [p.dataset.list, p.dataset.level, p.textContent])).toEqual([
    [undefined, undefined, "First"],
    ["numbered", "1", "One"],
    ["bullet", "2", "Inner bold"],
    ["numbered", "1", "Two"],
  ]);
  expect((window as unknown as { bad?: number }).bad).toBeUndefined();
});

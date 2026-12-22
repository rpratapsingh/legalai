import type { EditForWord } from "@legalai/api-client";
import { expect, test } from "vitest";
import { place, squash, stretch } from "./place";
import { install, Standin } from "./standin";
import { look, put, show } from "./word";

const LINES = [
  "Supply agreement",
  "1. The supplier's  total liability is limited to Rs. 5,000 in any year.",
  "2. Only the supplier may end this agreement, on ninety days' notice.",
  "3. Notices go to the addresses above.",
  "Signed by both sides.",
];
const edit = (
  ruleId: string,
  old: string,
  words: string,
  paragraph: string,
  more: Partial<EditForWord> = {},
): EditForWord => ({
  ruleId,
  topic: ruleId,
  reason: "",
  decision: "accepted",
  fromPlaybook: false,
  old,
  new: words,
  paragraph,
  ...more,
});
const cap = edit("cap", "Rs. 5,000", "Rs. 9,00,000", LINES[1]!),
  end = edit("end", "Only the supplier may", "Either side may", LINES[2]!),
  days = edit("days", "ninety days'", "thirty days' written", LINES[2]!);
const law = edit("law", "", "One arbitrator.", LINES[3]!),
  sure = edit("sure", "", "The goods are insured.\nThe buyer sees the policy.", LINES[3]!);
const all = [cap, end, days, law, sure],
  ids = all.map((e) => e.ruleId);
const open = (lines = LINES) => {
  const w = new Standin(lines);
  install(w);
  return w;
};
const states = async (edits = all) => Object.fromEntries([...(await look(edits))].map(([id, p]) => [id, p.state]));

test("every edit becomes a tracked change, and refusing them all gives the old contract back", async () => {
  const w = open();
  expect(new Set(Object.values(await states()))).toEqual(new Set(["open"]));
  expect([...(await put(all, ids)).values()]).toEqual(["in", "in", "in", "in", "in"]);
  expect(w.marks()).toEqual(
    [
      "Supply agreement",
      "1. The supplier's  total liability is limited to Rs. [-5,000-][+9,00,000+] in any year.",
      "2. [-Only the supplier-][+Either side+] may end this agreement, on [-ninety-][+thirty+] [-days'-][+days' written+] notice.",
      "3. Notices go to the addresses above.",
      "[+One arbitrator.+]",
      "[+The goods are insured.+]",
      "[+The buyer sees the policy.+]",
      "Signed by both sides.",
    ].map((l) =>
      l.replace("[-ninety-][+thirty+] [-days'-][+days' written+]", "[-ninety days'-][+thirty days' written+]"),
    ),
  );
  expect(w.before()).toEqual(LINES);
  expect(w.mode).toBe("Off"); // as the person had it
  expect(new Set(Object.values(await states()))).toEqual(new Set(["in"]));
  const before = w.marks();
  await put(all, ids); // a second click
  expect(w.marks()).toEqual(before);
});

test("an edit is refused when anything in its paragraph has changed since the review", async () => {
  open(LINES.map((l) => l.replace("in any year", "in any one year")));
  expect(await states()).toMatchObject({ cap: "changed", end: "open" });
  const w = open(LINES.map((l) => l.replace("is limited", "is not limited")));
  expect((await put(all, ["cap", "end"])).get("cap")).toBe("not_open");
  expect(w.marks()[1]).toBe(LINES[1]!.replace("is limited", "is not limited"));
  expect(w.marks()[2]).toContain("[+Either side+]");
});

test("a change made while the panel works is seen before the next edit", async () => {
  const w = open();
  w.onSync = () => {
    if (w.marks()[1]!.includes("[+")) w.doc[2]![0]!.text = "2. Nobody may end this agreement.";
  };
  const done = await put(all, ["cap", "end"]);
  expect([done.get("cap"), done.get("end")]).toEqual(["look", "not_open"]); // the first is in, but the document moved under it
  expect(w.marks()[2]).toBe("2. Nobody may end this agreement.");
});

test("someone else's tracked changes count as a change, and ours can be taken back in Word", async () => {
  const w = open();
  w.doc[1] = [
    { kind: "same", text: LINES[1]!.slice(0, -1) },
    { kind: "in", text: " and once only" },
    { kind: "same", text: "." },
  ];
  expect((await states()).cap).toBe("changed");
  const mine = open();
  await put(all, ["cap"]);
  mine.doc[1] = [{ kind: "same", text: LINES[1]! }]; // rejected in Word
  expect((await states()).cap).toBe("open");
  mine.doc[1] = [{ kind: "same", text: LINES[1]!.replace("Rs. 5,000", "Rs. 9,00,000") }]; // or accepted
  expect((await states()).cap).toBe("in");
});

test("a paragraph that stands there twice, or edits over the same words, are left to a person", async () => {
  open([...LINES, LINES[1]!]);
  expect((await states()).cap).toBe("twice");
  const whole = edit("whole", "is limited to Rs. 5,000 in any year", "has no limit", LINES[1]!);
  open();
  expect([...(await put([cap, whole], ["cap", "whole"])).values()]).toEqual(["in", "not_open"]);
  expect((await states([cap, whole])).whole).toBe("overlaps");
  expect(
    await states([edit("two", "Rs. 5,000", "a\nb", LINES[1]!), edit("no", "x", "y", "", { problem: "repeated" })]),
  ).toEqual({ two: "lines", no: "problem" });
});

test("long, repeated and odd words are found where they are", async () => {
  const long = `4. ${"The goods are kept dry and the goods are kept cool. ".repeat(12)}Cost ^p is\tborne by the buyer “alone” यह किराया है।`,
    last = edit(
      "last",
      long,
      long.replace("borne by the buyer", "borne by the supplier").replace("4. The", "4. All the"),
      long,
    );
  const w = open([long]);
  expect((await put([last], ["last"])).get("last")).toBe("in");
  expect(w.before()).toEqual([long]);
  expect(squash(w.now()[0]!).text).toBe(squash(last.new).text);
});

test("when Word finds something else than we do, nothing is changed", async () => {
  const w = open();
  const word = (globalThis as unknown as { Word: { run: (f: (c: never) => Promise<unknown>) => Promise<unknown> } })
      .Word,
    run = word.run;
  w.doc[1] = [{ kind: "same", text: LINES[1]! }];
  word.run = (f) =>
    run(((c: { document: { body: { paragraphs: { items: { search: unknown }[] } } } }) => {
      const list = c.document.body.paragraphs;
      const items = Object.getOwnPropertyDescriptor(list, "items")!;
      Object.defineProperty(list, "items", {
        get: () =>
          (items.get!.call(list) as { search: unknown }[]).map((p) =>
            Object.assign(p, { search: () => ({ load: () => undefined, items: [] }) }),
          ),
      });
      return f(c as never);
    }) as never);
  expect((await put(all, ["cap"])).get("cap")).toBe("by_hand");
  expect(w.marks()).toEqual(LINES);
  expect(w.mode).toBe("Off");
});

test("only what is new is replaced, and never nothing", () => {
  const of = (raw: string, old: string, words: string) => {
    const s = stretch(raw, { old, new: words })!;
    return [raw.slice(s.start, s.end), s.words];
  };
  expect(of("on ten  days notice", "ten days notice", "ten clear days notice")).toEqual(["ten", "ten clear"]);
  expect(of("pay now", "pay now", "please pay now")).toEqual(["pay", "please pay"]);
  expect(of("a b c", "a b c", "a c")).toEqual(["b", ""]);
  expect(stretch("a a", { old: "a", new: "b" })).toBeUndefined();
  expect(place([{ before: "a", now: "a" }], [])).toEqual(new Map());
});

test("a place can be shown", async () => {
  const w = open();
  await show(all, "end");
  expect(w.selected).toBe(2);
});

test("a new clause is in only where it belongs, not wherever its words appear", async () => {
  // The same sentence already stands at the end, but not after clause 3.
  open([...LINES.slice(0, 4), "Signed by both sides.", "One arbitrator."]);
  expect((await states([law]))["law"]).toBe("open");
  expect([...(await put([law], ["law"])).values()]).toEqual(["in"]);
  expect((await states([law]))["law"]).toBe("in");
});

test("a new clause with no words is a problem, never in", async () => {
  open();
  expect((await states([edit("blank", "", "  \n ", LINES[3]!)]))["blank"]).toBe("problem");
});

test("when Word fails part way, what went in is still reported", async () => {
  const w = open();
  const word = (globalThis as unknown as { Word: { run: (f: (c: never) => Promise<unknown>) => Promise<unknown> } })
      .Word,
    run = word.run;
  word.run = (f) =>
    run(((c: { document: { body: { paragraphs: { items: { search: unknown }[] } } } }) => {
      const list = c.document.body.paragraphs;
      const items = Object.getOwnPropertyDescriptor(list, "items")!;
      Object.defineProperty(list, "items", {
        get: () =>
          (items.get!.call(list) as { search: unknown }[]).map((p, i) =>
            i === 2
              ? Object.assign(p, {
                  search: () => {
                    throw new Error("SearchStringInvalidOrTooLong");
                  },
                })
              : p,
          ),
      });
      return f(c as never);
    }) as never);
  const done = await put(all, ["cap", "end", "days"]);
  expect(done.get("cap")).toBe("in");
  expect(done.get("end")).toBe("look");
  expect(done.has("days")).toBe(false); // not tried after the failure
  expect(w.marks()[1]).toContain("[+9,00,000+]");
  expect(w.mode).toBe("Off");
});

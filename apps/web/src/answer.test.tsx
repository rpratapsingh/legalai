import type { Paragraph, Question, Source } from "@legalai/api-client";
import { act, cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { AskNext, asText, Confidence, CopyAnswer, HowItGotThere, Paragraphs, PickWords } from "./answer";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const file = (id: string, title: string, page = 1): Source => ({
  kind: "file",
  passageId: id,
  title,
  citations: [],
  decided: "",
  paragraph: 0,
  page,
});
const one = file("p1", "invoice one.pdf");
const two = file("p2", "invoice two.pdf", 3);
const doubt = "The scan was read two ways here.";
const total: Paragraph = {
  number: 1,
  text: "Total due: ₹5,50,000 (₹2,00,000 + ₹3,50,000 = ₹5,50,000)",
  sources: [one, two],
  warning: doubt,
  calculation: {
    label: "Total due",
    result: "₹5,50,000",
    working: "₹2,00,000 + ₹3,50,000 = ₹5,50,000",
    notes: [],
    figures: [
      { what: "Pump set", written: "Rs. 2,00,000", source: 1 },
      { what: "Fitting", written: "Rs. 3,50,000", source: 2, warning: doubt },
    ],
  },
};
const table: Paragraph = {
  number: 2,
  text: "Invoices",
  sources: [one, two],
  table: {
    title: "Invoices",
    columns: ["Work", "Date", "Amount"],
    rows: [
      [
        { text: "Pump set", source: 1 },
        { text: "5 March 2024", source: 1 },
        { text: "Rs. 2,00,000", source: 1 },
      ],
      [
        { text: "Fitting", source: 2 },
        { text: "", source: 0 },
        { text: "Rs. 3,50,000", source: 2 },
      ],
    ],
    total: { column: 3, result: "₹5,50,000", working: "" },
  },
};
const question = (over: Partial<Question> = {}): Question => ({
  id: "q1",
  text: "What is due?",
  askedAt: "2026-12-29T00:00:00Z",
  status: "answered",
  removed: 0,
  keywordOnly: false,
  paragraphs: [],
  lookIn: "both",
  fileIds: [],
  readThreads: [],
  length: "medium",
  sourcesRead: [one, two],
  removedWhy: [],
  retried: false,
  askNext: [],
  facts: 0,
  fromFacts: false,
  ...over,
});

test("a sum shows its working, and a doubtful one is marked, not stated", async () => {
  const onSource = vi.fn();
  render(<Paragraphs all={[total]} onSource={onSource} />);
  expect(screen.getByText("₹2,00,000 + ₹3,50,000 = ₹5,50,000")).toBeTruthy();
  expect(screen.getByText("₹5,50,000").className).toContain("text-warn");
  expect(screen.getByText(doubt)).toBeTruthy();
  expect(screen.getByText(/not by the AI/)).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Source: invoice two.pdf, page 3" }));
  expect(onSource).toHaveBeenCalledWith(two);
});

test("a table links each cell to its source and says when there is none", async () => {
  const onSource = vi.fn();
  render(<Paragraphs all={[table]} onSource={onSource} />);
  const rows = screen.getAllByRole("row");
  expect(rows).toHaveLength(4);
  expect(within(rows[2]!).getByText("No source found")).toBeTruthy();
  expect(within(rows[3]!).getByText("₹5,50,000")).toBeTruthy();
  await userEvent.click(within(rows[1]!).getAllByRole("button", { name: "Source: invoice one.pdf, page 1" })[2]!);
  expect(onSource).toHaveBeenCalledWith(one);
});

test("the conclusion comes first, whatever order the points came in", () => {
  const p = (number: number, text: string, section?: Paragraph["section"]): Paragraph => ({
    number,
    text,
    section,
    sources: [one],
  });
  const { container } = render(
    <Paragraphs
      all={[p(1, "Open.", "not_settled"), p(2, "Point."), p(3, "Do this.", "next_steps"), p(4, "Short.", "conclusion")]}
      onSource={vi.fn()}
    />,
  );
  const words = container.textContent!;
  const at = ["Conclusion", "Short.", "Point.", "Next steps", "Do this.", "Not settled", "Open."].map((w) =>
    words.indexOf(w),
  );
  expect(at).toEqual([...at].sort((a, b) => a - b));
  expect(at[0]).toBeGreaterThanOrEqual(0);
});

test("confidence gives its reasons and never says the answer is right", () => {
  const { rerender } = render(<Confidence of={{ level: "low", reasons: ["look_first", "removed"] }} />);
  expect(screen.getByText("Low confidence")).toBeTruthy();
  expect(screen.getAllByRole("listitem", { hidden: true })).toHaveLength(2);
  rerender(<Confidence of={{ level: "high", reasons: [] }} />);
  expect(screen.getByText(/passed every check/)).toBeTruthy();
  expect(screen.getByText(/not that the answer is right/)).toBeTruthy();
});

test("how it got there names what was read and why points were removed", () => {
  render(
    <HowItGotThere
      q={question({
        paragraphs: [total],
        removed: 2,
        retried: true,
        removedWhy: [{ why: "figure is not in the source", points: 2 }],
      })}
      onSource={vi.fn()}
    />,
  );
  for (const words of [/case files and the law/, /Read 2 passages/, /once more/, /1 sum\b/, /1 point shown, 2 removed/])
    expect(screen.getByText(words)).toBeTruthy();
  expect(screen.getByText("2 removed: figure is not in the source.")).toBeTruthy();
});

test("a copy keeps the sources and the warnings", async () => {
  const writeText = vi.fn(async () => undefined);
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  const q = question({ paragraphs: [{ ...total, section: "conclusion" }] });
  render(<CopyAnswer q={q} />);
  await act(async () => screen.getByRole("button", { name: "Copy" }).click());
  expect(writeText).toHaveBeenCalledWith(asText(q));
  expect(asText(q)).toBe(
    `What is due?\n\nConclusion\n\n${total.text}\nLook at this first: ${doubt}\n[invoice one.pdf, page 1; invoice two.pdf, page 3]`,
  );
  expect(screen.getByText("Copied with its sources.")).toBeTruthy();
});

test("a question to go on with is asked with one click", async () => {
  const onAsk = vi.fn();
  render(<AskNext all={["Who signed it?"]} busy={false} onAsk={onAsk} />);
  await userEvent.click(screen.getByRole("button", { name: "Who signed it?" }));
  expect(onAsk).toHaveBeenCalledWith("Who signed it?");
});

test("picked words go to the reply box, and words elsewhere do not", async () => {
  const onPick = vi.fn();
  render(
    <>
      <PickWords onPick={onPick}>
        <p>The rent was due on the fifth.</p>
      </PickWords>
      <p>Something else on the page.</p>
    </>,
  );
  const pick = (words: string) =>
    act(() => {
      document.getSelection()!.selectAllChildren(screen.getByText(words));
      document.dispatchEvent(new Event("selectionchange"));
    });
  pick("Something else on the page.");
  expect(screen.queryByRole("toolbar")).toBeNull();
  pick("The rent was due on the fifth.");
  await userEvent.click(screen.getByRole("button", { name: "Say what's wrong" }));
  expect(onPick.mock.calls[0]![0]).toMatch(/^This looks wrong: “The rent was due on the fifth\.”/);
  expect(screen.queryByRole("toolbar")).toBeNull();
});

import type { Question } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, renderHook, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { AskBox, useAsk } from "./ask";
import { Later, QuestionBlock } from "./thread";

class Stream extends EventTarget {
  static CLOSED = 2;
  static all: Stream[] = [];
  readyState = 1;
  onerror?: () => void;
  constructor(readonly url: string) {
    super();
    Stream.all.push(this);
  }
  close() {
    this.readyState = Stream.CLOSED;
  }
  send(event: string, data: unknown) {
    act(() => void this.dispatchEvent(new MessageEvent(event, { data: JSON.stringify(data) })));
  }
}
beforeEach(() => {
  Stream.all = [];
  vi.stubGlobal("EventSource", Stream);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const source = {
  kind: "law" as const,
  passageId: "p1",
  title: "A versus B",
  citations: ["INSC:2022:1212"],
  decided: "2022-11-18",
  paragraph: 22,
  page: 118,
};
const para = (number: number, text: string) => ({ number, text, sources: [source] });
const question = (over: Partial<Question> = {}): Question => ({
  id: "q1",
  text: "What is the law?",
  askedAt: "2026-12-20T00:00:00Z",
  status: "running",
  removed: 0,
  keywordOnly: false,
  paragraphs: [],
  lookIn: "both",
  fileIds: [],
  readThreads: [],
  length: "medium",
  sourcesRead: [],
  removedWhy: [],
  retried: false,
  askNext: [],
  facts: 0,
  fromFacts: false,
  ...over,
});
const show = (q: Question, over = {}) =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <QuestionBlock question={q} onSource={vi.fn()} onConfirm={vi.fn()} onEnd={vi.fn()} onStop={vi.fn()} {...over} />
    </QueryClientProvider>,
  );

test("paragraphs appear as they arrive, once each and in order", () => {
  const onEnd = vi.fn();
  show(question(), { onEnd });
  const s = Stream.all[0]!;
  s.send("paragraph", para(2, "Second."));
  s.send("paragraph", para(1, "First."));
  s.send("paragraph", para(1, "First."));
  expect(screen.getAllByText(/^(First|Second)\.$/).map((e) => e.textContent)).toEqual(["First.", "Second."]);
  s.send("end", { status: "answered", removed: 2, keywordOnly: false });
  expect(screen.getByText(/2 points removed/)).toBeTruthy();
  expect(screen.queryByText("Stop")).toBeNull();
  expect(s.readyState).toBe(Stream.CLOSED);
  expect(onEnd).toHaveBeenCalledOnce();
});

test("a source opens from its citation", async () => {
  const onSource = vi.fn();
  show(question({ status: "answered", paragraphs: [para(1, "First.")] }), { onSource });
  await userEvent.click(screen.getByRole("button", { name: "A v. B, 2022 INSC 1212, para 22" }));
  expect(onSource).toHaveBeenCalledWith(source);
  expect(Stream.all).toHaveLength(0);
});

test("a case file is named as a file, never as a judgment", () => {
  show(
    question({
      status: "answered",
      paragraphs: [
        {
          number: 1,
          text: "Sixty days.",
          sources: [{ ...source, kind: "file", title: "Supply AGREEMENT.pdf", citations: [], paragraph: 0, page: 3 }],
        },
      ],
    }),
  );
  expect(screen.getByRole("button", { name: "Supply AGREEMENT.pdf, page 3" })).toBeTruthy();
});

const renderBox = (onAsk: () => Promise<unknown>) =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AskBox label="Ask" busy={false} error={null} onAsk={onAsk} />
    </QueryClientProvider>,
  );

test("the question says where to look", async () => {
  const onAsk = vi.fn(async () => undefined);
  renderBox(onAsk);
  await userEvent.selectOptions(screen.getByLabelText("Look in"), "files");
  await userEvent.type(screen.getByLabelText("Ask"), "Notice period?{enter}");
  expect(onAsk).toHaveBeenCalledWith(expect.objectContaining({ text: "Notice period?", lookIn: "files", work: false }));
});

test("text from a document is shown as text, never run as a page", () => {
  const { container } = show(
    question({ status: "answered", paragraphs: [para(1, '<img src="https://evil.example/leak">')] }),
  );
  expect(container.querySelector("img")).toBeNull();
  expect(screen.getByText(/evil\.example/)).toBeTruthy();
});

test.each([
  ["refused", /isn't something legalAI does/],
  ["nothing_found", /could support with a source/],
  ["failed", /couldn't be finished/],
  ["stopped", /Stopped/],
] as const)("%s is explained", (status, text) => {
  show(question({ status }));
  expect(screen.getByText(text)).toBeTruthy();
});

const replies = (status: number) =>
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(null, { status })),
  );
const drop = (s: Stream) => {
  s.readyState = Stream.CLOSED;
  act(() => s.onerror?.());
};

test("losing access is explained and leaves nothing spinning", async () => {
  replies(404);
  show(question());
  drop(Stream.all[0]!);
  expect(await screen.findByText(/connection to this answer was closed/)).toBeTruthy();
  expect(screen.queryByText("Stop")).toBeNull();
});

test("a dropped connection is opened again and the answer goes on", async () => {
  replies(502); // a service restarting
  show(question());
  Stream.all[0]!.send("paragraph", para(1, "First."));
  drop(Stream.all[0]!);
  await waitFor(() => expect(Stream.all).toHaveLength(2), { timeout: 3000 });
  const again = Stream.all[1]!;
  again.send("paragraph", para(1, "First."));
  again.send("paragraph", para(2, "Second."));
  expect(screen.getAllByText(/^(First|Second)\.$/).map((e) => e.textContent)).toEqual(["First.", "Second."]);
  expect(screen.queryByText(/connection to this answer was closed/)).toBeNull();
});

test("an event that cannot be read is fetched again, not skipped", async () => {
  replies(200);
  show(question());
  const s = Stream.all[0]!;
  act(() => void s.dispatchEvent(new MessageEvent("paragraph", { data: '{"text":"cut off' })));
  expect(s.readyState).toBe(Stream.CLOSED);
  await waitFor(() => expect(Stream.all).toHaveLength(2), { timeout: 3000 });
  Stream.all[1]!.send("paragraph", para(1, "First."));
  expect(screen.getByText("First.")).toBeTruthy();
});

test("a stream that keeps sending what cannot be read is given up", async () => {
  replies(200);
  show(question());
  for (let n = 0; n < 3; n++) {
    await waitFor(() => expect(Stream.all.length).toBeGreaterThan(n), { timeout: 5000 });
    act(() => void Stream.all[n]!.dispatchEvent(new MessageEvent("paragraph", { data: "{}" })));
  }
  expect(await screen.findByText(/connection to this answer was closed/)).toBeTruthy();
}, 15000);

test("a failed question keeps its text", async () => {
  renderBox(() => Promise.reject(new Error("offline")));
  await userEvent.type(screen.getByLabelText("Ask"), "My long question{enter}");
  expect((screen.getByLabelText("Ask") as HTMLTextAreaElement).value).toBe("My long question");
});

test("trying again after a failure reuses the same question id", async () => {
  const ids: string[] = [];
  let fail = true;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      ids.push((await r.json()).id);
      const body = fail ? "{}" : JSON.stringify({ questionId: ids.at(-1), threadId: "t1" });
      return new Response(body, { status: fail ? 500 : 202, headers: { "Content-Type": "application/json" } });
    }),
  );
  const { result } = renderHook(() => useAsk("p", "t1", vi.fn()), {
    wrapper: ({ children }) => <QueryClientProvider client={new QueryClient()}>{children}</QueryClientProvider>,
  });
  await act(() => result.current.mutateAsync({ text: "same" }).catch(() => undefined));
  fail = false;
  await act(() => result.current.mutateAsync({ text: "same" }));
  await act(() => result.current.mutateAsync({ text: "same" }));
  await waitFor(() => expect(ids).toHaveLength(3));
  expect(ids[0]).toBe(ids[1]);
  expect(ids[2]).not.toBe(ids[1]);
});

const negative = { kind: "overruled" as const, confirmed: false };
test("an unreviewed overruling is only called possible", () => {
  show(
    question({
      status: "answered",
      paragraphs: [{ number: 1, text: "First.", sources: [{ ...source, later: { checked: true, ...negative } }] }],
    }),
  );
  expect(screen.getByText(/Possibly overruled, not yet reviewed/)).toBeTruthy();
  cleanup();
  show(
    question({
      status: "answered",
      paragraphs: [
        { number: 1, text: "First.", sources: [{ ...source, later: { checked: true, ...negative, confirmed: true } }] },
      ],
    }),
  );
  expect(screen.getByText("Overruled")).toBeTruthy();
});

test("a check that could not be made is never shown as a clean result", () => {
  show(
    question({
      status: "answered",
      paragraphs: [{ number: 1, text: "First.", sources: [{ ...source, later: { checked: false } }] }],
    }),
  );
  expect(screen.getByText("Later treatment not checked")).toBeTruthy();
  cleanup();
  render(<Later later={{ judgmentsChecked: 0, checkedUntil: "", events: [], followedBy: 0, distinguishedBy: 0 }} />);
  expect(screen.getByText("Later treatment not checked")).toBeTruthy();
  expect(screen.queryByText(/No negative treatment/)).toBeNull();
});

test("the panel says who did it, in whose words, and how much was read", () => {
  const by = { title: "C versus D", citations: ["INSC:2012:1"], decided: "2012-04-27", benchSize: 2 };
  const later = {
    judgmentsChecked: 42000,
    checkedUntil: "2025-01-10",
    followedBy: 3,
    distinguishedBy: 1,
    events: [
      {
        ...negative,
        smallerBench: true,
        by,
        foundIn: by,
        passageId: "x",
        paragraph: 5,
        page: 9,
        sentence: "It is overruled.",
      },
    ],
  };
  render(<Later later={later} />);
  expect(screen.getByText("By C v. D, 2012 INSC 1 (27 Apr 2012)")).toBeTruthy();
  expect(screen.getByText(/It is overruled\./)).toBeTruthy();
  expect(screen.getByText(/bench was smaller/)).toBeTruthy();
  expect(screen.getByText(/42,000 Supreme Court judgments read/)).toBeTruthy();
  cleanup();
  render(<Later later={{ ...later, events: [] }} />);
  expect(screen.getByText("No negative treatment found in our library.")).toBeTruthy();
  expect(document.body.textContent).not.toMatch(/good law/i);
});

test("a reason for doubt stands with its paragraph, and only there", () => {
  show(
    question({
      status: "answered",
      paragraphs: [
        { ...para(1, "The rent is Rs. 30,000."), warning: "The file gives another figure for this as well." },
        para(2, "The lease is from 2022."),
      ],
    }),
  );
  expect(screen.getAllByText(/another figure/)).toHaveLength(1);
});

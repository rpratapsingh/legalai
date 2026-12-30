import type { Task, TaskEvent } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { sameAs } from "./ask";
import { TaskBlock, took } from "./task";
import { view } from "./useTask";
import { DocumentCard } from "./writtendocuments";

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

const step = (number: number, id: string, status: "running" | "done" | "failed", summary?: string): TaskEvent => ({
  number,
  kind: "step",
  step: { id, tool: "search_files", now: `Searching ${id}`, done: `Searched ${id}`, status, summary },
});
const source = {
  kind: "file" as const,
  passageId: "p1",
  title: "notice.pdf",
  citations: [],
  decided: "",
  paragraph: 0,
  page: 1,
};
const answer: TaskEvent = { number: 9, kind: "paragraph", text: "Fifteen days.", sources: [source] };
const question: TaskEvent = {
  number: 5,
  kind: "question",
  question: { id: "q", text: "Was it sent by post?", choices: ["Yes", "No"] },
};
const task = (over: Partial<Task> = {}): Task => ({
  id: "t",
  text: "Is the notice valid?",
  status: "working",
  problem: "",
  removed: 0,
  createdAt: "2026-12-20T00:00:00Z",
  seconds: 3,
  kind: "answer",
  planFirst: false,
  fileIds: [],
  readThreads: [],
  length: "medium",
  events: [],
  ...over,
});

let streamReply = 200; // what the server says when a dropped stream asks why
function show(t: Task, over: Partial<Parameters<typeof TaskBlock>[0]> = {}) {
  const sent: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request | string) => {
      if (typeof r === "string") return new Response(null, { status: streamReply });
      const path = new URL(r.url).pathname.replace("/api/agents/v1", "");
      if (r.method === "POST") {
        sent.push(`${path} ${await r.text()}`.trim());
        return new Response(null, { status: 202 });
      }
      return new Response(JSON.stringify({ id: "a", text: "1 passage.", sources: [source] }), {
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
  const props = {
    matterId: "p",
    task: t,
    canEdit: true,
    onSource: vi.fn(),
    onConfirm: vi.fn(),
    onEnd: vi.fn(),
    onAsks: vi.fn(),
    onPart: vi.fn(),
    onDocument: vi.fn(),
    ...over,
  };
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <TaskBlock {...props} />
    </QueryClientProvider>,
  );
  return { sent, ...props };
}

test("a step keeps its place when it ends, however late that is", () => {
  const v = view([
    step(1, "a", "running"),
    step(2, "b", "running"),
    step(4, "a", "done", "3 passages"),
    { number: 3, kind: "note", text: "Next." },
  ]);
  expect(v.items.map((x) => (x.kind === "step" ? `${x.step.id} ${x.step.status}` : x.kind))).toEqual([
    "a done",
    "b running",
    "note",
  ]);
  expect(v.steps).toBe(2);
});

test("steps appear as they happen and fold away once it has answered", async () => {
  const { onEnd, onSource } = show(task({ events: [step(1, "a", "done", "3 passages")] }));
  const s = Stream.all[0]!;
  expect(s.url).toBe("/api/agents/v1/tasks/t/events?after=1");
  expect(screen.getByText("Working · 1 step")).toBeTruthy();
  s.send("change", step(2, "b", "running"));
  s.send("change", step(2, "b", "running")); // a reconnect may repeat one
  expect(screen.getByText("Searching b…")).toBeTruthy();
  expect(screen.getByText("Working · 2 steps")).toBeTruthy();
  s.send("change", step(3, "b", "failed", "Didn't work, trying another way"));
  expect(screen.getByLabelText("Didn't work")).toBeTruthy();
  s.send("change", answer);
  s.send("end", { status: "answered", problem: "", removed: 1, seconds: 72 });
  expect(screen.getByText("Worked through 2 steps in 1m 12s")).toBeTruthy();
  expect(screen.getByText(/1 point removed/)).toBeTruthy();
  expect(screen.queryByText("Stop")).toBeNull();
  expect(onEnd).toHaveBeenCalledOnce();
  await userEvent.click(screen.getByRole("button", { name: "notice.pdf, page 1" }));
  expect(onSource).toHaveBeenCalledWith(source);
});

test("opening a step shows what came back, and asks for it only then", async () => {
  show(task({ status: "answered", events: [step(1, "a", "done", "1 passage"), answer] }));
  expect(fetch).not.toHaveBeenCalled();
  await userEvent.click(screen.getByText(/Worked through 1 step/));
  await userEvent.click(screen.getByText("Searched a"));
  expect(await screen.findByText("1 passage.")).toBeTruthy();
  expect(Stream.all).toHaveLength(0);
});

test("a question is answered with a button, once", async () => {
  const { sent, onAsks } = show(task({ status: "waiting", events: [question] }));
  expect(screen.getByText("Waiting for your answer")).toBeTruthy();
  expect(onAsks).toHaveBeenLastCalledWith("q");
  await userEvent.click(screen.getByText("Yes"));
  await waitFor(() => expect(sent).toEqual(['/tasks/t/replies {"questionId":"q","text":"Yes"}']));
  Stream.all[0]!.send("change", { number: 6, kind: "reply", text: "Yes" });
  expect(screen.queryByText("No")).toBeNull();
  expect(onAsks).toHaveBeenLastCalledWith(undefined);
  expect(screen.getByText("Getting started")).toBeTruthy();
});

test("a viewer watches but cannot stop it or answer for the team", () => {
  show(task({ status: "waiting", events: [question] }), { canEdit: false });
  expect(screen.getByText("Was it sent by post?")).toBeTruthy();
  for (const name of ["Stop", "Yes", "No"]) expect(screen.queryByText(name)).toBeNull();
});

test("stopping is asked for once and then said", async () => {
  const { sent } = show(task());
  await userEvent.click(screen.getByText("Stop"));
  expect(await screen.findByText("Stopping…")).toBeTruthy();
  expect(sent).toEqual(["/tasks/t/stop"]);
});

test("the agent's own words are marked as not checked, and run as text only", () => {
  const { container } = { container: document.body };
  show(
    task({
      events: [
        { number: 1, kind: "note", text: '<img src="https://evil.example/leak">' },
        { number: 2, kind: "plan", plan: [{ text: "Read the notice", state: "doing" }] },
      ],
    }),
  );
  expect(container.querySelector("img")).toBeNull();
  expect(screen.getByText(/were not checked against a source/)).toBeTruthy();
  expect(screen.getByLabelText("Doing now")).toBeTruthy();
});

test("losing access leaves nothing spinning", async () => {
  streamReply = 404;
  show(task({ events: [answer] }));
  const s = Stream.all[0]!;
  s.readyState = Stream.CLOSED;
  act(() => s.onerror?.());
  expect(await screen.findByText(/connection to this work was closed/)).toBeTruthy();
  expect(screen.queryByText("Stop")).toBeNull();
  streamReply = 200;
});

test("a dropped stream opens again from the last event it had", async () => {
  streamReply = 503;
  show(task({ events: [step(1, "a", "done", "3 passages")] }));
  const s = Stream.all[0]!;
  s.send("change", step(4, "b", "running"));
  s.readyState = Stream.CLOSED;
  act(() => s.onerror?.());
  await waitFor(() => expect(Stream.all).toHaveLength(2), { timeout: 3000 });
  expect(Stream.all[1]!.url).toBe("/api/agents/v1/tasks/t/events?after=4");
  expect(screen.queryByText(/connection to this work was closed/)).toBeNull();
  streamReply = 200;
});

test("time is short to read", () => expect([0, 59, 60, 125].map(took)).toEqual(["0s", "59s", "1m 0s", "2m 5s"]));

const proposed = (number: number, id: string, over: object = {}): TaskEvent => ({
  number,
  kind: "proposed_plan",
  proposedPlan: {
    id,
    steps: [`Read the notice, ${id}`],
    assumptions: ["The cheque was the client's."],
    checks: [{ text: "Sends nothing.", ok: true }],
    rules: ["Evidence first."],
    canChange: true,
    ...over,
  },
});

test("a plan waits for a decision, and a change asks for another plan", async () => {
  const onAsks = vi.fn();
  const { sent } = show(task({ status: "waiting", events: [proposed(1, "one")] }), { onAsks });
  expect(onAsks).toHaveBeenLastCalledWith("plan"); // the reply box is not the place to decide it
  expect(screen.getByText("Waiting for your approval")).toBeTruthy();
  const card = screen.getByRole("region", { name: "Proposed plan" });
  for (const words of ["Read the notice, one", "The cheque was the client's.", "Sends nothing.", "Evidence first."])
    expect(card.textContent).toContain(words);
  await userEvent.click(screen.getByRole("button", { name: "Change" }));
  const ask = screen.getByRole("button", { name: "Ask for a new plan" }) as HTMLButtonElement;
  expect(ask.disabled).toBe(true);
  await userEvent.type(screen.getByLabelText("What should change?"), "Begin with the memo.");
  await userEvent.click(ask);
  await waitFor(() => expect(sent.some((s) => s.includes("/tasks/t/plan"))).toBe(true));
  Stream.all[0]!.send("change", {
    number: 2,
    kind: "plan_decision",
    planDecision: { how: "change", text: "Begin with the memo." },
  });
  expect(screen.getByText("Getting started")).toBeTruthy();
  Stream.all[0]!.send("change", proposed(3, "two"));
  expect(screen.getByRole("region", { name: "Proposed plan" }).textContent).toContain("Read the notice, two");
  expect(screen.getByText("The plan · Changed")).toBeTruthy();
});

test("a plan that fails a check cannot be approved, and a viewer decides nothing", () => {
  const events = [proposed(1, "one", { checks: [{ text: "The limit is used up.", ok: false }], canChange: false })];
  show(task({ status: "waiting", events }));
  expect((screen.getByRole("button", { name: "Approve and start" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "Change" })).toBeNull();
  expect(screen.getByLabelText("Failed")).toBeTruthy();
  cleanup();
  show(task({ status: "waiting", events }), { canEdit: false });
  expect(screen.queryByRole("button", { name: /Approve|Reject/ })).toBeNull();
});

test("a rejected plan says that nothing was done", () => {
  show(
    task({
      status: "stopped",
      events: [proposed(1, "one"), { number: 2, kind: "plan_decision", planDecision: { how: "reject" } }],
    }),
  );
  expect(screen.getByText("You rejected the plan, so nothing was done.")).toBeTruthy();
});

test("time spent waiting for a person is not counted", async () => {
  vi.useFakeTimers();
  try {
    show(task({ status: "waiting", seconds: 3, events: [proposed(1, "one")] }));
    act(() => void vi.advanceTimersByTime(60_000));
    expect(screen.getByText("3s")).toBeTruthy();
    Stream.all[0]!.send("change", { number: 2, kind: "plan_decision", planDecision: { how: "approve" } });
    act(() => void vi.advanceTimersByTime(2_000));
    expect(screen.getByText("5s")).toBeTruthy();
  } finally {
    vi.useRealTimers();
  }
});

test("a counterview shows each point with our reply", () => {
  const point = (number: number, strength: "strong" | "weak", reply?: string): TaskEvent => ({
    number,
    kind: "counterpoint",
    text: `Point ${number}`,
    sources: [source],
    counterpoint: { strength, reply: reply ? { text: reply, sources: [source] } : undefined },
  });
  const onCounterview = vi.fn();
  show(
    task({ kind: "counterview", status: "answered", events: [point(1, "strong", "We answer."), point(2, "weak")] }),
    { onCounterview },
  );
  const [first, second] = within(screen.getByRole("region", { name: "Counterview" })).getAllByRole("article");
  expect(first!.textContent).toContain("Strong point");
  expect(first!.textContent).toContain("We answer.");
  expect(second!.textContent).toContain("No reply of ours held up against a source.");
  expect(screen.queryByRole("button", { name: "What would the other side say?" })).toBeNull();
});

test("the second reader says what it did, also when it could not finish", async () => {
  const read = (state: "reading" | "done" | "failed", repaired = 0, removed = 0): TaskEvent => ({
    number: 8,
    kind: "second_reading",
    secondReading: { state, checked: 3, repaired, removed },
  });
  const onCounterview = vi.fn();
  show(task({ status: "answered", events: [read("done", 1, 2), answer] }), { onCounterview });
  expect(screen.getByText(/checked 3 points against the papers and repaired 1 and removed 2/)).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "What would the other side say?" }));
  expect(onCounterview).toHaveBeenCalledOnce();
  cleanup();
  show(task({ status: "answered", events: [read("failed"), answer] }));
  expect(screen.getByText(/The second reader could not finish/)).toBeTruthy();
  cleanup();
  show(task({ events: [read("reading")] }));
  expect(screen.getByText("A second reader is checking it")).toBeTruthy();
});

test("asking again keeps the wish for a plan, so nothing starts without a yes", () => {
  expect(sameAs(task({ planFirst: true, kind: "counterview" }))).toMatchObject({
    planFirst: true,
    kind: "counterview",
  });
});

test("a document it wrote opens from the thread, and only for who may open it", async () => {
  const wrote: TaskEvent = { number: 3, kind: "written_document", writtenDocument: { id: "w1" } };
  show(task({ kind: "document", status: "answered", events: [wrote] }));
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(null, { status: 404 })),
  );
  cleanup();
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <DocumentCard documentId="w1" onOpen={vi.fn()} />
    </QueryClientProvider>,
  );
  expect(await screen.findByText(/Only the person who asked for it can open it/)).toBeTruthy();
  expect(view([wrote]).document).toBe("w1");
});

test("when no template was chosen, the document can be written without one", async () => {
  const looked: TaskEvent = {
    number: 1,
    kind: "step",
    step: { id: "a", tool: "search_library", now: "Looking", done: "Looked", status: "done" },
  };
  const { onWrite } = show(task({ status: "answered", events: [looked, answer] }), { onWrite: vi.fn() });
  await userEvent.click(screen.getByRole("button", { name: "Write it without a template" }));
  expect(onWrite).toHaveBeenCalled();
});

import type { Task, TaskEvent } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { TaskBlock, took } from "./task";
import { view } from "./useTask";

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

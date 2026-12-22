import type { PartDetail, PartVersion, TaskEvent, TaskPart } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { PartList, PartPanel, partsDone } from "./parts";
import { view } from "./useTask";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const part = (id: string, status: TaskPart["status"], found = 0, version = 1): TaskPart => ({
  id,
  title: `${id}.pdf`,
  status,
  found,
  version,
});
const source = {
  kind: "file" as const,
  passageId: "x",
  title: "a.pdf",
  citations: [],
  decided: "",
  paragraph: 0,
  page: 2,
};
const version = (over: Partial<PartVersion> = {}): PartVersion => ({
  id: "a",
  kind: "first",
  asked: "",
  status: "reported",
  removed: 0,
  createdAt: "2026-12-20T00:00:00Z",
  points: [{ text: "Sixty days.", sources: [source] }],
  ...over,
});
const detail = (over: Partial<PartDetail> = {}): PartDetail => ({
  id: "a",
  taskId: "t",
  threadId: "h",
  projectId: "p",
  title: "a.pdf",
  covers: "What notice is needed?",
  current: "a",
  versions: [version()],
  ...over,
});

function show(d: PartDetail, canEdit = true) {
  const sent: string[] = [];
  let now = d;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      if (r.method === "POST") {
        const b = await r.json();
        sent.push(`${b.kind}: ${b.text}`);
        return new Response(null, { status: 202 });
      }
      return new Response(JSON.stringify(now), { headers: { "Content-Type": "application/json" } });
    }),
  );
  const props = {
    open: "a",
    parts: [part("a", "reported", 1)],
    canEdit,
    onOpen: vi.fn(),
    onSource: vi.fn(),
    onClose: vi.fn(),
    onChanged: vi.fn(),
  };
  const queries = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={queries}>
      <PartPanel {...props} />
    </QueryClientProvider>,
  );
  return {
    sent,
    ...props,
    next: async (x: PartDetail) => {
      now = x;
      await queries.invalidateQueries();
    },
  };
}

test("a part keeps its place and shows its newest state", () => {
  const e = (number: number, p: TaskPart): TaskEvent => ({ number, kind: "part", part: p });
  const all = view([
    e(1, part("a", "queued")),
    e(2, part("b", "queued")),
    e(3, part("b", "reported", 2)),
    e(4, part("a", "failed")),
  ]).parts;
  expect(all.map((p) => `${p.id} ${p.status}`)).toEqual(["a failed", "b reported"]);
  expect(partsDone([...all, part("c", "working")])).toBe("2 of 3 parts done");
});

test("a long list is shortened, and a row opens its part", async () => {
  const onOpen = vi.fn();
  render(
    <PartList
      parts={Array.from({ length: 15 }, (_, i) => part(`f${i}`, "reported", 3, i === 0 ? 2 : 1))}
      onOpen={onOpen}
    />,
  );
  expect(screen.queryByText("f14.pdf")).toBeNull();
  expect(screen.getByText("version 2")).toBeTruthy();
  await userEvent.click(screen.getByText("Show all 15"));
  await userEvent.click(screen.getByText("f14.pdf"));
  expect(onOpen).toHaveBeenCalledWith("f14");
});

test("a part says what it covers and each point opens at its source", async () => {
  const { onSource } = show(detail());
  expect(await screen.findByText("What notice is needed?")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "a.pdf, page 2" }));
  expect(onSource).toHaveBeenCalledWith(source);
});

test("asking and improving are two different things", async () => {
  const { sent } = show(detail());
  await userEvent.type(await screen.findByLabelText(/Ask this part/), "Who signed?");
  await userEvent.click(screen.getByText("Ask"));
  await waitFor(() => expect(sent).toEqual(["question: Who signed?"]));
  await userEvent.type(screen.getByLabelText(/Ask this part/), "Add the dates");
  await userEvent.click(screen.getByText("Improve"));
  await waitFor(() => expect(sent).toEqual(["question: Who signed?", "improve: Add the dates"]));
});

test("an improvement that finds nothing leaves the earlier version in use, and says so", async () => {
  show(
    detail({
      versions: [
        version(),
        version({ id: "b", kind: "improve", asked: "Add the dates", status: "nothing", points: [] }),
      ],
    }),
  );
  expect(await screen.findByText("Sixty days.")).toBeTruthy();
  expect(screen.getByText(/earlier version stays in use/)).toBeTruthy();
});

test("a new version in use is told to the thread", async () => {
  const { next, onChanged } = show(detail());
  await screen.findByText("Sixty days.");
  expect(onChanged).not.toHaveBeenCalled();
  await next(
    detail({
      current: "b",
      versions: [
        version(),
        version({ id: "b", kind: "improve", asked: "Shorter", points: [{ text: "60 days.", sources: [source] }] }),
      ],
    }),
  );
  expect(await screen.findByText("60 days.")).toBeTruthy();
  expect(screen.queryByText("Sixty days.")).toBeNull();
  expect(onChanged).toHaveBeenCalledOnce();
});

test("a file that could not be read is never shown as empty", async () => {
  show(detail({ current: undefined, versions: [version({ status: "failed", points: [] })] }), false);
  expect(await screen.findByText(/Nothing is known about it yet/)).toBeTruthy();
  expect(screen.queryByText("Ask")).toBeNull();
});

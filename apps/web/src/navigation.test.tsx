import type { Me } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { LawThread, MyThreads } from "./mythreads";
import { Settings } from "./settings";
import { Shell } from "./shell";
import { NewThread } from "./workspaces";

const asha: Me = {
  id: "u",
  email: "asha@example.test",
  isAdmin: false,
  isReviewer: false,
  isLibraryApprover: false,
  twoMatters: false,
  outsideSearches: false,
  firm: "Example Firm",
};
const matter = {
  id: "m1",
  clientId: "c",
  clientName: "Client",
  name: "Pump dispute",
  kind: "litigation",
  status: "active",
  role: "owner",
};
const law = {
  id: "q1",
  text: "What is the notice period?",
  askedAt: "2026-12-20T00:00:00Z",
  status: "answered",
  removed: 0,
  keywordOnly: false,
  paragraphs: [],
  lookIn: "law",
  fileIds: [],
  readThreads: [],
  length: "medium",
  sourcesRead: [
    { kind: "judgment", passageId: "p1", title: "A v. B", citations: ["2001 INSC 1"], paragraph: 4, quote: "Notice" },
  ],
  removedWhy: [],
  retried: false,
  askNext: [],
  facts: 0,
  fromFacts: false,
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

type Sent = { method: string; path: string; body?: Record<string, unknown> };

/** The app at an address, with answers by "METHOD path", and what it sent. */
function show(path: string, answers: Record<string, unknown>, me: Me = asha) {
  const sent: Sent[] = [];
  vi.stubGlobal("scrollTo", vi.fn());
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const at = new URL(r.url).pathname.replace(/^\/api\/[a-z]+/, "");
      const body = r.method === "GET" ? undefined : await r.text();
      sent.push({ method: r.method, path: at, body: body ? JSON.parse(body) : undefined });
      const answer = await answers[`${r.method} ${at}`];
      if (typeof answer === "number")
        return new Response(answer === 204 ? null : "{}", {
          status: answer,
          headers: { "Content-Type": "application/json" },
        });
      return new Response(JSON.stringify(answer ?? {}), { headers: { "Content-Type": "application/json" } });
    }),
  );
  const root = createRootRoute({
    component: () => (
      <Shell me={me}>
        <Outlet />
      </Shell>
    ),
  });
  const at = (p: string, component?: () => unknown) =>
    createRoute({ getParentRoute: () => root, path: p, component: component as never });
  const router = createRouter({
    routeTree: root.addChildren([
      at("/"),
      at("/new", NewThread),
      at("/threads", MyThreads),
      at("/threads/$threadId", LawThread),
      at("/settings", Settings),
      at("/matters/$matterId"),
      at("/matters/$matterId/file"),
      at("/matters/$matterId/tables/$tableId"),
      at("/matters/$matterId/threads/$threadId"),
    ]),
    history: createMemoryHistory({ initialEntries: [path] }),
  });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );
  return { sent, router };
}
const quiet = { chronologyRuns: [], tasks: [], news: [], seenUntil: "2026-12-01T00:00:00Z" };

test("the search finds matters, threads and files, and the arrow keys walk them", async () => {
  const { sent, router } = show("/", {
    "GET /v1/waiting": quiet,
    "GET /v1/matters": { matters: [matter] },
    "POST /v1/search": {
      matters: [{ id: "m1", name: "Pump dispute", clientName: "Client", matterNumber: "AR-17" }],
      files: [{ id: "f1", name: "scan.pdf", title: "Pump invoice", matterId: "m1", matterName: "Pump dispute" }],
    },
    "POST /v1/threads/search": {
      threads: [{ id: "t9", title: "Pump law", pinned: false, at: "2026-12-20T00:00:00Z" }],
    },
  });
  await screen.findAllByText("My threads");
  fireEvent.keyDown(document, { key: "k", metaKey: true });
  const dialog = await screen.findByRole("dialog", { name: "Search" });
  const input = within(dialog).getByRole("textbox");
  expect(document.activeElement).toBe(input);
  await userEvent.type(input, "p");
  await userEvent.type(input, "ump");
  expect(await within(dialog).findByText("Pump invoice")).toBeTruthy();
  expect(within(dialog).getByText("No matter. Only you can see it.")).toBeTruthy();
  // The words travel in the body, never in an address, and not after each letter.
  expect(sent.filter((s) => s.path === "/v1/search").map((s) => s.body)).toEqual([{ query: "pump" }]);
  await userEvent.keyboard("{ArrowDown}{ArrowDown}{ArrowDown}");
  expect(document.activeElement?.textContent).toContain("Pump invoice");
  await userEvent.keyboard("{Enter}");
  await waitFor(() => expect(router.state.location.pathname).toBe("/matters/m1/file"));
  expect(router.state.location.search).toEqual({ file: "f1" });
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("a search shows the first few of each kind, and the rest when asked", async () => {
  const many = Array.from({ length: 7 }, (_, i) => ({ id: `m${i}`, name: `Loom ${i}`, clientName: "Client" }));
  show("/", {
    "GET /v1/waiting": quiet,
    "POST /v1/search": { matters: many, files: [] },
    "POST /v1/threads/search": { threads: [] },
  });
  await userEvent.click((await screen.findAllByRole("button", { name: /^Search/ }))[0]!);
  const dialog = screen.getByRole("dialog");
  await userEvent.type(dialog.querySelector("input")!, "loom");
  await within(dialog).findByText("Loom 4");
  expect(within(dialog).queryByText("Loom 5")).toBeNull();
  await userEvent.click(within(dialog).getByRole("button", { name: "Show more matters" }));
  expect(within(dialog).getByText("Loom 6")).toBeTruthy();
});

test("a search that finds nothing says so, and Escape closes it", async () => {
  show("/", {
    "GET /v1/waiting": quiet,
    "POST /v1/search": { matters: [], files: [] },
    "POST /v1/threads/search": { threads: [] },
  });
  await userEvent.click((await screen.findAllByRole("button", { name: /^Search/ }))[0]!);
  await userEvent.type(screen.getByRole("dialog").querySelector("input")!, "zebra");
  expect(await screen.findByText(/Nothing you can open/)).toBeTruthy();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("the bell counts what waits and what is new, and looking makes it old", async () => {
  const { sent } = show("/", {
    "GET /v1/matters": { matters: [matter] },
    "GET /v1/waiting": {
      ...quiet,
      tasks: [{ id: "k", matterId: "m1", threadId: "t1", question: "By post?" }],
      news: [
        { kind: "table", id: "b1", matterId: "m1", title: "Leases", failed: false, at: "2026-12-20T00:00:00Z" },
        { kind: "task", id: "t2", matterId: "m1", title: "Costs", failed: true, at: "2026-11-20T00:00:00Z" },
      ],
    },
    "POST /v1/waiting/seen": 204,
  });
  const bell = (await screen.findAllByRole("button", { name: "Waiting for you: 2" }))[0]!;
  await userEvent.click(bell);
  const box = screen.getByRole("region", { name: "Waiting for you" });
  expect(within(box).getByText("By post?").closest("a")!.getAttribute("href")).toBe("/matters/m1/threads/t1");
  const table = within(box)
    .getByText(/The table is filled/)
    .closest("a")!;
  expect(table.getAttribute("href")).toBe("/matters/m1/tables/b1");
  expect(table.textContent).toContain("New:");
  expect(within(box).getByText("The work couldn't be finished").closest("a")!.textContent).not.toContain("New:");
  await waitFor(() =>
    expect(sent.find((s) => s.path === "/v1/waiting/seen")?.body).toEqual({ until: "2026-12-20T00:00:00Z" }),
  );
  // What needs a decision still counts. What was new is still marked, until the bell is closed.
  expect((await screen.findAllByRole("button", { name: "Waiting for you: 1" })).length).toBeGreaterThan(0);
  expect(table.textContent).toContain("New:");
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("region", { name: "Waiting for you" })).toBeNull();
});

test("an admin and an approver are told what they have to decide, and nobody else is asked for it", async () => {
  const answers = {
    "GET /v1/waiting": quiet,
    "GET /v1/library": { items: [{ id: "i", waiting: 1, mine: false }] },
    "GET /v1/deletions": {
      deletions: [
        { id: "d", state: "asked", mine: false },
        { id: "e", state: "asked", mine: true },
      ],
    },
  };
  show("/", answers, { ...asha, isAdmin: true, isLibraryApprover: true });
  expect((await screen.findAllByRole("button", { name: "Waiting for you: 2" })).length).toBeGreaterThan(0);
  cleanup();
  const { sent } = show("/", answers);
  await screen.findAllByRole("button", { name: "Waiting for you: nothing" });
  expect(sent.some((s) => s.path === "/v1/deletions" || s.path === "/v1/library")).toBe(false);
});

test("my threads: pinned first, a star for each, and a thread without a matter says so", async () => {
  const { sent } = show("/threads", {
    "GET /v1/waiting": quiet,
    "GET /v1/matters": { matters: [matter] },
    "GET /v1/threads": {
      threads: [
        { id: "t1", matterId: "m1", title: "Limitation", pinned: true, at: "2026-12-20T00:00:00Z" },
        { id: "t2", title: "Notice period", pinned: false, at: "2026-12-21T00:00:00Z" },
      ],
    },
    "PUT /v1/threads/t2/pin": 204,
    "DELETE /v1/threads/t1/pin": 204,
  });
  const main = await screen.findByRole("main");
  expect((await within(main).findByRole("link", { name: /Limitation/ })).getAttribute("href")).toBe(
    "/matters/m1/threads/t1",
  );
  const own = within(main).getByRole("link", { name: /Notice period/ });
  expect(own.getAttribute("href")).toBe("/threads/t2");
  expect(own.textContent).toContain("Only you can see it");
  await userEvent.click(within(main).getByRole("button", { name: "Pin “Notice period”" }));
  const star = within(main).getByRole("button", { name: "Pin “Limitation”" });
  expect(star.getAttribute("aria-pressed")).toBe("true");
  await userEvent.click(star);
  await waitFor(() =>
    expect(sent.filter((s) => s.path.endsWith("/pin")).map((s) => s.method)).toEqual(["PUT", "DELETE"]),
  );
});

test("a question of law sends its words, a length and nothing of a matter", async () => {
  const { sent, router } = show("/new?matter=none", {
    "GET /v1/waiting": quiet,
    "GET /v1/matters": { matters: [matter] },
    "POST /v1/questions": { questionId: "q", threadId: "t5" },
  });
  const box = await screen.findByRole("textbox", { name: "Ask about the law" });
  expect(screen.getByText(/reads no file of any matter/)).toBeTruthy();
  for (const gone of ["How to answer", "Look in"]) expect(screen.queryByLabelText(gone)).toBeNull();
  expect(screen.queryByText(/Sources:/)).toBeNull();
  await userEvent.type(box, "What is @ the notice period?{Enter}");
  await waitFor(() => expect(router.state.location.pathname).toBe("/threads/t5"));
  const { id, ...rest } = sent.find((s) => s.path === "/v1/questions")!.body!;
  expect(id).toBeTruthy();
  expect(rest).toEqual({ text: "What is @ the notice period?", confirmed: false, length: "medium" });
  expect(sent.some((s) => s.path.includes("/files"))).toBe(false);
});

test("a thread without a matter shows what it read, and is deleted only after a second click", async () => {
  const { sent, router } = show("/threads/t2", {
    "GET /v1/waiting": quiet,
    "GET /v1/threads/t2": { id: "t2", title: "Notice period", pinned: false, questions: [law] },
    "GET /v1/threads": { threads: [] },
    "DELETE /v1/threads/t2": 204,
  });
  expect(await screen.findByText(/Nobody else can see this thread/)).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Details" }));
  const panel = screen.getByRole("complementary", { name: "Thread details" });
  expect(within(panel).getByText("What is the notice period?")).toBeTruthy();
  expect(within(panel).getByText(/Read 1 passage/)).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Delete" }));
  expect(sent.some((s) => s.method === "DELETE")).toBe(false);
  await userEvent.click(screen.getByRole("button", { name: "Delete for good" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/threads"));
  expect(sent.some((s) => s.method === "DELETE" && s.path === "/v1/threads/t2")).toBe(true);
});

test("a thread of a matter never shows as one that nobody else can see", async () => {
  const { router } = show("/threads/t3", {
    "GET /v1/waiting": quiet,
    "GET /v1/threads/t3": { id: "t3", matterId: "m1", title: "Shared", pinned: false, questions: [law] },
  });
  await waitFor(() => expect(router.state.location.pathname).toBe("/matters/m1/threads/t3"));
  expect(screen.queryByText(/Nobody else can see/)).toBeNull();
});

test("the matter cannot change while a question is on its way", async () => {
  const answers: Record<string, unknown> = {
    "GET /v1/waiting": quiet,
    "GET /v1/matters": { matters: [matter] },
    "POST /v1/questions": new Promise(() => undefined),
  };
  show("/new?matter=none", answers);
  await userEvent.type(await screen.findByRole("textbox", { name: "Ask about the law" }), "Which court?{Enter}");
  await waitFor(() => expect(screen.getByLabelText<HTMLSelectElement>(/^Matter/).disabled).toBe(true));
});

test("a failed look for news keeps a half-written question in a thread without a matter", async () => {
  const answers: Record<string, unknown> = {
    "GET /v1/waiting": quiet,
    "GET /v1/threads/t2": { id: "t2", title: "Notice period", pinned: false, questions: [law] },
  };
  const { sent } = show("/threads/t2", answers);
  await userEvent.type(await screen.findByRole("textbox", { name: "Reply in this thread" }), "And when it is late");
  const reads = () => sent.filter((s) => s.path === "/v1/threads/t2").length;
  const before = reads();
  const alerts = () => screen.queryAllByRole("alert").length;
  const quietBefore = alerts();
  answers["GET /v1/threads/t2"] = 500;
  fireEvent(window, new Event("visibilitychange"));
  await waitFor(() => expect(reads()).toBeGreaterThan(before));
  await waitFor(() => expect(alerts()).toBeGreaterThan(quietBefore));
  expect(screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Reply in this thread" }).value).toBe(
    "And when it is late",
  );
});

test("the search keeps the keyboard, and gives it back where it was", async () => {
  show("/threads/t2", {
    "GET /v1/waiting": quiet,
    "GET /v1/threads/t2": { id: "t2", title: "Notice period", pinned: false, questions: [law] },
  });
  const box = await screen.findByRole("textbox", { name: "Reply in this thread" });
  await userEvent.click(box);
  fireEvent.keyDown(document, { key: "k", ctrlKey: true });
  const dialog = await screen.findByRole("dialog", { name: "Search" });
  await userEvent.click(within(dialog).getByText(/Type a name, a client/));
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(document.activeElement).toBe(box);
});

test("settings: a password only where one is kept, and signing out everywhere asks first", async () => {
  const answers = {
    "GET /v1/waiting": quiet,
    "GET /v1/preferences": { preferences: [], most: 10 },
    "GET /v1/auth/password": { page: true },
    "DELETE /v1/sessions": 500,
  };
  const { sent } = show("/settings", answers);
  const change = await screen.findByRole("button", { name: "Change password" });
  expect(change.closest("form")!.getAttribute("action")).toBe("/api/core/v1/auth/password");
  await userEvent.click(screen.getByRole("button", { name: "Sign out everywhere" }));
  expect(sent.some((s) => s.path === "/v1/sessions")).toBe(false);
  await userEvent.click(screen.getByRole("button", { name: "Yes, sign out everywhere" }));
  const section = screen.getByRole("region", { name: "Sign out everywhere" });
  expect(await within(section).findByText(/That didn't work/)).toBeTruthy(); // still signed in, and it says so
  cleanup();
  show("/settings", { ...answers, "GET /v1/auth/password": { page: false } });
  expect(await screen.findByText(/Your password isn't kept here/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Change password" })).toBeNull();
});

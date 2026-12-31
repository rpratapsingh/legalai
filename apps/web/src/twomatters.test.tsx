import type { Matter, Question } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { asText } from "./answer";
import { AskBox, type Asked, sameAs } from "./ask";
import { ThreadView } from "./thread";
import { CompareMatters, TwoMattersSwitch } from "./twomatters";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const matter = (id: string, name: string, client: string, over: Partial<Matter> = {}) =>
  ({ id, name, clientId: client, clientName: client, role: "owner", status: "active", ...over }) as Matter;
const loom = matter("m", "Loom sale", "Banyan");
const matters = [
  loom,
  matter("same", "Loom service", "Banyan"),
  matter("other", "Shop lease", "Orvane", { role: "viewer" }),
];
const question = (over: Partial<Question> = {}): Question => ({
  id: "q1",
  text: "Which notice is stricter?",
  askedAt: "2026-12-20T00:00:00Z",
  status: "answered",
  removed: 0,
  keywordOnly: false,
  secondMatterId: "other",
  paragraphs: [
    {
      number: 1,
      text: "The lease asks for more.",
      sources: ["m", "other"].map((id) => ({
        kind: "file" as const,
        passageId: `p-${id}`,
        matterId: id,
        title: "notice.pdf",
        citations: [],
        decided: "",
        paragraph: 0,
        page: 1,
      })),
    },
  ],
  lookIn: "both",
  fileIds: [],
  readThreads: [],
  length: "medium",
  sourcesRead: [],
  removedWhy: [],
  retried: false,
  askNext: ["What about the deposit?"],
  facts: 0,
  fromFacts: false,
  ...over,
});

function serve(twoMatters: boolean, over: Record<string, unknown> = {}) {
  const sent: { call: string; body: string }[] = [];
  const answers: Record<string, unknown> = {
    "GET /api/core/v1/me": { id: "a", isAdmin: true, twoMatters },
    "GET /api/core/v1/two-matters": { on: twoMatters },
    "GET /api/core/v1/matters": { matters },
    "GET /api/research/v1/matters/m/threads": {
      threads: [
        { id: "t1", title: "Notice of one matter" },
        { id: "t2", title: "Notice of both", secondMatterId: "other" },
      ],
    },
    "GET /api/core/v1/matters/m/files": { files: [] },
    "GET /api/agents/v1/matters/m/threads/t/tasks": { tasks: [] },
    ...over,
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const call = `${r.method} ${new URL(r.url).pathname}`;
      sent.push({ call, body: await r.text() });
      const a = answers[call];
      return a === undefined
        ? new Response(null, { status: r.method === "GET" ? 404 : 204 })
        : new Response(JSON.stringify(a), { headers: { "Content-Type": "application/json" } });
    }),
  );
  return sent;
}
function show(page: ReactNode) {
  vi.stubGlobal("scrollTo", vi.fn());
  const root = createRootRoute({ component: Outlet }),
    home = createRoute({ getParentRoute: () => root, path: "/", component: () => page }),
    any = createRoute({ getParentRoute: () => root, path: "$", component: () => null });
  const router = createRouter({ routeTree: root.addChildren([home, any]), history: createMemoryHistory() });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );
  return router;
}
const box = (asked: Asked[], over: object = {}) => (
  <AskBox
    label="Ask"
    busy={false}
    error={null}
    matter={loom}
    mayAdd
    onAsk={async (a) => void asked.push(a)}
    {...over}
  />
);

test("a matter can be added only when the firm allows it", async () => {
  const sent = serve(false);
  show(box([]));
  await waitFor(() => expect(sent.some((s) => s.call.endsWith("/v1/me"))).toBe(true));
  expect(screen.queryByLabelText("Add a matter")).toBeNull();
});

test("adding another client's matter warns, asks for a quick answer and is sent once", async () => {
  serve(true);
  const asked: Asked[] = [];
  show(box(asked, { threadId: "t" }));
  await userEvent.selectOptions(await screen.findByLabelText("How to answer"), "work");
  const add = await screen.findByLabelText("Add a matter");
  await within(add).findByRole("option", { name: "Orvane / Shop lease" });
  expect(within(add).queryByRole("option", { name: /Loom sale/ })).toBeNull();
  await userEvent.selectOptions(add, "other");
  const note = screen.getByRole("note");
  expect(note.textContent).toContain("belongs to another client, Orvane");
  expect(note.textContent).toContain("everything already in it");
  // The agent stays with one matter, and the law alone would read neither.
  expect(screen.queryByLabelText("How to answer")).toBeNull();
  expect(screen.queryByRole("option", { name: "Law only" })).toBeNull();

  await userEvent.type(screen.getByLabelText("Ask"), "Remember that the rent is Rs. 5,100{Enter}");
  expect((await screen.findByRole("alert")).textContent).toContain("can't be saved");
  expect(asked).toHaveLength(0);
  await userEvent.clear(screen.getByLabelText("Ask"));
  await userEvent.type(screen.getByLabelText("Ask"), "Which is stricter?{Enter}");
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]).toMatchObject({ text: "Which is stricter?", work: false, secondMatterId: "other" });
  expect(screen.queryByRole("note")).toBeNull();
});

test("a matter of the same client is added without the warning about clients, and can be taken out", async () => {
  serve(true);
  const asked: Asked[] = [];
  show(box(asked, { startWith: "same" }));
  await screen.findByText("Loom service");
  expect(screen.getByRole("note").textContent).toBe("Only people who can open both matters will see this thread.");
  await userEvent.click(screen.getByRole("button", { name: "Leave out the other matter" }));
  await userEvent.type(screen.getByLabelText("Ask"), "Notice?{Enter}");
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]).not.toHaveProperty("secondMatterId");
});

test("an @ offers a thread that read another matter only where that matter is read too", async () => {
  serve(true);
  show(box([]));
  await userEvent.type(await screen.findByLabelText("Ask"), "As in @notice");
  await screen.findByRole("option", { name: /Notice of one matter/ });
  expect(screen.queryByRole("option", { name: /Notice of both/ })).toBeNull();
  cleanup();
  show(box([], { second: "other" }));
  await userEvent.type(await screen.findByLabelText("Ask"), "As in @notice");
  await screen.findByRole("option", { name: /Notice of both/ });
});

const thread = (over = {}) => ({
  "GET /api/research/v1/threads/t": {
    id: "t",
    title: "Notices",
    matterId: "m",
    secondMatterId: "other",
    pinned: false,
    mayAddMatter: false,
    questions: [question()],
    ...over,
  },
});

test("a thread of two matters names both, and opens a source in the matter it is from", async () => {
  const sent = serve(true, thread());
  show(<ThreadView matter={loom} threadId="t" />);
  expect(await screen.findByText(/Only people who can open both see this/)).toBeTruthy();
  expect(screen.queryByLabelText("Add a matter")).toBeNull();
  expect(screen.queryByRole("button", { name: /Save facts/ })).toBeNull();
  await userEvent.click(await screen.findByRole("button", { name: /notice\.pdf, page 1.*Shop lease/ }));
  await waitFor(() =>
    expect(sent.some((s) => s.call === "GET /api/research/v1/matters/other/file-passages/p-other")).toBe(true),
  );
  const link = await screen.findByRole("link", { name: /Open the file/ });
  expect(link.getAttribute("href")).toContain("/matters/other/file");
});

test("switched off again, such a thread can be read and takes no question", async () => {
  serve(false, thread());
  show(<ThreadView matter={loom} threadId="t" />);
  expect(await screen.findByText(/your firm no longer allows that/)).toBeTruthy();
  expect(screen.getByText("The lease asks for more.")).toBeTruthy();
  expect(screen.queryByLabelText("Reply in this thread")).toBeNull();
  expect(screen.queryByText("What about the deposit?")).toBeNull();
});

test("an agent's work in a thread keeps a second matter out", async () => {
  serve(true, {
    ...thread({ secondMatterId: undefined, mayAddMatter: true, questions: [question({ secondMatterId: undefined })] }),
  });
  show(<ThreadView matter={loom} threadId="t" />);
  expect(await screen.findByLabelText("Add a matter")).toBeTruthy();
  cleanup();
  serve(true, {
    ...thread({ secondMatterId: undefined, mayAddMatter: true, questions: [] }),
    "GET /api/agents/v1/matters/m/threads/t/tasks": {
      tasks: [
        {
          id: "k",
          text: "Work on it",
          status: "answered",
          kind: "answer",
          createdAt: "2026-12-20T00:00:00Z",
          events: [],
          fileIds: [],
          readThreads: [],
          length: "medium",
        },
      ],
    },
  });
  show(<ThreadView matter={loom} threadId="t" />);
  expect(await screen.findByText("Work on it")).toBeTruthy();
  expect(screen.queryByLabelText("Add a matter")).toBeNull();
});

test("a thread that read the other matter is left out together with that matter", async () => {
  serve(true);
  const asked: Asked[] = [];
  show(box(asked, { startWith: "other" }));
  await userEvent.type(await screen.findByLabelText("Ask"), "As in @notice of both");
  await userEvent.click(await screen.findByRole("option", { name: /Notice of both/ }));
  await screen.findByRole("button", { name: "Leave out Notice of both" });
  await userEvent.click(screen.getByRole("button", { name: "Leave out the other matter" }));
  expect(screen.queryByRole("button", { name: "Leave out Notice of both" })).toBeNull();
  await userEvent.type(screen.getByLabelText("Ask"), " what now?{Enter}");
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]?.readThreads ?? []).toEqual([]);
});

test("the next question names a thread again only while this one may read it", () => {
  const readThreads = [
    { id: "one", title: "One", answers: 1 },
    { id: "both", title: "Both", answers: 1, secondMatterId: "other" },
  ];
  expect(sameAs(question({ readThreads })).readThreads).toEqual(["one"]);
  expect(sameAs(question({ readThreads }), "third").readThreads).toEqual(["one"]);
  expect(sameAs(question({ readThreads }), "other").readThreads).toEqual(["one", "both"]);
});

test("a question that waits for a yes can't be confirmed once the firm switched it off", async () => {
  const waits = thread({ questions: [question({ status: "needs_confirmation", paragraphs: [] })] });
  serve(true, waits);
  show(<ThreadView matter={loom} threadId="t" />);
  expect(await screen.findByRole("button", { name: /Yes, it's for my matter/ })).toBeTruthy();
  cleanup();
  serve(false, waits);
  show(<ThreadView matter={loom} threadId="t" />);
  expect(await screen.findByText(/your firm no longer allows that/)).toBeTruthy();
  expect(screen.getByText(/^Not answered/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /Yes, it's for my matter/ })).toBeNull();
});

test("the case facts of both matters are shown, each with its matter", async () => {
  const fact = (id: string, text: string) => ({ id, text, state: "saved", leftOut: false, sources: [] });
  serve(true, {
    ...thread(),
    "GET /api/agents/v1/matters/m/facts": { facts: [] },
    "GET /api/agents/v1/matters/other/facts": { facts: [fact("f", "The rent is due on the fifth.")] },
  });
  show(<ThreadView matter={loom} threadId="t" />);
  const used = (await screen.findByText(/Case facts used here/)).closest("details")!;
  await waitFor(() => expect(used.textContent).toContain("Case facts used here from Shop lease: 1"));
  expect(used.textContent).toContain("The rent is due on the fifth.");
});

test("the dashboard starts a thread with the chosen matter", async () => {
  serve(true);
  const router = show(<CompareMatters matter={loom} />);
  const pick = await screen.findByLabelText("Choose a matter");
  await within(pick).findByRole("option", { name: "Orvane / Shop lease" });
  expect((screen.getByRole("button", { name: "Compare" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.selectOptions(pick, "other");
  await userEvent.click(screen.getByRole("button", { name: "Compare" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/new"));
  expect(router.state.location.search).toEqual({ matter: "m", with: "other" });
});

test("the switch is the admin's, and says what it does", async () => {
  const sent = serve(false);
  show(<TwoMattersSwitch />);
  const on = await screen.findByRole("checkbox", { name: /Let a thread read a second matter/ });
  await userEvent.click(on);
  await waitFor(() =>
    expect(sent.find((s) => s.call === "PUT /api/core/v1/two-matters")?.body).toBe(JSON.stringify({ on: true })),
  );
});

test("a copied answer says which matter each file is from", () => {
  const text = asText(question(), matters);
  expect(text).toContain("notice.pdf, page 1, in the matter Loom sale; notice.pdf, page 1, in the matter Shop lease");
});

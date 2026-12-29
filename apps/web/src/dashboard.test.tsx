import type { Brief, Client, Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import type { ReactNode } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { Dashboard, fromToday } from "./dashboard";
import { clientFor, NewMatter, rows } from "./matterform";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const matter = (over: Partial<Matter> = {}): Matter => ({
  id: "p",
  clientId: "c",
  clientName: "C",
  name: "P",
  kind: "litigation",
  status: "active",
  role: "owner",
  opposingParty: "Sample Mills",
  court: "",
  caseNumber: "",
  clientGoal: "Recover the price",
  practiceAreas: ["Recovery"],
  matterNumber: "",
  description: "",
  ourSide: "plaintiff",
  ...over,
});
const brief = (over: Partial<Brief> = {}): Brief => ({
  state: "done",
  asked: false,
  finishedAt: "2026-12-29T05:00:00Z",
  paragraphs: [
    {
      text: "Example Pumps demands Rs. 4,86,000.",
      sources: [{ fileId: "f", title: "notice.pdf", passageId: "x", page: 2, quote: "demands Rs. 4,86,000" }],
    },
  ],
  removed: 1,
  hidden: 0,
  deadlines: [
    {
      id: "d",
      kind: "time_limit",
      day: "2027-01-12",
      sentence: "Reply within fifteen days.",
      fileId: "f",
      fileName: "notice.pdf",
      page: 1,
      passageId: "y",
      review: "open",
    },
  ],
  counts: { disagreements: 2, missing: 1, risks: 0, dates: 5, drafts: 0 },
  ...over,
});
const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
function serve(answers: Record<string, unknown>) {
  const sent: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const call = `${r.method} ${new URL(r.url).pathname}`;
      sent.push(`${call} ${await r.text()}`.trim());
      const a = answers[call];
      return a === undefined ? new Response(null, { status: r.method === "GET" ? 404 : 202 }) : json(a);
    }),
  );
  return sent;
}
function show(page: ReactNode) {
  vi.stubGlobal("scrollTo", vi.fn());
  const root = createRootRoute(),
    home = createRoute({ getParentRoute: () => root, path: "/", component: () => page }),
    any = createRoute({ getParentRoute: () => root, path: "$" });
  const router = createRouter({ routeTree: root.addChildren([home, any]), history: createMemoryHistory() });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );
}

test("days from today are said as a lawyer says them", () => {
  const now = new Date(2026, 11, 29);
  expect(fromToday("2026-12-29", now)).toBe("today");
  expect(fromToday("2026-12-30", now)).toBe("tomorrow");
  expect(fromToday("2027-01-12", now)).toBe("in 14 days");
});

test("the dashboard shows the summary with its sources, the deadlines and what waits", async () => {
  const sent = serve({
    "GET /api/agents/v1/matters/p/brief": brief(),
    "GET /api/core/v1/matters/p/files": { files: [] },
  });
  show(<Dashboard matter={matter()} />);
  expect(await screen.findByText(/Example Pumps demands/)).toBeTruthy();
  expect(screen.getByRole("button", { name: "The words in notice.pdf, page 2" })).toBeTruthy();
  expect(screen.getByText(/1 point was left out/)).toBeTruthy();
  expect(screen.getByText("Reply within fifteen days.")).toBeTruthy();
  expect(screen.getByText("Worked out by us")).toBeTruthy();
  expect(screen.getByText("Papers that disagree").previousSibling?.textContent).toBe("2");
  expect(screen.getByText("Recover the price")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Go over it now" }));
  await waitFor(() => expect(sent.some((s) => s.startsWith("POST /api/agents/v1/matters/p/brief"))).toBe(true));
});

test("a viewer cannot ask for it or change the details, and an empty matter says what will happen", async () => {
  serve({
    "GET /api/agents/v1/matters/p/brief": brief({
      state: "none",
      paragraphs: [],
      removed: 0,
      deadlines: [],
      finishedAt: undefined,
    }),
    "GET /api/core/v1/matters/p/files": { files: [] },
  });
  show(<Dashboard matter={matter({ role: "viewer" })} />);
  expect(await screen.findByText(/goes over the matter by itself/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Go over it now" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Change the details" })).toBeNull();
});

test("a typed client is matched, offered, or made new", () => {
  const clients: Client[] = [{ id: "1", name: "Example Pumps", matterCount: 1 }];
  expect(clientFor("example pumps", clients).exact?.id).toBe("1");
  expect(clientFor("Example", clients).maybe?.id).toBe("1");
  expect(clientFor("Orvane Steel", clients)).toEqual({ maybe: undefined });
});

test("a pasted list becomes matters, and a bad line is named", () => {
  const got = rows(
    "Example Pumps | Seals | Litigation | EP/7\nSample Mills\tLease\tadvisory\nNo name |  \nX | Y | Shipping",
  );
  expect(got[0]).toMatchObject({
    client: "Example Pumps",
    name: "Seals",
    kind: "litigation",
    number: "EP/7",
    problem: "",
  });
  expect(got[1]).toMatchObject({ client: "Sample Mills", kind: "advisory", problem: "" });
  expect(got[2]?.problem).toMatch(/Give a client/);
  expect(got[3]?.problem).toMatch(/not a type/);
});

test("a description fills the form, and a new client is made with the matter", async () => {
  const sent = serve({
    "GET /api/core/v1/clients": { clients: [{ id: "1", name: "Example Pumps", matterCount: 1 }] },
    "POST /api/agents/v1/matter-form": {
      name: "Recovery from Orvane",
      clientName: "Orvane Steel",
      kind: "litigation",
      opposingParty: "Sample Mills",
      court: "",
      caseNumber: "",
      clientGoal: "Recover the price",
      practiceAreas: ["Recovery"],
      ourSide: "plaintiff",
      description: "Orvane Steel wants its price from Sample Mills.",
    },
    "POST /api/core/v1/clients": { id: "9", name: "Orvane Steel", matterCount: 0 },
    "POST /api/core/v1/matters": { id: "m", possibleConflict: false },
  });
  show(<NewMatter onCancel={() => {}} />);
  await userEvent.click(await screen.findByRole("button", { name: "Start from a description" }));
  await userEvent.type(screen.getByLabelText("Describe the matter in your own words"), "Orvane Steel wants its price.");
  await userEvent.click(screen.getByRole("button", { name: "Fill in the form" }));
  expect(await screen.findByDisplayValue("Recovery from Orvane")).toBeTruthy();
  expect(screen.getByText(/A new client, “Orvane Steel”, is made/)).toBeTruthy();
  expect(screen.getByDisplayValue("Recover the price")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Create matter" }));
  await waitFor(() => expect(sent.some((s) => s.startsWith("POST /api/core/v1/matters"))).toBe(true));
  const made = sent.find((s) => s.startsWith("POST /api/core/v1/matters")) ?? "";
  expect(made).toContain('"clientId":"9"');
  expect(made).toContain('"practiceAreas":["Recovery"]');
  expect(sent.findIndex((s) => s.startsWith("POST /api/core/v1/clients"))).toBeLessThan(sent.indexOf(made));
});

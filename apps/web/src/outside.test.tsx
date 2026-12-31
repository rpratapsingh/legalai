import type { Matter, OutsideSearch, PlannedSearch, ProposedPlan } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { NewMatter } from "./matterform";
import { fits, NeverOutside, OutsideAdmin, OutsideResults } from "./outside";
import { PlanCard } from "./plan";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function serve(answers: Record<string, unknown>) {
  const sent: { call: string; body: string }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const call = `${r.method} ${new URL(r.url).pathname}`;
      sent.push({ call, body: await r.text() });
      const a = answers[call];
      if (typeof a === "number") return new Response(null, { status: a });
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
}

const search = (over: Partial<PlannedSearch> = {}): PlannedSearch => ({
  id: "s1",
  source: "indian_kanoon",
  sourceName: "Indian Kanoon",
  court: "delhi",
  courtName: "Delhi High Court",
  words: "limitation for a money claim",
  takenOut: ["name", "words from the files"],
  ...over,
});
const plan = (searches: PlannedSearch[]): ProposedPlan => ({
  id: "p1",
  steps: ["Look for the law."],
  assumptions: [],
  checks: [{ text: "There is room.", ok: true }],
  rules: [],
  canChange: true,
  searches,
});
const card = (searches: PlannedSearch[]) => show(<PlanCard taskId="t" plan={plan(searches)} canEdit open />);
const decision = (sent: { call: string; body: string }[]) =>
  JSON.parse(sent.find((s) => s.call.endsWith("/tasks/t/plan"))!.body);

test("a search leaves only when it is ticked, with the words as they stand", async () => {
  const sent = serve({});
  card([search(), search({ id: "s2", sourceName: "Example Board", court: "", courtName: "", takenOut: [] })]);
  expect(await screen.findByText("Our code took out a name, words from the files.")).toBeTruthy();
  const words = screen.getByLabelText("Words for Indian Kanoon, Delhi High Court");
  await userEvent.click(screen.getByLabelText("Send to Indian Kanoon, Delhi High Court"));
  await userEvent.type(words, " on a loan");
  await userEvent.click(screen.getByRole("button", { name: "Approve and send the search" }));
  await waitFor(() => expect(sent.length).toBe(1));
  expect(decision(sent)).toEqual({
    planId: "p1",
    how: "approve",
    searches: [{ id: "s1", words: "limitation for a money claim on a loan" }],
  });
});

test("without a tick nothing is sent, and too many words cannot be", async () => {
  const sent = serve({});
  card([search()]);
  const tick = await screen.findByLabelText("Send to Indian Kanoon, Delhi High Court");
  await userEvent.click(tick);
  await userEvent.type(screen.getByLabelText(/^Words for/), " a".repeat(12));
  expect(screen.getByRole("alert").textContent).toContain("between 1 and 16 words");
  expect((screen.getByRole("button", { name: /^Approve/ }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.click(tick);
  await userEvent.click(screen.getByRole("button", { name: "Approve and start" }));
  await waitFor(() => expect(sent.length).toBe(1));
  expect(decision(sent)).toEqual({ planId: "p1", how: "approve" });
  expect(fits("  ")).toBe(false);
});

test("leads are shown as leads, and a script is never a link", () => {
  const one = (over: Partial<OutsideSearch>): OutsideSearch => ({
    id: "s1",
    source: "Indian Kanoon",
    court: "",
    words: "limitation",
    state: "sent",
    reason: "",
    leads: [],
    ...over,
  });
  render(
    <OutsideResults
      all={[
        one({
          leads: [
            { title: "Alpha vs Beta", detail: "2019", link: "https://example.test/1" },
            { title: "A trick", detail: "", link: "javascript:alert(1)" },
          ],
        }),
        one({ id: "s2", state: "held", reason: "named" }),
        one({ id: "s3", state: "failed" }),
      ]}
    />,
  );
  const links = screen.getAllByRole("link");
  expect(links.map((l) => l.getAttribute("href"))).toEqual(["https://example.test/1"]);
  expect(links[0]!.getAttribute("rel")).toContain("noreferrer");
  expect(screen.getByText(/never a source of the answer/)).toBeTruthy();
  expect(screen.getByText(/nothing left the firm. It still held a name/)).toBeTruthy();
  expect(screen.getByText(/The words may have reached the source/)).toBeTruthy();
});

const m = { id: "m", name: "Loom", role: "viewer", status: "active" } as Matter;
const kept = "/api/core/v1/matters/m/kept-inside";

test("a matter's switch shows only where searches are allowed, and a member cannot turn it off", async () => {
  serve({ "GET /api/core/v1/me": { outsideSearches: false } });
  show(<NeverOutside matter={m} />);
  await waitFor(() => expect(fetch).toHaveBeenCalled());
  expect(screen.queryByRole("checkbox")).toBeNull();
  cleanup();

  const sent = serve({
    "GET /api/core/v1/me": { outsideSearches: true },
    [`GET ${kept}`]: { on: false, mayStop: false },
  });
  show(<NeverOutside matter={m} />);
  await userEvent.click(await screen.findByLabelText(/Never search outside for this matter/));
  await waitFor(() => expect(sent.some((s) => s.call === `PUT ${kept}`)).toBe(true));
  cleanup();

  serve({ "GET /api/core/v1/me": { outsideSearches: true }, [`GET ${kept}`]: { on: true, mayStop: false } });
  show(<NeverOutside matter={m} />);
  const box = (await screen.findByRole("checkbox")) as HTMLInputElement;
  expect(box.checked && box.disabled).toBe(true);
});

test("an admin allows one source and reads the log without a restricted matter's words", async () => {
  const entry = {
    number: 2,
    at: "2026-12-30T10:00:00Z",
    who: "asha@example.test",
    matter: "Loom",
    client: "Banyan",
    restricted: false,
    source: "Indian Kanoon",
    court: "Delhi High Court",
    words: "claim of [name]",
    state: "held",
    reason: "named",
    results: 0,
  };
  const sent = serve({
    "GET /api/core/v1/outside-searches": {
      on: true,
      sources: [
        { id: "indian_kanoon", name: "Indian Kanoon", kind: "judgments", allowed: true },
        { id: "example_board", name: "Example Board", kind: "site", allowed: false },
      ],
      keptInside: [{ matterId: "k", matter: "Quiet matter", client: "Orvane" }],
      more: false,
    },
    "GET /api/core/v1/outside-searches/log": {
      searches: [
        entry,
        { ...entry, number: 1, matter: "A restricted matter", client: "", restricted: true, words: "" },
      ],
      more: false,
    },
  });
  show(<OutsideAdmin />);
  expect(await screen.findByText("“claim of [name]”")).toBeTruthy();
  expect(screen.getByText("The words of a restricted matter are not shown")).toBeTruthy();
  await userEvent.click(screen.getByLabelText(/Example Board/));
  await waitFor(() => expect(sent.some((s) => s.call.startsWith("PUT"))).toBe(true));
  expect(JSON.parse(sent.find((s) => s.call.startsWith("PUT"))!.body)).toEqual({
    on: true,
    sources: ["indian_kanoon", "example_board"],
  });
  await userEvent.click(screen.getByRole("button", { name: "Allow searches for Quiet matter" }));
  await waitFor(() => expect(sent.some((s) => s.call === "DELETE /api/core/v1/matters/k/kept-inside")).toBe(true));
});

const court = { id: "example_court", name: "High Court of Example", caseTypes: ["CS(COMM)"] };

test("a court's record fills the form for the side we act for", async () => {
  const sent = serve({
    "GET /api/core/v1/me": { outsideSearches: true },
    "GET /api/core/v1/clients": { clients: [] },
    "GET /api/core/v1/courts": { courts: [court] },
    "POST /api/core/v1/court-record": {
      title: "Banyan vs Orvane",
      petitioners: ["Banyan Example"],
      respondents: ["Orvane Example", "Another"],
      court: court.name,
      caseNumber: "CS(COMM) 118/2025",
      filedOn: "12-01-2025",
      nextHearing: "18-02-2027",
    },
  });
  show(<NewMatter onCancel={() => {}} />);
  await userEvent.click(await screen.findByRole("button", { name: "Start from a court record" }));
  await userEvent.type(screen.getByLabelText("Number"), "118");
  await userEvent.type(screen.getByLabelText("Year"), "2025");
  await userEvent.click(screen.getByRole("button", { name: "Find the case" }));
  await userEvent.click(await screen.findByRole("button", { name: "Orvane Example" }));
  expect(JSON.parse(sent.find((s) => s.call.endsWith("/court-record"))!.body)).toEqual({
    court: "example_court",
    caseType: "CS(COMM)",
    number: "118",
    year: 2025,
  });
  expect(screen.getByDisplayValue("Banyan vs Orvane")).toBeTruthy();
  expect((screen.getByLabelText(/^Client/) as HTMLInputElement).value).toBe("Orvane Example");
  expect((screen.getByLabelText(/^Opposing party/) as HTMLInputElement).value).toBe("Banyan Example");
  expect(screen.getByDisplayValue("Filed on 12-01-2025. Next hearing on 18-02-2027.")).toBeTruthy();
  expect(sent.some((s) => s.call === "POST /api/core/v1/matters")).toBe(false);
});

test("a case the court does not show is said so, and the choice is hidden while it is off", async () => {
  serve({
    "GET /api/core/v1/me": { outsideSearches: true },
    "GET /api/core/v1/clients": { clients: [] },
    "GET /api/core/v1/courts": { courts: [court] },
    "POST /api/core/v1/court-record": 404,
  });
  show(<NewMatter onCancel={() => {}} />);
  await userEvent.click(await screen.findByRole("button", { name: "Start from a court record" }));
  await userEvent.type(screen.getByLabelText("Number"), "9");
  await userEvent.type(screen.getByLabelText("Year"), "2025");
  await userEvent.click(screen.getByRole("button", { name: "Find the case" }));
  expect((await screen.findByRole("alert")).textContent).toBe("The court shows no case with that number.");
  cleanup();
  serve({ "GET /api/core/v1/me": { outsideSearches: false }, "GET /api/core/v1/clients": { clients: [] } });
  show(<NewMatter onCancel={() => {}} />);
  await screen.findByRole("button", { name: "Start from a description" });
  expect(screen.queryByRole("button", { name: "Start from a court record" })).toBeNull();
});

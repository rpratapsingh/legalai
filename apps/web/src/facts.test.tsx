import type { DateList, Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { afterEach, expect, test, vi } from "vitest";
import { CaseFacts, points, span, takeAsked } from "./facts";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const matter = (role: Matter["role"] = "owner"): Matter => ({
  id: "p",
  clientId: "c",
  clientName: "C",
  name: "P",
  kind: "litigation",
  status: "active",
  role,
  opposingParty: "",
  court: "",
  caseNumber: "",
  clientGoal: "",
  practiceAreas: [],
  matterNumber: "",
  description: "",
  ourSide: "",
});
const found = (id: string, day: string, sentence: string, topic: DateList["dates"][number]["topic"], over = {}) => ({
  id,
  day,
  noYear: false,
  written: day,
  sentence,
  kind: "event" as const,
  review: "open" as const,
  fileName: "notice.pdf",
  passageId: `x${id}`,
  page: 1,
  topic,
  ...over,
});
const list: DateList = {
  dates: [
    found("a", "2025-01-20", "Paid Rs. 4,86,000 on 20 January 2025.", "payment"),
    found("b", "2024-04-01", "The supply agreement was signed on 1 April 2024.", "agreement"),
    found("c", "2024-02-02", "On 2 February, without a year.", "other", { noYear: true }),
    found("d", "2024-05-05", "A dismissed date.", "other", { review: "dismissed" }),
  ],
  timeLimits: [],
  added: [
    {
      id: "e",
      day: "2027-03-03",
      sentence: "Hearing fixed for arguments.",
      topic: "hearing",
      mine: true,
      addedAt: "2026-12-29T00:00:00Z",
    },
  ],
};

test("dates without a year or dismissed have no place on the line", () => {
  const p = points(list);
  expect(p.map((x) => x.id)).toEqual(["b", "a", "e"]);
  expect(p[2]?.from).toBe("lawyer");
  const [lo, hi] = span(p, Date.parse("2026-12-29"));
  expect(lo).toBeLessThan(Date.parse("2024-04-01"));
  expect(hi).toBeGreaterThan(Date.parse("2027-03-03"));
});

function show(role?: Matter["role"]) {
  const sent: string[] = [];
  vi.stubGlobal("scrollTo", vi.fn());
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const call = `${r.method} ${new URL(r.url).pathname}`;
      sent.push(`${call} ${await r.text()}`.trim());
      const body =
        call === "GET /api/agents/v1/matters/p/dates"
          ? list
          : call === "GET /api/agents/v1/matters/p/brief"
            ? {
                state: "none",
                paragraphs: [],
                removed: 0,
                hidden: 0,
                deadlines: [],
                counts: { disagreements: 0, missing: 0, risks: 0, dates: 0, drafts: 0 },
              }
            : call === "GET /api/agents/v1/matters/p/facts"
              ? { facts: [], most: 50 }
              : call === "POST /api/agents/v1/matters/p/facts"
                ? { saved: true, unchecked: false }
                : undefined;
      return body
        ? new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } })
        : new Response(null, { status: 204 });
    }),
  );
  const root = createRootRoute(),
    home = createRoute({ getParentRoute: () => root, path: "/", component: () => <CaseFacts matter={matter(role)} /> }),
    other = createRoute({ getParentRoute: () => root, path: "/new", component: () => <p>New thread</p> });
  const router = createRouter({ routeTree: root.addChildren([home, other]), history: createMemoryHistory() });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );
  return sent;
}

test("the timeline lists its dates, shows one kind, and marks the lawyer's own", async () => {
  const sent = show();
  expect(await screen.findByText(/Paid Rs. 4,86,000/)).toBeTruthy();
  expect(screen.getByText("Added by you")).toBeTruthy();
  expect(screen.getByText("Today")).toBeTruthy();
  expect(screen.queryByText("A dismissed date.")).toBeNull();
  await userEvent.selectOptions(screen.getByLabelText("Show"), "payment");
  expect(screen.queryByText(/supply agreement/)).toBeNull();
  expect(screen.getByText(/2 more dates are outside this view/)).toBeTruthy();
  const row = screen.getByText(/Paid Rs. 4,86,000/).closest("li") as HTMLElement;
  await userEvent.click(within(row).getByRole("button", { name: "Save as fact" }));
  await waitFor(() => expect(within(row).getByText("Saved to the case facts")).toBeTruthy());
  expect(sent.find((s) => s.startsWith("POST /api/agents/v1/matters/p/facts"))).toContain(
    '"text":"Paid Rs. 4,86,000 on 20 January 2025.","passageIds":["xa"]',
  );
  await userEvent.type(screen.getByLabelText("Add a date"), "2027-01-15");
  await userEvent.type(screen.getByLabelText("What happened or is due"), "Reply due to the court.");
  await userEvent.click(screen.getByRole("button", { name: "Add" }));
  await waitFor(() => expect(sent.some((s) => s.includes('"day":"2027-01-15"'))).toBe(true));
  await userEvent.click(within(row).getByRole("button", { name: "Ask about this" }));
  expect(await screen.findByText("New thread")).toBeTruthy();
  expect(takeAsked()).toContain("Paid Rs. 4,86,000");
  expect(takeAsked()).toBeUndefined();
});

test("a viewer sees the dates but cannot add, save or ask", async () => {
  show("viewer");
  expect(await screen.findByText(/Paid Rs. 4,86,000/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Save as fact" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Ask about this" })).toBeNull();
  expect(screen.queryByLabelText("Add a date")).toBeNull();
});

import type { Matter, Problem, UnsureReading } from "@legalai/api-client";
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
import { differing, figuresDiffering, withCorrections } from "./differ";
import { Review } from "./review";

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
const clash: Problem = {
  id: "d1",
  kind: "contradiction",
  serious: "high",
  title: "They disagree on the rent.",
  sources: [
    {
      passageId: "a",
      title: "lease.pdf",
      page: 1,
      quote: "The monthly rent is Rs. 25,000.",
    },
    {
      passageId: "b",
      title: "letter.pdf",
      page: 2,
      quote: "The monthly rent is Rs. 20,000.",
    },
  ],
  foundBy: "run",
  review: "open",
};
const unsure: UnsureReading = {
  id: "r1",
  fileId: "f",
  fileName: "scan.pdf",
  page: 3,
  readAs: "Seals 40 5,1 100",
  second: "Seals 40 5,100",
  decision: "open",
  corrected: "",
  used: true,
};

/** A small server that remembers what was decided. */
function serve(used = true, second = unsure.second) {
  const sent: { url: string; body: unknown }[] = [];
  let problem = clash,
    reading: UnsureReading = { ...unsure, second };
  vi.stubGlobal("fetch", async (r: Request) => {
    const url = new URL(r.url).pathname;
    if (r.method === "PUT") {
      const body = (await r.json()) as {
        settled?: string;
        source?: number;
        decision?: string;
        corrected?: string;
      };
      sent.push({ url, body });
      if (body.settled) {
        problem =
          body.settled === "open"
            ? clash
            : body.settled === "both"
              ? { ...clash, review: "dismissed", settled: "both" }
              : {
                  ...clash,
                  review: "accepted",
                  settled: "one",
                  rightSource: body.source,
                };
        return new Response(null, { status: 204 });
      }
      reading = {
        ...unsure,
        decision: body.decision as UnsureReading["decision"],
        corrected: body.corrected ?? "",
        used,
      };
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/problems"))
      return Response.json({
        problems: [problem, { ...clash, id: "k", kind: "risk" }],
      });
    return Response.json({
      open: reading.decision === "open" ? 1 : 0,
      readings: [reading],
    });
  });
  return sent;
}
function show(m = matter()) {
  const root = createRootRoute();
  const router = createRouter({
    routeTree: root.addChildren([
      createRoute({
        getParentRoute: () => root,
        path: "/",
        component: () => <Review matter={m} />,
      }),
      createRoute({
        getParentRoute: () => root,
        path: "/matters/$matterId/file",
      }),
    ]),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );
}

test("only the words that differ are marked", () => {
  const marked = (a: string, b: string) =>
    differing(a, b)
      .filter((p) => p.differs)
      .map((p) => p.text);
  expect(marked("The rent is Rs. 25,000.", "the rent is Rs. 20,000")).toEqual(["25,000."]);
  expect(marked("paid on 4 March 2024", "paid on 9 April 2024")).toEqual(["4 March"]);
  expect(marked("Same words", "same  words.")).toEqual([]);
  expect(marked("किराया ₹ 90 है", "किराया ₹ 96 है")).toEqual(["90"]);
  for (const a of ["  a  b ", "", "x"])
    expect(
      differing(a, "y")
        .map((p) => p.text)
        .join(""),
    ).toBe(a);
});

test("in a second reading only the figures that differ are marked", () => {
  const got = figuresDiffering(
    "Item 3: drive shafts, 26 pieces at Rs. 6,60,366 due 11.03.2025",
    "Item3:driveshafts,26pieces at Rs.6,60,36due 11.03.2025",
  );
  expect(got.filter((p) => p.differs).map((p) => p.text)).toEqual(["6,60,366"]);
  expect(got.map((p) => p.text).join("")).toContain("Item 3: drive shafts, 26 pieces at Rs. 6,60,366 due");
});

test("a corrected line replaces the one it corrects, when it has one place", () => {
  expect(withCorrections("a 40\nb 40x", [{ readAs: "b 40x", corrected: "b 46" }])).toEqual(["a 40\nb 46", 1]);
  expect(withCorrections("40 and 40", [{ readAs: "40", corrected: "46" }])).toEqual(["40 and 40", 0]);
});

test("a disagreement is settled and can be opened again", async () => {
  const sent = serve();
  show();
  const open = await screen.findByRole("region", {
    name: "Papers that disagree",
  });
  expect(await within(open).findByText("25,000.")).toBeTruthy();
  expect(within(open).getAllByRole("listitem")).toHaveLength(1); // a risk is not a disagreement
  await userEvent.click(within(open).getByRole("button", { name: "This one is right: letter.pdf" }));
  const settled = await screen.findByRole("region", { name: "Settled" });
  expect(within(settled).getByText("letter.pdf is right")).toBeTruthy();
  expect(within(open).getByText("Every one is settled.")).toBeTruthy();
  await userEvent.click(within(settled).getByRole("button", { name: "Undo" }));
  await userEvent.click(await within(open).findByRole("button", { name: "Both are right" }));
  await screen.findByRole("region", { name: "Settled" });
  expect(sent.map((s) => s.body)).toEqual([{ settled: "one", source: 1 }, { settled: "open" }, { settled: "both" }]);
});

test("an unsure line is corrected, and says when answers cannot use it", async () => {
  const sent = serve(false);
  show();
  const hard = await screen.findByRole("region", { name: "Hard to read" });
  const page = await within(hard).findByRole("link", {
    name: "scan.pdf, page 3",
  });
  expect(page.getAttribute("href")).toContain("page=3");
  await userEvent.click(within(hard).getByRole("button", { name: "Correct it" }));
  const box = within(hard).getByLabelText("The whole line, as the page has it");
  await userEvent.clear(box);
  await userEvent.type(box, "Seals 40 5,100");
  await userEvent.click(within(hard).getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(sent[0]?.body).toEqual({
      decision: "corrected",
      corrected: "Seals 40 5,100",
    }),
  );
  const settled = await screen.findByRole("region", { name: "Settled" });
  expect(within(settled).getByText("Corrected")).toBeTruthy();
  expect(await screen.findByText(/search and answers still use the first reading/)).toBeTruthy();
  expect(within(hard).getByText("No line waits for you.")).toBeTruthy();
});

test("a line read the same twice says why it is here", async () => {
  serve(true, unsure.readAs);
  show();
  expect(await screen.findByText(/a figure here has an unusual form/)).toBeTruthy();
  expect(screen.queryByText("Second time")).toBeNull();
});

test("a viewer sees everything and decides nothing", async () => {
  serve();
  show(matter("viewer"));
  expect(await screen.findByText("They disagree on the rent.")).toBeTruthy();
  await screen.findByRole("link", { name: "scan.pdf, page 3" });
  expect(screen.queryByRole("button", { name: /right|Correct it/ })).toBeNull();
});

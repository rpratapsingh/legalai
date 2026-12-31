import type { ReviewItem, ReviewState } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { LawReview } from "./lawreview";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const named = (title: string) => ({ title, citations: ["INSC:2012:1"], decided: "2012-04-27", benchSize: 5 });
const item = (id: string, over: Partial<ReviewItem> = {}): ReviewItem => ({
  id,
  kind: "overruled",
  state: "open",
  cited: named(`${id} versus B`),
  by: named("C versus D"),
  foundIn: named("C versus D"),
  timesCited: 1200,
  smallerBench: false,
  ...over,
});

/** A queue that behaves like the real one: what is decided leaves its list. */
function show(all: ReviewItem[]) {
  const sent: string[] = [];
  const count = (s: ReviewState) => all.filter((i) => i.state === s).length;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const url = new URL(r.url),
        id = url.pathname.split("/law-review/")[1],
        found = all.find((i) => i.id === id);
      const json = (body: unknown) =>
        new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
      if (r.method === "POST") {
        const b = await r.json();
        sent.push(`${id} ${b.decision}${b.note ? ` (${b.note})` : ""}`);
        found!.state = b.decision;
        return new Response(null, { status: 204 });
      }
      if (found)
        return json({
          item: found,
          sentence: "It is overruled.",
          passages: [{ paragraph: 7, page: 1, text: "We have read it. It is overruled. Costs follow.", found: true }],
          history: [],
        });
      const state = url.searchParams.get("state");
      return json({
        items: all.filter((i) => i.state === state),
        open: count("open"),
        confirmed: count("confirmed"),
        rejected: count("rejected"),
      });
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <LawReview
        me={{
          id: "u",
          email: "reviewer@example.test",
          isAdmin: false,
          isReviewer: true,
          isLibraryApprover: false,
          twoMatters: false,
          outsideSearches: false,
          firm: "Law review",
        }}
      />
    </QueryClientProvider>,
  );
  return sent;
}

test("a reviewer sees the claim, both judgments and the words it rests on", async () => {
  show([item("A")]);
  expect(await screen.findByText("Was this judgment overruled?")).toBeTruthy();
  expect(await screen.findByText("“It is overruled.”")).toBeTruthy();
  expect(screen.getByText("C v. D, 2012 INSC 1")).toBeTruthy();
  expect(screen.getByText("It is overruled.").tagName).toBe("MARK");
  expect(screen.getAllByText(/cited by 1,200/).length).toBe(2);
});

test("keys decide and move on, and one key takes it back", async () => {
  const sent = show([item("A"), item("E")]);
  await screen.findByText("A v. B, 2012 INSC 1");
  await userEvent.keyboard("c");
  expect(await screen.findByText("E v. B, 2012 INSC 1")).toBeTruthy();
  expect(screen.getByText(/Confirmed: A v. B/)).toBeTruthy();
  await userEvent.keyboard("u");
  await waitFor(() => expect(sent).toEqual(["A confirmed", "A open"]));
  expect(await screen.findByText("A v. B, 2012 INSC 1")).toBeTruthy(); // back at the one that was undone
  expect(screen.queryByRole("button", { name: "Undo" })).toBeNull();
});

test("typing a note is never taken for a command", async () => {
  const sent = show([item("A")]);
  await screen.findByText("A v. B, 2012 INSC 1");
  await userEvent.type(screen.getByLabelText("Note (optional)"), "cruel: it only refers");
  expect(sent).toEqual([]);
  await userEvent.click(screen.getByRole("button", { name: "Reject" }));
  await waitFor(() => expect(sent).toEqual(["A rejected (cruel: it only refers)"]));
  expect(await screen.findByText("Nothing is waiting for review.")).toBeTruthy();
});

test("a smaller bench is pointed out", async () => {
  show([item("A", { smallerBench: true, by: undefined })]);
  expect(await screen.findByText(/may not have had the power/)).toBeTruthy();
  expect(screen.getByText("Noted in, without saying by whom")).toBeTruthy();
});

test("rows on the criminal codes have a queue of their own", async () => {
  const sent: string[] = [];
  const row = {
    id: "r1",
    state: "open",
    kind: "merged",
    topic: "Cheating to obtain property",
    note: "",
    oldEdition: "",
    old: { code: "IPC", section: "420", page: 90, source: "https://old.example/ipc.pdf" },
    new: { code: "BNS", section: "318(4)", page: 80, source: "https://new.example/bns.pdf" },
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const json = (body: unknown) =>
        new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
      const path = new URL(r.url).pathname;
      if (r.method === "POST") {
        sent.push(`${path.split("/v1/")[1]} ${(await r.json()).decision}`);
        row.state = "confirmed";
        return new Response(null, { status: 204 });
      }
      if (path.endsWith("/law-review-codes"))
        return json({
          items: new URL(r.url).searchParams.get("state") === row.state ? [row] : [],
          open: 1,
          confirmed: 0,
          rejected: 0,
        });
      if (path.endsWith("/r1")) return json({ history: [] });
      return json({ items: [], open: 0, confirmed: 0, rejected: 0 });
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <LawReview
        me={{
          id: "u",
          email: "reviewer@example.test",
          isAdmin: false,
          isReviewer: true,
          isLibraryApprover: false,
          twoMatters: false,
          outsideSearches: false,
          firm: "Law review",
        }}
      />
    </QueryClientProvider>,
  );
  await userEvent.click(screen.getByRole("button", { name: "Criminal codes" }));
  expect(await screen.findByText("Was this section merged here?")).toBeTruthy();
  expect(screen.getByText("IPC 420 to BNS 318(4)")).toBeTruthy();
  expect(screen.getAllByRole("link", { name: "Official text" })[0]!.getAttribute("href")).toBe(
    "https://old.example/ipc.pdf#page=90",
  );
  await userEvent.keyboard("c");
  await waitFor(() => expect(sent).toEqual(["law-review-codes/r1 confirmed"]));
});

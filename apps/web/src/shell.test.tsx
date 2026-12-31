import type { Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { recent } from "./data";
import { Sidebar } from "./shell";

const matter = (n: number, clientName = "Example Client"): Matter => ({
  id: `0${n}`,
  clientId: "c",
  clientName,
  name: `Matter ${n}`,
  kind: "litigation",
  status: "active",
  role: "owner",
  opposingParty: "",
  court: "",
  caseNumber: "",
  clientGoal: "",
  practiceAreas: [],
  matterNumber: "",
  description: "",
  ourSide: "",
});
beforeEach(() => {
  document.documentElement.removeAttribute("data-theme");
  localStorage.clear();
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function show(path: string, answers: Record<string, unknown>) {
  vi.stubGlobal("scrollTo", vi.fn());
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async (r: Request) =>
        new Response(JSON.stringify(answers[new URL(r.url).pathname] ?? {}), {
          headers: { "Content-Type": "application/json" },
        }),
    ),
  );
  const root = createRootRoute({
    component: () => (
      <Sidebar
        onSearch={vi.fn()}
        me={{
          id: "u",
          email: "asha@example.test",
          isAdmin: false,
          isReviewer: false,
          isLibraryApprover: false,
          twoMatters: false,
          outsideSearches: false,
          firm: "Example Firm",
        }}
      />
    ),
  });
  const at = (p: string) => createRoute({ getParentRoute: () => root, path: p });
  const router = createRouter({
    routeTree: root.addChildren([
      at("/"),
      at("/new"),
      at("/matters/$matterId"),
      at("/matters/$matterId/threads/$threadId"),
    ]),
    history: createMemoryHistory({ initialEntries: [path] }),
  });
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );
}

test("recent matters are the newest, and the open one is never missing", () => {
  const all = [1, 2, 3, 4, 5, 6, 7, 8].map((n) => matter(n));
  expect(recent(all).map((p) => p.name)).toEqual([8, 7, 6, 5, 4, 3].map((n) => `Matter ${n}`));
  expect(recent(all, "01").map((p) => p.name)).toEqual([1, 8, 7, 6, 5, 4].map((n) => `Matter ${n}`));
  expect(recent(all, "08")).toHaveLength(6);
});

test("each matter carries its client, and one that waits says so in words", async () => {
  show("/", {
    "/api/core/v1/clients": { clients: [{ id: "c", name: "Example Client", matterCount: 2 }] },
    "/api/core/v1/matters": { matters: [matter(1), matter(2, "Other Client")] },
    "/api/agents/v1/waiting": {
      chronologyRuns: [],
      tasks: [{ id: "t", matterId: "02", threadId: "x", question: "By post?" }],
      news: [],
      seenUntil: "2026-12-01T00:00:00Z",
    },
  });
  const two = (await screen.findByText("Matter 2")).closest("a")!,
    one = screen.getByText("Matter 1").closest("a")!;
  expect(within(two).getByText("Other Client")).toBeTruthy();
  expect(await within(two).findByText("Waiting for you")).toBeTruthy();
  expect(within(one).queryByText("Waiting for you")).toBeNull();
});

test("the open thread is marked as the current page, under its matter", async () => {
  show("/matters/01/threads/t1", {
    "/api/core/v1/matters": { matters: [matter(1), matter(2)] },
    "/api/research/v1/matters/01/threads": {
      threads: [
        { id: "t1", title: "Notice period", createdAt: "2026-12-20T00:00:00Z" },
        { id: "t2", title: "Costs", createdAt: "2026-12-20T00:00:00Z" },
      ],
    },
  });
  expect((await screen.findByText("Notice period")).getAttribute("aria-current")).toBe("page");
  expect(screen.getByText("Costs").getAttribute("aria-current")).toBeNull();
});

test("dark colours are a choice that is remembered", async () => {
  show("/", {});
  await userEvent.click(await screen.findByLabelText(/Your account/));
  await userEvent.click(screen.getByText("Use dark colours"));
  expect(document.documentElement.dataset.theme).toBe("dark");
  expect(localStorage.getItem("theme")).toBe("dark");
  expect(screen.getByText("Use light colours")).toBeTruthy();
});

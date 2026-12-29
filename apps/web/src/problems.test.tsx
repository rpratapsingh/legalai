import type { Problem, ProblemList, Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { choose, Problems } from "./problems";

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
const place = (title: string, quote: string) => ({ passageId: title, title, page: 1, quote });
const problem = (over: Partial<Problem> = {}): Problem => ({
  id: "i",
  kind: "contradiction",
  serious: "high",
  title: "They disagree on the payment.",
  foundBy: "run",
  review: "open",
  sources: [place("receipt.pdf", "paid on 3 May"), place("reply.docx", "no payment came")],
  ...over,
});
const run = (over: Partial<NonNullable<ProblemList["run"]>> = {}): ProblemList["run"] => ({
  id: "r",
  status: "done",
  problem: "",
  leftOut: 0,
  createdAt: "2026-12-20T00:00:00Z",
  files: 2,
  filesDone: 2,
  notRead: [],
  ...over,
});
function show(list: ProblemList, role?: Matter["role"]) {
  const sent: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      if (r.method !== "GET") {
        sent.push(`${r.method} ${new URL(r.url).pathname.split("/v1")[1]} ${await r.text()}`.trim());
        return new Response(null, { status: r.method === "PUT" ? 204 : 202 });
      }
      return new Response(JSON.stringify(list), { headers: { "Content-Type": "application/json" } });
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <Problems matter={matter(role)} />
    </QueryClientProvider>,
  );
  return sent;
}

test("a contradiction shows both statements, each with its file", async () => {
  const sent = show({ problems: [problem()], run: run() });
  expect(await screen.findByText("They disagree on the payment.")).toBeTruthy();
  expect(screen.getByRole("button", { name: "receipt.pdf, page 1" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "reply.docx, page 1" })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Accept" }));
  await waitFor(() => expect(sent).toEqual(['PUT /problems/i/review {"review":"accepted"}']));
});

test("finding nothing is never called a clean result", async () => {
  show({ problems: [], run: run({ notRead: ["scan.pdf"], leftOut: 12 }) });
  expect(await screen.findByText("Nothing was found. That does not show that there are no problems.")).toBeTruthy();
  expect(screen.getByText("Could not be read: scan.pdf.")).toBeTruthy();
  expect(screen.getByText(/12 statements were not compared/)).toBeTruthy();
});

test("the progress is said, and only an editor can start or stop it", async () => {
  const sent = show({ problems: [], run: run({ status: "working", filesDone: 1 }) });
  expect(await screen.findByText("Reading files: 1 of 2 done")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Stop" }));
  await waitFor(() => expect(sent).toEqual(["POST /problem-runs/r/stop"]));
  cleanup();
  show({ problems: [problem({ review: "accepted" })], run: run() }, "viewer");
  await screen.findByText("Accepted");
  expect(screen.queryByRole("button", { name: /Look|Undo|Dismiss/ })).toBeNull();
});

test("a search looks in the quotes too", () => {
  const all = [
    problem(),
    problem({ id: "j", title: "A late fee.", review: "dismissed", sources: [place("lease.pdf", "two percent a day")] }),
  ];
  expect(choose(all, "two percent", false).map((i) => i.id)).toEqual(["j"]);
  expect(choose(all, "", true).map((i) => i.id)).toEqual(["i"]);
});

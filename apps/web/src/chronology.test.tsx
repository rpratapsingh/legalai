import type { Finding, FoundDate, Project, Run, TimeLimit } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { Dates, ending, Findings, pick, when } from "./chronology";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const project = (role: Project["role"]): Project => ({
  id: "p",
  clientId: "c",
  clientName: "C",
  name: "P",
  kind: "contract",
  status: "active",
  role,
  opposingParty: "",
  court: "",
  caseNumber: "",
});
const date = (over: Partial<FoundDate> = {}): FoundDate => ({
  id: "d",
  day: "2024-03-14",
  noYear: false,
  written: "14 March 2024",
  sentence: "Served on 14 March 2024.",
  kind: "event",
  review: "open",
  documentName: "notice.pdf",
  passageId: "x",
  page: 2,
  ...over,
});
const limit = (over: Partial<TimeLimit> = {}): TimeLimit => ({
  id: "l",
  written: "within fifteen days of receipt",
  sentence: "Pay within fifteen days of receipt.",
  startFrom: "unknown",
  startWritten: "",
  canCount: true,
  note: "",
  review: "open",
  documentName: "notice.pdf",
  passageId: "x",
  page: 2,
  ...over,
});
const counted = (over: Partial<TimeLimit> = {}) =>
  limit({
    id: "m",
    sentence: "Pay within 15 days from 1 March 2024.",
    start: "2024-03-01",
    startFrom: "file",
    startWritten: "1 March 2024",
    ends: "2024-03-16",
    note: "15 calendar days after 1 March 2024. That first day is not counted. Holidays and court rules are not considered.",
    ...over,
  });
const run = (over: Partial<Run> = {}): Run => ({
  id: "r",
  projectId: "p",
  title: "Chronology",
  status: "finished",
  problem: "",
  files: 2,
  pages: 300,
  filesDone: 2,
  modelCalls: 1,
  createdAt: "2026-12-20T00:00:00Z",
  ...over,
});

/** Answers each path and records every change sent. */
function serve(answers: Record<string, unknown>) {
  const sent: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const path = new URL(r.url).pathname.replace("/api/agents/v1", "");
      if (r.method !== "GET") {
        sent.push(`${r.method} ${path} ${await r.text()}`.trim());
        return new Response(null, { status: r.method === "PUT" ? 204 : 202 });
      }
      return new Response(JSON.stringify(answers[path] ?? {}), { headers: { "Content-Type": "application/json" } });
    }),
  );
  return sent;
}
const show = (what: React.ReactNode) =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {what}
    </QueryClientProvider>,
  );

test("a missing year is said, never guessed", () => {
  expect(when(date())).toBe("14 Mar 2024");
  const text = when(date({ day: "2000-02-02", noYear: true }));
  expect(text).toBe("2 February, year not stated");
  expect(text).not.toContain("2000");
});

test("a large task waits, and starts only when the lawyer agrees", async () => {
  const sent = serve({
    "/projects/p/runs": { runs: [run({ status: "waiting", filesDone: 0 })] },
    "/projects/p/dates": { dates: [], limits: [] },
    "/runs/r": { run: run({ status: "waiting", filesDone: 0 }), parts: [] },
  });
  show(<Dates project={project("editor")} />);
  expect(await screen.findByText("Read 2 documents, 300 pages?")).toBeTruthy();
  expect(sent).toEqual([]);
  await userEvent.click(screen.getByText("Start reading"));
  await waitFor(() => expect(sent).toEqual(["POST /runs/r/approve"]));
});

test("dates show the document's words, and reference dates are folded but counted", async () => {
  const sent = serve({
    "/projects/p/runs": { runs: [run()] },
    "/runs/r": {
      run: run(),
      parts: [
        {
          id: "a",
          documentName: "notice.pdf",
          pages: 2,
          status: "partial",
          note: "The dates were found but could not all be sorted.",
          dates: 2,
          limits: 1,
        },
      ],
    },
    "/projects/p/dates": {
      dates: [date(), date({ id: "e", kind: "reference", sentence: "Notification dated 1 July 2017." })],
      limits: [],
    },
  });
  show(<Dates project={project("owner")} />);
  expect(await screen.findByText("Served on 14 March 2024.")).toBeTruthy();
  expect(await screen.findByText("Check this")).toBeTruthy();
  expect(screen.queryByText("Notification dated 1 July 2017.")).toBeNull();
  await userEvent.click(screen.getByText(/Show 1 date that only/));
  expect(screen.getByText("Notification dated 1 July 2017.")).toBeTruthy();
  await userEvent.click(screen.getAllByText("Confirm")[0]!);
  await waitFor(() => expect(sent).toEqual(['PUT /dates/d/review {"review":"confirmed"}']));
});

test("viewers see dates and findings but cannot decide or start anything", async () => {
  serve({
    "/projects/p/runs": { runs: [] },
    "/projects/p/dates": { dates: [date()], limits: [limit(), counted()] },
    "/projects/p/findings": {
      findings: [
        { id: "f", kind: "possible_deadline", review: "open", date: date() },
        { id: "g", kind: "time_limit", review: "open", limit: limit() },
      ],
    },
  });
  show(
    <>
      <Dates project={project("viewer")} />
      <Findings project={project("viewer")} />
    </>,
  );
  expect(await screen.findByText("Possible deadline: 14 Mar 2024")).toBeTruthy();
  for (const name of ["Confirm", "Dismiss", "Build chronology", "Work out the end date", "Change the starting date"])
    expect(screen.queryByText(name)).toBeNull();
});

test("findings are searched, filtered and put in order of seriousness", () => {
  const finding = (
    id: string,
    kind: Finding["kind"],
    review: Finding["review"],
    day: string,
    sentence: string,
  ): Finding => ({ id, kind, review, date: date({ id, day, sentence }) });
  const all = [
    finding("a", "year_missing", "open", "2000-02-02", "The loom stopped."),
    finding("b", "possible_deadline", "confirmed", "2024-05-01", "Pay by 1 May."),
    finding("c", "possible_deadline", "open", "2024-03-01", "Reply by 1 March."),
  ];
  const ids = (...a: Parameters<typeof pick> extends [unknown, ...infer R] ? R : never) =>
    pick(all, ...a)
      .map((f) => f.id)
      .join("");
  expect(ids("", false, "serious")).toBe("cba");
  expect(ids("", false, "date")).toBe("acb");
  expect(ids("", true, "serious")).toBe("ca");
  expect(ids("LOOM", false, "serious")).toBe("a");
});

test("a worked-out date is marked, says how it was counted, and stands in order", async () => {
  const sent = serve({
    "/projects/p/runs": { runs: [] },
    "/projects/p/dates": {
      dates: [
        date({ day: "2024-03-01", sentence: "Dated 1 March 2024." }),
        date({ id: "e", day: "2024-04-01", sentence: "He left on 1 April 2024." }),
      ],
      limits: [counted()],
    },
  });
  show(<Dates project={project("owner")} />);
  expect(await screen.findByText("Ends 16 Mar 2024")).toBeTruthy();
  expect(screen.getAllByText("Worked out, not in the file")).toHaveLength(1); // the dates in the file have no such mark
  expect(
    screen.getByText(
      /first day is not counted\. Holidays and court rules are not considered\. The starting date is written in the file as “1 March 2024”/,
    ),
  ).toBeTruthy();
  const rows = screen.getAllByRole("listitem").map((r) => r.textContent);
  expect(rows.map((r) => /Dated|Ends|left/.exec(r ?? "")?.[0])).toEqual(["Dated", "Ends", "left"]);
  await userEvent.click(screen.getAllByText("Confirm")[1]!);
  await waitFor(() => expect(sent).toEqual(['PUT /limits/m/review {"review":"confirmed","ends":"2024-03-16"}']));
});

test("without a certain start the lawyer types it, and cannot confirm before", async () => {
  const sent = serve({
    "/projects/p/runs": { runs: [] },
    "/projects/p/dates": { dates: [], limits: [limit()] },
    "/projects/p/findings": { findings: [{ id: "g", kind: "time_limit", review: "open", limit: limit() }] },
  });
  for (const tab of [
    <Dates key="dates" project={project("editor")} />,
    <Findings key="findings" project={project("editor")} />,
  ]) {
    show(tab);
    expect(await screen.findByText("Pay within fifteen days of receipt.")).toBeTruthy();
    expect(screen.getByText("Starting date needed")).toBeTruthy();
    expect(screen.queryByText("Confirm")).toBeNull();
    expect(screen.getByText("Dismiss")).toBeTruthy();
    await userEvent.type(screen.getByLabelText("Starting date"), "2024-03-14");
    await userEvent.click(screen.getByText("Work out the end date"));
    await waitFor(() => expect(sent.splice(0)).toEqual(['PUT /limits/l/start {"day":"2024-03-14"}']));
    cleanup();
  }
});

test("a limit we must not count says why and takes no starting date", async () => {
  const hours = limit({ canCount: false, note: "This limit is in hours. Work it out from the exact time." });
  serve({ "/projects/p/runs": { runs: [] }, "/projects/p/dates": { dates: [], limits: [hours] } });
  show(<Dates project={project("owner")} />);
  expect(await screen.findByText(hours.note)).toBeTruthy();
  expect(screen.queryByLabelText("Starting date")).toBeNull();
  expect(ending(hours)).toBe("Work out yourself");
});

test("time limits are found by their words, and those without an end date come last", () => {
  const all: Finding[] = [
    { id: "a", kind: "time_limit", review: "open", limit: limit() },
    { id: "b", kind: "time_limit", review: "open", limit: counted() },
    { id: "c", kind: "possible_deadline", review: "open", date: date() },
  ];
  expect(
    pick(all, "", false, "serious")
      .map((f) => f.id)
      .join(""),
  ).toBe("cba");
  expect(
    pick(all, "fifteen", false, "date")
      .map((f) => f.id)
      .join(""),
  ).toBe("a");
});

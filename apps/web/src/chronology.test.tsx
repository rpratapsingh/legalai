import type { Finding, FoundDate, Project, Run } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { Dates, Findings, pick, when } from "./chronology";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
const project = (role: Project["role"]): Project => ({ id: "p", clientId: "c", clientName: "C", name: "P", kind: "contract", status: "active", role, opposingParty: "", court: "", caseNumber: "" });
const date = (over: Partial<FoundDate> = {}): FoundDate => ({ id: "d", day: "2024-03-14", noYear: false, written: "14 March 2024", sentence: "Served on 14 March 2024.", kind: "event", review: "open", documentName: "notice.pdf", passageId: "x", page: 2, ...over });
const run = (over: Partial<Run> = {}): Run => ({ id: "r", projectId: "p", title: "Chronology", status: "finished", problem: "", files: 2, pages: 300, filesDone: 2, modelCalls: 1, createdAt: "2026-12-20T00:00:00Z", ...over });

/** Answers each path and records every change sent. */
function serve(answers: Record<string, unknown>) {
  const sent: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (r: Request) => {
    const path = new URL(r.url).pathname.replace("/api/agents/v1", "");
    if (r.method !== "GET") { sent.push(`${r.method} ${path} ${await r.text()}`.trim()); return new Response(null, { status: r.method === "PUT" ? 204 : 202 }); }
    return new Response(JSON.stringify(answers[path] ?? {}), { headers: { "Content-Type": "application/json" } });
  }));
  return sent;
}
const show = (what: React.ReactNode) => render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{what}</QueryClientProvider>);

test("a missing year is said, never guessed", () => {
  expect(when(date())).toBe("14 Mar 2024");
  const text = when(date({ day: "2000-02-02", noYear: true }));
  expect(text).toBe("2 February, year not stated");
  expect(text).not.toContain("2000");
});

test("a large task waits, and starts only when the lawyer agrees", async () => {
  const sent = serve({ "/projects/p/runs": { runs: [run({ status: "waiting", filesDone: 0 })] }, "/projects/p/dates": { dates: [] }, "/runs/r": { run: run({ status: "waiting", filesDone: 0 }), parts: [] } });
  show(<Dates project={project("editor")} />);
  expect(await screen.findByText("Read 2 documents, 300 pages?")).toBeTruthy();
  expect(sent).toEqual([]);
  await userEvent.click(screen.getByText("Start reading"));
  await waitFor(() => expect(sent).toEqual(["POST /runs/r/approve"]));
});

test("dates show the document's words, and reference dates are folded but counted", async () => {
  const sent = serve({ "/projects/p/runs": { runs: [run()] }, "/runs/r": { run: run(), parts: [{ id: "a", documentName: "notice.pdf", pages: 2, status: "partial", note: "The dates were found but could not all be sorted.", dates: 2 }] },
    "/projects/p/dates": { dates: [date(), date({ id: "e", kind: "reference", sentence: "Notification dated 1 July 2017." })] } });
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
  serve({ "/projects/p/runs": { runs: [] }, "/projects/p/dates": { dates: [date()] }, "/projects/p/findings": { findings: [{ id: "f", kind: "possible_deadline", review: "open", date: date() }] } });
  show(<><Dates project={project("viewer")} /><Findings project={project("viewer")} /></>);
  expect(await screen.findByText("Possible deadline: 14 Mar 2024")).toBeTruthy();
  for (const name of ["Confirm", "Dismiss", "Build chronology"]) expect(screen.queryByText(name)).toBeNull();
});

test("findings are searched, filtered and put in order of seriousness", () => {
  const finding = (id: string, kind: Finding["kind"], review: Finding["review"], day: string, sentence: string): Finding => ({ id, kind, review, date: date({ id, day, sentence }) });
  const all = [finding("a", "year_missing", "open", "2000-02-02", "The loom stopped."), finding("b", "possible_deadline", "confirmed", "2024-05-01", "Pay by 1 May."), finding("c", "possible_deadline", "open", "2024-03-01", "Reply by 1 March.")];
  const ids = (...a: Parameters<typeof pick> extends [unknown, ...infer R] ? R : never) => pick(all, ...a).map((f) => f.id).join("");
  expect(ids("", false, "serious")).toBe("cba");
  expect(ids("", false, "date")).toBe("acb");
  expect(ids("", true, "serious")).toBe("ca");
  expect(ids("LOOM", false, "serious")).toBe("a");
});

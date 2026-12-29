import type { Matter, ReviewTable, TableCell } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { inWords, ProposedTableCard, readings, Tables, TableView } from "./tables";

const went = vi.fn();
vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: React.ReactNode }) => <a href="/">{children}</a>,
  useNavigate: () => went,
}));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  went.mockReset();
});
const matter = (role: Matter["role"] = "owner"): Matter => ({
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
  clientGoal: "",
  practiceAreas: [],
  matterNumber: "",
  description: "",
  ourSide: "",
});
const cell = (id: string, over: Partial<TableCell> = {}): TableCell => ({
  id,
  columnId: id[0]!,
  fileId: id[1]!,
  status: "found",
  answer: "INR 250000",
  value: "",
  confirmed: false,
  ...over,
});
const table = (over: Partial<ReviewTable> = {}): ReviewTable => ({
  id: "t",
  matterId: "p",
  title: "Leases",
  createdAt: "2026-12-20T00:00:00Z",
  working: false,
  columns: [
    { id: "r", title: "Rent", question: "What is the rent?", kind: "amount", choices: [] },
    { id: "d", title: "Made on", question: "When?", kind: "date", choices: [] },
  ],
  rows: [
    { fileId: "1", name: "lease.pdf", pages: 4 },
    { fileId: "2", name: "scan.pdf", pages: 2 },
  ],
  cells: [
    cell("r1"),
    cell("d1", { answer: "2020-03-03" }),
    cell("r2", { status: "failed", answer: "" }),
    cell("d2", { status: "not_found", answer: "" }),
  ],
  ...over,
});

function serve(answers: Record<string, unknown>) {
  const sent: { to: string; body: Record<string, unknown> }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const path = new URL(r.url).pathname.replace(/^\/api\/\w+\/v1/, "");
      if (r.method !== "GET") {
        const text = await r.text();
        sent.push({ to: `${r.method} ${path}`, body: text ? JSON.parse(text) : {} });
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

test("dates and sums read the way a lawyer writes them", () => {
  expect(inWords("amount", "INR 250000")).toBe("₹2,50,000");
  expect(inWords("amount", "INR 20000\nUSD 1200.5")).toBe("₹20,000\nUS$1,200.5");
  expect(inWords("date", "2020-03-03")).toBe("3 Mar 2020");
  expect(inWords("text", "2020-03-03")).toBe("2020-03-03");
});

test("the size of the work is said before it starts", () => {
  const limits = { byKind: {}, files: 200, columns: 20, cells: 2000 };
  expect(readings(50, 10, limits)).toEqual({ tooMany: false, text: "50 files, 10 questions: 500 readings." });
  expect(readings(150, 20, limits).tooMany).toBe(true);
});

test("a table shows what was found, what was not, and what failed", async () => {
  serve({ "/tables/t": table() });
  show(<TableView matter={matter()} tableId="t" />);
  expect(await screen.findByRole("button", { name: "Rent, lease.pdf: ₹2,50,000" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "Made on, scan.pdf: Not found in this file" })).toBeTruthy();
  await userEvent.click(screen.getByLabelText("Only files with something to check"));
  expect(screen.queryByText("lease.pdf")).toBeNull();
  expect(screen.getByText("scan.pdf")).toBeTruthy();
});

test("a cell opens with its words, and a correction keeps what was found", async () => {
  const sent = serve({
    "/tables/t": table(),
    "/cells/r1": {
      cell: cell("r1"),
      note: "",
      removed: 1,
      edits: [],
      points: [{ answer: "INR 250000", quote: "shall pay Rs. 2,50,000/-", passageId: "x", page: 3 }],
    },
  });
  show(<TableView matter={matter()} tableId="t" />);
  await userEvent.click(await screen.findByRole("button", { name: /^Rent, lease.pdf/ }));
  const panel = within(await screen.findByRole("complementary", { name: "Cell" }));
  expect(await panel.findByText("“shall pay Rs. 2,50,000/-”")).toBeTruthy();
  expect(panel.getByRole("button", { name: "lease.pdf, page 3" })).toBeTruthy();
  expect(panel.getByText(/1 answer left out/)).toBeTruthy();
  await userEvent.click(panel.getByRole("button", { name: "Correct" }));
  await userEvent.clear(panel.getByLabelText("The right answer"));
  await userEvent.type(panel.getByLabelText("The right answer"), "₹2,60,000");
  await userEvent.click(panel.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(sent).toEqual([{ to: "PUT /cells/r1", body: { action: "corrected", text: "₹2,60,000" } }]),
  );
});

test("cells that failed can be read again, by someone who may edit", async () => {
  const sent = serve({ "/tables/t": table() });
  show(<TableView matter={matter()} tableId="t" />);
  await userEvent.click(await screen.findByRole("button", { name: "Read 1 again" }));
  await waitFor(() => expect(sent.map((s) => s.to)).toEqual(["POST /tables/t/fills"]));
  expect(Object.keys(sent[0]!.body)).toEqual(["id"]);
  cleanup();
  show(<TableView matter={matter("viewer")} tableId="t" />);
  await screen.findByText("Leases");
  expect(screen.queryByRole("button", { name: /again|Add|Stop/ })).toBeNull();
});

test("a new table starts with suggested questions and chosen files", async () => {
  const sent = serve({
    "/matters/p/tables": { tables: [] },
    "/matters/p/files": {
      files: [
        { id: "1", name: "lease.pdf", status: "ready", pages: 4 },
        { id: "2", name: "new.pdf", status: "reading", pages: 0 },
      ],
    },
    "/table-suggestions": {
      files: 200,
      columns: 20,
      cells: 2000,
      byKind: { contract: [{ title: "Term", question: "How long?", kind: "text" }] },
    },
  });
  show(<Tables matter={matter()} />);
  await userEvent.click(await screen.findByRole("button", { name: "New table" }));
  expect((screen.getByRole("button", { name: "Start reading" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.type(screen.getByLabelText("Name"), "Leases");
  await userEvent.click(await screen.findByRole("button", { name: "Term" }));
  await userEvent.click(await screen.findByLabelText("All 1 file"));
  expect(screen.getByText("1 file not ready, so not listed.")).toBeTruthy();
  expect(screen.getByText("1 file, 1 question: 1 reading.")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Start reading" }));
  await waitFor(() => expect(went).toHaveBeenCalled());
  expect(sent[0]!.body).toMatchObject({
    title: "Leases",
    fileIds: ["1"],
    columns: [{ title: "Term", question: "How long?", kind: "text" }],
  });
});

test("a table the agent proposes is made by a click, and then opens", async () => {
  const sent: unknown[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      if (r.method === "POST") {
        sent.push(await r.json());
        return new Response(null, { status: 202 });
      }
      return new Response(JSON.stringify({ error: "not found" }), {
        status: 404,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
  const proposed = {
    id: "s1",
    title: "Notices",
    columns: [{ title: "Date", question: "What is its date?", kind: "date" as const }],
    files: [
      { id: "1", name: "a.pdf" },
      { id: "2", name: "b.pdf" },
    ],
  };
  show(<ProposedTableCard matterId="p" table={proposed} canEdit />);
  await userEvent.click(await screen.findByRole("button", { name: "Make this table" }));
  expect(await screen.findByText("Open the table")).toBeTruthy();
  expect(sent).toEqual([{ id: "s1", title: "Notices", columns: proposed.columns, fileIds: ["1", "2"] }]);
  cleanup();
  show(<ProposedTableCard matterId="p" table={proposed} canEdit={false} />);
  await screen.findByText("Proposed table");
  expect(screen.queryByRole("button")).toBeNull();
});

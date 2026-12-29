import type { ContractReview, ContractRule, Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { Contracts, ContractView } from "./contracts";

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
const rule = (id: string, over: Partial<ContractRule> = {}): ContractRule => ({
  id,
  topic: `Topic ${id}`,
  want: "We want it.",
  fallback: "",
  never: "",
  clause: "",
  required: false,
  status: "fits",
  withinFallback: false,
  reason: "",
  note: "",
  leftOut: 0,
  settled: false,
  needsYou: false,
  places: [],
  decisions: [],
  ...over,
});
const review = (over: Partial<ContractReview> = {}): ContractReview => ({
  id: "r",
  matterId: "p",
  fileId: "d",
  fileName: "supply.docx",
  pages: 4,
  unread: "",
  playbook: "Buyer",
  createdAt: "2026-12-20T00:00:00Z",
  working: false,
  open: 2,
  rules: [
    rule("cap", {
      status: "differs",
      needsYou: true,
      reason: "It caps liability.",
      places: [
        { quote: "limited to Rs. 5,000", passageId: "x", page: 3, decides: true },
        { quote: "see clause nine", passageId: "y", page: 4, decides: false },
      ],
      edit: { old: "Rs. 5,000", new: "Rs. 9,000", fromPlaybook: false, decision: "open", passageId: "x", page: 3 },
    }),
    rule("law", {
      status: "missing",
      required: true,
      needsYou: true,
      edit: { old: "", new: "One arbitrator.", fromPlaybook: true, decision: "open" },
    }),
    rule("end", { withinFallback: true }),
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
        return new Response(null, { status: 204 });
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

test("a review needs a file and an approved playbook", async () => {
  const line = (id: string, over = {}) => ({
    id,
    kind: "playbook",
    title: `B ${id}`,
    about: "",
    live: true,
    retired: false,
    owner: "A",
    waiting: 0,
    mine: false,
    ...over,
  });
  const sent = serve({
    "/matters/p/contract-reviews": { reviews: [] },
    "/library": { items: [line("good"), line("old", { retired: true }), line("text", { kind: "template" })] },
    "/matters/p/files": {
      files: [
        { id: "f", name: "supply.docx", status: "ready", pages: 4 },
        { id: "g", name: "late.pdf", status: "reading" },
      ],
    },
  });
  show(<Contracts matter={matter()} />);
  await userEvent.click(await screen.findByRole("button", { name: "Review a contract" }));
  await userEvent.click(await screen.findByLabelText("supply.docx"));
  const start = screen.getByRole("button", { name: "Start the review" }) as HTMLButtonElement;
  expect(start.disabled).toBe(true);
  for (const t of ["B old", "B text", "late.pdf"]) expect(screen.queryByText(t)).toBeNull();
  await userEvent.click(await screen.findByLabelText(/B good/));
  await userEvent.click(start);
  await waitFor(() => expect(went).toHaveBeenCalled());
  expect(sent[0]).toMatchObject({ to: "POST /matters/p/contract-reviews", body: { fileId: "f", playbookId: "good" } });
});

test("each rule shows its result, its place and one edit to decide", async () => {
  const sent = serve({ "/contract-reviews/r": review() });
  show(<ContractView matter={matter()} reviewId="r" />);
  const cap = within(await screen.findByRole("region", { name: "Topic cap" }));
  expect(cap.getByText("Differs")).toBeTruthy();
  expect(cap.getByRole("button", { name: /limited to Rs. 5,000/ })).toBeTruthy();
  expect(cap.getByText("One more place on this")).toBeTruthy();
  expect(cap.getByText(/Written by the AI/)).toBeTruthy();
  const law = within(screen.getByRole("region", { name: "Topic law" }));
  expect(law.getByText("Must be in the contract")).toBeTruthy();
  expect(law.getByText(/The firm's own wording/)).toBeTruthy();
  expect(screen.getByText("Fits what we can accept")).toBeTruthy();
  await userEvent.click(law.getByRole("button", { name: "Accept" }));
  await waitFor(() =>
    expect(sent).toContainEqual({ to: "PUT /contract-rules/law/edit", body: { action: "accepted" } }),
  );
  await userEvent.click(cap.getByRole("button", { name: "Change" }));
  const box = cap.getByLabelText("The new words");
  await userEvent.clear(box);
  await userEvent.type(box, "Rs. 12,000");
  await userEvent.click(cap.getByRole("button", { name: "Accept with these words" }));
  await waitFor(() =>
    expect(sent).toContainEqual({
      to: "PUT /contract-rules/cap/edit",
      body: { action: "changed", text: "Rs. 12,000" },
    }),
  );
  await userEvent.click(screen.getByLabelText("Only what needs you"));
  expect(screen.queryByRole("region", { name: "Topic end" })).toBeNull();
});

test("unread pages and rules that were not checked are said", async () => {
  const sent = serve({
    "/contract-reviews/r": review({
      unread: "2, 3",
      rules: [rule("x", { status: "failed", needsYou: true, note: "This rule could not be checked. Try again." })],
    }),
  });
  show(<ContractView matter={matter()} reviewId="r" />);
  expect(await screen.findByText(/These pages could not be read: 2, 3/)).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Check 1 again" }));
  await waitFor(() => expect(sent[0]!.to).toBe("POST /contract-reviews/r/again"));
});

test("a viewer decides nothing", async () => {
  serve({ "/contract-reviews/r": review() });
  show(<ContractView matter={matter("viewer")} reviewId="r" />);
  expect(await screen.findByText("Differs")).toBeTruthy();
  for (const name of ["Accept", "Change", "Reject", "I have dealt with this"])
    expect(screen.queryByRole("button", { name })).toBeNull();
});

test("accepted edits go into a copy, and what is not in it is said", async () => {
  const c = review({
    rules: [
      rule("cap", { status: "differs", edit: { old: "a", new: "b", fromPlaybook: false, decision: "accepted" } }),
    ],
  });
  const asked: unknown[] = [];
  let scanned = false;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const path = new URL(r.url).pathname,
        json = (x: unknown) => new Response(JSON.stringify(x), { headers: { "Content-Type": "application/json" } });
      if (path.endsWith("/copy")) {
        asked.push(await r.json());
        return json({
          outcome: "made",
          name: "supply (edits).docx",
          made: 1,
          addedAfter: "5. Notices",
          notMade: [{ topic: "Notice", reason: "repeated" }],
        });
      }
      if (path.endsWith("/files")) {
        const now = scanned;
        scanned = true;
        return json({
          files: [
            {
              id: (asked[0] as { id: string }).id,
              name: "supply (edits).docx",
              status: now ? "ready" : "checking",
              problem: "",
            },
          ],
        });
      }
      return json(c);
    }),
  );
  show(<ContractView matter={matter()} reviewId="r" />);
  await userEvent.click(await screen.findByLabelText("Add the reasons as comments"));
  expect(screen.getByText(/the other side too/)).toBeTruthy();
  await userEvent.click(screen.getByLabelText("Add the reasons as comments")); // off unless asked for
  await userEvent.click(screen.getByRole("button", { name: "Make a copy with tracked changes" }));
  expect(await screen.findByText("The copy is being scanned…")).toBeTruthy();
  expect(screen.queryByRole("button", { name: /^Download/ })).toBeNull();
  expect(screen.getByText(/New clauses were put after “5. Notices”/)).toBeTruthy();
  expect(screen.getByText(/Notice: the words stand in more than one place/)).toBeTruthy();
  expect(await screen.findByRole("button", { name: "Download supply (edits).docx" }, { timeout: 4000 })).toBeTruthy();
  expect(asked[0]).toMatchObject({ comments: false });
});

test("no copy is offered to a viewer or for a PDF", async () => {
  const c = (fileName: string) =>
    review({
      fileName,
      rules: [rule("cap", { edit: { old: "a", new: "b", fromPlaybook: false, decision: "accepted" } })],
    });
  serve({ "/contract-reviews/r": c("supply.docx") });
  show(<ContractView matter={matter("viewer")} reviewId="r" />);
  await screen.findByText("supply.docx");
  expect(screen.queryByRole("button", { name: /tracked changes/ })).toBeNull();
  cleanup();
  serve({ "/contract-reviews/r": c("supply.pdf") });
  show(<ContractView matter={matter()} reviewId="r" />);
  expect(await screen.findByText(/this is a PDF/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /tracked changes/ })).toBeNull();
});

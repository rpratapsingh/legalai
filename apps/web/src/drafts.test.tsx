import type { Draft, DraftParagraph, DraftSection, Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { Drafts, DraftView } from "./drafts";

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
const paragraph = (id: string, over: Partial<DraftParagraph> = {}): DraftParagraph => ({
  id,
  kind: "template",
  text: `Words ${id}.`,
  note: "",
  confirmed: false,
  sources: [],
  ...over,
});
const section = (id: string, over: Partial<DraftSection> = {}): DraftSection => ({
  id,
  heading: `Part ${id}`,
  template: "",
  ask: "",
  status: "written",
  version: 1,
  note: "",
  leftOut: 0,
  paragraphs: [],
  ...over,
});
const source = {
  kind: "file" as const,
  passageId: "x",
  title: "lease.pdf",
  citations: [],
  decided: "",
  paragraph: 0,
  page: 3,
  quote: "Rs. 25,000 each month",
};
const draft = (over: Partial<Draft> = {}): Draft => ({
  id: "d",
  matterId: "p",
  title: "Rent notice",
  template: "Notice",
  createdAt: "2026-12-20T00:00:00Z",
  working: false,
  ready: false,
  open: 2,
  files: [],
  sections: [
    section("a", {
      paragraphs: [
        paragraph("1", { kind: "sourced", text: "The rent is Rs. 25,000.", sources: [source] }),
        paragraph("2", { kind: "check", text: "Owed: [[sum]].", note: "Something is missing here." }),
      ],
    }),
    section("b", {
      leftOut: 1,
      paragraphs: [paragraph("3", { kind: "check", text: "We ask for it.", note: "No source was found for this." })],
    }),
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
const button = (name: string) => screen.getByRole("button", { name }) as HTMLButtonElement;

test("a new draft starts from an approved template only", async () => {
  const line = (id: string, over = {}) => ({
    id,
    kind: "template",
    title: `T ${id}`,
    about: "",
    live: true,
    retired: false,
    owner: "A",
    waiting: 0,
    mine: false,
    ...over,
  });
  const sent = serve({
    "/matters/p/drafts": { drafts: [] },
    "/library": {
      items: [
        line("good"),
        line("old", { retired: true }),
        line("new", { live: false }),
        line("rule", { kind: "playbook" }),
      ],
    },
    "/matters/p/files": { files: [{ id: "f", name: "lease.pdf", status: "ready", pages: 4 }] },
  });
  show(<Drafts matter={matter()} />);
  await userEvent.click(await screen.findByRole("button", { name: "New draft" }));
  await userEvent.click(await screen.findByLabelText(/T good/));
  for (const t of ["T old", "T new", "T rule"]) expect(screen.queryByText(t)).toBeNull();
  expect(button("Show the outline").disabled).toBe(true);
  await userEvent.type(screen.getByLabelText("Name"), "Notice to the tenant");
  await userEvent.click(button("Show the outline"));
  await waitFor(() => expect(went).toHaveBeenCalled());
  expect(sent[0]!.to).toBe("POST /matters/p/drafts");
  expect(sent[0]!.body).toMatchObject({ title: "Notice to the tenant", templateId: "good" });
  expect(sent[0]!.body.fileIds).toBeUndefined(); // none chosen means all
});

test("each paragraph says where it comes from, and what is open blocks ready", async () => {
  serve({ "/drafts/d": draft() });
  show(<DraftView matter={matter()} draftId="d" />);
  expect(await screen.findByText("2 places need you before this is ready.")).toBeTruthy();
  expect(button("Mark as ready").disabled).toBe(true);
  expect(
    within(screen.getByRole("group", { name: "Sourced" })).getByRole("button", { name: "lease.pdf, page 3" }),
  ).toBeTruthy();
  expect(screen.getByText(/One suggestion was left out/)).toBeTruthy();
});

test("a gap is filled in, never confirmed", async () => {
  const sent = serve({ "/drafts/d": draft() });
  show(<DraftView matter={matter()} draftId="d" />);
  const [open, loose] = await screen.findAllByRole("group", { name: "Check this" });
  expect(within(open!).queryByRole("button", { name: "It is right" })).toBeNull();
  expect(within(open!).queryByRole("button", { name: "Find a source" })).toBeNull();
  await userEvent.click(within(open!).getByRole("button", { name: "Fill it in" }));
  const box = screen.getByLabelText("The words");
  await userEvent.clear(box);
  await userEvent.type(box, "Owed: Rs. 50,000.");
  await userEvent.click(button("Save"));
  await waitFor(() =>
    expect(sent).toContainEqual({
      to: "PUT /draft-paragraphs/2",
      body: { action: "edited", text: "Owed: Rs. 50,000." },
    }),
  );
  await userEvent.click(within(loose!).getByRole("button", { name: "It is right" }));
  await waitFor(() => expect(sent).toContainEqual({ to: "PUT /draft-paragraphs/3", body: { action: "confirmed" } }));
  await userEvent.click(within(loose!).getByRole("button", { name: "Find a source" }));
  await waitFor(() => expect(sent.some((s) => s.to === "POST /draft-paragraphs/3/source")).toBe(true));
});

test("the outline can be changed before anything is written", async () => {
  const sent = serve({
    "/drafts/d": draft({
      sections: [
        section("a", { status: "planned", version: 0, template: "Pay [[sum]]." }),
        section("b", { status: "planned", version: 0 }),
      ],
    }),
  });
  show(<DraftView matter={matter()} draftId="d" />);
  expect(await screen.findByRole("button", { name: "Write it" })).toBeTruthy();
  await userEvent.click(button("Change the outline"));
  await userEvent.click(button("Move section 2 up"));
  await userEvent.click(button("Add a section"));
  expect(button("Save the outline").disabled).toBe(true); // it has no heading yet
  await userEvent.type(screen.getByLabelText("Section 3"), "Costs");
  await userEvent.click(button("Save the outline"));
  await waitFor(() => expect(sent).toHaveLength(1));
  const parts = sent[0]!.body.sections as { id: string; heading: string }[];
  expect(parts.map((p) => p.heading)).toEqual(["Part b", "Part a", "Costs"]);
});

test("writing a section again asks first", async () => {
  const sent = serve({ "/drafts/d": draft() });
  show(<DraftView matter={matter()} draftId="d" />);
  const part = within(await screen.findByRole("region", { name: "Part a" }));
  await userEvent.click(part.getByRole("button", { name: "Write again…" }));
  expect(sent).toHaveLength(0);
  await userEvent.click(part.getByRole("button", { name: "Write again" }));
  await waitFor(() => expect(sent[0]).toMatchObject({ to: "POST /drafts/d/write", body: { sections: ["a"] } }));
});

test("a viewer reads the draft and changes nothing", async () => {
  serve({ "/drafts/d": draft({ open: 0, ready: true }) });
  show(<DraftView matter={matter("viewer")} draftId="d" />);
  expect(await screen.findByText("Ready")).toBeTruthy();
  for (const name of [
    "Edit",
    "Take out",
    "Write again…",
    "Add a paragraph",
    "Change the outline",
    "Not ready after all",
  ])
    expect(screen.queryByRole("button", { name })).toBeNull();
});

test("the Word file has its sources unless they are not wanted, and its name says it is not ready", async () => {
  const asked: string[] = [],
    saved: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request | string) => {
      if (typeof r === "string") {
        asked.push(r);
        return new Response("PK");
      }
      return new Response(JSON.stringify(draft()), { headers: { "Content-Type": "application/json" } });
    }),
  );
  URL.createObjectURL = vi.fn(() => "blob:x");
  URL.revokeObjectURL = vi.fn();
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    saved.push(this.download);
  });
  show(<DraftView matter={matter("viewer")} draftId="d" />);
  await userEvent.click(await screen.findByRole("button", { name: "Save as Word" }));
  await userEvent.click(screen.getByLabelText("With sources"));
  await userEvent.click(button("Save as Word"));
  await waitFor(() =>
    expect(asked).toEqual([
      "/api/agents/v1/drafts/d/export?sources=true",
      "/api/agents/v1/drafts/d/export?sources=false",
    ]),
  );
  await waitFor(() => expect(saved).toEqual(["Rent notice (not ready).docx", "Rent notice (not ready).docx"]));
  vi.restoreAllMocks();
});

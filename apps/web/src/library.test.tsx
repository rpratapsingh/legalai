import type { LibraryItem, LibraryVersion } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { Editor, Item, Library, LibraryWaits, Wording } from "./library";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const me = (isLibraryApprover: boolean) => ({
  id: "a",
  email: "a@f.test",
  isAdmin: false,
  isReviewer: false,
  isLibraryApprover,
  firm: "F",
});
const version = (to: Partial<LibraryVersion>): LibraryVersion => ({
  id: "v1",
  number: 1,
  title: "Notice",
  about: "",
  state: "approved",
  fromMatter: false,
  madeBy: "Asha",
  madeAt: "2026-12-20T10:00:00Z",
  mine: false,
  decidedBy: "Bilal",
  decidedAt: "2026-12-20T11:00:00Z",
  note: "",
  reviewBy: "2099-01-01",
  sections: [],
  text: "Thirty days.",
  rules: [],
  ...to,
});
const item = (versions: LibraryVersion[], liveVersion?: string): LibraryItem => ({
  id: "i",
  kind: "clause",
  ownerId: "o",
  owner: "Omar",
  liveVersion,
  retired: false,
  versions,
});
function serve(answers: Record<string, unknown>, status = 204) {
  const sent: { to: string; body: string }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const path = new URL(r.url).pathname.split("/v1")[1]!;
      if (r.method !== "GET") {
        sent.push({ to: `${r.method} ${path}`, body: await r.text() });
        return new Response(status === 204 ? null : "{}", { status });
      }
      return new Response(JSON.stringify(answers[path] ?? {}), { headers: { "Content-Type": "application/json" } });
    }),
  );
  return sent;
}
const show = (what: React.ReactNode) => {
  const root = createRootRoute({ component: () => <>{what}</> });
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider
        router={createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ["/"] }) }) as never}
      />
    </QueryClientProvider>,
  );
};

test("gaps in the wording are marked, also for a screen reader", () => {
  const { container } = render(<Wording text={"To [[name of the tenant]], pay [[sum]]."} />);
  expect([...container.querySelectorAll("mark")].map((m) => m.textContent)).toEqual([
    "Gap: name of the tenant",
    "Gap: sum",
  ]);
  expect(container.textContent).not.toContain("[[");
});

test("an approver decides about others' suggestions and sees what would change", async () => {
  const sent = serve({ "/me": me(true), "/people": { people: [] } });
  show(
    <Item
      item={item(
        [
          version({
            id: "v2",
            number: 2,
            state: "suggested",
            text: "Sixty days.",
            fromMatter: true,
            decidedBy: undefined,
            reviewBy: undefined,
          }),
          version({}),
        ],
        "v1",
      )}
    />,
  );
  await userEvent.click(await screen.findByRole("button", { name: /Version 2/ }));
  expect(screen.getByText(/names nobody and gives nothing away/)).toBeTruthy();
  expect(screen.getByText("Changed")).toBeTruthy();
  expect(screen.getByText("Thirty days.")).toBeTruthy(); // what is in use now
  await userEvent.click(await screen.findByRole("button", { name: "Approve" }));
  await waitFor(() => expect(sent[0]?.to).toBe("POST /library-versions/v2/decision"));
  expect(JSON.parse(sent[0]!.body)).toMatchObject({ approve: true, note: "" });
  expect(JSON.parse(sent[0]!.body).reviewBy).toMatch(/^\d{4}-\d\d-\d\d$/);
});

test("nobody approves their own suggestion, and others are not asked to", async () => {
  serve({ "/me": me(true), "/people": { people: [] } });
  show(<Item item={item([version({ state: "suggested", mine: true, decidedBy: undefined })])} />);
  expect(await screen.findByText(/Someone else decides about your own/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
  cleanup();
  serve({ "/me": me(false), "/people": { people: [] } });
  show(<Item item={item([version({ state: "suggested", decidedBy: undefined })])} />);
  expect(await screen.findByText(/Nobody is offered it yet/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
});

test("wording from a matter is only suggested after names were taken out", async () => {
  const sent = serve({});
  show(<Editor kind="clause" onClose={() => {}} />);
  await userEvent.type(await screen.findByLabelText("Name"), "Notice");
  await userEvent.type(screen.getByLabelText("Wording"), "Thirty days.");
  const send = screen.getByRole("button", { name: "Suggest it" }) as HTMLButtonElement;
  expect(send.disabled).toBe(false);
  await userEvent.click(screen.getByLabelText("This wording comes from a matter"));
  expect(send.disabled).toBe(true);
  await userEvent.click(screen.getByLabelText(/I took out names/));
  await userEvent.click(send);
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(JSON.parse(sent[0]!.body)).toMatchObject({
    kind: "clause",
    title: "Notice",
    text: "Thirty days.",
    fromMatter: true,
  });
});

test("a required rule needs the wording to add", async () => {
  serve({});
  show(<Editor kind="playbook" onClose={() => {}} />);
  await userEvent.type(await screen.findByLabelText("Name"), "Buyer's side");
  await userEvent.type(screen.getByLabelText(/Rule 1/), "Liability");
  await userEvent.type(screen.getByLabelText("What we want"), "A cap.");
  const send = screen.getByRole("button", { name: "Suggest it" }) as HTMLButtonElement;
  expect(send.disabled).toBe(false);
  await userEvent.click(screen.getByLabelText(/A contract without this is incomplete/));
  expect(send.disabled).toBe(true);
  await userEvent.type(screen.getByLabelText("Wording to use"), "The limit is the price.");
  expect(send.disabled).toBe(false);
});

const line = {
  id: "i",
  kind: "clause",
  title: "Notice",
  about: "",
  live: true,
  number: 1,
  retired: false,
  reviewBy: "2020-01-01",
  owner: "Omar",
  waiting: 0,
  mine: false,
};
test("the list says what waits, what is old and what is retired", async () => {
  serve({
    "/me": me(true),
    "/library": {
      items: [
        line,
        { ...line, id: "w", title: "Penalty", live: false, waiting: 1 },
        { ...line, id: "r", title: "Old wording", retired: true },
      ],
    },
  });
  show(
    <>
      <Library />
      <LibraryWaits />
    </>,
  );
  const waits = within((await screen.findByText("Waiting for your decision")).closest("section")!);
  expect(waits.getByText("Penalty")).toBeTruthy();
  expect(screen.getByText("Look at it again")).toBeTruthy();
  expect(within(screen.getByText("Retired").closest("section")!).getByText("Old wording")).toBeTruthy();
  expect(await screen.findByText("1 waiting for you")).toBeTruthy();
});

test("a template started from a matter's Word file counts as from a matter", async () => {
  const sent = serve({
    "/matters": { matters: [{ id: "p", clientName: "C", name: "Lease" }] },
    "/matters/p/files": {
      files: [
        { id: "w", name: "notice.docx", status: "ready" },
        { id: "x", name: "scan.pdf", status: "ready" },
        { id: "y", name: "late.docx", status: "reading" },
      ],
    },
    "/matters/p/files/w/template": {
      sections: [
        { heading: "Facts", text: "The rent is due." },
        { heading: "Demand", text: "Pay it." },
      ],
    },
  });
  show(<Editor kind="template" onClose={() => undefined} />);
  await userEvent.click(await screen.findByRole("button", { name: "Start from a Word file" }));
  await screen.findByRole("option", { name: "C: Lease" });
  await userEvent.selectOptions(screen.getByLabelText("Matter"), "p");
  await screen.findByRole("option", { name: "notice.docx" });
  for (const n of ["scan.pdf", "late.docx"]) expect(screen.queryByRole("option", { name: n })).toBeNull();
  await userEvent.selectOptions(screen.getByLabelText("File"), "w");
  await userEvent.click(screen.getByRole("button", { name: "Use its wording" }));
  expect(await screen.findByDisplayValue("Pay it.")).toBeTruthy();
  const from = screen.getByLabelText("This wording comes from a matter") as HTMLInputElement;
  expect([from.checked, from.disabled]).toEqual([true, true]);
  await userEvent.type(screen.getByLabelText("Name"), "Notice");
  const go = screen.getByRole("button", { name: "Suggest it" }) as HTMLButtonElement;
  expect(go.disabled).toBe(true);
  await userEvent.click(screen.getByLabelText(/I took out names/));
  await userEvent.click(go);
  await waitFor(() =>
    expect(JSON.parse(sent[0]!.body)).toMatchObject({
      fromMatter: true,
      sections: [{ heading: "Facts" }, { heading: "Demand" }],
    }),
  );
});

test("a skill's instruction and format are shown to whoever decides", async () => {
  serve({ "/me": me(true), "/people": { people: [] } });
  const v = version({
    state: "suggested",
    title: "Short note",
    text: "Be brief.",
    format: "Re: [[subject]]",
    fromMatter: true,
  });
  show(<Item item={{ ...item([v]), kind: "skill" }} />);
  expect(await screen.findByText("Be brief.")).toBeTruthy();
  expect(screen.getByRole("heading", { name: "Format to follow" })).toBeTruthy();
  expect(screen.getByText("subject", { exact: false, selector: "mark" })).toBeTruthy();
  expect(screen.getByText(/comes from a matter/)).toBeTruthy();
});

test("a changed skill is suggested with its format", async () => {
  const sent = serve({});
  show(
    <Editor
      kind="skill"
      itemId="i"
      from={version({ title: "Short note", text: "Be brief.", format: "Re:" })}
      onClose={() => {}}
    />,
  );
  await userEvent.type(await screen.findByLabelText("Format to follow, optional"), " x");
  await userEvent.click(screen.getByRole("button", { name: "Suggest it" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(JSON.parse(sent[0]!.body)).toMatchObject({
    kind: "skill",
    title: "Short note",
    text: "Be brief.",
    format: "Re: x",
  });
});

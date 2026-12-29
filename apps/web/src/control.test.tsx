import type { Access, Group, PersonInfo, Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { MatterPeople } from "./access";
import { ControlCenter } from "./control";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const boss: PersonInfo = {
  id: "b",
  name: "Boss",
  email: "boss@f.test",
  isAdmin: true,
  isLibraryApprover: false,
  active: true,
  synced: false,
};
const omar: PersonInfo = {
  id: "o",
  name: "",
  email: "omar@f.test",
  isAdmin: false,
  isLibraryApprover: false,
  active: true,
  synced: false,
};
const tax: Group = { id: "g", name: "Tax", members: ["o"], synced: false };
function serve(answers: Record<string, unknown>, status = 204) {
  const sent: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const path = new URL(r.url).pathname.split("/v1")[1]!;
      if (r.method !== "GET") {
        sent.push(`${r.method} ${path} ${await r.text()}`.trim());
        return new Response(status === 204 ? null : "{}", { status });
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
const firm = (isAdmin = true) => ({
  "/me": { id: "b", email: "boss@f.test", isAdmin, isReviewer: false, isLibraryApprover: false, firm: "Sample Firm" },
  "/people": { people: [boss, omar] },
  "/groups": { groups: [tax] },
  "/deletions": { trashDays: 30, deletions: [] },
  "/usage": { month: "2026-12", tokens: 0, thisMonth: 0, jobs: [], people: [], matters: [] },
  "/matters/p/deletion": { held: false, trashDays: 30 },
  "/matters-without-owner": { matters: [{ id: "m", name: "Mill dispute", clientName: "Example" }] },
});

test("only an admin gets the control center", async () => {
  serve(firm(false));
  show(<ControlCenter />);
  expect((await screen.findByRole("alert")).textContent).toMatch(/isn't here/);
  expect(screen.queryByText("Control center")).toBeNull();
});

test("deactivating someone says what happens and asks first", async () => {
  const sent = serve(firm());
  show(<ControlCenter />);
  const line = within((await screen.findByText("omar@f.test")).closest("li")!);
  await userEvent.click(line.getByRole("button", { name: "Deactivate" }));
  expect(sent).toEqual([]);
  const ask = within(line.getByRole("alertdialog"));
  expect(ask.getByText(/signed out everywhere at once/)).toBeTruthy();
  await userEvent.click(ask.getByRole("button", { name: "Deactivate" }));
  await waitFor(() => expect(sent).toEqual(['PUT /people/o {"name":"","isAdmin":false,"active":false}']));
});

test("the last admin cannot go, and the reason is given", async () => {
  serve(firm(), 400);
  show(<ControlCenter />);
  const line = within((await screen.findByText("Boss")).closest("li")!);
  await userEvent.click(line.getByRole("button", { name: "Remove as admin" }));
  expect((await line.findByRole("alert")).textContent).toMatch(/at least one admin/);
});

test("a matter without an owner gets one, and never the admin", async () => {
  const sent = serve(firm());
  show(<ControlCenter />);
  await userEvent.click(await screen.findByRole("button", { name: /Matters without an owner/ }));
  const choose = await screen.findByLabelText("New owner of Mill dispute");
  await waitFor(() =>
    expect(
      within(choose)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Choose an owner…", "omar@f.test"]),
  );
  await userEvent.selectOptions(choose, "o");
  await waitFor(() => expect(sent).toEqual(['POST /matters-without-owner/m {"personId":"o"}']));
});

const matter = (role: Matter["role"]): Matter => ({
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
const access: Access = {
  people: [{ id: "b", name: "Boss", email: "boss@f.test", role: "owner", keptOut: false }],
  groups: [],
};

test("an owner puts a group on a matter", async () => {
  const sent = serve({ ...firm(), "/matters/p/access": access });
  show(<MatterPeople matter={matter("owner")} />);
  const pick = await screen.findByLabelText(/Add a colleague or a group/);
  await waitFor(() => expect(within(pick).getByText("Tax, 1 person")).toBeTruthy());
  await userEvent.selectOptions(pick, "group:g");
  await userEvent.selectOptions(screen.getByLabelText("Role"), "viewer");
  await userEvent.click(screen.getByRole("button", { name: "Add" }));
  await waitFor(() => expect(sent).toEqual(['PUT /matters/p/groups/g {"role":"viewer"}']));
});

test("others on the matter see who is there and change nothing", async () => {
  serve({ ...firm(), "/matters/p/access": access });
  show(<MatterPeople matter={matter("editor")} />);
  expect(await screen.findByText("Boss")).toBeTruthy();
  expect(screen.getByText("Owner")).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
  expect(screen.queryByRole("combobox")).toBeNull();
});

test("a wall is put between a person and a matter found by name", async () => {
  const sent = serve({
    ...firm(),
    "/ethical-walls": { walls: [] },
    "/wall-targets": {
      targets: [
        { clientId: "c", name: "Mills", clientName: "Mills" },
        { matterId: "m", name: "Mill dispute", clientName: "Mills" },
      ],
    },
  });
  show(<ControlCenter />);
  await userEvent.click(await screen.findByRole("button", { name: "Ethical walls" }));
  const add = (await screen.findByRole("button", { name: "Add wall" })) as HTMLButtonElement;
  const who = screen.getByLabelText(/Keep away/);
  await waitFor(() => expect(within(who).getByText("omar@f.test")).toBeTruthy());
  expect(within(who).queryByText(/Boss/)).toBeNull(); // never against yourself
  await userEvent.selectOptions(who, "person:o");
  await userEvent.type(screen.getByLabelText(/From which client or matter/), "mil");
  await userEvent.click(await screen.findByRole("button", { name: /Mill dispute/ }));
  expect(add.disabled).toBe(true); // a reason is needed
  await userEvent.type(screen.getByLabelText(/Reason/), "acted for the other side");
  await userEvent.click(add);
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]).toMatch(
    /^POST \/ethical-walls \{"id":"[0-9a-f-]+","personId":"o","matterId":"m","reason":"acted for the other side"\}$/,
  );
});

test("lifting a wall asks first", async () => {
  const sent = serve({
    ...firm(),
    "/ethical-walls": {
      walls: [
        {
          id: "w",
          groupId: "g",
          who: "Tax",
          clientId: "c",
          target: "Mills",
          clientName: "Mills",
          reason: "conflict",
          createdAt: "2026-12-20T10:00:00Z",
          createdBy: "Boss",
        },
      ],
    },
  });
  show(<ControlCenter />);
  await userEvent.click(await screen.findByRole("button", { name: "Ethical walls" }));
  await userEvent.click(await screen.findByRole("button", { name: "Lift the wall between Tax and Mills" }));
  expect(sent).toEqual([]);
  await userEvent.click(screen.getByRole("button", { name: "Lift wall" }));
  await waitFor(() => expect(sent).toEqual(["DELETE /ethical-walls/w"]));
});

test("an owner is told who still cannot open the matter", async () => {
  serve({
    ...firm(),
    "/matters/p/access": {
      people: [
        { ...access.people[0], keptOut: false },
        { id: "o", name: "Omar", email: "omar@f.test", role: "viewer", keptOut: true },
      ],
      groups: [],
    },
  });
  show(<MatterPeople matter={matter("owner")} />);
  expect(await screen.findAllByText(/Cannot open this matter/)).toHaveLength(1);
});

test("the activity log is filtered, grouped by day, and never names a restricted matter", async () => {
  const asked: string[] = [];
  serve({
    ...firm(),
    "/activity": {
      more: true,
      entries: [
        {
          id: 9,
          at: "2026-12-20T10:00:00Z",
          who: "Asha",
          what: "Opened the matter",
          matter: "Mill dispute",
          client: "Mills",
          restricted: false,
        },
        {
          id: 8,
          at: "2026-12-19T20:00:00Z",
          who: "Omar",
          what: "Asked a question",
          matter: "A restricted matter",
          client: "",
          restricted: true,
        },
        {
          id: 7,
          at: "2026-12-19T10:00:00Z",
          who: "Boss",
          what: "Signed in",
          matter: "",
          client: "",
          restricted: false,
        },
      ],
    },
  });
  const real = globalThis.fetch;
  vi.stubGlobal("fetch", (r: Request) => {
    if (r.url.includes("/activity")) asked.push(new URL(r.url).search);
    return real(r);
  });
  show(<ControlCenter />);
  await userEvent.click(await screen.findByRole("button", { name: "Activity" }));
  expect(await screen.findByText("Mill dispute, Mills")).toBeTruthy();
  expect(screen.getByText("Restricted matter")).toBeTruthy();
  // 8 pm in London is already the next day in India.
  expect(screen.getAllByRole("heading", { level: 3 })).toHaveLength(2);
  await userEvent.selectOptions(screen.getByLabelText("What"), "files");
  await waitFor(() => expect(asked).toContain("?kind=files"));
  await userEvent.click(screen.getByRole("button", { name: "Show older" }));
  await waitFor(() => expect(asked).toContain("?kind=files&before=7"));
});

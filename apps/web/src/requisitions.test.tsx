import type { Matter, MatterFile, Paper } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { afterEach, expect, test, vi } from "vitest";
import { asText, Requisitions } from "./requisitions";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const matter = (role: Matter["role"] = "owner"): Matter => ({
  id: "p",
  clientId: "c",
  clientName: "C",
  name: "Pump supply",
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
const paper = (over: Partial<Paper> = {}): Paper => ({
  id: "a",
  title: "Annexure B is mentioned.",
  priority: "high",
  sources: [{ passageId: "x", title: "agreement.pdf", page: 2, quote: "as listed in Annexure B" }],
  foundBy: "run",
  state: "needed",
  mayBe: [],
  ...over,
});
const file = (over: Partial<MatterFile> = {}) =>
  ({ id: "f", name: "annexure.pdf", status: "ready", warnings: [], ...over }) as MatterFile;

/** A small server: a paper is here only while its file is ready. */
function serve(papers: Paper[], files: MatterFile[] = [], uploaded: MatterFile = file(), looked = true) {
  const sent: { method: string; url: string; body: unknown }[] = [];
  vi.stubGlobal("fetch", async (r: Request | string) => {
    if (typeof r === "string") return new Response(); // the store
    const url = new URL(r.url).pathname;
    if (r.method !== "GET") {
      const text = await r.text();
      const body = text ? JSON.parse(text) : undefined;
      sent.push({ method: r.method, url, body });
      if (url.endsWith("/files")) {
        files = [...files, uploaded];
        return Response.json({ id: uploaded.id, uploadUrl: "https://store.test/x" }, { status: 201 });
      }
      if (url.endsWith("/papers")) papers = [...papers, paper({ ...body, sources: [], foundBy: "lawyer" })];
      if (r.method === "PUT")
        papers = papers.map((p) =>
          url.endsWith(`/papers/${p.id}`) ? { ...p, state: body.state, fileId: body.fileId } : p,
        );
      return new Response(null, { status: 204 });
    }
    if (url.endsWith("/files")) return Response.json({ files });
    const ready = (id?: string) => files.some((f) => f.id === id && f.status === "ready");
    return Response.json({
      looked,
      papers: papers.map((p) => (p.fileId ? { ...p, state: ready(p.fileId) ? "here" : "given" } : p)),
    });
  });
  return sent;
}
function show(role?: Matter["role"]) {
  const root = createRootRoute();
  const routes = [
    createRoute({ getParentRoute: () => root, path: "/", component: () => <Requisitions matter={matter(role)} /> }),
    createRoute({ getParentRoute: () => root, path: "/matters/$matterId/file" }),
    createRoute({ getParentRoute: () => root, path: "/matters/$matterId/findings" }),
  ];
  const router = createRouter({ routeTree: root.addChildren(routes), history: createMemoryHistory() });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );
}
const under = async (name: string) => within(await screen.findByRole("region", { name }));

test("uploading a paper ticks it off once its file is read, and it can be undone", async () => {
  const sent = serve([paper()]);
  show();
  expect(await (await under("Still needed")).findByText("agreement.pdf, page 2")).toBeTruthy();
  await userEvent.upload(screen.getByLabelText(/^Choose the file for/), new File(["x"], "annexure.pdf"));
  const here = await under("Here now");
  expect(here.getByRole("link", { name: "annexure.pdf" })).toBeTruthy();
  expect(sent.at(-1)).toEqual({ method: "PUT", url: "/api/agents/v1/papers/a", body: { state: "given", fileId: "f" } });
  await userEvent.click(here.getByRole("button", { name: /^Undo/ }));
  await under("Still needed");
});

test("a file that cannot be used leaves the paper on the list and says why", async () => {
  serve([paper({ fileId: "f" })], [file({ status: "failed", problem: "This file is damaged." })]);
  show();
  const row = await under("Still needed");
  expect(await row.findByText(/could not be used. This file is damaged./)).toBeTruthy();
  expect(row.getByRole("button", { name: /^Upload/ })).toBeTruthy();
});

test("while a file is read nobody is asked for the paper, and a removed file asks again", async () => {
  serve(
    [paper({ fileId: "f" }), paper({ id: "b", title: "The reply.", fileId: "gone" })],
    [file({ status: "reading" })],
  );
  show();
  const row = await under("Still needed");
  expect(await row.findByText("Reading annexure.pdf…")).toBeTruthy();
  expect(row.getByText("The file given for it is no longer in this matter.")).toBeTruthy();
  expect(row.getAllByRole("button", { name: /^Upload/ })).toHaveLength(1);
});

test("a copy of a file that was here already can answer the paper", async () => {
  const sent = serve([paper()], [file({ id: "old", name: "scan 7.pdf" })], {
    ...file({ status: "duplicate" }),
    sameAs: { id: "old", name: "scan 7.pdf" },
  });
  show();
  await userEvent.upload(await screen.findByLabelText(/^Choose the file for/), new File(["x"], "annexure.pdf"));
  await userEvent.click(await screen.findByRole("button", { name: /^Tick it off/ }));
  await under("Here now");
  expect(sent.at(-1)?.body).toEqual({ state: "given", fileId: "old" });
});

test("a lawyer adds a paper, and marks one as not needed", async () => {
  const sent = serve([paper()]);
  show();
  await userEvent.type(await screen.findByLabelText("Another paper you need"), " The board resolution ");
  await userEvent.selectOptions(screen.getByLabelText("Priority"), "low");
  await userEvent.click(screen.getByRole("button", { name: "Add to the list" }));
  await screen.findByText("Added by a lawyer");
  expect(sent[0]?.body).toMatchObject({ title: "The board resolution", priority: "low" });
  await userEvent.click(screen.getByRole("button", { name: "Not needed: Annexure B is mentioned." }));
  expect((await under("Not needed")).getByText("Annexure B is mentioned.")).toBeTruthy();
});

test("a zip file is refused before anything is sent", async () => {
  const sent = serve([paper()]);
  show();
  const picker = await screen.findByLabelText(/^Choose the file for/);
  await userEvent.setup({ applyAccept: false }).upload(picker, new File(["x"], "all.zip"));
  expect((await screen.findByRole("alert")).textContent).toContain("not a zip file");
  expect(sent).toHaveLength(0);
});

test("a viewer reads and copies the list but changes nothing", async () => {
  serve([paper()]);
  show("viewer");
  await under("Still needed");
  await waitFor(() => expect(screen.getByRole("button", { name: "Copy list" })).toBeTruthy());
  expect(screen.queryByRole("button", { name: /^(Upload|Not needed|Add to)/ })).toBeNull();
});

test("the copied list holds only what is still to be asked for", () => {
  const papers = [
    paper(),
    paper({ id: "b", title: "The reply.", priority: "low", sources: [], foundBy: "lawyer" }),
    paper({ id: "c", title: "On its way.", state: "given", fileId: "f" }),
    paper({ id: "d", title: "Here.", state: "here" }),
    paper({ id: "e", title: "No.", state: "not_needed" }),
  ];
  expect(asText("Pump supply", papers, [file({ status: "reading" })])).toBe(
    "Papers still needed: Pump supply\n\n1. Annexure B is mentioned. (high priority; named in agreement.pdf, page 2)\n2. The reply. (low priority)",
  );
});

test("an empty list never says that every paper is here", async () => {
  serve([], [], file(), false);
  show();
  expect(await screen.findByText(/Nobody has looked through the files yet/)).toBeTruthy();
  cleanup();
  serve([]);
  show();
  expect(await screen.findByText(/does not show that every paper is here/)).toBeTruthy();
});

test("a file that may be the paper is offered, and the lawyer decides", async () => {
  const sent = serve([paper({ mayBe: ["f"] })], [file({ title: "Annexure B" })]);
  show();
  expect(await screen.findByText(/This may be it/)).toBeTruthy();
  expect(screen.getByRole("link", { name: "Annexure B" })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: /Yes, this is it/ }));
  await waitFor(() => expect(sent.at(-1)?.body).toEqual({ state: "given", fileId: "f" }));
});

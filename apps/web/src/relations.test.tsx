import type { FileRelation, Matter, MatterFile, RelationRun } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { attached, FindRelated, RelatedFiles } from "./relations";

beforeEach(() => vi.stubGlobal("scrollTo", vi.fn()));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const matter = (role: Matter["role"] = "owner") => ({ id: "p", name: "P", status: "active", role }) as Matter;
const file = (id: string, over: Partial<MatterFile> = {}) =>
  ({ id, name: `${id}.pdf`, title: "", status: "ready", kind: "pdf", warnings: [], ...over }) as MatterFile;
const relation = (over: Partial<FileRelation> = {}): FileRelation => ({
  id: "r",
  fromFile: "reply",
  toFile: "notice",
  kind: "replies_to",
  state: "exact",
  foundBy: "run",
  inFile: "reply",
  passageId: "x",
  page: 2,
  quote: "We refer to your notice.",
  ...over,
});
const files = [
  file("reply"),
  file("notice", { title: "Legal notice" }),
  file("lease"),
  file("busy", { status: "reading" }),
];

/** A small server that keeps what was decided. */
function serve(relations: FileRelation[], docs = files, run?: Partial<RelationRun>) {
  const sent: string[] = [];
  vi.stubGlobal("fetch", async (r: Request) => {
    const url = new URL(r.url).pathname;
    if (r.method === "GET")
      return Response.json(
        url.endsWith("/files")
          ? { files: docs }
          : {
              relations,
              run: run && {
                id: "run",
                status: "done",
                problem: "",
                createdAt: "",
                files: 0,
                filesDone: 0,
                notRead: [],
                ...run,
              },
            },
      );
    const text = await r.text();
    const body = text ? JSON.parse(text) : {};
    delete body.id;
    sent.push(`${r.method} ${url.replace("/api/agents/v1", "")} ${JSON.stringify(body)}`);
    if (r.method === "PUT")
      relations = relations.map((x) =>
        url.endsWith(`/${x.id}`) ? { ...x, state: body.state === "open" ? "unclear" : body.state } : x,
      );
    return new Response(null, { status: r.method === "PUT" ? 204 : 202 });
  });
  return sent;
}

function show(what: () => React.ReactNode) {
  const root = createRootRoute(),
    home = createRoute({ getParentRoute: () => root, path: "/", component: what }),
    page = createRoute({ getParentRoute: () => root, path: "/matters/$matterId/file" });
  const router = createRouter({ routeTree: root.addChildren([home, page]), history: createMemoryHistory() });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );
}
const panel = (fileId: string, role?: Matter["role"]) =>
  show(() => <RelatedFiles matter={matter(role)} fileId={fileId} onClose={vi.fn()} />);

test("each end of a relation reads its own way, with the words and the page", async () => {
  serve([relation()]);
  panel("notice");
  const group = await screen.findByRole("region", { name: "Replied to by" });
  expect(within(group).getByRole("link", { name: "reply.pdf" })).toBeTruthy();
  expect(within(group).getByText(/We refer to your notice/)).toBeTruthy();
  expect(within(group).getByRole("link", { name: "reply.pdf, page 2" }).getAttribute("href")).toContain("passage=x");
  expect(within(group).getByText("Exact match")).toBeTruthy();
});

test("an unclear one says so, and a lawyer confirms it, parts the files, or takes it back", async () => {
  const sent = serve([relation({ state: "unclear" })]);
  panel("reply");
  expect(await screen.findByText("Check this")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: /^Confirm/ }));
  expect(await screen.findByText("Confirmed")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: /^Undo/ }));
  await userEvent.click(await screen.findByRole("button", { name: /^Not related/ }));
  expect(await screen.findByText("Marked not related · 1")).toBeTruthy();
  expect(screen.queryByRole("region", { name: "Replies to" })).toBeNull();
  expect(sent.map((s) => s.split(" ").at(-1))).toEqual([
    '{"state":"confirmed"}',
    '{"state":"open"}',
    '{"state":"dismissed"}',
  ]);
});

test("a viewer sees the relations and can change nothing", async () => {
  serve([relation({ state: "unclear" })]);
  panel("reply", "viewer");
  expect(await screen.findByText("Check this")).toBeTruthy();
  expect(screen.queryByRole("button", { name: /Confirm|Not related|Add a related/ })).toBeNull();
});

test("a lawyer adds one from either end, and only files that can be read are offered", async () => {
  const sent = serve([relation({ state: "confirmed" })]);
  panel("reply");
  await userEvent.click(await screen.findByRole("button", { name: "Add a related file" }));
  const other = screen.getByLabelText("The other file");
  // The notice is joined already, and busy.pdf is not read yet.
  expect(
    within(other)
      .getAllByRole("option")
      .map((o) => o.textContent),
  ).toEqual(["Choose a file", "lease.pdf"]);
  await userEvent.selectOptions(other, "lease.pdf");
  await userEvent.selectOptions(screen.getByLabelText("How they belong together"), "The other changes this file");
  await userEvent.click(screen.getByRole("button", { name: "Add" }));
  await waitFor(() =>
    expect(sent).toEqual(['POST /matters/p/file-relations {"fromFile":"lease","toFile":"reply","kind":"changes"}']),
  );
});

test("files that came with an e-mail are shown without a search, and those of a zip are not", async () => {
  const docs = [
    file("mail", { kind: "email" }),
    file("bill", { partOf: "mail" }),
    file("zip", { kind: "archive", status: "unpacked" }),
    file("inside", { partOf: "zip" }),
  ];
  expect(attached("bill", docs)).toEqual([{ kind: "to", file: docs[0] }]);
  expect(attached("mail", docs)).toEqual([{ kind: "from", file: docs[1] }]);
  expect(attached("inside", docs).concat(attached("zip", docs))).toEqual([]);
  serve([], docs);
  panel("bill");
  expect(await screen.findByText("It came with this e-mail.")).toBeTruthy();
});

test("the Files tab starts a search, and lists what to check", async () => {
  const sent = serve(
    [relation(), relation({ id: "s", state: "unclear", toFile: "lease", kind: "mentions" })],
    files,
    {},
  );
  show(() => <FindRelated matter={matter()} docs={files} />);
  expect(await screen.findByText(/2 pairs of related files, 1 to check/)).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Check them" }));
  expect(screen.getAllByRole("button", { name: /^Confirm/ })).toHaveLength(1);
  expect(screen.getByText("mentions")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Find related files" }));
  await waitFor(() => expect(sent).toEqual(["POST /matters/p/relation-runs {}"]));
});

test("a search that works shows how far it is, and can be stopped", async () => {
  const sent = serve([], files, { status: "working", files: 3, filesDone: 1, notRead: ["lease"] });
  show(() => <FindRelated matter={matter()} docs={files} />);
  expect(await screen.findByText(/Reading files: 1 of 3 done/)).toBeTruthy();
  expect(screen.getByText("Could not be read: lease.pdf.")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: /^Stop/ }));
  expect(sent).toEqual(["POST /relation-runs/run/stop {}"]);
});

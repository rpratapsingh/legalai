import type { MatterFile, Matter } from "@legalai/api-client";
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
import { AttachFiles, folderOf, MatterFiles, refuse, Status } from "./files";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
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
const doc = (over: Partial<MatterFile> = {}): MatterFile => ({
  id: "d",
  name: "a.pdf",
  bytes: 1,
  status: "ready",
  kind: "pdf",
  path: "",
  title: "",
  docType: "",
  summary: "",
  summarySources: [],
  figures: "",
  problem: "",
  pages: 2,
  warnings: [],
  createdAt: "2026-12-20T00:00:00Z",
  ...over,
});
const show = async (role: Matter["role"]) => {
  vi.stubGlobal("scrollTo", vi.fn());
  const root = createRootRoute(),
    home = createRoute({
      getParentRoute: () => root,
      path: "/",
      component: () => <MatterFiles matter={matter(role)} />,
    }),
    file = createRoute({ getParentRoute: () => root, path: "/matters/$matterId/file" });
  const router = createRouter({ routeTree: root.addChildren([home, file]), history: createMemoryHistory() });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );
  await screen.findByRole("heading", { name: "Files" });
};
/** Answers by "METHOD /path", and remembers what was sent. */
const serve = (answers: Record<string, unknown>) => {
  const sent: { call: string; body: string }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const call = `${r.method} ${new URL(r.url).pathname.replace("/api/core/v1/matters/p", "")}`;
      sent.push({ call, body: await r.text() });
      const a = answers[call];
      return a instanceof Response ? a.clone() : a === undefined ? new Response(null, { status: 204 }) : json(a);
    }),
  );
  return sent;
};
const folders = [
  { id: "f1", name: "Orders" },
  { id: "f2", name: "Pleadings" },
];
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

test("files that cannot be read are refused before sending", () => {
  expect(refuse({ name: "Claim.PDF", size: 10 })).toBeUndefined();
  expect(refuse({ name: "letter.docx", size: 10 })).toBeUndefined();
  for (const name of ["ledger.xlsx", "deck.pptx", "photo.JPG", "scan.png", "mail.eml", "papers.zip"])
    expect(refuse({ name, size: 10 })).toBeUndefined();
  expect(refuse({ name: "old.doc", size: 10 })).toMatch(/Only PDF, Word, Excel/);
  expect(refuse({ name: "run.exe", size: 10 })).toMatch(/Only PDF, Word, Excel/);
  expect(refuse({ name: "a.pdf", size: 0 })).toMatch(/empty/);
  expect(refuse({ name: "a.pdf", size: 201 * 1024 * 1024 })).toMatch(/200 MB/);
});

test("a zip says how many files came out of it, and a file the folder it came in", () => {
  render(<Status d={doc({ status: "unpacked", kind: "archive" })} parts={3} />);
  expect(screen.getByText("Opened: 3 files added from it")).toBeTruthy();
  const inFolder = Object.assign(new File(["x"], "claim.pdf"), { path: "/Invented papers/02 Letters/claim.pdf" });
  expect(folderOf(inFolder)).toBe("Invented papers/02 Letters");
  expect(folderOf(new File(["x"], "claim.pdf"))).toBe("");
});

test("legalAI's folders sort files by what they are, and show their title and date", async () => {
  serve({
    "GET /files": {
      files: [
        doc({
          id: "a",
          name: "scan0042.pdf",
          title: "Invented claim letter",
          docType: "correspondence",
          docDate: "2024-11-18",
        }),
        doc({ id: "b", name: "agreement.pdf", title: "Invented supply agreement", docType: "contract" }),
      ],
    },
    "GET /folders": { folders: [] },
  });
  await show("owner");
  expect(await screen.findByText("Invented claim letter")).toBeTruthy();
  expect(screen.getByText("scan0042.pdf")).toBeTruthy(); // its own name stays beside the title
  expect(screen.getByText("18 Nov 2024")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: /^Contracts and agreements/ }));
  expect(screen.getByText("Invented supply agreement")).toBeTruthy();
  expect(screen.queryByText("Invented claim letter")).toBeNull();
});

test("a file whose figures were read differently twice says so", () => {
  render(<Status d={doc({ figures: "partly" })} />);
  expect(screen.getByText("Ready, figures partly checked")).toBeTruthy();
});

test("pages to check are named, not hidden behind Ready", () => {
  render(<Status d={doc({ warnings: ["page 4: hard to read, please check"] })} />);
  expect(screen.getByText("Ready, check 1 page")).toBeTruthy();
  expect(screen.getByText(/page 4/)).toBeTruthy();
});

test("the file goes to storage without our cookies, then reading starts", async () => {
  const calls: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request | string, init?: RequestInit) => {
      const url = typeof r === "string" ? r : r.url,
        method = typeof r === "string" ? init?.method : r.method;
      calls.push(`${method} ${url.replace("http://localhost:3000", "")} ${init?.credentials ?? ""}`.trim());
      if (url.startsWith("http://storage")) return new Response(null, { status: 200 });
      if (method === "POST")
        return url.endsWith("/uploaded")
          ? new Response(null, { status: 202 })
          : json({ id: "d1", uploadUrl: "http://storage/one-time" }, 201);
      return json({ files: [], folders: [] });
    }),
  );
  await show("owner");
  await userEvent.upload(screen.getByLabelText("Choose files"), new File(["x"], "a.pdf", { type: "application/pdf" }));
  await waitFor(() =>
    expect(calls.filter((c) => !c.startsWith("GET"))).toEqual([
      "POST /api/core/v1/matters/p/files",
      "PUT http://storage/one-time omit",
      "POST /api/core/v1/matters/p/files/d1/uploaded",
    ]),
  );
});

test("a failed upload says so and never starts reading", async () => {
  const posts: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request | string) => {
      if (typeof r === "string") return new Response(null, { status: 403 });
      if (r.method === "POST") {
        posts.push(r.url);
        return json({ id: "d1", uploadUrl: "http://storage/x" }, 201);
      }
      return json({ files: [], folders: [] });
    }),
  );
  await show("owner");
  await userEvent.upload(screen.getByLabelText("Choose files"), new File(["x"], "a.pdf"));
  expect(await screen.findByText(/upload didn't finish/)).toBeTruthy();
  expect(posts).toHaveLength(1);
});

test("viewers can read the list but not add to it", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => json({ files: [doc()], folders: [] })),
  );
  await show("viewer");
  expect(await screen.findByText("Ready")).toBeTruthy();
  expect(screen.queryByText("Add files")).toBeNull();
});

test("files added in a reply box join the files, and a wrong one is named", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request | string) =>
      typeof r === "string"
        ? new Response(null, { status: 200 })
        : r.url.endsWith("/uploaded")
          ? new Response(null, { status: 202 })
          : json({ id: "d1", uploadUrl: "http://storage/x" }, 201),
    ),
  );
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AttachFiles matterId="p" />
    </QueryClientProvider>,
  );
  await userEvent.upload(screen.getByLabelText("Choose files"), [
    new File(["x"], "a.pdf"),
    new File([""], "empty.pdf"),
  ]);
  expect(await screen.findByText(/1 file added to Files/)).toBeTruthy();
  expect(screen.getByText("empty.pdf: This file is empty.")).toBeTruthy();
});

test("a folder shows its own files, and only an empty one can be deleted", async () => {
  serve({
    "GET /files": { files: [doc({ name: "order.pdf", folderId: "f1" }), doc({ id: "d2", name: "loose.pdf" })] },
    "GET /folders": { folders },
  });
  await show("owner");
  await userEvent.click(await screen.findByRole("button", { name: "Your folders" }));
  await userEvent.click(await screen.findByRole("button", { name: /^Orders/ }));
  expect(screen.getByText("order.pdf")).toBeTruthy();
  expect(screen.queryByText("loose.pdf")).toBeNull();
  expect(screen.getByRole("button", { name: "Rename" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Delete folder" })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: /^Pleadings/ }));
  expect(screen.getByRole("button", { name: "Delete folder" })).toBeTruthy();
});

test("chosen files move together", async () => {
  const sent = serve({
    "GET /files": { files: [doc(), doc({ id: "d2", name: "b.pdf" })] },
    "GET /folders": { folders },
  });
  await show("editor");
  await userEvent.click(await screen.findByLabelText("Choose a.pdf"));
  await userEvent.click(screen.getByLabelText("Choose b.pdf"));
  await userEvent.selectOptions(screen.getByLabelText("Move to"), "Pleadings");
  await userEvent.click(screen.getByRole("button", { name: "Move" }));
  await waitFor(() =>
    expect(sent.find((s) => s.call === "POST /files/move")?.body).toBe(
      JSON.stringify({ fileIds: ["d", "d2"], folderId: "f2" }),
    ),
  );
  await waitFor(() => expect(screen.queryByText("2 files chosen")).toBeNull());
});

test("the usual folders fit the type of matter, and a viewer is offered nothing", async () => {
  const sent = serve({
    "GET /files": { files: [doc({ status: "needs_password" })] },
    "GET /folders": { folders: [{ id: "f", name: "drafts" }] },
    "POST /folders": { id: "x", name: "Signed copies" },
  });
  await show("owner");
  await userEvent.click(await screen.findByRole("button", { name: "Your folders" }));
  expect(await screen.findByRole("button", { name: "Add folder Signed copies" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Add folder Drafts" })).toBeNull(); // already there
  await userEvent.click(screen.getByRole("button", { name: "Add folder Signed copies" }));
  await waitFor(() => expect(sent.find((s) => s.call === "POST /folders")?.body).toBe('{"name":"Signed copies"}'));
  cleanup();
  await show("viewer");
  await userEvent.click(await screen.findByRole("button", { name: "Your folders" }));
  expect(await screen.findByRole("button", { name: /^drafts/ })).toBeTruthy();
  for (const name of ["New folder", "Enter password", "Add files", /^Add folder/])
    expect(screen.queryByRole("button", { name })).toBeNull();
  expect(screen.queryByRole("checkbox")).toBeNull();
});

test("names are found as you type, and words inside files on request", async () => {
  const hit = (over: object) => ({
    passageId: "x1",
    fileId: "d",
    name: "a.pdf",
    page: 7,
    text: "on sixty days notice",
    ...over,
  });
  const sent = serve({
    "GET /files": {
      files: [
        doc(),
        doc({ id: "d2", name: "Lease.pdf", folderId: "f1" }),
        doc({ id: "d3", name: "new.pdf", status: "indexing" }),
      ],
    },
    "GET /folders": { folders },
    "POST /files/search": {
      hits: [hit({}), hit({ passageId: "x2", fileId: "d3", name: "new.pdf" })],
      keywordOnly: false,
    },
  });
  await show("viewer");
  const box = await screen.findByLabelText("Search files");
  await userEvent.type(box, "leas");
  expect(screen.getByRole("link", { name: "Lease.pdf" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "a.pdf" })).toBeNull();
  expect(sent.some((s) => s.call.includes("search"))).toBe(false);
  await userEvent.clear(box);
  await userEvent.type(box, "notice{Enter}");
  const found = within(await screen.findByRole("region", { name: "Inside files" }));
  expect((await found.findByRole("link", { name: "a.pdf, page 7" })).getAttribute("href")).toBe(
    "/matters/p/file?passage=x1",
  );
  expect(found.queryByText(/new\.pdf/)).toBeNull(); // still being read
});

test("a wrong password says how many tries are left, and the box is cleared", async () => {
  const answers: Record<string, unknown> = {
    "GET /files": { files: [doc({ name: "locked.pdf", status: "needs_password" })] },
    "GET /folders": { folders: [] },
    "POST /files/d/unlock": json({ reason: "wrong_password", triesLeft: 1 }, 422),
  };
  const sent = serve(answers);
  await show("owner");
  expect(await screen.findByText("Needs a password")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Enter password" }));
  const box = screen.getByLabelText(/^Password for locked.pdf/) as HTMLInputElement;
  expect(box.type).toBe("password");
  const send = async (word: string) => {
    await userEvent.type(box, word);
    await userEvent.click(screen.getByRole("button", { name: "Unlock" }));
  };
  await send("guess one");
  expect(await screen.findByText(/didn't open the file. 1 try left/)).toBeTruthy();
  expect(box.value).toBe("");
  answers["POST /files/d/unlock"] = json({ minutes: 12 }, 429);
  await send("guess two");
  expect(await screen.findByText(/Too many wrong passwords. Try again in 12 minutes/)).toBeTruthy();
  answers["POST /files/d/unlock"] = json({ reason: "unreadable", triesLeft: 3 }, 422);
  await send("right, but damaged");
  expect(await screen.findByText(/can't be unlocked here/)).toBeTruthy();
  answers["POST /files/d/unlock"] = new Response(null, { status: 202 });
  answers["GET /files"] = { files: [doc({ name: "locked.pdf", status: "failed", problem: "x" })] };
  await send("the right one");
  await waitFor(() => expect(screen.queryByLabelText(/^Password for/)).toBeNull());
  expect(sent.filter((s) => s.call.endsWith("/unlock")).map((s) => JSON.parse(s.body).password)).toEqual([
    "guess one",
    "guess two",
    "right, but damaged",
    "the right one",
  ]);
  expect(document.body.innerHTML).not.toMatch(/guess|the right one/);
});

test("a copy names the file it copies, and an editor can read it anyway", async () => {
  const answers: Record<string, unknown> = {
    "GET /files": {
      files: [
        doc({ id: "c", name: "notice.pdf", status: "duplicate", pages: 0, sameAs: { id: "d", name: "notice.pdf" } }),
        doc({ id: "d", name: "notice.pdf", createdAt: "2026-12-19T00:00:00Z" }),
        doc({ id: "e", name: "old.pdf", status: "duplicate", pages: 0 }),
      ],
    },
    "GET /folders": { folders: [] },
    "POST /files/c/read": new Response(null, { status: 202 }),
  };
  const sent = serve(answers);
  await show("editor");
  const copy = await screen.findByText(/Same as/);
  expect(copy.textContent).toBe("Same as notice.pdf, not read");
  expect(within(copy).getByRole("link", { name: "notice.pdf" }).getAttribute("href")).toContain("file=d");
  expect(screen.getByText("Copy of a file that was removed, not read")).toBeTruthy();
  // Two files of one name say when each came.
  expect(screen.getByText(/^added 20 Dec 2026, 5:30\sAM$/i)).toBeTruthy();
  expect(screen.getByText(/^added 19 Dec 2026, 5:30\sAM$/i)).toBeTruthy();
  // A copy is waiting for a person, not for the system: no polling.
  await new Promise((r) => setTimeout(r, 1600));
  expect(sent.filter((s) => s.call === "GET /files")).toHaveLength(1);
  await userEvent.click(screen.getByRole("button", { name: "Read notice.pdf anyway" }));
  await waitFor(() => expect(sent.some((s) => s.call === "POST /files/c/read")).toBe(true));
});

test("a viewer cannot read a copy anyway", async () => {
  serve({
    "GET /files": { files: [doc({ status: "duplicate", sameAs: { id: "x", name: "b.pdf" } })] },
    "GET /folders": { folders: [] },
  });
  await show("viewer");
  expect(await screen.findByText(/Same as/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /anyway/ })).toBeNull();
});

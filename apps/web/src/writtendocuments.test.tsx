import type { Matter, WrittenBlock, WrittenDocument } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { MadeByUs, WrittenDocumentView } from "./writtendocuments";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: React.ReactNode }) => <a href="/">{children}</a>,
  useBlocker: () => ({ status: "idle" }),
}));
beforeEach(() => {
  // jsdom lays nothing out; the editor asks where the caret is.
  Range.prototype.getClientRects = () => [] as unknown as DOMRectList;
  Range.prototype.getBoundingClientRect = () => new DOMRect();
  document.elementFromPoint = () => null;
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const matter = (role: Matter["role"] = "owner") => ({ id: "p", role, status: "active", name: "P" }) as Matter;
const source = {
  kind: "file" as const,
  passageId: "x",
  title: "memo.pdf",
  citations: [],
  decided: "",
  paragraph: 0,
  page: 2,
  quote: "returned unpaid",
};
const blocks: WrittenBlock[] = [
  {
    id: "1",
    kind: "paragraph",
    level: 0,
    runs: [{ text: "The cheque was returned unpaid." }],
    state: "sourced",
    note: "",
    confirmed: false,
    sources: [source],
  },
  {
    id: "2",
    kind: "paragraph",
    level: 0,
    runs: [{ text: "The drawer meant to cheat." }],
    state: "check",
    note: "No source was found for this.",
    confirmed: false,
    sources: [],
  },
];
const written = (over: Partial<WrittenDocument["summary"]> = {}): WrittenDocument => ({
  summary: {
    id: "d",
    title: "Cheque notice",
    ready: false,
    open: 1,
    added: false,
    mine: true,
    madeAt: "2026-12-20T00:00:00Z",
    savedAt: "2026-12-20T00:00:00Z",
    ...over,
  } as WrittenDocument["summary"],
  matterId: "p",
  version: 1,
  latest: 1,
  blocks,
});

function serve(now: WrittenDocument, status = 204) {
  const sent: { to: string; body: Record<string, unknown> }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const path = new URL(r.url).pathname.replace(/^\/api\/\w+\/v1/, "");
      if (r.method !== "GET") {
        const text = await r.text();
        sent.push({ to: `${r.method} ${path}`, body: text ? JSON.parse(text) : {} });
        return new Response(null, { status });
      }
      const body = path.endsWith("/versions")
        ? { versions: [2, 1].map((version) => ({ version, mine: true, madeAt: "2026-12-20T00:00:00Z" })) }
        : now;
      return new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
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
const button = (name: string | RegExp) => screen.getByRole<HTMLButtonElement>("button", { name });

test("a save sends every paragraph with its ID, and an open place blocks ready", async () => {
  const sent = serve(written());
  show(<WrittenDocumentView matter={matter()} documentId="d" as="panel" onClose={vi.fn()} />);
  await screen.findByRole("textbox", { name: "The document" });
  expect(screen.getByText("One place needs you before this is ready.")).toBeTruthy();
  expect(button("Mark as ready").disabled).toBe(true);
  expect(screen.getByText("Nobody else can open this, not even the matter's owner.")).toBeTruthy();
  const name = screen.getByRole("textbox", { name: "Name of the document" });
  await userEvent.clear(name);
  await userEvent.type(name, "Demand notice");
  await userEvent.click(button("Save"));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]!.to).toBe("POST /written-documents/d/versions");
  expect(sent[0]!.body).toMatchObject({ basedOn: 1, title: "Demand notice" });
  expect((sent[0]!.body.blocks as { id: string }[]).map((b) => b.id)).toEqual(["1", "2"]);
});

test("the paragraph with the caret shows its source, and a mark is settled with one click", async () => {
  const sent = serve(written());
  show(<WrittenDocumentView matter={matter()} documentId="d" as="panel" onClose={vi.fn()} />);
  const strip = await screen.findByRole("group", { name: "This paragraph" });
  expect(within(strip).getByRole("button", { name: "memo.pdf, page 2" })).toBeTruthy();
  await userEvent.click(button("Go to the first"));
  await userEvent.click(await within(strip).findByRole("button", { name: "That's right" }));
  await waitFor(() => expect(screen.queryByText(/needs you before/)).toBeNull());
  await userEvent.click(button("Save"));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect((sent[0]!.body.blocks as object[])[1]).toMatchObject({ id: "2", confirmed: true });
});

test("a save that lost to another one says so and keeps what was typed", async () => {
  serve(written(), 409);
  show(<WrittenDocumentView matter={matter()} documentId="d" as="panel" onClose={vi.fn()} />);
  await screen.findByRole("textbox", { name: "The document" });
  const name = screen.getByRole<HTMLInputElement>("textbox", { name: "Name of the document" });
  await userEvent.type(name, " two");
  await userEvent.click(button("Save"));
  expect(await screen.findByText(/There is a newer version/)).toBeTruthy();
  expect(name.value).toBe("Cheque notice two");
  expect(button("Save").disabled).toBe(false);
});

test("leaving with unsaved words asks first", async () => {
  serve(written());
  const onClose = vi.fn();
  show(<WrittenDocumentView matter={matter()} documentId="d" as="panel" onClose={onClose} />);
  await screen.findByRole("textbox", { name: "The document" });
  await userEvent.type(screen.getByRole("textbox", { name: "Name of the document" }), "x");
  await userEvent.click(button("Close document"));
  expect(onClose).not.toHaveBeenCalled();
  await userEvent.click(button("Go on writing"));
  await userEvent.click(button("Close document"));
  await userEvent.click(button("Leave without saving"));
  expect(onClose).toHaveBeenCalled();
});

test("adding to the matter is asked twice, and a viewer only reads", async () => {
  const sent = serve(written());
  show(<WrittenDocumentView matter={matter()} documentId="d" as="panel" onClose={vi.fn()} />);
  await userEvent.click(await screen.findByRole("button", { name: "Add to the matter" }));
  expect(sent).toHaveLength(0);
  await userEvent.click(button("Add it"));
  await waitFor(() => expect(sent.map((x) => x.to)).toEqual(["POST /written-documents/d/add"]));
  cleanup();
  serve(written({ added: true, mine: false }));
  show(<WrittenDocumentView matter={matter("viewer")} documentId="d" as="page" />);
  expect(await screen.findByText("The cheque was returned unpaid.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: /Save|ready|Add/ })).toBeNull();
  expect(button("Download, as Word")).toBeTruthy();
});

test("the folder says which documents are for you only", () => {
  show(<MadeByUs matterId="p" all={[written().summary, written({ id: "e", title: "Reply", added: true }).summary]} />);
  const [mine, shared] = screen.getAllByRole("listitem");
  expect(within(mine!).getByText("For you only")).toBeTruthy();
  expect(within(shared!).queryByText("For you only")).toBeNull();
});

import type { Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { SourcePanel } from "./thread";
import { FilePage, placeFrom } from "./viewer";

type Told = { page: number; cited?: string };
const pdf = vi.hoisted(() => ({ drawn: [] as Told[], closed: 0, hasText: true, marked: true }));
vi.mock("./pdf", () => ({
  openPdf: async () => ({
    pages: 9,
    close: () => {
      pdf.closed++;
    },
    sheet: async (page: number, _width: number, cited?: string) => {
      pdf.drawn.push({ page, cited });
      const element = document.createElement("div");
      element.textContent = `picture of page ${page}`;
      return { element, hasText: pdf.hasText, marked: pdf.marked };
    },
  }),
}));
beforeEach(() => {
  Object.assign(pdf, { drawn: [], closed: 0, hasText: true, marked: true });
  vi.stubGlobal("scrollTo", vi.fn());
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const matter: Matter = {
  id: "p",
  clientId: "c",
  clientName: "C",
  name: "Matter",
  kind: "contract",
  status: "active",
  role: "viewer",
  opposingParty: "",
  court: "",
  caseNumber: "",
  clientGoal: "",
  practiceAreas: [],
  matterNumber: "",
  description: "",
  ourSide: "",
};
const cited = { passageId: "x", fileId: "d", name: "lease.pdf", page: 4, text: "on sixty days notice" };
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

function open(
  at: string,
  { kind = "pdf", file = "%PDF", link = 200 }: { kind?: string; file?: string; link?: number } = {},
) {
  const fetched: { url: string; init?: RequestInit }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request | string, init?: RequestInit) => {
      const url = typeof r === "string" ? r : new URL(r.url).pathname;
      fetched.push({ url, init });
      if (url.startsWith("http://storage")) return new Response(file);
      if (url.endsWith("/link"))
        return json(
          link === 200 ? { url: "http://storage/for-a-minute", kind, name: "lease.pdf" } : { error: "not found" },
          link,
        );
      if (url.endsWith("/files")) return json({ files: [] });
      if (url.endsWith("/file-relations")) return json({ relations: [] });
      return json(url.includes("/passages/") ? cited : matter);
    }),
  );
  const root = createRootRoute(),
    page = createRoute({
      getParentRoute: () => root,
      path: "/matters/$matterId/file",
      component: FilePage,
      validateSearch: placeFrom,
    });
  const panel = createRoute({
    getParentRoute: () => root,
    path: "/panel",
    component: () => (
      <SourcePanel
        matterId="p"
        onClose={vi.fn()}
        source={{ kind: "file", passageId: "x", title: "lease.pdf", citations: [], decided: "", paragraph: 0, page: 4 }}
      />
    ),
  });
  const history = createMemoryHistory({ initialEntries: [at] });
  const router = createRouter({ routeTree: root.addChildren([page, panel]), history });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );
  return { fetched, history };
}

test("a cited passage opens its file at its page, with the words to mark", async () => {
  const { fetched } = open("/matters/p/file?passage=x");
  expect(await screen.findByText("picture of page 4")).toBeTruthy();
  expect(pdf.drawn.at(-1)).toEqual({ page: 4, cited: "on sixty days notice" });
  await waitFor(() => expect(screen.queryByRole("status")).toBeNull()); // "Drawing the page…" goes just after the picture appears
  const got = fetched.find((f) => f.url.startsWith("http://storage"));
  expect(got?.init).toMatchObject({ credentials: "omit", referrerPolicy: "no-referrer" });
});

test("a link can name any page, and turning the page keeps the address right", async () => {
  const { history } = open("/matters/p/file?file=d&page=7");
  expect(await screen.findByText("picture of page 7")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Next page" }));
  expect(await screen.findByText("picture of page 8")).toBeTruthy();
  expect(history.location.search).toContain("page=8");
  const box = screen.getByLabelText("Page");
  await userEvent.clear(box);
  await userEvent.type(box, "2{Enter}");
  expect(await screen.findByText("picture of page 2")).toBeTruthy();
  expect(pdf.drawn.every((d) => d.cited === undefined)).toBe(true);
});

test("a page that is past the end opens the last one", async () => {
  open("/matters/p/file?file=d&page=400");
  expect(await screen.findByText("picture of page 9")).toBeTruthy();
});

test("a scan shows the page and the words beside it", async () => {
  Object.assign(pdf, { hasText: false, marked: false });
  open("/matters/p/file?passage=x");
  expect(await screen.findByText("picture of page 4")).toBeTruthy();
  await waitFor(() =>
    expect(screen.getByRole("status").textContent).toMatch(/This page is a scan.*on sixty days notice/),
  );
});

test("a Word file is only ever text, with the cited words marked", async () => {
  const text = 'Ends on sixty\ndays notice. <img src="http://elsewhere.example/x.png"><script>alert(1)</script>';
  open("/matters/p/file?passage=x", { kind: "text", file: JSON.stringify({ pages: [{ number: 1, text }] }) });
  await waitFor(() => expect(document.querySelector("mark")?.textContent).toBe("on sixty\ndays notice"));
  expect(document.querySelector("article img, article script")).toBeNull();
  expect(document.querySelector("article")?.textContent).toContain("<img src=");
});

test("a file that may not be opened says so, and nothing is fetched", async () => {
  const { fetched } = open("/matters/p/file?file=d", { link: 404 });
  expect(await screen.findByText(/isn't here, or you don't have access/)).toBeTruthy();
  expect(fetched.some((f) => f.url.startsWith("http://storage"))).toBe(false);
});

test("leaving closes the file", async () => {
  open("/matters/p/file?file=d");
  await screen.findByText("picture of page 1");
  cleanup();
  expect(pdf.closed).toBe(1);
});

test("the source panel links to the cited page", async () => {
  open("/panel");
  expect((await screen.findByRole("link", { name: "Open the file at page 4" })).getAttribute("href")).toBe(
    "/matters/p/file?passage=x",
  );
});

const scanned = (number: number) =>
  JSON.stringify({
    pages: [
      {
        number,
        method: "ocr",
        text: "Schedule of looms\nNo. | Date | Amount\n1 | 05/08/2017 | 58,77,610.65\n2 | | 44,29,392.16\nSigned at Jaipur",
        tables: [{ line: 1, rows: 3 }],
      },
    ],
  });

test.each([
  ["pdf", 4],
  ["image", 1],
])("a table on a scanned %s is shown as cells", async (kind, page) => {
  URL.createObjectURL = () => "blob:photo";
  URL.revokeObjectURL = vi.fn();
  open(`/matters/p/file?file=d&page=${page}`, { kind, file: scanned(page) });
  await userEvent.click(await screen.findByRole("button", { name: "Transcription" }));
  const cells = (await screen.findAllByRole("cell")).map((c) => c.textContent);
  expect(cells).toEqual(["No.", "Date", "Amount", "1", "05/08/2017", "58,77,610.65", "2", "", "44,29,392.16"]);
  expect(screen.getByText(/Schedule of looms/)).toBeTruthy();
  expect(screen.getByText(/Signed at Jaipur/)).toBeTruthy();
  // Zoom is for the drawn page of a PDF; a photo has none.
  expect(!!screen.queryByRole("button", { name: "Larger" })).toBe(kind === "pdf");
});

test("cited words that run into a table mark only the rows they are in", async () => {
  const text = "Notice\nCrates | 40 | on sixty\ndays notice | 12 | Seals\nBolts | 9 | nothing\nSigned";
  const file = JSON.stringify({ pages: [{ number: 4, method: "ocr", text, tables: [{ line: 1, rows: 3 }] }] });
  open("/matters/p/file?passage=x", { file });
  await userEvent.click(await screen.findByRole("button", { name: "Transcription" }));
  const rows = await screen.findAllByRole("row");
  await waitFor(() => expect(rows.map((r) => r.className !== "")).toEqual([true, true, false]));
});

test("the related files open beside the page, and the address keeps them open", async () => {
  const { history } = open("/matters/p/file?file=d&page=2");
  const button = await screen.findByRole("button", { name: /^Related files/ });
  expect(screen.queryByText(/and the words that say so/)).toBeNull();
  await userEvent.click(button);
  expect(await screen.findByText(/and the words that say so/)).toBeTruthy();
  expect(history.location.search).toContain("page=2&related=true");
  await userEvent.click(button);
  await waitFor(() => expect(screen.queryByText(/and the words that say so/)).toBeNull());
  expect(placeFrom({ file: "d", related: "yes" }).related).toBeUndefined();
});

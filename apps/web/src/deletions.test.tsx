import type { DeletionRecord, Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { DeleteMatter, Deletions, FilesInTrash, Holds, MattersInTrash, TrashFile } from "./deletions";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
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
const matter: Matter = {
  id: "p",
  clientId: "c",
  clientName: "C",
  name: "Mill dispute",
  kind: "contract",
  status: "active",
  role: "owner",
  opposingParty: "",
  court: "",
  caseNumber: "",
  clientGoal: "",
  practiceAreas: [],
  matterNumber: "",
  description: "",
  ourSide: "",
};
const record = (to: Partial<DeletionRecord>): DeletionRecord => ({
  id: "d",
  state: "asked",
  isFile: false,
  matter: "Mill dispute",
  client: "Mills",
  askedBy: "Asha",
  askedAt: "2026-12-20T10:00:00Z",
  mine: false,
  held: false,
  counts: {},
  ...to,
});

test("deleting a file says what happens, asks first, and explains a legal hold", async () => {
  const sent = serve({}, 409);
  show(<TrashFile matterId="p" id="f" name="notice.pdf" />);
  await userEvent.click(screen.getByRole("button", { name: "Delete notice.pdf" }));
  expect(sent).toEqual([]);
  expect(screen.getByText(/can be brought back/)).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Put in the trash" }));
  expect((await screen.findByRole("alert")).textContent).toMatch(/legal hold applies/);
  expect(sent).toEqual(["PUT /matters/p/trash/f"]);
});

test("files and matters in the trash can be brought back, and an empty trash shows nothing", async () => {
  const sent = serve({
    "/matters/p/trash": {
      files: [
        {
          id: "f",
          name: "notice.pdf",
          trashedBy: "Asha",
          trashedAt: "2026-12-20T10:00:00Z",
          eraseAfter: "2027-01-19T10:00:00Z",
        },
      ],
    },
    "/trash": { matters: [{ id: "m", name: "Old case", clientName: "Mills", eraseAfter: "2027-01-19T10:00:00Z" }] },
  });
  show(
    <>
      <FilesInTrash matterId="p" canEdit />
      <MattersInTrash />
    </>,
  );
  await userEvent.click(await screen.findByRole("button", { name: "Bring back notice.pdf" }));
  await userEvent.click(await screen.findByRole("button", { name: "Bring back Old case" }));
  await waitFor(() => expect(sent).toEqual(["DELETE /matters/p/trash/f", "DELETE /trash/m"]));
  cleanup();
  serve({ "/matters/p/trash": { files: [] }, "/trash": { matters: [] } });
  const { container } = show(
    <>
      <FilesInTrash matterId="p" canEdit />
      <MattersInTrash />
    </>,
  );
  await waitFor(() => expect(vi.mocked(fetch)).toHaveBeenCalledTimes(2));
  expect(container.textContent).toBe("");
});

test("an owner asks, and a hold takes the choice away", async () => {
  const sent = serve({ "/matters/p/deletion": { held: false, trashDays: 30 } });
  show(<DeleteMatter matter={matter} />);
  await userEvent.click(await screen.findByRole("button", { name: "Ask to delete" }));
  await userEvent.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Ask to delete" }));
  await waitFor(() => expect(sent).toEqual(["PUT /matters/p/deletion"]));
  cleanup();
  serve({ "/matters/p/deletion": { held: true, trashDays: 30 } });
  show(<DeleteMatter matter={matter} />);
  expect(await screen.findByText(/cannot be deleted/)).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
});

test("an admin decides about others' requests, never their own, and sees the records", async () => {
  const sent = serve({
    "/deletions": {
      trashDays: 30,
      deletions: [
        record({}),
        record({ id: "own", matter: "My case", mine: true }),
        record({
          id: "e",
          state: "erased",
          matter: "Gone case",
          decidedBy: "Boss",
          erasedAt: "2026-12-01T10:00:00Z",
          counts: { files: 1, passages: 1200, stored: 3, work: 40 },
        }),
      ],
    },
  });
  show(<Deletions />);
  expect(await screen.findByText(/1 file, 1,200 passages, 3 stored copies and 40 records of work/)).toBeTruthy();
  expect(within(screen.getByText("My case").closest("li")!).queryByRole("button")).toBeNull();
  const line = within(screen.getByText("Mill dispute").closest("li")!);
  await userEvent.click(line.getByRole("button", { name: "Approve" }));
  expect(sent).toEqual([]);
  await userEvent.click(line.getByRole("button", { name: "Approve deleting" }));
  await waitFor(() => expect(sent).toEqual(['POST /deletions/d {"approve":true}']));
});

test("the admin who asked to lift a hold cannot confirm it", async () => {
  const hold = {
    id: "h",
    name: "Mills",
    clientName: "Mills",
    clientId: "c",
    reason: "a court ordered it",
    placedBy: "Boss",
    placedAt: "2026-12-20T10:00:00Z",
    mine: false,
  };
  const sent = serve({
    "/legal-holds": {
      holds: [
        { ...hold, liftAskedBy: "Boss", mine: true },
        { ...hold, id: "i", name: "Other", liftAskedBy: "Asha" },
      ],
    },
  });
  show(<Holds />);
  expect(
    within((await screen.findByText("Waits for another admin to confirm")).closest("li")!).queryByRole("button"),
  ).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Confirm lifting the hold on Other" }));
  await waitFor(() => expect(sent).toEqual(["DELETE /legal-holds/i"]));
});

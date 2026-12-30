import type { Matter, MatterFile } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { AskBox, type Asked } from "./ask";
import { matching, mentioned } from "./sources";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const file = (id: string, name: string, over: Partial<MatterFile> = {}) =>
  ({ id, name, title: "", status: "ready", docType: "", ...over }) as MatterFile;
const all = [
  file("f1", "lease.pdf", { folderId: "d1", docType: "contract" }),
  file("f2", "rent notice.pdf", { folderId: "d1" }),
  file("f3", "photo.jpg"),
  file("f4", "late scan.pdf", { status: "indexing" }),
];

const skills = [{ id: "s1", name: "Reply to a notice", text: "Answer each point.", format: "", fromMatter: false }];
const firm = [{ id: "s2", name: "Rent notice", about: "", hasFormat: true }];

function show(clearer: object = { outcome: "clearer", text: "Is the lease still in force?" }) {
  const asked: Asked[] = [];
  const paths: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const path = new URL(r.url).pathname;
      paths.push(path);
      const body = path.endsWith("/files")
        ? { files: all }
        : path.endsWith("/skills")
          ? { skills, firm, most: 50 }
          : path.endsWith("/folders")
            ? { folders: [{ id: "d1", name: "Lease papers" }] }
            : path.endsWith("/threads")
              ? {
                  threads: [
                    { id: "t1", title: "When did the lease end?" },
                    { id: "here", title: "The lease now" },
                  ],
                }
              : clearer;
      return new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <AskBox
        label="Ask"
        busy={false}
        error={null}
        matter={{ id: "m" } as Matter}
        threadId="here"
        onAsk={async (a) => void asked.push(a)}
      />
    </QueryClientProvider>,
  );
  return { asked, paths };
}
const box = () => screen.getByLabelText("Ask") as HTMLTextAreaElement;

test("a folder ticks its files, and the next question starts from every file again", async () => {
  const { asked } = show();
  await userEvent.click(screen.getByRole("button", { name: "Sources: every file" }));
  await userEvent.click(await screen.findByRole("checkbox", { name: /Lease papers/ }));
  await userEvent.click(screen.getByRole("checkbox", { name: "photo.jpg" }));
  await userEvent.click(screen.getByRole("checkbox", { name: "lease.pdf" }));
  expect(screen.queryByRole("checkbox", { name: "late scan.pdf" })).toBeNull();
  expect(screen.getByText(/1 file can't be chosen/)).toBeTruthy();
  expect(screen.getByRole("button", { name: "Sources: 2 files" })).toBeTruthy();
  await userEvent.selectOptions(screen.getByLabelText(/Length/), "short");
  await userEvent.type(box(), "Who signed?{enter}");
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]).toMatchObject({ text: "Who signed?", fileIds: ["f2", "f3"], length: "short", readThreads: [] });
  expect(screen.getByRole("button", { name: "Sources: every file" })).toBeTruthy();
});

test("the search box narrows files and folders", async () => {
  show();
  await userEvent.click(screen.getByRole("button", { name: "Sources: every file" }));
  await screen.findByRole("checkbox", { name: "photo.jpg" });
  await userEvent.type(screen.getByLabelText("Search files and folders"), "notice");
  expect(screen.getAllByRole("checkbox")).toHaveLength(1);
});

test("an @ names a file with the keyboard, and Enter does not send the question", async () => {
  const { asked } = show();
  await userEvent.type(box(), "What does @rent");
  await screen.findByRole("option", { name: /rent notice\.pdf/ });
  await userEvent.keyboard("{Enter}");
  expect(asked).toHaveLength(0);
  expect(box().value).toBe("What does “rent notice.pdf” ");
  await userEvent.keyboard("say?{Enter}");
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]).toMatchObject({ text: "What does “rent notice.pdf” say?", fileIds: ["f2"] });
});

test("an @ names another thread, never the open one, and it can be left out again", async () => {
  const { asked } = show();
  await userEvent.type(box(), "As in @lease");
  const list = await screen.findByRole("listbox");
  await within(list).findByRole("option", { name: /When did the lease end/ });
  expect(within(list).queryByText("The lease now")).toBeNull();
  await userEvent.click(within(list).getByRole("option", { name: /When did the lease end/ }));
  await userEvent.type(box(), "who paid?{Enter}");
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]).toMatchObject({ readThreads: ["t1"], fileIds: [] });

  await userEvent.type(box(), "@when");
  await userEvent.click(await screen.findByRole("option", { name: /When did the lease end/ }));
  await userEvent.click(screen.getByRole("button", { name: "Leave out When did the lease end?" }));
  await userEvent.type(box(), "again{Enter}");
  await waitFor(() => expect(asked).toHaveLength(2));
  expect(asked[1]!.readThreads).toEqual([]);
});

test("law only sends no files", async () => {
  const { asked } = show();
  await userEvent.click(screen.getByRole("button", { name: "Sources: every file" }));
  await userEvent.click(await screen.findByRole("checkbox", { name: "photo.jpg" }));
  await userEvent.selectOptions(screen.getByLabelText("Look in"), "law");
  expect(screen.queryByText("Read only")).toBeNull();
  await userEvent.type(box(), "Notice period?{Enter}");
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]!.fileIds).toBeUndefined();
});

test("a clearer wording changes nothing until it is taken", async () => {
  const { asked, paths } = show();
  await userEvent.type(box(), "lease still ok or not");
  await userEvent.click(screen.getByRole("button", { name: "Make my question clearer" }));
  expect(await screen.findByText("Is the lease still in force?")).toBeTruthy();
  expect(paths).toContain("/api/research/v1/matters/m/clearer-question");
  expect(box().value).toBe("lease still ok or not");
  await userEvent.click(screen.getByRole("button", { name: "Keep mine" }));
  expect(screen.queryByText("Is the lease still in force?")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Make my question clearer" }));
  await userEvent.click(await screen.findByRole("button", { name: "Use this" }));
  expect(box().value).toBe("Is the lease still in force?");
  expect(asked).toHaveLength(0);
});

test("it says so when there is no better wording", async () => {
  show({ outcome: "same", text: "" });
  await userEvent.type(box(), "Who signed?");
  await userEvent.click(screen.getByRole("button", { name: "Make my question clearer" }));
  expect(await screen.findByText(/no clearer wording/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Use this" })).toBeNull();
});

test("an @ counts only at the start of a word", () => {
  expect(mentioned("see @lea")).toBe("lea");
  expect(mentioned("@")).toBe("");
  expect(mentioned("write to asha@example")).toBeUndefined();
  expect(mentioned("see @lease\nand")).toBeUndefined();
  expect(matching("scan", all, [])).toEqual([]); // it has not been read
});

test("a slash at the start runs a skill, with or without more words", async () => {
  const { asked } = show();
  await userEvent.type(box(), "/not");
  const list = await screen.findByRole("listbox", { name: "Skills" });
  expect(within(list).getAllByRole("option")).toHaveLength(2);
  expect(within(list).getByRole("option", { name: /Reply to a notice.*My skill/ })).toBeTruthy();
  await userEvent.keyboard("{enter}");
  expect(box().value).toBe("");
  expect(screen.getByRole("button", { name: "Leave out Reply to a notice" })).toBeTruthy();
  expect((screen.getByLabelText("How to answer") as HTMLSelectElement).value).toBe("quick");
  await userEvent.type(box(), "{enter}"); // nothing typed: its name says what was asked
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]).toMatchObject({ text: "Reply to a notice", skillId: "s1", work: false });
  // The next question runs none.
  expect(screen.queryByRole("button", { name: "Leave out Reply to a notice" })).toBeNull();
  await userEvent.type(box(), "Was it late?{enter}");
  await waitFor(() => expect(asked).toHaveLength(2));
  expect(asked[1]!.skillId).toBeUndefined();
});

test("a skill with a format writes a document", async () => {
  const { asked } = show();
  await userEvent.type(box(), "/rent");
  await userEvent.click(await screen.findByRole("option", { name: /Rent notice.*Firm skill/ }));
  await userEvent.type(box(), "for March{enter}");
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]).toMatchObject({ text: "for March", skillId: "s2", work: true, kind: "document" });
  // The next question is asked the way the lawyer had chosen before.
  await waitFor(() => expect((screen.getByLabelText("How to answer") as HTMLSelectElement).value).toBe("quick"));
  await userEvent.type(box(), "/rent");
  await userEvent.click(await screen.findByRole("option", { name: /Rent notice/ }));
  await userEvent.click(screen.getByRole("button", { name: "Leave out Rent notice" }));
  expect((screen.getByLabelText("How to answer") as HTMLSelectElement).value).toBe("quick");
});

test("the list of skills closes with Escape and after sending", async () => {
  const { asked } = show();
  await userEvent.type(box(), "/zebra");
  expect(await screen.findByText(/No skill has this name/)).toBeTruthy();
  await userEvent.keyboard("{Escape}");
  expect(screen.queryByText(/No skill has this name/)).toBeNull();
  await userEvent.type(box(), "s");
  expect(await screen.findByText(/No skill has this name/)).toBeTruthy();
  await userEvent.keyboard("{enter}");
  await waitFor(() => expect(asked).toHaveLength(1));
  await waitFor(() => expect(screen.queryByText(/No skill has this name/)).toBeNull());
});

test("a slash inside the words is only a slash", async () => {
  const { paths } = show();
  await userEvent.type(box(), "Was 3/4 paid and/or due?");
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(paths.some((p) => p.endsWith("/skills"))).toBe(false);
});

test("a name no skill has says so, and the words can still be sent", async () => {
  const { asked } = show();
  await userEvent.type(box(), "/zebra");
  expect(await screen.findByText(/No skill has this name/)).toBeTruthy();
  await userEvent.keyboard("{Escape}{enter}");
  await waitFor(() => expect(asked).toHaveLength(1));
  expect(asked[0]).toMatchObject({ text: "/zebra" });
});

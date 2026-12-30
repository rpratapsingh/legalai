import type { Skill } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { Skills } from "./skills";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const skill = (over: Partial<Skill> = {}): Skill => ({
  id: "s1",
  name: "Reply to a notice",
  text: "Answer each point.",
  format: "",
  fromMatter: false,
  ...over,
});

function show(skills: Skill[], { most = 50, status = 204, hindi = false } = {}) {
  const sent: { call: string; body: Record<string, unknown> }[] = [];
  const answers: Record<string, unknown> = {
    "/skills": { skills, firm: [{ id: "f1", name: "Rent notice", about: "For tenants", hasFormat: true }], most },
    "/matters": { matters: [{ id: "m", name: "Loom dispute", clientName: "Mehta Looms" }] },
    "/matters/m/files": {
      files: [
        { id: "w", name: "notice.docx", status: "ready" },
        { id: "p", name: "scan.pdf", status: "ready" },
      ],
    },
    "/matters/m/files/w/format": {
      text: "To [[name 1]],\nYou owe [[amount]].",
      names: 1,
      dates: 2,
      amounts: 1,
      numbers: 0,
      hindi,
    },
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const path = new URL(r.url).pathname.split("/v1")[1]!;
      if (r.method === "GET") return Response.json(answers[path] ?? {});
      sent.push({ call: `${r.method} ${path}`, body: r.method === "DELETE" ? {} : await r.json() });
      return new Response(status === 204 ? null : "{}", { status });
    }),
  );
  const root = createRootRoute({ component: Skills });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <RouterProvider
        router={createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ["/"] }) }) as never}
      />
    </QueryClientProvider>,
  );
  return sent;
}
const button = (name: string | RegExp) => screen.getByRole("button", { name }) as HTMLButtonElement;

test("a format from a file must be read before it is saved", async () => {
  const sent = show([]);
  await userEvent.click(await screen.findByRole("button", { name: "New skill" }));
  await userEvent.type(screen.getByLabelText("Name"), "Notice");
  await userEvent.type(screen.getByLabelText("What to do"), "Write a notice.");
  expect(button("Save").disabled).toBe(false);
  await userEvent.click(button("Take the format from a Word file"));
  await userEvent.selectOptions(await screen.findByLabelText("Matter"), "m");
  await screen.findByRole("option", { name: "notice.docx" });
  expect(screen.queryByRole("option", { name: "scan.pdf" })).toBeNull();
  await userEvent.selectOptions(screen.getByLabelText("File"), "w");
  await userEvent.click(button("Use its wording"));
  expect(await screen.findByText(/1 name, 2 dates, 1 amount and 0 other numbers/)).toBeTruthy();
  expect(button("Save").disabled).toBe(true);
  await userEvent.click(screen.getByRole("checkbox", { name: /I read it/ }));
  expect(button("Save").disabled).toBe(false);
  // Words changed after that have to be read again.
  await userEvent.type(screen.getByLabelText(/Format to follow/), " Mehta");
  expect(button("Save").disabled).toBe(true);
  await userEvent.click(screen.getByRole("checkbox", { name: /I read it/ }));
  await userEvent.click(button("Save"));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0]!.call).toMatch(/^PUT \/skills\//);
  expect(sent[0]!.body).toEqual({
    name: "Notice",
    text: "Write a notice.",
    format: "To [[name 1]],\nYou owe [[amount]]. Mehta",
    fromMatter: true,
  });
});

test("a file with Hindi gets a stronger warning", async () => {
  show([skill()], { hindi: true });
  await userEvent.click(await screen.findByRole("button", { name: "Change Reply to a notice" }));
  await userEvent.click(button("Take the format from a Word file"));
  await userEvent.selectOptions(await screen.findByLabelText("Matter"), "m");
  await screen.findByRole("option", { name: "notice.docx" });
  await userEvent.selectOptions(screen.getByLabelText("File"), "w");
  await userEvent.click(button("Use its wording"));
  expect(await screen.findByText(/This file holds Hindi/)).toBeTruthy();
});

test("sharing says who reads it, and only a click sends it", async () => {
  const sent = show([skill({ format: "Re: [[subject]]", fromMatter: true })]);
  await userEvent.click(await screen.findByRole("button", { name: "Share Reply to a notice with the firm" }));
  expect(screen.getByText(/library approvers will read it/)).toBeTruthy();
  expect(screen.getByText(/comes from a file of a matter/)).toBeTruthy();
  expect(sent).toHaveLength(0);
  await userEvent.click(button("Send it for approval"));
  await waitFor(() => expect(sent.map((s) => s.call)).toEqual(["POST /skills/s1/share"]));
});

test("each skill says how its copy for the firm stands", async () => {
  show([
    skill({ id: "a", name: "A", shared: { state: "suggested", changed: false, live: false } }),
    skill({ id: "b", name: "B", shared: { state: "approved", changed: true, live: true } }),
    skill({ id: "c", name: "C", shared: { state: "refused", changed: false, live: true } }),
    skill({ id: "d", name: "D", shared: { state: "approved", changed: false, live: false } }),
  ]);
  expect(await screen.findByText("Waiting for approval")).toBeTruthy();
  expect(screen.getAllByText("Shared with the firm")).toHaveLength(1);
  expect(screen.getAllByText("An earlier version is shared")).toHaveLength(1);
  expect(screen.getByText("Retired by the firm")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Share A with the firm" })).toBeNull();
  expect(button("Share B with the firm")).toBeTruthy();
  expect(button("Share C with the firm")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Rent notice" })).toBeTruthy();
});

test("deleting asks first, and a name used twice is explained", async () => {
  const sent = show([skill()], { status: 409 });
  await userEvent.click(await screen.findByRole("button", { name: "Delete Reply to a notice" }));
  expect(sent).toHaveLength(0);
  await userEvent.click(button("Cancel"));
  await userEvent.click(button("Change Reply to a notice"));
  await userEvent.click(button("Save"));
  expect((await screen.findByRole("alert")).textContent).toMatch(/another skill with this name/);
});

test("at the most there is no way to add another", async () => {
  show([skill()], { most: 1 });
  expect(await screen.findByText(/You can keep 1/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "New skill" })).toBeNull();
});

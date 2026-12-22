import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { ProposedDraftCard, ProposedReviewCard } from "./proposed";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: React.ReactNode }) => <a href="/">{children}</a>,
}));
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const show = (what: React.ReactNode) =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {what}
    </QueryClientProvider>,
  );
function nothingMadeYet() {
  const sent: { to: string; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      if (r.method === "POST") {
        sent.push({ to: new URL(r.url).pathname, body: await r.json() });
        return new Response(null, { status: 204 });
      }
      return new Response(JSON.stringify({ error: "not found" }), {
        status: 404,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
  return sent;
}

test("a proposed draft is made by a click, and then opens", async () => {
  const sent = nothingMadeYet();
  const draft = { id: "s1", title: "To the tenant", templateId: "t", template: "Rent notice", files: [] };
  show(<ProposedDraftCard projectId="p" draft={draft} canEdit />);
  const button = await screen.findByRole("button", { name: "Make this draft" });
  expect(sent).toHaveLength(0);
  await userEvent.click(button);
  expect(await screen.findByText("Open the draft")).toBeTruthy();
  expect(sent).toEqual([
    { to: "/api/agents/v1/projects/p/drafts", body: { id: "s1", title: "To the tenant", templateId: "t" } },
  ]);
});

test("a proposed review starts by a click, and a viewer cannot start it", async () => {
  const sent = nothingMadeYet();
  const review = { id: "s2", file: { id: "f", name: "supply.docx" }, playbookId: "b", playbook: "Buyer" };
  show(<ProposedReviewCard projectId="p" review={review} canEdit={false} />);
  await screen.findByText("Proposed contract review");
  expect(screen.queryByRole("button")).toBeNull();
  cleanup();
  show(<ProposedReviewCard projectId="p" review={review} canEdit />);
  await userEvent.click(await screen.findByRole("button", { name: "Start this review" }));
  expect(await screen.findByText("Open the review")).toBeTruthy();
  expect(sent[0]!.body).toEqual({ id: "s2", documentId: "f", playbookId: "b" });
});

import type { Usage } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { jobName, ModelUsage, UsageWarning } from "./usage";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const line = (name: string, tokens: number, client = "") => ({ name, client, restricted: false, calls: 1, tokens });
const usage = (to: Partial<Usage> = {}): Usage => ({
  month: "2026-12",
  tokens: 1234567,
  thisMonth: 1234567,
  jobs: [line("research_answer", 1234560), line("brand_new_job", 7)],
  people: [line("Asha", 1234567)],
  matters: [line("Mill dispute", 1234567, "Mills")],
  ...to,
});
function serve(answer: Usage) {
  const sent: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      if (r.method !== "GET") {
        sent.push(await r.text());
        return new Response(null, { status: 204 });
      }
      sent.push(new URL(r.url).search);
      return new Response(JSON.stringify(answer), { headers: { "Content-Type": "application/json" } });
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

test("usage is added up in plain words, and a limit can be set and removed", async () => {
  const sent = serve(usage());
  show(<ModelUsage />);
  expect(await screen.findByText("Answers")).toBeTruthy();
  expect(screen.getByText("Brand new job")).toBeTruthy();
  expect(screen.getAllByText("12,34,567").length).toBeGreaterThan(1); // as India writes it
  expect(screen.getByText("<1%")).toBeTruthy();
  const box = screen.getByLabelText(/Monthly limit/);
  await userEvent.type(box, "2,000,000");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(sent).toContain('{"tokens":2000000}'));
  await userEvent.clear(box);
  await userEvent.type(box, "lots");
  expect(screen.getByRole("alert").textContent).toMatch(/whole number/);
});

test("the warning starts at 80% and says what happens at 100%", async () => {
  for (const [used, words] of [
    [79, null],
    [80, /80% of its limit/],
    [100, /New questions and tasks are refused/],
  ] as const) {
    serve(usage({ thisMonth: used, limit: 100 }));
    const { container } = show(<UsageWarning onOpen={() => {}} />);
    if (words) expect(await screen.findByText(words)).toBeTruthy();
    else {
      await waitFor(() => expect(fetch).toHaveBeenCalled());
      expect(container.textContent).toBe("");
    }
    cleanup();
  }
});

test("every kind of work has a readable name", () => expect(jobName("query_rewrite")).toBe("Query rewrite"));

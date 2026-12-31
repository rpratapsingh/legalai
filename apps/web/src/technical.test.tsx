import type { TechnicalQuestion, TechnicalTask, WorkStage } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { Technical } from "./technical";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const stage = (to: Partial<WorkStage> = {}): WorkStage => ({
  job: "research_answer",
  provider: "p",
  model: "big",
  calls: 2,
  failed: 0,
  repeats: 0,
  inputTokens: 120000,
  outputTokens: 300,
  cachedTokens: 0,
  ms: 4000,
  dollars: 0,
  unpriced: 2,
  ...to,
});
const base = { person: "Asha", matter: "Mill dispute", client: "Mills", restricted: false, removed: 0 };
const question = (id: string, to: Partial<TechnicalQuestion> = {}): TechnicalQuestion => ({
  ...base,
  id,
  at: "2026-12-30T06:00:00Z",
  finishedAt: "2026-12-30T06:01:15Z",
  state: "answered",
  retried: false,
  stages: [stage()],
  ...to,
});
const task: TechnicalTask = {
  ...base,
  id: "t",
  at: "2026-12-30T06:00:00Z",
  finishedAt: "2026-12-30T07:00:00Z",
  state: "answered",
  waitedSeconds: 3000,
  turns: 4,
  repaired: 2,
  tools: [
    { tool: "search_files", calls: 5, failed: 1 },
    { tool: "unknown", calls: 1, failed: 1 },
  ],
  stages: [stage({ dollars: 0.5, unpriced: 0 }), stage({ job: "claim_support", dollars: 0.25, unpriced: 1 })],
};
function serve(answers: Record<string, unknown>) {
  const asked: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const url = new URL(r.url);
      asked.push(url.pathname.split("/v1")[1]! + url.search);
      return new Response(JSON.stringify(answers[url.pathname.split("/v1")[1]!]), {
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
  return asked;
}
const show = () =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <Technical />
    </QueryClientProvider>,
  );

test("a question shows its figures, a walled matter shows no name, and a missing price is said", async () => {
  const asked = serve({
    "/technical/questions": {
      questions: [
        question("a", { retried: true, removed: 1 }),
        question("b", {
          matter: "",
          client: "",
          restricted: true,
          state: "running",
          finishedAt: undefined,
          stages: [],
        }),
      ],
      more: true,
      figures: true,
    },
  });
  show();
  const first = (await screen.findByText("Mill dispute, Mills")).closest("tr")!;
  expect(first.textContent).toContain("1 min 15 s");
  expect(first.textContent).toContain("written again, 1 paragraph left out");
  expect(first.textContent).toContain("1,20,000 · 300");
  expect(first.textContent).toContain("No price set");
  expect(screen.getByText("A restricted matter")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Show older" }));
  await waitFor(() => expect(asked).toContain("/technical/questions?before=b"));
  await userEvent.selectOptions(screen.getByLabelText("State"), "failed");
  await waitFor(() => expect(asked).toContain("/technical/questions?state=failed"));
  expect(screen.queryByRole("option", { name: "Working" })).toBeNull();
});

test("a longer task opens by stage, model and tool, and leaves out the time it waited", async () => {
  serve({
    "/technical/questions": { questions: [], more: false, figures: true },
    "/technical/tasks": { tasks: [task], more: false, figures: true },
  });
  show();
  await userEvent.click(screen.getByRole("button", { name: "Longer tasks" }));
  const row = (await screen.findByText("Mill dispute, Mills")).closest("tr")!;
  expect(row.textContent).toContain("10 min 0 s");
  expect(row.textContent).toContain("2 failed");
  expect(row.textContent).toContain("2 points repaired");
  expect(row.textContent).toContain("$0.75, and 1 without a price");
  await userEvent.click(within(row).getByRole("button"));
  expect(screen.getByText("Checking sources, big")).toBeTruthy();
  expect(screen.getByText("big").closest("tr")!.textContent).toContain("2,40,000");
  expect(screen.getByText("Search the files").closest("tr")!.textContent).toBe("Search the files51");
  expect(screen.getByText("A tool that does not exist")).toBeTruthy();
  expect(screen.getByText(/waited 50 min 0 s for the lawyer/)).toBeTruthy();
});

test("the page says so when the gateway gave no figures", async () => {
  serve({ "/technical/questions": { questions: [question("a", { stages: [] })], more: false, figures: false } });
  show();
  expect(await screen.findByText(/did not answer/)).toBeTruthy();
  expect(screen.getByText("Mill dispute, Mills")).toBeTruthy();
});

test("the models are listed and cannot be changed", async () => {
  const model = { provider: "p", model: "big", fallback: "", contextTokens: 200000, maxOutputTokens: 0 };
  serve({
    "/technical/questions": { questions: [], more: false, figures: true },
    "/technical/models": {
      profile: "fake",
      models: [
        { ...model, job: "research_answer", fallback: "claim_support" },
        { ...model, job: "rerank", provider: "none", model: "" },
      ],
    },
  });
  show();
  await userEvent.click(screen.getByRole("button", { name: "Models" }));
  expect((await screen.findByText("Answers")).closest("tr")!.textContent).toContain("The model for: Checking sources");
  expect(screen.getByText("Switched off")).toBeTruthy();
  expect(screen.queryByRole("textbox")).toBeNull();
});

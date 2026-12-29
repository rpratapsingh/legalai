import type { ModelCall, ModelCallSummary, Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { mayReadRecord, ModelRecord } from "./records";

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
const summary = (over: Partial<ModelCallSummary> = {}): ModelCallSummary => ({
  id: "c1",
  at: "2026-12-22T05:00:00Z",
  personId: "u1",
  work: "question:01a2966a-6c9c-7d52-9194-2a75c10c01f8",
  reference: "4bf92f3577b34da6a3ce929d0e0e4736",
  kind: "generate",
  job: "research_answer",
  provider: "ollama",
  model: "qwen3:1.7b",
  inputTokens: 1200,
  outputTokens: 80,
  cachedTokens: 0,
  ms: 6300,
  attempts: 1,
  outcome: "ok",
  erased: false,
  ...over,
});
const call: ModelCall = {
  summary: summary(),
  instructions: "Answer only from the sources.",
  sources: [{ label: "S1", passageId: "x", text: "The loom on line three stopped." }],
  turns: [{ role: "ROLE_USER", text: "When did the loom stop?" }],
  tools: [],
  jsonSchema: "",
  reply: '{"paragraphs":[]}',
  replyCalls: [],
  promptSha256: "ab".repeat(32),
  settings: { Model: "qwen3:1.7b" },
};

function show(calls: ModelCallSummary[]) {
  const asked: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const path = new URL(r.url).pathname;
      asked.push(path);
      if (path.endsWith("/v1/people"))
        return new Response(
          JSON.stringify({
            people: [{ id: "u1", name: "Asha Example", email: "asha@example.test", isAdmin: false, active: true }],
          }),
          { headers: { "Content-Type": "application/json" } },
        );
      const body = path.endsWith("/model-calls") ? { calls } : call;
      return new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ModelRecord matter={matter("owner")} />
    </QueryClientProvider>,
  );
  return asked;
}

test("only owners and editors are offered the record", () => {
  expect([mayReadRecord(matter("owner")), mayReadRecord(matter("editor")), mayReadRecord(matter("viewer"))]).toEqual([
    true,
    true,
    false,
  ]);
});

test("each call says who, for what, which model, how much and how it ended", async () => {
  show([summary(), summary({ id: "c2", outcome: "failed", job: "claim_support", erased: true })]);
  expect(await screen.findAllByText("Asha Example")).toHaveLength(2);
  expect(screen.getAllByRole("cell", { name: "Question" })).toHaveLength(2);
  expect(screen.getByText("Answers")).toBeTruthy();
  expect(screen.getByText("Failed")).toBeTruthy();
  expect(screen.getByText("File erased")).toBeTruthy();
  expect(screen.getAllByText("1,200 · 80")).toHaveLength(2);
});

test("a call shows exactly what was sent and what came back", async () => {
  const asked = show([summary()]);
  await userEvent.click((await screen.findAllByRole("button"))[0]!);
  expect(await screen.findByText("Answer only from the sources.")).toBeTruthy();
  expect(screen.getByText("The loom on line three stopped.")).toBeTruthy();
  expect(screen.getByText(/When did the loom stop\?/)).toBeTruthy();
  expect(screen.getByText('{"paragraphs":[]}')).toBeTruthy();
  expect(screen.getByText("ab".repeat(32))).toBeTruthy();
  expect(screen.getByRole("button", { name: "Save this record" })).toBeTruthy();
  expect(asked.some((p) => p.endsWith("/matters/p/model-calls/c1"))).toBe(true);
});

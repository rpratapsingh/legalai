import type { ActSection } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { SourceButton } from "./answer";
import { SourcePanel } from "./thread";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const source = {
  kind: "act" as const,
  passageId: "v1",
  title: "Section 5, Invented Tenancy Act, 2001",
  citations: [],
  decided: "2009-06-01",
  paragraph: 0,
  page: 0,
};
const old = {
  id: "v1",
  from: "2001-04-01",
  until: "2010-01-01",
  state: "in_force" as const,
  changedBy: "",
  became: "",
  text: "Fifteen days' notice.",
};
const now = {
  id: "v2",
  from: "2010-01-01",
  until: "",
  state: "in_force" as const,
  changedBy: "An amending Act, section 3",
  became: "",
  text: "Thirty days' notice.",
};
function show(over: Partial<ActSection> = {}) {
  const view: ActSection = {
    act: "Invented Tenancy Act, 2001",
    number: "5",
    heading: "Notice",
    invented: true,
    source: "Written for tests",
    sourceUrl: "",
    checkedUntil: "2026-12-20",
    corrected: false,
    cited: old,
    versions: [old, now],
    ...over,
  };
  const call = vi.fn(
    async (_: Request) => new Response(JSON.stringify(view), { headers: { "Content-Type": "application/json" } }),
  );
  vi.stubGlobal("fetch", call);
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <SourcePanel matterId="p" source={source} onClose={() => undefined} />
    </QueryClientProvider>,
  );
  return call;
}

test("a section shows the text of the day asked about, and what came later", async () => {
  const call = show();
  expect(await screen.findByText("Fifteen days' notice.")).toBeTruthy();
  expect(screen.getByText(/As it stood on 1 Jun/)).toBeTruthy();
  expect(screen.getAllByText(/1 Apr 2001 to 31 Dec 2009/).length).toBe(2);
  expect(screen.getByText("Thirty days' notice.")).toBeTruthy();
  expect(screen.getByText("Invented for tests, not law")).toBeTruthy();
  expect(new URL(call.mock.calls[0]![0].url).pathname).toBe("/api/research/v1/act-sections/v1");
});

test("a section that was struck down never looks as if it stands", async () => {
  show({
    cited: { ...old, state: "struck_down", until: "", text: "", changedBy: "A judgment" },
    versions: [],
    corrected: true,
  });
  expect(await screen.findByText(/Struck down/)).toBeTruthy();
  expect(screen.getByText(/was corrected after this was cited/)).toBeTruthy();
});

test("the button names the day", () => {
  render(<SourceButton s={source} onOpen={() => undefined} />);
  expect(screen.getByRole("button").textContent).toMatch(/Section 5, Invented Tenancy Act, 2001, as on 1 Jun/);
});

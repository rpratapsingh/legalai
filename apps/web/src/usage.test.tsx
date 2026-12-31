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
  peopleFound: 1,
  mattersFound: 1,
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

test("every kind of work has a readable name", () => {
  expect(jobName("query_rewrite")).toBe("Wording a question or a search");
  expect(jobName("brand_new_job")).toBe("Brand new job");
});

test("past the 50 that used most, the rest is one line, so the shares still add up", async () => {
  serve(
    usage({
      tokens: 2000,
      people: [line("Asha", 1500)],
      peopleFound: 1946,
      morePeople: { count: 1945, calls: 9, tokens: 500 },
      matters: [line("Mill dispute", 2000, "Mills")],
    }),
  );
  show(<ModelUsage />);
  expect(await screen.findByText("1,945 more people")).toBeTruthy();
  expect(screen.getByText("25%")).toBeTruthy();
  expect(screen.queryByText(/more matters/)).toBeNull();
});

test("a long list can be searched and turned a page at a time", async () => {
  const asked = serve(
    usage({
      people: Array.from({ length: 50 }, (_, i) => line(`Person ${i}`, 10)),
      peopleFound: 120,
      morePeople: { count: 70, calls: 70, tokens: 700 },
    }),
  );
  show(<ModelUsage />);
  expect(await screen.findByText("1–50 of 120")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Next" })); // only people have a second page
  await waitFor(() => expect(asked).toContain("?peoplePage=2"));
  await userEvent.type(screen.getByLabelText("Find a matter or client"), "mill 50%");
  await waitFor(() => expect(asked.some((q) => new URLSearchParams(q).get("matters") === "mill 50%")).toBe(true));
  expect(new URLSearchParams(asked.at(-1)).get("mattersPage")).toBeNull();
});

test("a search that finds nothing says so", async () => {
  serve(usage({ matters: [], mattersFound: 0 }));
  show(<ModelUsage />);
  await userEvent.type(await screen.findByLabelText("Find a matter or client"), "zzz");
  expect(await screen.findByText(/No matter or client with that name/)).toBeTruthy();
});

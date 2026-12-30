import type { Fact, Matter, Question } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { MyPreferences } from "./preferences";
import { candidates, FactsFromAnswer, remembered, SavedFacts, SoFar, soFar, ThreadFacts } from "./savedfacts";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const fact = (over: Partial<Fact> = {}): Fact => ({
  id: "f",
  text: "The notice was sent on 3 March 2025.",
  state: "saved",
  fromAgent: false,
  mine: true,
  changedAt: "2026-12-20T00:00:00Z",
  sources: [{ passageId: "x", title: "notice.pdf", page: 2 }],
  leftOut: false,
  ...over,
});
const matter = (role: Matter["role"] = "owner"): Matter => ({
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
const point = (number: number, text: string, over = {}) => ({
  number,
  text,
  sources: [
    {
      kind: "file" as const,
      passageId: `x${number}`,
      title: "a.pdf",
      citations: [],
      decided: "",
      paragraph: 0,
      page: 1,
    },
  ],
  ...over,
});
const question = (over: Partial<Question> = {}): Question => ({
  id: "q",
  text: "When was it sent?",
  askedAt: "2026-12-20T00:00:00Z",
  status: "answered",
  removed: 0,
  keywordOnly: false,
  paragraphs: [],
  lookIn: "both",
  fileIds: [],
  readThreads: [],
  length: "medium",
  sourcesRead: [],
  removedWhy: [],
  retried: false,
  askNext: [],
  facts: 0,
  fromFacts: false,
  ...over,
});

/** Draws a screen whose saves are answered in turn; a save after the last answer is simply saved. */
function show(what: ReactNode, lists: object, answers: object[] = []) {
  const sent: { call: string; body?: { id?: string; text?: string; passageIds?: string[]; settled?: object[] } }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const json = (o: object) => new Response(JSON.stringify(o), { headers: { "Content-Type": "application/json" } });
      if (r.method === "GET") return json(lists);
      const body = await r.text();
      sent.push({ call: `${r.method} ${new URL(r.url).pathname.split("/v1")[1]}`, body: body && JSON.parse(body) });
      return body && !r.url.endsWith("/preferences")
        ? json(answers.shift() ?? { saved: true, unchecked: false })
        : new Response(null, { status: 204 });
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {what}
    </QueryClientProvider>,
  );
  return sent;
}

test("a fact opens its page, and one in the lawyer's own words says so", async () => {
  const onSource = vi.fn();
  show(<SavedFacts matter={matter("viewer")} onSource={onSource} />, {
    facts: [fact(), fact({ id: "g", text: "We act for the buyer.", sources: [] })],
    most: 50,
  });
  await userEvent.click(await screen.findByRole("button", { name: "notice.pdf, page 2" }));
  expect(onSource).toHaveBeenCalledWith(expect.objectContaining({ kind: "file", passageId: "x", page: 2 }));
  expect(screen.getByText(/In your own words, so never cited/)).toBeTruthy();
  for (const name of ["Add fact", "Edit", "Delete"]) expect(screen.queryByRole("button", { name })).toBeNull();
});

test("a fact the agent proposed is used only when a person saves it", async () => {
  const sent = show(<SavedFacts matter={matter()} onSource={vi.fn()} />, {
    facts: [fact({ state: "proposed", fromAgent: true, mine: false })],
    most: 50,
  });
  expect(await screen.findByText(/Not used until someone saves them/)).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(sent.map((s) => s.call)).toEqual(["PUT /facts/f"]));
});

test("the new fact takes the place of the saved one, and can be undone", async () => {
  const old = fact();
  const sent = show(<SavedFacts matter={matter()} onSource={vi.fn()} />, { facts: [old], most: 50 }, [
    { saved: false, unchecked: false, against: old },
  ]);
  await userEvent.type(await screen.findByLabelText(/Add a fact/), "It was sent on 5 March 2025.");
  await userEvent.click(screen.getByRole("button", { name: "Add fact" }));
  expect(await screen.findByText(/disagrees with a saved fact/)).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Use the new one" }));
  expect(await screen.findByText("1 fact saved to the case facts.")).toBeTruthy();
  expect(sent[1]?.body).toMatchObject({ id: sent[0]?.body?.id, settled: [{ factId: "f", how: "replace" }] });
  await userEvent.click(screen.getByRole("button", { name: "Undo" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Undo" })).toBeNull());
  expect(sent[2]?.call).toBe(`DELETE /facts/${sent[0]?.body?.id}`);
  expect(sent[3]?.body).toMatchObject({ text: old.text, passageIds: ["x"] });
});

test("keeping the saved one saves nothing, and both can be right", async () => {
  const against = { saved: false, unchecked: false, against: fact() };
  const sent = show(<SavedFacts matter={matter()} onSource={vi.fn()} />, { facts: [fact()], most: 50 }, [
    against,
    against,
    { saved: true, unchecked: true },
  ]);
  await userEvent.type(await screen.findByLabelText(/Add a fact/), "First.");
  await userEvent.click(screen.getByRole("button", { name: "Add fact" }));
  await userEvent.click(await screen.findByRole("button", { name: "Keep the saved one" }));
  await waitFor(() => expect(screen.queryByText(/disagrees/)).toBeNull());
  expect(sent).toHaveLength(1);
  await userEvent.type(screen.getByLabelText(/Add a fact/), "Second.");
  await userEvent.click(screen.getByRole("button", { name: "Add fact" }));
  await userEvent.click(await screen.findByRole("button", { name: "Both are right" }));
  expect(await screen.findByText(/could not check them all/)).toBeTruthy();
  expect(sent[2]?.body?.settled).toEqual([{ factId: "f", how: "both" }]);
});

test("an answer offers only what the files say without doubt", async () => {
  const q = question({
    paragraphs: [
      point(1, "Sent on 3 March."),
      point(2, "Received on 5 March."),
      point(3, "Doubtful.", { warning: "A figure is not confirmed." }),
      point(4, "The law says so.", { sources: [{ ...point(4, "").sources[0], kind: "law" }] }),
      point(5, "Nothing behind it.", { sources: [] }),
    ],
  });
  expect(candidates(q).map((p) => p.number)).toEqual([1, 2]);
  const sent = show(<FactsFromAnswer matter={matter()} question={q} />, { facts: [], most: 50 });
  await userEvent.click(await screen.findByRole("button", { name: "See them" }));
  await userEvent.click(screen.getByLabelText("Save point 2"));
  const words = screen.getByLabelText("Words of point 1");
  await userEvent.clear(words);
  await userEvent.type(words, "The notice went out on 3 March.");
  await userEvent.click(screen.getByRole("button", { name: "Save 1 fact" }));
  expect(await screen.findByText("1 fact saved to the case facts.")).toBeTruthy();
  expect(sent.map((s) => s.body)).toMatchObject([{ text: "The notice went out on 3 March.", passageIds: ["x1"] }]);
});

test.each([
  ["Remember that the notice went out on 3 March", "The notice went out on 3 March"],
  ["please remember: we act for the buyer.", "We act for the buyer."],
  ["Remember", undefined],
  ["Remember who signed the deed?", undefined],
  ["What should we remember?", undefined],
  ["Remembering the notice", undefined],
])("%s", (text, want) => expect(remembered(text)).toBe(want));

test("a fact can be left out of one thread", async () => {
  const sent = show(<ThreadFacts matterId="p" threadId="t" />, {
    facts: [fact(), fact({ id: "g", text: "We act for the buyer.", leftOut: true })],
    most: 50,
  });
  await userEvent.click(await screen.findByText("Case facts used here: 1 of 2"));
  await userEvent.click(screen.getByLabelText("The notice was sent on 3 March 2025."));
  await waitFor(() => expect(sent.map((s) => s.call)).toEqual(["PUT /facts/f/threads/t"]));
  await userEvent.click(screen.getByLabelText("We act for the buyer."));
  await waitFor(() => expect(sent[1]?.call).toBe("DELETE /facts/g/threads/t"));
});

test("the thread so far gives each conclusion, once there is more than one answer", () => {
  const first = question({ paragraphs: [point(1, "A detail."), point(2, "It was late.", { section: "conclusion" })] });
  const second = question({ id: "r", text: "And then?", paragraphs: [point(1, "A reply was due.")] });
  expect(soFar([{ q: first }, { q: question({ id: "s", status: "stopped" }) }, { q: second }])).toEqual([
    { id: "q", asked: "When was it sent?", point: "It was late." },
    { id: "r", asked: "And then?", point: "A reply was due." },
  ]);
  const { container } = render(<SoFar turns={[{ q: first }]} />);
  expect(container.textContent).toBe("");
});

test("a preference is added and deleted", async () => {
  const sent = show(<MyPreferences />, { preferences: [{ id: "a", text: "Begin with the conclusion" }], most: 10 });
  await userEvent.type(await screen.findByLabelText("New preference"), "Use short sentences");
  await userEvent.click(screen.getByRole("button", { name: "Add" }));
  await waitFor(() => expect(sent[0]?.body?.text).toBe("Use short sentences"));
  await userEvent.click(screen.getByRole("button", { name: "Delete" }));
  await waitFor(() => expect(sent[1]?.call).toBe("DELETE /preferences/a"));
});

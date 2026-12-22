import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { readFileSync } from "node:fs";
import { Dialog } from "./dialog";
import { Panel } from "./panel";
import { install, Standin } from "./standin";
import { signOut } from "./signin";

const KEY = "k".repeat(43),
  LINES = ["Supply agreement", "1. Liability is limited to Rs. 5,000.", "2. Notice is ten days."];
const edit = (ruleId: string, over = {}) => ({
  ruleId,
  topic: ruleId,
  reason: "",
  decision: "accepted",
  fromPlaybook: false,
  old: "Rs. 5,000",
  new: "Rs. 9,000",
  paragraph: LINES[1],
  ...over,
});
let w: Standin,
  asked: { to: string; key: string | null; cookies: string }[],
  answers: Record<string, unknown>,
  refuse: Record<string, number>,
  hear: Record<string, (e: unknown) => void>,
  closed: number;
beforeEach(() => {
  w = new Standin(LINES);
  asked = [];
  refuse = {};
  hear = {};
  closed = 0;
  install(w);
  answers = {
    "/matters": { matters: [{ id: "p", clientName: "C", name: "Looms" }] },
    "/matters/p/contract-reviews": {
      reviews: [
        { id: "r1", fileName: "other.docx", playbook: "Buyer" },
        { id: "r", fileName: "supply agreement.docx", playbook: "Buyer" },
      ],
    },
    "/contract-reviews/r/word": {
      fileName: "supply agreement.docx",
      playbook: "Buyer",
      outcome: "found",
      canEdit: true,
      edits: [
        edit("Liability"),
        edit("Notice", { decision: "open", old: "ten days", new: "thirty days", paragraph: LINES[2] }),
      ],
    },
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request | string, i?: RequestInit) => {
      const q = typeof r === "string" ? new Request(new URL(r, "http://localhost"), i) : r,
        path = new URL(q.url).pathname.replace(/^\/api\/\w+\/v1/, "");
      asked.push({ to: `${q.method} ${path}`, key: q.headers.get("Authorization"), cookies: q.credentials });
      const no = refuse[`${q.method} ${path}`];
      if (no) return new Response("{}", { status: no });
      return q.method === "GET"
        ? new Response(JSON.stringify(answers[path]), { headers: { "Content-Type": "application/json" } })
        : new Response(null, { status: 204 });
    }),
  );
  Office.context.ui.displayDialogAsync = ((_: string, __: unknown, back: (r: unknown) => void) =>
    back({
      status: "succeeded",
      value: {
        addEventHandler: (n: string, f: (e: unknown) => void) => {
          hear[n] = f;
        },
        close: () => {
          closed++;
        },
      },
    })) as never;
});
afterEach(async () => {
  cleanup();
  await signOut();
  vi.unstubAllGlobals();
});
const open = () =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <Panel />
    </QueryClientProvider>,
  );
async function signed() {
  open();
  await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
  hear.message!({ message: JSON.stringify({ key: KEY }), origin: location.origin });
  await screen.findByRole("option", { name: "C: Looms" });
}
async function chosen() {
  await signed();
  await userEvent.selectOptions(screen.getByLabelText("Matter"), "p");
  await screen.findByRole("option", { name: /this file's name/ });
  await userEvent.selectOptions(screen.getByLabelText("Contract review"), "r");
  await screen.findByRole("region", { name: "Edits" });
}

test("only our own sign-in window can hand over a key, and it is sent without cookies", async () => {
  open();
  await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
  hear.message!({ message: JSON.stringify({ key: KEY }), origin: "https://elsewhere.example" });
  hear.message!({ message: "nonsense", origin: location.origin });
  hear.message!({ message: JSON.stringify({ key: "<script>" }), origin: location.origin });
  expect([asked.length, closed]).toEqual([0, 0]);
  hear.message!({ message: JSON.stringify({ key: KEY }), origin: location.origin });
  await screen.findByRole("option", { name: "C: Looms" });
  expect(closed).toBe(1);
  expect(asked[0]).toEqual({ to: "GET /matters", key: `Bearer ${KEY}`, cookies: "omit" });
  expect([localStorage.length, sessionStorage.length]).toEqual([0, 0]);
});

test("accepted edits go in as tracked changes, after the activity log", async () => {
  await chosen();
  expect(
    screen
      .getAllByRole("option")
      .map((o) => o.textContent)
      .slice(-2),
  ).toEqual(["supply agreement.docx, Buyer (this file's name)", "other.docx, Buyer"]);
  expect(within(screen.getByRole("listitem", { name: "Notice" })).getByText("To decide")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Put in the accepted edit" }));
  expect(await screen.findByText("In the document")).toBeTruthy();
  expect(asked.at(-1)!.to).toBe("POST /contract-reviews/r/word");
  expect(w.marks()).toEqual(["Supply agreement", "1. Liability is limited to Rs. [-5,000-][+9,000+].", LINES[2]]); // the undecided one stays out
  await userEvent.click(screen.getByRole("button", { name: "Accept the edit for Notice" }));
  await waitFor(() => expect(asked.some((a) => a.to === "PUT /contract-rules/Notice/edit")).toBe(true));
});

test("without the log nothing is changed", async () => {
  await chosen();
  refuse["POST /contract-reviews/r/word"] = 500;
  await userEvent.click(screen.getByRole("button", { name: "Put in the edit for Liability" }));
  expect(await screen.findByText(/stopped before it was finished/)).toBeTruthy();
  expect(w.marks()).toEqual(LINES);
});

test("changed text is said, and another document is noticed", async () => {
  w.doc[1] = [{ kind: "same", text: "1. Liability is not limited to Rs. 5,000." }];
  await chosen();
  const cap = within(screen.getByRole("listitem", { name: "Liability" }));
  expect(cap.getByText("Text has changed")).toBeTruthy();
  expect(cap.queryByRole("button", { name: /Put in/ })).toBeNull();
  expect((screen.getByRole("button", { name: "Nothing to put in" }) as HTMLButtonElement).disabled).toBe(true);
  w.doc = [[{ kind: "same", text: "A letter" }]];
  await userEvent.click(screen.getByRole("button", { name: "Check again" }));
  expect(await screen.findByText(/None of these edits fits here/)).toBeTruthy();
});

test("a session that ended signs the panel out and forgets what it showed", async () => {
  await chosen();
  for (const k of ["POST /contract-reviews/r/word"]) refuse[k] = 401;
  await userEvent.click(screen.getByRole("button", { name: "Put in the accepted edit" }));
  expect(await screen.findByText("Your session ended. Sign in again.")).toBeTruthy();
  expect(screen.queryByText("Liability")).toBeNull();
  expect(w.marks()).toEqual(LINES);
});

test("signing out makes the key worthless", async () => {
  await signed();
  await userEvent.click(screen.getByRole("button", { name: "Sign out" }));
  await waitFor(() => expect(asked.at(-1)).toMatchObject({ to: "POST /auth/addin/end", key: `Bearer ${KEY}` }));
  expect(await screen.findByRole("button", { name: "Sign in" })).toBeTruthy();
});

test("an old Word is told so before anyone signs in", () => {
  install(w, ["1.1", "1.2", "1.3"]);
  open();
  expect(screen.getByText(/version 2208 or newer/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Sign in" })).toBeNull();
});

test("the sign-in window asks for the address only when nobody is signed in", async () => {
  refuse["POST /auth/addin"] = 401;
  const { container } = render(<Dialog />);
  expect(await screen.findByLabelText("Work email")).toBeTruthy();
  expect(container.querySelector("form")!.getAttribute("action")).toBe("/api/core/v1/auth/login");
  expect((container.querySelector("input[name=to]") as HTMLInputElement).value).toBe("word");
  cleanup();
  const told: string[] = [];
  Office.context.ui.messageParent = ((m: string) => told.push(m)) as never;
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(JSON.stringify({ key: KEY }))),
  );
  render(<Dialog />);
  expect(await screen.findByText(/Go back to Word/)).toBeTruthy();
  expect(told).toEqual([JSON.stringify({ key: KEY })]);
});

test("the manifest is whole and names one address", () => {
  const raw = readFileSync("manifest.xml", "utf8"),
    xml = new DOMParser().parseFromString(raw, "application/xml");
  expect(xml.querySelector("parsererror")).toBeNull();
  expect(new Set(raw.match(/https:\/\/[^/"]+/g))).toEqual(new Set(["https://ADDIN-HOST"]));
  const used = [...raw.matchAll(/resid="(\w+)"/g)].map((m) => m[1]),
    made = [...raw.matchAll(/bt:(?:Image|Url|String) id="(\w+)"/g)].map((m) => m[1]);
  expect(used.filter((u) => !made.includes(u))).toEqual([]);
});

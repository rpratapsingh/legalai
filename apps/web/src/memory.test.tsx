import type { Note, Matter } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { Memory } from "./memory";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const note = (over: Partial<Note> = {}): Note => ({
  id: "n",
  text: "We act for the buyer.",
  state: "saved",
  fromAgent: false,
  mine: true,
  changedAt: "2026-12-20T00:00:00Z",
  ...over,
});
function show(notes: Note[], role: Matter["role"] = "owner", most = 50) {
  const sent: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      if (r.method !== "GET") {
        const body = await r.text();
        sent.push(`${r.method} ${new URL(r.url).pathname.split("/v1")[1]}${body ? ` ${JSON.parse(body).text}` : ""}`);
        return new Response(null, { status: 204 });
      }
      return new Response(JSON.stringify({ notes, most }), { headers: { "Content-Type": "application/json" } });
    }),
  );
  const matter: Matter = {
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
  };
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <Memory matter={matter} />
    </QueryClientProvider>,
  );
  return sent;
}

test("a note the agent proposed is kept only when a person saves it", async () => {
  const sent = show([
    note({ id: "a", text: "Letters go to Jaipur.", state: "proposed", fromAgent: true, mine: false }),
    note(),
  ]);
  const line = within((await screen.findByText("Letters go to Jaipur.")).closest("li")!);
  expect(screen.getByText("Not used until someone saves them.")).toBeTruthy();
  await userEvent.click(line.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(sent).toEqual(["PUT /notes/a Letters go to Jaipur."]));
});

test("a note can be added, changed and deleted", async () => {
  const sent = show([note()]);
  await screen.findByText("We act for the buyer.");
  await userEvent.type(screen.getByLabelText("New note"), "Be brief.");
  await userEvent.click(screen.getByRole("button", { name: "Add" }));
  await waitFor(() => expect(sent).toEqual(["POST /matters/p/notes Be brief."]));
  await userEvent.click(screen.getByRole("button", { name: "Edit" }));
  await userEvent.type(screen.getByLabelText("Note"), " Only.");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(sent[1]).toBe("PUT /notes/n We act for the buyer. Only."));
  await userEvent.click(await screen.findByRole("button", { name: "Delete" }));
  await waitFor(() => expect(sent[2]).toBe("DELETE /notes/n"));
});

test("a viewer reads, and a full memory says so", async () => {
  show([note()], "viewer");
  await screen.findByText("We act for the buyer.");
  expect(screen.queryByRole("button")).toBeNull();
  cleanup();
  show([note()], "owner", 1);
  expect(await screen.findByText(/which is the most it can/)).toBeTruthy();
  expect(screen.queryByLabelText("New note")).toBeNull();
});

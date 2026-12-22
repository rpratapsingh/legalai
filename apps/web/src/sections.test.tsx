import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { changed, SectionNotesView } from "./sections";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
const note = {
  code: "IPC",
  section: "420",
  old: true,
  otherCode: "BNS",
  others: [{ section: "318(4)", topic: "Cheating to obtain property", note: "" }],
  confirmed: false,
  incomplete: false,
};
function show(text: string, reply: unknown) {
  const call = vi.fn(
    async () => new Response(JSON.stringify(reply), { headers: { "Content-Type": "application/json" } }),
  );
  vi.stubGlobal("fetch", call);
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <SectionNotesView text={text} />
    </QueryClientProvider>,
  );
  return call;
}

test("each kind of change is put in words that are true for it", () => {
  expect(changed(note)).toBe("Section 420 IPC is now section 318(4) BNS: cheating to obtain property.");
  expect(changed({ ...note, section: "497", others: [] })).toBe("Section 497 IPC has no counterpart in the BNS.");
  expect(
    changed({
      ...note,
      section: "498A",
      others: [
        { section: "85", topic: "Cruelty", note: "" },
        { section: "86", topic: "Cruelty", note: "" },
      ],
    }),
  ).toBe("Section 498A IPC is now sections 85 and 86 BNS: cruelty.");
  expect(
    changed({
      ...note,
      code: "BNS",
      section: "318",
      old: false,
      otherCode: "IPC",
      others: ["415", "417", "420"].map((s) => ({ section: s, topic: s, note: "" })),
    }),
  ).toBe("Section 318 BNS replaced sections 415, 417 and 420 IPC.");
  expect(changed({ ...note, code: "BNS", section: "111", old: false, otherCode: "IPC", others: [] })).toBe(
    "Section 111 BNS is new. The IPC had no such section.",
  );
  expect(changed({ ...note, others: [], incomplete: true })).toBe("Section 420 IPC: what replaced it is not settled.");
});

test("a draft says so, and comes with the rule on older cases", async () => {
  show("Is section 420 IPC bailable?", {
    checked: true,
    notes: [note],
    rules: [{ oldCode: "IPC", newCode: "BNS", rule: "An older offence stays under the IPC.", confirmed: true }],
  });
  expect(await screen.findByText(/is now section 318\(4\) BNS/)).toBeTruthy();
  expect(screen.getAllByText("Draft, not yet reviewed").length).toBe(1);
  expect(screen.getByText(/An older offence stays under the IPC/)).toBeTruthy();
});

test("a failed lookup is said, and other answers ask nothing", async () => {
  show("Section 420 IPC", { checked: false, notes: [], rules: [] });
  expect(await screen.findByText(/could not check/)).toBeTruthy();
  cleanup();
  expect(show("Section 138 of the Negotiable Instruments Act", {})).not.toHaveBeenCalled();
});

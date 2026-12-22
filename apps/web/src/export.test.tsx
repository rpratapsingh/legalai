import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { ExportButtons, fileName } from "./export";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});
const show = () =>
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ExportButtons path="/v1/tables/t/export" name="Leases: A/B" />
    </QueryClientProvider>,
  );

test("a file gets a name every computer accepts", () => {
  expect(fileName("Leases: A/B")).toBe("Leases A B");
  expect(fileName(" :/ ")).toBe("export");
});

test("a click saves the file under the table's name", async () => {
  const asked = vi.fn(async (_: string) => new Response("PK"));
  vi.stubGlobal("fetch", asked);
  URL.createObjectURL = vi.fn(() => "blob:x");
  URL.revokeObjectURL = vi.fn();
  const saved: string[] = [];
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    saved.push(this.download);
  });
  show();
  await userEvent.click(screen.getByRole("button", { name: "Save as Word" }));
  await waitFor(() => expect(saved).toEqual(["Leases A B.docx"]));
  expect(asked.mock.calls[0]![0]).toBe("/api/agents/v1/tables/t/export?as=word");
});

test("a file that could not be made is said, not saved", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response("{}", { status: 500 })),
  );
  const click = vi.spyOn(HTMLAnchorElement.prototype, "click");
  show();
  await userEvent.click(screen.getByRole("button", { name: "Save as Excel" }));
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(click).not.toHaveBeenCalled();
});

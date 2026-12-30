import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { ReviewRules } from "./reviewrules";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function show(rules: { id: string; text: string }[], most = 10) {
  const sent: { call: string; text?: string }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      if (r.method === "GET") return Response.json({ rules, most });
      const body = r.method === "DELETE" ? {} : await r.json();
      sent.push({ call: `${r.method} ${new URL(r.url).pathname.split("/v1")[1]}`, text: body.text });
      return new Response(null, { status: 204 });
    }),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <ReviewRules />
    </QueryClientProvider>,
  );
  return sent;
}

test("an admin adds, edits and removes a rule", async () => {
  const sent = show([{ id: "a", text: "Evidence before conclusions" }]);
  await userEvent.click(await screen.findByRole("button", { name: "Edit: Evidence before conclusions" }));
  await userEvent.clear(screen.getByLabelText("Rule"));
  await userEvent.type(screen.getByLabelText("Rule"), "Evidence first");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await userEvent.click(await screen.findByRole("button", { name: "Remove: Evidence before conclusions" }));
  // An idea fills the box; it is added only on a click.
  expect(screen.queryByRole("button", { name: "Evidence before conclusions" })).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Say which facts are disputed" }));
  expect(sent).toHaveLength(2);
  await userEvent.click(screen.getByRole("button", { name: "Add" }));
  await waitFor(() => expect(sent).toHaveLength(3));
  expect(sent[0]).toEqual({ call: "PUT /review-rules/a", text: "Evidence first" });
  expect(sent[1]!.call).toBe("DELETE /review-rules/a");
  expect(sent[2]).toEqual({ call: "POST /review-rules", text: "Say which facts are disputed" });
});

test("a firm with the most rules cannot add another", async () => {
  show([{ id: "a", text: "One" }], 1);
  expect(await screen.findByText(/A firm can keep 1/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Add" })).toBeNull();
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { SignInPage, SignInSettings } from "./signin";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("the address goes in the form's body, never in a link", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(JSON.stringify({ microsoft: true, google: false }))),
  );
  render(<SignInPage />);
  const form = (screen.getByLabelText("Work email") as HTMLInputElement).form!;
  expect(form.method).toBe("post");
  expect(form.getAttribute("action")).toBe("/api/core/v1/auth/login");
  expect(screen.getByLabelText("Work email").getAttribute("name")).toBe("email");
  const button = (await screen.findByRole("button", { name: "Continue with Microsoft" })) as HTMLButtonElement;
  expect([button.name, button.value, button.type]).toEqual(["way", "microsoft", "submit"]);
  expect(button.form).not.toBe(form); // or Enter in the address would press this button
  expect(screen.queryByRole("button", { name: /Google/ })).toBeNull(); // not set up here
  expect(screen.queryByRole("alert")).toBeNull();
});

const settings = (over: object) => ({
  logins: [],
  keys: [],
  ways: [],
  password: true,
  passwordCode: false,
  invitations: true,
  ...over,
});
function showSettings(over: object) {
  const sent: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      if (r.method !== "GET") {
        sent.push(`${r.method} ${new URL(r.url).pathname.split("/v1")[1]} ${await r.text()}`);
        return new Response(null, { status: 204 });
      }
      return new Response(JSON.stringify(settings(over)), { headers: { "Content-Type": "application/json" } });
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <SignInSettings />
    </QueryClientProvider>,
  );
  return sent;
}

test("an admin asks for a code only after reading what it means", async () => {
  const sent = showSettings({ ways: [{ way: "google", proof: "firm.test" }] });
  expect(await screen.findByText("Only from firm.test")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Ask for a code as well" }));
  expect(screen.getByText(/needs a new invitation/)).toBeTruthy();
  expect(sent).toEqual([]);
  await userEvent.click(screen.getByRole("button", { name: "Ask for a code" }));
  await waitFor(() => expect(sent).toEqual(['PUT /sign-in/code {"on":true}']));
});

test("a firm with its own login has no other way", async () => {
  showSettings({ logins: [{ domain: "north.test", provider: "north" }], password: false });
  expect(await screen.findByText(/does not work beside it/)).toBeTruthy();
  expect(screen.queryByRole("button", { name: /code/ })).toBeNull();
});

test("a key is shown once, and ending one asks first", async () => {
  const sent: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (r: Request) => {
      const path = new URL(r.url).pathname.split("/v1")[1];
      if (r.method !== "GET") sent.push(`${r.method} ${path}`);
      if (r.method === "POST")
        return new Response(JSON.stringify({ id: "n", key: "legalai_sync_abc" }), {
          status: 201,
          headers: { "Content-Type": "application/json" },
        });
      if (r.method === "DELETE") return new Response(null, { status: 204 });
      return new Response(
        JSON.stringify({
          ways: [],
          password: false,
          passwordCode: false,
          invitations: false,
          logins: [{ domain: "north.test", provider: "north" }],
          keys: [{ id: "k", createdBy: "Nina", createdAt: "2026-12-20T10:00:00Z" }],
        }),
        { headers: { "Content-Type": "application/json" } },
      );
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <SignInSettings />
    </QueryClientProvider>,
  );
  expect(await screen.findByText("north.test")).toBeTruthy();
  expect(screen.getByText("Not used yet")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Make another key" }));
  expect(await screen.findByText("legalai_sync_abc")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "I have saved it" }));
  expect(screen.queryByText("legalai_sync_abc")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "End this key" }));
  expect(sent).toEqual(["POST /sync-keys"]);
  await userEvent.click(screen.getByRole("button", { name: "End key" }));
  await waitFor(() => expect(sent).toEqual(["POST /sync-keys", "DELETE /sync-keys/k"]));
});

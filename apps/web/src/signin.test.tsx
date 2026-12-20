import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { SignInPage, SignInSettings } from "./signin";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

test("the address goes in the form's body, never in a link", () => {
  const { container } = render(<SignInPage />);
  const form = container.querySelector("form")!;
  expect(form.method).toBe("post");
  expect(form.getAttribute("action")).toBe("/api/core/v1/auth/login");
  expect(screen.getByLabelText("Work email").getAttribute("name")).toBe("email");
});

test("a key is shown once, and ending one asks first", async () => {
  const sent: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (r: Request) => {
    const path = new URL(r.url).pathname.split("/v1")[1];
    if (r.method !== "GET") sent.push(`${r.method} ${path}`);
    if (r.method === "POST") return new Response(JSON.stringify({ id: "n", key: "legalai_sync_abc" }), { status: 201, headers: { "Content-Type": "application/json" } });
    if (r.method === "DELETE") return new Response(null, { status: 204 });
    return new Response(JSON.stringify({ logins: [{ domain: "north.test", provider: "north" }], keys: [{ id: "k", createdBy: "Nina", createdAt: "2026-12-20T10:00:00Z" }] }), { headers: { "Content-Type": "application/json" } });
  }));
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><SignInSettings /></QueryClientProvider>);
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

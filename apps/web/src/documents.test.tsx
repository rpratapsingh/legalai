import type { Document, Project } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { AttachFiles, Documents, refuse, Status } from "./documents";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
const project = (role: Project["role"]): Project => ({ id: "p", clientId: "c", clientName: "C", name: "P", kind: "contract", status: "active", role, opposingParty: "", court: "", caseNumber: "" });
const doc = (over: Partial<Document> = {}): Document => ({ id: "d", name: "a.pdf", bytes: 1, status: "ready", problem: "", pages: 2, warnings: [], createdAt: "2026-12-20T00:00:00Z", ...over });
const show = (role: Project["role"]) => render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><Documents project={project(role)} /></QueryClientProvider>);
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

test("files that cannot be read are refused before sending", () => {
  expect(refuse({ name: "Claim.PDF", size: 10 })).toBeUndefined();
  expect(refuse({ name: "letter.docx", size: 10 })).toBeUndefined();
  expect(refuse({ name: "old.doc", size: 10 })).toMatch(/Only PDF and Word/);
  expect(refuse({ name: "a.pdf", size: 0 })).toMatch(/empty/);
  expect(refuse({ name: "a.pdf", size: 201 * 1024 * 1024 })).toMatch(/200 MB/);
});

test("pages to check are named, not hidden behind Ready", () => {
  render(<Status d={doc({ warnings: ["page 4: hard to read, please check"] })} />);
  expect(screen.getByText("Ready, check 1 page")).toBeTruthy();
  expect(screen.getByText(/page 4/)).toBeTruthy();
});

test("the file goes to storage without our cookies, then reading starts", async () => {
  const calls: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (r: Request | string, init?: RequestInit) => {
    const url = typeof r === "string" ? r : r.url, method = typeof r === "string" ? init?.method : r.method;
    calls.push(`${method} ${url.replace("http://localhost:3000", "")} ${init?.credentials ?? ""}`.trim());
    if (url.startsWith("http://storage")) return new Response(null, { status: 200 });
    if (method === "POST") return url.endsWith("/uploaded") ? new Response(null, { status: 202 }) : json({ id: "d1", uploadUrl: "http://storage/one-time" }, 201);
    return json({ documents: [] });
  }));
  show("owner");
  await userEvent.upload(screen.getByLabelText("Choose files"), new File(["x"], "a.pdf", { type: "application/pdf" }));
  await waitFor(() => expect(calls.filter((c) => !c.startsWith("GET"))).toEqual(["POST /api/core/v1/projects/p/documents", "PUT http://storage/one-time omit", "POST /api/core/v1/projects/p/documents/d1/uploaded"]));
});

test("a failed upload says so and never starts reading", async () => {
  const posts: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (r: Request | string) => {
    if (typeof r === "string") return new Response(null, { status: 403 });
    if (r.method === "POST") { posts.push(r.url); return json({ id: "d1", uploadUrl: "http://storage/x" }, 201); }
    return json({ documents: [] });
  }));
  show("owner");
  await userEvent.upload(screen.getByLabelText("Choose files"), new File(["x"], "a.pdf"));
  expect(await screen.findByText(/upload didn't finish/)).toBeTruthy();
  expect(posts).toHaveLength(1);
});

test("viewers can read the list but not add to it", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => json({ documents: [doc()] })));
  show("viewer");
  expect(await screen.findByText("Ready")).toBeTruthy();
  expect(screen.queryByText("Add files")).toBeNull();
});

test("files added in a reply box join the documents, and a wrong one is named", async () => {
  vi.stubGlobal("fetch", vi.fn(async (r: Request | string) => typeof r === "string" ? new Response(null, { status: 200 }) : r.url.endsWith("/uploaded") ? new Response(null, { status: 202 }) : json({ id: "d1", uploadUrl: "http://storage/x" }, 201)));
  render(<QueryClientProvider client={new QueryClient()}><AttachFiles projectId="p" /></QueryClientProvider>);
  await userEvent.upload(screen.getByLabelText("Choose files"), [new File(["x"], "a.pdf"), new File([""], "empty.pdf")]);
  expect(await screen.findByText(/1 file added to Documents/)).toBeTruthy();
  expect(screen.getByText("empty.pdf: This file is empty.")).toBeTruthy();
});

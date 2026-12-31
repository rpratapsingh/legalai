import type { LinkContents, MatterFile, MicrosoftState } from "@legalai/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { CameFrom, FirmMicrosoft, FromLink, MyMicrosoft } from "./microsoft";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const state = (over: Partial<MicrosoftState> = {}): MicrosoftState => ({
  ready: true,
  firm: true,
  mine: true,
  address: "asha@example.test",
  by: "Admin",
  ...over,
});

/** Answers by method and path. Each call is written down. */
function serve(answers: Record<string, () => Response>) {
  const calls: { what: string; body: unknown }[] = [];
  vi.stubGlobal("fetch", async (r: Request) => {
    const what = `${r.method} ${new URL(r.url).pathname.replace(/^.*\/v1/, "")}`;
    const text = await r.text();
    calls.push({ what, body: text ? JSON.parse(text) : undefined });
    return answers[what]?.() ?? new Response(null, { status: 404 });
  });
  return calls;
}
const show = (what: ReactNode) =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {what}
    </QueryClientProvider>,
  );
const code = { code: "ABCD1234", address: "https://microsoft.com/devicelogin", ends: "2999-01-01T00:00:00Z", pause: 0 };

test("a person types the code at Microsoft, and the screen notices by itself", async () => {
  let mine = false;
  let asked = 0;
  serve({
    "GET /microsoft": () => json(state({ mine })),
    "POST /microsoft/me": () => json(code),
    "POST /microsoft/finish": () => {
      asked++;
      mine = asked > 2;
      return json({ state: mine ? "connected" : "waiting" });
    },
  });
  show(<MyMicrosoft />);
  await userEvent.click(await screen.findByRole("button", { name: "Connect my account" }));
  expect(await screen.findByText("ABCD1234")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Microsoft's sign-in page" }).getAttribute("href")).toBe(code.address);
  expect(await screen.findByText(/Connected as asha@example.test/)).toBeTruthy();
  expect(screen.queryByText("ABCD1234")).toBeNull();
});

test("another person's account is refused in words, and nothing is connected", async () => {
  serve({
    "GET /microsoft": () => json(state({ mine: false })),
    "POST /microsoft/me": () => json(code),
    "POST /microsoft/finish": () => json({ state: "other_account" }),
  });
  show(<MyMicrosoft />);
  await userEvent.click(await screen.findByRole("button", { name: "Connect my account" }));
  expect((await screen.findByRole("alert")).textContent).toMatch(/another address than yours/);
  expect(screen.getByRole("button", { name: "Connect my account" })).toBeTruthy();
});

test("nobody can connect before the firm, and nothing shows where it isn't set up", async () => {
  serve({ "GET /microsoft": () => json(state({ firm: false, mine: false })) });
  show(<MyMicrosoft />);
  expect(await screen.findByText(/A firm admin has to connect/)).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
  cleanup();
  serve({ "GET /microsoft": () => json(state({ ready: false, firm: false, mine: false })) });
  show(<FirmMicrosoft />);
  expect(await screen.findByText(/isn't registered with Microsoft yet/)).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
});

test("an admin disconnects only after a second click", async () => {
  const calls = serve({
    "GET /microsoft": () => json(state()),
    "DELETE /microsoft/firm": () => new Response(null, { status: 204 }),
  });
  show(<FirmMicrosoft />);
  await userEvent.click(await screen.findByRole("button", { name: "Disconnect" }));
  expect(calls.some((c) => c.what.startsWith("DELETE"))).toBe(false);
  await userEvent.click(screen.getByRole("button", { name: "Yes, disconnect" }));
  await waitFor(() => expect(calls.some((c) => c.what === "DELETE /microsoft/firm")).toBe(true));
});

const folder: LinkContents = {
  problem: "",
  files: [
    { key: "d/1", name: "notice.pdf", path: "Claim", bytes: 2048, left: "" },
    { key: "d/2", name: "reply.pdf", path: "Claim/Letters", bytes: 3 * 1024 * 1024, left: "" },
    { key: "d/3", name: "plan.dwg", path: "Claim", bytes: 10, left: "type" },
  ],
};

test("a folder is shown first, and only the ticked files are added", async () => {
  const closed = vi.fn();
  const calls = serve({
    "GET /microsoft": () => json(state()),
    "POST /matters/m/link": () => json(folder),
    "POST /matters/m/link/files": () => json({ added: 1, problem: "" }, 202),
  });
  show(<FromLink matterId="m" folderId="f" onClose={closed} />);
  await userEvent.type(screen.getByLabelText(/Link to a file or folder/), "https://f.sharepoint.com/x");
  await userEvent.click(screen.getByRole("button", { name: "Show files" }));
  expect(await screen.findByRole("button", { name: "Add 2 files" })).toBeTruthy();
  const drawing = screen.getByRole("checkbox", { name: /plan.dwg/ }) as HTMLInputElement;
  expect(drawing.disabled && !drawing.checked).toBe(true);
  expect(screen.getByText("Not a kind of file legalAI reads")).toBeTruthy();
  await userEvent.click(screen.getByRole("checkbox", { name: /reply.pdf/ }));
  await userEvent.click(screen.getByRole("button", { name: "Add 1 file" }));
  await waitFor(() => expect(closed).toHaveBeenCalled());

  expect(calls.find((c) => c.what === "POST /matters/m/link/files")?.body).toEqual({
    link: "https://f.sharepoint.com/x",
    keys: ["d/1"],
    folderId: "f",
  });
});

test("a private link says what to do, and access lost before adding keeps the panel open", async () => {
  let problem = "needs_account";
  const closed = vi.fn();
  serve({
    "GET /microsoft": () => json(state({ mine: false })),
    "POST /matters/m/link": () => json(problem ? { files: [], problem } : folder),
    "POST /matters/m/link/files": () => json({ added: 0, problem: "no_access" }, 202),
  });
  show(<FromLink matterId="m" onClose={closed} />);
  await userEvent.type(screen.getByLabelText(/Link to a file or folder/), "https://f.sharepoint.com/x");
  await userEvent.click(screen.getByRole("button", { name: "Show files" }));
  expect(await screen.findByText(/opens only for people who are signed in/)).toBeTruthy();
  expect(screen.getByRole("button", { name: "Connect my account" })).toBeTruthy();
  problem = "";
  await userEvent.click(screen.getByRole("button", { name: "Show files" }));
  await userEvent.click(await screen.findByRole("button", { name: "Add 2 files" }));
  expect(await screen.findByText(/can't open this link/)).toBeTruthy();
  expect(closed).not.toHaveBeenCalled();
});

test("a file says where it came from, and opens only a web address", () => {
  const d = (page: string) => ({ cameFrom: { place: "f.sharepoint.com", page } }) as MatterFile;
  show(<CameFrom d={d("https://f.sharepoint.com/a.pdf")} />);
  expect(screen.getByRole("link").getAttribute("href")).toBe("https://f.sharepoint.com/a.pdf");
  cleanup();
  show(<CameFrom d={d("javascript:alert(1)")} />);
  expect(screen.queryByRole("link")).toBeNull();
  expect(screen.getByText(/f.sharepoint.com/)).toBeTruthy();
});

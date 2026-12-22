import { ApiError, read } from "@legalai/api-client";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { ErrorNote } from "./ui";

afterEach(cleanup);
const ref = "4bf92f3577b34da6a3ce929d0e0e4736";

test("a fault on our side shows the reference support needs", async () => {
  const error = await read(
    Promise.resolve({ response: new Response(null, { status: 503, headers: { "X-Reference": ref } }) }),
  ).catch((e: unknown) => e);
  expect(error).toBeInstanceOf(ApiError);
  render(<ErrorNote error={error} />);
  expect(screen.getByRole("alert").textContent).toContain(`Reference for support: ${ref}`);
});

test("a refusal or something odd in the header shows none", async () => {
  render(<ErrorNote error={new ApiError(404, ref)} />);
  expect(screen.getByRole("alert").textContent).not.toContain("Reference");
  cleanup();
  const odd = await read(
    Promise.resolve({ response: new Response(null, { status: 500, headers: { "X-Reference": "<b>not ours</b>" } }) }),
  ).catch((e: unknown) => e);
  expect((odd as ApiError).reference).toBe("");
});

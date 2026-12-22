import { ApiError } from "@legalai/api-client";
import { expect, test } from "vitest";
import { gone } from "./data";

test("polling stops on a refusal, not on a hiccup", () => {
  for (const status of [401, 403, 404, 400]) expect(gone(new ApiError(status))).toBe(true);
  for (const status of [429, 500, 502, 503]) expect(gone(new ApiError(status))).toBe(false);
  expect(gone(new TypeError("Failed to fetch"))).toBe(false); // offline for a moment
  expect(gone(null)).toBe(false);
});

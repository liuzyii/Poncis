// @vitest-environment node
import { expect, it } from "vitest";
import { loginReturn } from "./login-return";

it("preserves an application route, query and fragment", () => {
  expect(loginReturn("/project-sets/123/terms?projectId=%22456%22#pending")).toBe("/project-sets/123/terms?projectId=%22456%22#pending");
});
it.each([undefined, "https://outside.invalid", "//outside.invalid", "/\\outside.invalid", "/login?returnTo=/login", "/api/users", "/projects/../../login", "/projects\n/123"])("rejects unsafe or non-application login return %j", value => {
  expect(loginReturn(value)).toBeUndefined();
});

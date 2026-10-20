import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { useProjectAutomationDrafts } from "./automation-drafts";
import { useWorkspace } from "./store";

beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.setState({
    user: {
      id: "actor",
      name: "成员",
      email: "actor@example.invalid",
      admin: false,
      disabled: false,
      is_placeholder: false,
    },
    activeTeamId: "team",
  });
});

it("does not read server task results without a project scope", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = renderHook(() => useProjectAutomationDrafts(""), {
    wrapper: ({ children }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  });
  expect(view.result.current.isEnabled).toBe(false);
  expect(view.result.current.data).toBeUndefined();
  expect(fetch).not.toHaveBeenCalled();
  expect(client.getQueryCache().getAll().every((query) => !query.isActive())).toBe(true);
});

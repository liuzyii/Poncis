import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useAutomationRunning } from "./task-batches";
import { useWorkspace } from "./store";
import type { TaskRunPage } from "./task-types";

// Recovered from dangling blob 8c422493c22d. The old TrackedTask frontier and
// reopenTaskBatch were removed with the request-receipt cache; recovery now lives
// in useTaskResultRecovery (see task-queries.test.tsx for bounded reads, late
// output identity checks and failure retry). Only the shared running scope remains.

const summary = (active: number): TaskRunPage => ({
  items: [],
  total: active,
  active_count: active,
});

function mount(scope: {
  kind: "analysis" | "prefill";
  projectId: string;
  pageId?: string;
  enabled?: boolean;
}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const view = renderHook(() => useAutomationRunning(scope), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  return { ...view, client };
}

beforeEach(() => {
  sessionStorage.clear();
  localStorage.clear();
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({
    id: "member",
    name: "成员",
    email: "member@example.invalid",
    admin: false,
    disabled: false,
    is_placeholder: false,
  });
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => vi.restoreAllMocks());

it("keeps project-wide and page-scoped running summaries on separate task lists", async () => {
  const calls: string[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path) => {
    const value = String(path);
    calls.push(value);
    return new Response(
      JSON.stringify(summary(value.includes("page_id=") ? 1 : 2)),
    );
  });
  const project = mount({ kind: "analysis", projectId: "chapter" });
  await waitFor(() => expect(project.result.current.running).toBe(true));
  const page = mount({
    kind: "analysis",
    projectId: "chapter",
    pageId: "page-19",
  });
  await waitFor(() => expect(page.result.current.running).toBe(true));
  const searches = calls.map(
    (path) => new URL(path, "http://localhost").searchParams,
  );
  expect(
    searches.some(
      (params) =>
        params.get("project_id") === "chapter" &&
        !params.has("page_id") &&
        params.get("kind") === "analysis" &&
        params.get("limit") === "1",
    ),
  ).toBe(true);
  expect(
    searches.some(
      (params) =>
        params.get("project_id") === "chapter" &&
        params.get("page_id") === "page-19",
    ),
  ).toBe(true);
  project.unmount();
  page.unmount();
  project.client.clear();
  page.client.clear();
});

it("reports running only while the shared summary has an active attempt", async () => {
  let active = 2;
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async () =>
      new Response(JSON.stringify(summary(active))),
    );
  const view = mount({ kind: "prefill", projectId: "chapter" });
  await waitFor(() => expect(view.result.current.running).toBe(true));
  active = 0;
  view.result.current.retry();
  await waitFor(() => expect(view.result.current.running).toBe(false));
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(active).toBe(0);
  view.unmount();
  view.client.clear();
});

it("surfaces a failed summary read and rereads it on retry", async () => {
  let fail = true;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async () => {
    if (fail) throw new TypeError("Failed to fetch");
    return new Response(JSON.stringify(summary(1)));
  });
  const view = mount({ kind: "analysis", projectId: "chapter" });
  await waitFor(() =>
    expect(view.result.current.error).toBeInstanceOf(TypeError),
  );
  expect(view.result.current.running).toBe(false);
  fail = false;
  view.result.current.retry();
  await waitFor(() => expect(view.result.current.running).toBe(true));
  expect(view.result.current.error).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(2);
  view.unmount();
  view.client.clear();
});

it("does not read a team-wide list without a project or when disabled", async () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const empty = mount({ kind: "prefill", projectId: "" });
  const disabled = mount({
    kind: "prefill",
    projectId: "chapter",
    enabled: false,
  });
  await act(async () => {
    await Promise.resolve();
  });
  expect(fetch).not.toHaveBeenCalled();
  empty.unmount();
  disabled.unmount();
  empty.client.clear();
  disabled.client.clear();
});

it("does not publish the previous account's late summary into the new account", async () => {
  let finishFirst!: (value: Response) => void;
  let calls = 0;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => {
    calls++;
    if (calls === 1)
      return new Promise<Response>((resolve) => {
        finishFirst = resolve;
      });
    return Promise.resolve(new Response(JSON.stringify(summary(0))));
  });
  const view = mount({ kind: "prefill", projectId: "chapter" });
  await waitFor(() => expect(calls).toBe(1));
  act(() =>
    useWorkspace.getState().setUser({
      id: "other",
      name: "另一位",
      email: "other@example.invalid",
      admin: false,
      disabled: false,
      is_placeholder: false,
    }),
  );
  act(() => useWorkspace.getState().setActiveTeam("team"));
  await waitFor(() => expect(calls).toBe(2));
  await act(async () =>
    finishFirst(new Response(JSON.stringify(summary(5)))),
  );
  await waitFor(() => expect(view.result.current.running).toBe(false));
  expect(view.result.current.error).toBeNull();
  view.unmount();
  view.client.clear();
});

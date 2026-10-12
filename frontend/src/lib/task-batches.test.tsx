import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { reopenTaskBatch, useAutomationRunning } from "./task-batches";
import { useWorkspace } from "./store";
import type { Task, TrackedTask } from "./types";

beforeEach(() => {
  sessionStorage.clear(); localStorage.clear(); useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "member", name: "成员", email: "member@example.invalid", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => vi.restoreAllMocks());

function batch(count: number, kind: "analysis" | "prefill" = "prefill") {
  const tasks: TrackedTask[] = Array.from({ length: count }, (_, index) => ({
    id: String(index + 1), kind, projectId: "chapter", targetId: "target", title: "本话任务",
  }));
  useWorkspace.getState().addTasks(tasks);
  return useWorkspace.getState().tasks;
}
function show(kind: "analysis" | "prefill" = "prefill") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = renderHook(() => useAutomationRunning({ kind, projectId: "chapter", targetId: "target" }), {
    wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  });
  return { ...view, client };
}
function response(id: string, status: Task["status"]) {
  return new Response(JSON.stringify({ id, project_id: "chapter", target_id: "target", status, error: null }));
}

it.each(["analysis", "prefill"] as const)("polls only the %s frontier instead of five thousand accepted receipts", async kind => {
  batch(5000, kind);
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    expect(path).toBe(`/api/${kind}-tasks/1`);
    return response("1", "running");
  });
  const view = show(kind);
  await waitFor(() => expect(view.client.getQueryData<Task>(["task", kind, "1"])?.status).toBe("running"));
  expect(fetch).toHaveBeenCalledOnce();
  expect(view.result.current.running).toBe(true);
  expect(useWorkspace.getState().tasks).toHaveLength(5000);
  expect(view.client.getQueryCache().findAll({ queryKey: ["task-batch"] })).toHaveLength(1);
  view.unmount(); view.client.clear();
});

it("advances completed pages in bounded serial reads, continues past failures and skips missing pages", async () => {
  batch(19);
  const reads: string[] = [];
  let active = 0, maximum = 0;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    const id = String(path).split("/").at(-1)!;
    reads.push(id); maximum = Math.max(maximum, ++active);
    await Promise.resolve(); active--;
    if (id === "7") return new Response(JSON.stringify({ error: { code: "not_found" } }), { status: 404 });
    return response(id, id === "3" ? "failed" : id === "12" ? "cancelled" : "succeeded");
  });
  const view = show();
  const refresh = vi.spyOn(view.client, "invalidateQueries");
  await waitFor(() => expect(view.client.getQueryData<{ cursor: number }>(["task-batch", "prefill", "1", "member", "team"])?.cursor).toBe(8));
  expect(reads).toHaveLength(8);
  expect(view.result.current.running).toBe(true);
  await waitFor(() => expect(view.result.current.running).toBe(false), { timeout: 4000 });
  expect(reads).toEqual(Array.from({ length: 19 }, (_, index) => String(index + 1)));
  expect(maximum).toBe(1);
  expect(fetch).toHaveBeenCalledTimes(19);
  expect(refresh).toHaveBeenCalled();
  await act(async () => { await view.client.invalidateQueries(); });
  expect(fetch).toHaveBeenCalledTimes(19);
  view.unmount(); view.client.clear();
});

it("reopens an earlier failed receipt after explicit retry without rereading completed later pages", async () => {
  const tasks = batch(12);
  let retried = false;
  const reads: string[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    const id = String(path).split("/").at(-1)!;
    reads.push(id);
    return response(id, id === "2" ? retried ? "running" : "failed" : "succeeded");
  });
  const view = show();
  await waitFor(() => expect(view.result.current.running).toBe(false), { timeout: 3000 });
  expect(reads).toHaveLength(12);
  await act(async () => {
    retried = true;
    view.client.setQueryData<Task>(["task", "prefill", "2"], { id: "2", project_id: "chapter", target_id: "target", status: "queued", error: null });
    await reopenTaskBatch(view.client, tasks[1]);
  });
  await waitFor(() => expect(view.result.current.running).toBe(true));
  expect(reads.slice(12).every(id => id === "2")).toBe(true);
  expect(view.client.getQueryData<Task>(["task", "prefill", "12"])?.status).toBe("succeeded");
  view.unmount(); view.client.clear();
});

it("does not publish an old account's late frontier result into the new account", async () => {
  batch(19);
  let finish!: (value: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(resolve => { finish = resolve; }));
  const view = show();
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.getState().setUser({ id: "other", name: "另一位", email: "other@example.invalid", admin: false, disabled: false, is_placeholder: false }));
  await act(async () => finish(response("1", "running")));
  expect(view.result.current.running).toBe(false);
  expect(view.result.current.error).toBeUndefined();
  expect(view.client.getQueryData(["task", "prefill", "1"])).toBeUndefined();
  expect(useWorkspace.getState().tasks).toEqual([]);
  view.unmount(); view.client.clear();
});

it("silently rereads the same account's frontier after a team switch cancels a shared old read", async () => {
  batch(19);
  let finish!: (value: Response) => void, reads = 0;
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => {
    if (++reads === 1) return new Promise<Response>(resolve => { finish = resolve; });
    return response("1", "running");
  });
  const view = show();
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.getState().setActiveTeam("other-team"));
  await act(async () => finish(response("1", "succeeded")));
  expect(view.result.current.error).toBeUndefined();
  expect(view.result.current.running).toBe(true);
  expect(view.client.getQueryData(["task", "prefill", "1"])).toBeUndefined();
  await waitFor(() => expect(view.client.getQueryData<Task>(["task", "prefill", "1"])?.status).toBe("running"), { timeout: 2000 });
  expect(reads).toBe(2);
  expect(view.result.current.error).toBeUndefined();
  view.unmount(); view.client.clear();
});

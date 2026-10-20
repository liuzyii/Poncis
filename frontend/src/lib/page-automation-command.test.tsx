import { act, renderHook } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { ApiError } from "./api";
import { usePageAutomationCommand } from "./page-automation-command";
import type { Task } from "./types";

const receipt = (status: Task["status"]): Task => ({
  id: "task", project_id: "project", page_id: "page", status,
  queued_at: "2026-10-20T00:00:00Z", result: status === "succeeded" ? { items: [] } : null,
});
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); });

it.each(["analysis", "prefill"] as const)("keeps one %s command pending until typed polling returns a terminal result", async kind => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const fetch = vi.spyOn(globalThis, "fetch")
    .mockResolvedValueOnce(json(receipt("queued")))
    .mockResolvedValueOnce(json(receipt("running")))
    .mockResolvedValueOnce(json(receipt("succeeded")));
  const hook = renderHook(() => usePageAutomationCommand("actor:team:page"));
  let settled = false;
  const pending = hook.result.current(kind, "page", {}, () => true).then(value => { settled = true; return value; });
  await act(async () => vi.advanceTimersByTimeAsync(0));
  expect(settled).toBe(false);
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect(settled).toBe(false);
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect((await pending).status).toBe("succeeded");
  expect(fetch.mock.calls.map(([path]) => path)).toEqual([
    `/api/pages/page/${kind}`, `/api/${kind}-tasks/task`, `/api/${kind}-tasks/task`,
  ]);
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
});

it.each(["failed", "cancelled"] as const)("settles polling when the task is %s", async status => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(json(receipt("running"))).mockResolvedValueOnce(json(receipt(status)));
  const hook = renderHook(() => usePageAutomationCommand("scope"));
  const pending = hook.result.current("analysis", "page", {}, () => true);
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect((await pending).status).toBe(status);
  await act(async () => vi.advanceTimersByTimeAsync(5000));
  expect(fetch).toHaveBeenCalledTimes(2);
});

it.each(["page", "identity"])("aborts pending reads on %s changes instead of merging a late result", async change => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(json(receipt("running")));
  const hook = renderHook(({ scope }) => usePageAutomationCommand(scope), { initialProps: { scope: "actor:team:page" } });
  const pending = hook.result.current("analysis", "page", {}, () => true).catch(error => error);
  await act(async () => vi.advanceTimersByTimeAsync(0));
  hook.rerender({ scope: change === "page" ? "actor:team:another-page" : "new-login:team:page" });
  expect((await pending).name).toBe("AbortError");
  expect(fetch.mock.calls[0][1]?.signal?.aborted).toBe(true);
  await act(async () => vi.advanceTimersByTimeAsync(5000));
  expect(fetch).toHaveBeenCalledOnce();
});

it("surfaces a result-service failure without resubmitting or polling forever", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(json(receipt("running")))
    .mockResolvedValueOnce(json({ error: { code: "unavailable", message: "Result service unavailable" } }, 503));
  const hook = renderHook(() => usePageAutomationCommand("scope"));
  const pending = hook.result.current("prefill", "page", {}, () => true).catch(error => error);
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  const error = await pending;
  expect(error).toBeInstanceOf(ApiError);
  expect(error.status).toBe(503);
  await act(async () => vi.advanceTimersByTimeAsync(5000));
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("rejects a reused task ID from another queued timestamp", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(json(receipt("running")))
    .mockResolvedValueOnce(json({ ...receipt("succeeded"), queued_at: "2026-10-21T00:00:00Z" }));
  const hook = renderHook(() => usePageAutomationCommand("scope"));
  const pending = hook.result.current("analysis", "page", {}, () => true).catch(error => error);
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect((await pending).message).toBe("任务记录已变化，请重新载入。");
});

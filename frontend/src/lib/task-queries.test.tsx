import { type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  invalidateTaskQueries,
  pageAutomationPending,
  taskListPath,
  taskResultKey,
  useServerAutomationTasks,
  useTaskDetail,
  useTaskResultRecovery,
} from "./task-queries";
import { taskReceiptKey, taskSearch, type TaskRun } from "./task-types";
import { useWorkspace } from "./store";
const json = (value: unknown) => new Response(JSON.stringify(value));
const counts = {
  total: 196,
  queued: 0,
  running: 195,
  succeeded: 1,
  failed: 0,
  cancelled: 0,
};
const run = {
  id: "run",
  queued_at: "2026-10-19T00:00:00Z",
  kind: "analysis",
  project_id: "chapter",
  project_name: "第40话",
  status: "running",
  counts,
} as TaskRun;
const receipt = (id = "ready") => ({
  id,
  queued_at: "2026-10-19T00:00:00Z",
  project_id: "chapter",
  page_id: `page-${id}`,
  source_set_version: 5,
  status: "succeeded",
  result: { items: [] },
  error: null,
});
const item = (id: string, available = true) => ({
  task_id: id,
  queued_at: "2026-10-19T00:00:00Z",
  kind: "analysis",
  status: "succeeded",
  available,
  project_id: "chapter",
  page_id: `page-${id}`,
});
function mount(accept?: Parameters<typeof useServerAutomationTasks>[1]) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return {
    ...renderHook(
      () => useServerAutomationTasks("chapter", accept),
      {
        wrapper: ({ children }: { children: ReactNode }) => (
          <QueryClientProvider client={client}>{children}</QueryClientProvider>
        ),
      },
    ),
    client,
  };
}
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.setState({
    user: {
      id: "member",
      name: "成员",
      email: "m@a.c",
      admin: false,
      disabled: false,
      is_placeholder: false,
    },
    activeTeamId: "team",
    draftHydrationReady: true,
  });
});
afterEach(() => vi.restoreAllMocks());
it("preserves explicit scopes, all five detail filters and opaque cursors", () => {
  const search = taskSearch({
      projectId: "outside",
      pageId: "missing",
      after: "opaque:+/cursor",
      status: "failed",
      detailStatus: "queued",
      page: "2",
    }),
    url = new URL(taskListPath("team", search), location.origin);
  expect(url.searchParams.get("project_id")).toBe("outside");
  expect(url.searchParams.get("page_id")).toBe("missing");
  expect(url.searchParams.get("after")).toBe("opaque:+/cursor");
  expect(search).toMatchObject({ page: 2, detailStatus: "queued" });
  expect(taskSearch({ detailStatus: "awaiting" }).detailStatus).toBeUndefined();
});
it("restores retained results from running batches and never reads unavailable private or transient outputs", async () => {
  const accept = vi.fn(async () => {}),
    fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname === "/api/tasks") {
        expect(url.searchParams.has("status")).toBe(false);
        return json({ items: [run], active_count: 195 });
      }
      if (url.pathname === "/api/tasks/run") {
        expect(url.searchParams.get("status")).toBe("succeeded");
        expect(url.searchParams.get("limit")).toBe("500");
        return json({ group: run, items: [item("ready"), item("transient", false)] });
      }
      expect(url.pathname).toBe("/api/analysis-tasks/ready");
      return json(receipt());
    });
  const hook = mount(accept);
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true));
  expect(accept).toHaveBeenCalledOnce();
  expect(
    hook.client.getQueryData(
      taskResultKey(
        {
          actorId: "member",
          teamId: "team",
          identityVersion: useWorkspace.getState().identityVersion,
        },
        "analysis",
        "ready",
        "2026-10-19T00:00:00Z",
      ),
    ),
  ).toMatchObject({ id: "ready" });
  expect(fetch).toHaveBeenCalledTimes(3);
  hook.unmount();
  hook.client.clear();
});
it("bounds output reads and does not reread unchanged terminal history", async () => {
  let active = 0,
    maximum = 0,
    reads = 0,
    details = 0;
  const complete = {
    ...run,
    status: "succeeded",
    counts: { ...counts, total: 8, running: 0, succeeded: 8 },
  };
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname === "/api/tasks")
      return json({ items: [complete], active_count: 0 });
    if (url.pathname === "/api/tasks/run") {
      details++;
      return json({
        group: complete,
        items: Array.from({ length: 8 }, (_, i) => item(String(i))),
      });
    }
    active++;
    maximum = Math.max(maximum, active);
    reads++;
    await new Promise((resolve) => setTimeout(resolve, 1));
    active--;
    return json(receipt(url.pathname.split("/").at(-1)));
  });
  const hook = mount();
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true));
  expect(reads).toBe(8);
  expect(maximum).toBe(4);
  await act(async () => {
    await hook.result.current.refetch();
  });
  expect(reads).toBe(8);
  expect(details).toBe(1);
  hook.unmount();
  hook.client.clear();
});
it("refreshes known running batches even when they initially contain no successes", async () => {
  let successful = false;
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) => {
      const url = new URL(String(input), location.origin),
        current = {
          ...run,
          counts: { ...counts, succeeded: successful ? 1 : 0 },
        };
      if (url.pathname === "/api/tasks")
        return json({ items: [current], active_count: 1 });
      if (url.pathname === "/api/tasks/run")
        return json({ group: current, items: successful ? [item("ready")] : [] });
      return json(receipt());
    });
  const accept = vi.fn(async () => {}),
    hook = mount(accept);
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true));
  expect(accept).not.toHaveBeenCalled();
  successful = true;
  await act(async () => {
    await hook.result.current.refetch();
  });
  expect(accept).toHaveBeenCalledOnce();
  expect(
    fetch.mock.calls.filter(([path]) =>
      String(path).includes("/analysis-tasks/"),
    ),
  ).toHaveLength(1);
  hook.unmount();
  hook.client.clear();
});
it("rechecks a null analysis output after metadata invalidations instead of settling its revision", async () => {
  let outputs = 0,
    details = 0;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname === "/api/tasks")
      return json({ items: [run], active_count: 1 });
    if (url.pathname === "/api/tasks/run") {
      details++;
      return json({ group: run, items: [item("ready")] });
    }
    outputs++;
    return json({ ...receipt(), result: null });
  });
  const hook = mount();
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true));
  // The publication window is retried twice, and the unresolved revision stays eligible.
  expect(outputs).toBe(3);
  await act(async () => {
    await invalidateTaskQueries(hook.client, {
      actorId: "member",
      teamId: "team",
    });
  });
  expect(details).toBe(2);
  expect(outputs).toBe(6);
  hook.unmount();
  hook.client.clear();
});
it("briefly retries a prefill output published just after its successful status", async () => {
  let reads = 0;
  const complete = { ...run, kind: "prefill", status: "succeeded", counts: { ...counts, total: 1, running: 0, succeeded: 1 } };
  vi.spyOn(globalThis, "fetch").mockImplementation(async input => {
    const url = new URL(String(input), location.origin);
    if (url.pathname === "/api/tasks") return json({ items: [complete], active_count: 0 });
    if (url.pathname === "/api/tasks/run") return json({ group: complete, items: [{ ...item("ready"), kind: "prefill" }] });
    expect(url.pathname).toBe("/api/prefill-tasks/ready");
    reads++;
    return json({ ...receipt(), result: reads === 1 ? null : { items: [] } });
  });
  const accept = vi.fn(async () => {}), hook = mount(accept);
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true));
  expect(reads).toBe(2);
  expect(accept).toHaveBeenCalledOnce();
  await act(async () => { await hook.result.current.refetch(); });
  expect(reads).toBe(2);
  hook.unmount();
  hook.client.clear();
});
it("rechecks a null prefill output after the next summary refresh without a status change", async () => {
  let published = false, reads = 0, details = 0;
  const complete = { ...run, kind: "prefill", status: "succeeded", counts: { ...counts, total: 1, running: 0, succeeded: 1 } };
  vi.spyOn(globalThis, "fetch").mockImplementation(async input => {
    const url = new URL(String(input), location.origin);
    if (url.pathname === "/api/tasks") return json({ items: [complete], active_count: 0 });
    if (url.pathname === "/api/tasks/run") {
      details++;
      return json({ group: complete, items: [{ ...item("ready"), kind: "prefill" }] });
    }
    expect(url.pathname).toBe("/api/prefill-tasks/ready");
    reads++;
    return json({ ...receipt(), result: published ? { items: [] } : null });
  });
  const accept = vi.fn(async () => {}), hook = mount(accept);
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true));
  expect(reads).toBe(3);
  expect(accept).not.toHaveBeenCalled();
  published = true;
  await act(async () => { await hook.client.refetchQueries({ predicate: query => query.queryKey[0] === "task-runs" }); });
  await waitFor(() => expect(accept).toHaveBeenCalledOnce());
  expect(reads).toBe(4);
  expect(details).toBe(2);
  await act(async () => { await hook.result.current.refetch(); });
  expect(reads).toBe(4);
  hook.unmount();
  hook.client.clear();
});
it("does not publish a late output after the identity lifetime changes", async () => {
  let finish!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname === "/api/tasks") return json({ items: [run] });
    if (url.pathname === "/api/tasks/run")
      return json({ group: run, items: [item("ready")] });
    return new Promise((resolve) => {
      finish = resolve;
    });
  });
  const accept = vi.fn(async () => {}),
    hook = mount(accept);
  await waitFor(() => expect(finish).toBeDefined());
  act(() =>
    useWorkspace.setState((state) => ({
      identityVersion: state.identityVersion + 1,
    })),
  );
  await act(async () => finish(json(receipt())));
  expect(accept).not.toHaveBeenCalled();
  hook.unmount();
  hook.client.clear();
});
it("stops polling a settled detail while retaining an active detail interval", async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    json({ group: { ...run, status: "succeeded" }, items: [] }),
  );
  const hook = renderHook(() => useTaskDetail("run"), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true));
  const query = client.getQueryCache().getAll()[0],
    interval = query.options as { refetchInterval?: (q: unknown) => unknown };
  expect(interval.refetchInterval?.(query)).toBe(false);
  hook.unmount();
  client.clear();
});

it("cancels an in-flight result merge when deleting its task and refreshes export availability", async () => {
  let listed = true,
    finish!: (response: Response) => void;
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname === "/api/tasks")
        return json({
          items: listed ? [run] : [],
          active_count: listed ? 1 : 0,
        });
      if (url.pathname === "/api/tasks/run")
        return json({ group: run, items: [item("ready")] });
      return new Promise((resolve) => {
        finish = resolve;
      });
    });
  const accept = vi.fn(async () => {}),
    hook = mount(accept);
  await waitFor(() => expect(finish).toBeDefined());
  listed = false;
  await act(async () => {
    await invalidateTaskQueries(hook.client, {
      actorId: "member",
      teamId: "team",
    });
  });
  await act(async () => finish(json(receipt())));
  expect(accept).not.toHaveBeenCalled();
  expect(
    fetch.mock.calls.filter(([path]) =>
      String(path).includes("/analysis-tasks/"),
    ),
  ).toHaveLength(1);
  hook.unmount();
  hook.client.clear();
});

it("lets the initiating page command merge its captured drafts before background recovery", async () => {
 let finish!: () => void;
 const client=new QueryClient();
 const identity=useWorkspace.getState().identityVersion;
 const mutation=client.getMutationCache().build(client,{
  mutationKey:["page-automation","analysis"],
  mutationFn:(_input: {actorId:string;teamId:string;identity:number;projectId:string;pageId:string;deferRecovery?:boolean})=>new Promise<void>(resolve=>{finish=resolve;}),
 });
 const work=mutation.execute({actorId:"member",teamId:"team",identity,projectId:"chapter",pageId:"page-ready"});
 await waitFor(()=>expect(finish).toBeDefined());
 expect(pageAutomationPending(client,"analysis","chapter","page-ready")).toBe(true);
 expect(pageAutomationPending(client,"prefill","chapter","page-ready")).toBe(false);
 expect(pageAutomationPending(client,"analysis","chapter","other-page")).toBe(false);
 useWorkspace.setState({identityVersion:identity+1});
 expect(pageAutomationPending(client,"analysis","chapter","page-ready")).toBe(false);
 useWorkspace.setState({identityVersion:identity});
 finish();await work;
 expect(pageAutomationPending(client,"analysis","chapter","page-ready")).toBe(false);
 client.clear();
});
it("does not mark deferred page outputs consumed and restores them after the command settles", async () => {
 let finish!:()=>void;
 const accept=vi.fn(async()=>{});
 vi.spyOn(globalThis,"fetch").mockImplementation(async input=>{
  const url=new URL(String(input),location.origin);
  if(url.pathname==="/api/tasks")return json({items:[run],active_count:195});
  if(url.pathname==="/api/tasks/run")return json({group:run,items:[{...item("ready"),page_id:"page-ready"}]});
  return json(receipt());
 });
 const hook=mount(accept);
 const mutation=hook.client.getMutationCache().build(hook.client,{
  mutationKey:["page-automation","analysis"],
  mutationFn:(_input: {actorId:string;teamId:string;identity:number;projectId:string;pageId:string})=>new Promise<void>(resolve=>{finish=resolve;}),
 });
 const work=mutation.execute({actorId:"member",teamId:"team",identity:useWorkspace.getState().identityVersion,projectId:"chapter",pageId:"page-ready"});
 await waitFor(()=>expect(hook.result.current.isSuccess).toBe(true));
 expect(accept).not.toHaveBeenCalled();
 finish();await work;
 await act(async()=>{await hook.result.current.refetch();});
 expect(accept).toHaveBeenCalledOnce();
 hook.unmount();hook.client.clear();
});

it("distinguishes reused task ids and rejects a delivery without its backend queued time", () => {
  expect(taskReceiptKey("member", "team", "analysis", "ready", "2026-10-19T00:00:00Z"))
    .not.toBe(taskReceiptKey("member", "team", "analysis", "ready", "2026-10-18T00:00:00Z"));
  expect(() => taskReceiptKey("member", "team", "analysis", "ready")).toThrow("任务缺少入队时间");
});
it("recovers a rebuilt batch with the same ids and counts when its queued time changes", async () => {
  let queuedAt = "2026-10-18T00:00:00Z", outputReads = 0;
  vi.spyOn(globalThis, "fetch").mockImplementation(async input => {
    const url = new URL(String(input), location.origin);
    const completed = { ...run, queued_at: queuedAt, status: "succeeded", counts: { ...counts, running: 0, succeeded: 1 } };
    if (url.pathname === "/api/tasks") return json({ items: [completed], active_count: 0 });
    if (url.pathname === "/api/tasks/run") return json({ group: completed, items: [{ ...item("ready"), queued_at: queuedAt }] });
    outputReads++;
    return json({ ...receipt(), queued_at: queuedAt });
  });
  const accept = vi.fn(async () => {}), hook = mount(accept);
  await waitFor(() => expect(accept).toHaveBeenCalledTimes(1));
  queuedAt = "2026-10-19T00:00:00Z";
  await act(async () => { await invalidateTaskQueries(hook.client, { actorId: "member", teamId: "team" }); });
  await waitFor(() => expect(accept).toHaveBeenCalledTimes(2));
  expect(outputReads).toBe(2);
  await act(async () => { await hook.result.current.refetch(); });
  expect(accept).toHaveBeenCalledTimes(2);
  hook.unmount(); hook.client.clear();
});

it.each([
  ["task id", { id: "other-task" }],
  ["queued time", { queued_at: "2026-10-20T00:00:00Z" }],
  ["missing queued time", { queued_at: undefined }],
  ["project", { project_id: "other-chapter" }],
  ["page", { page_id: "other-page" }],
  ["missing page", { page_id: undefined }],
] as const)("rejects a recovered output with a different %s before caching or consuming it", async (_name, mismatch) => {
  let invalid = true, reads = 0;
  const completed = { ...run, status: "succeeded", counts: { ...counts, total: 1, running: 0, succeeded: 1 } };
  vi.spyOn(globalThis, "fetch").mockImplementation(async input => {
    const url = new URL(String(input), location.origin);
    if (url.pathname === "/api/tasks") return json({ items: [completed], active_count: 0 });
    if (url.pathname === "/api/tasks/run") return json({ group: completed, items: [item("ready")] });
    reads++;
    return json(invalid ? { ...receipt(), ...mismatch } : receipt());
  });
  const accept = vi.fn(async () => {}), hook = mount(accept);
  await waitFor(() => expect(hook.result.current.isError).toBe(true));
  expect(accept).not.toHaveBeenCalled();
  expect(useWorkspace.getState().receivedResults).toEqual({});
  expect(hook.client.getQueryData(taskResultKey({
    actorId: "member", teamId: "team", identityVersion: useWorkspace.getState().identityVersion,
  }, "analysis", "ready", item("ready").queued_at))).toBeUndefined();
  invalid = false;
  await act(async () => { await hook.result.current.refetch(); });
  expect(accept).toHaveBeenCalledOnce();
  expect(reads).toBe(2);
  hook.unmount(); hook.client.clear();
});

it.each([false, true])("rechecks a cached term receipt identity before delivery (mismatch=%s)", async mismatch => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const { page_id: _page, ...termItem } = { ...item("ready"), kind: "terms" };
  const { page_id: _receiptPage, ...termReceipt } = receipt();
  const completed = { ...run, kind: "terms", status: "succeeded", counts: { ...counts, total: 1, running: 0, succeeded: 1 } };
  const cached = { ...termReceipt, queued_at: mismatch ? "2026-10-20T00:00:00Z" : termItem.queued_at };
  client.setQueryData(taskResultKey({
    actorId: "member", teamId: "team", identityVersion: useWorkspace.getState().identityVersion,
  }, "terms", "ready", termItem.queued_at), cached);
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async input => {
    const url = new URL(String(input), location.origin);
    if (url.pathname === "/api/tasks") return json({ items: [completed], active_count: 0 });
    if (url.pathname === "/api/tasks/run") return json({ group: completed, items: [termItem] });
    throw new Error("A fresh term output should come from the query cache");
  });
  const accept = vi.fn(async () => {});
  const hook = renderHook(() => useTaskResultRecovery({
    scope: { projectSetId: "series" }, kinds: ["terms"], enabled: true, accept,
  }), { wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider> });
  await waitFor(() => expect(mismatch ? hook.result.current.isError : hook.result.current.isSuccess).toBe(true));
  expect(accept).toHaveBeenCalledTimes(mismatch ? 0 : 1);
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(useWorkspace.getState().receivedResults).toEqual({});
  hook.unmount(); client.clear();
});

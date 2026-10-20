import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { useCollaboration } from "./queries";
import { sourceDraftKey, useWorkspace } from "./store";
import { receiveAutomationResult } from "./automation-drafts";
import type { AnalysisTask, PageDetail, Source } from "./types";

class Socket {
  static instances: Socket[] = [];
  onopen?: () => void;
  onmessage?: (event?: { data: string }) => void;
  onclose?: (event: { code: number }) => void;
  onerror?: () => void;
  constructor() { Socket.instances.push(this); }
  close() { this.onclose?.({ code: 1000 }); }
}

const notification = (kind: string) => ({
  data: JSON.stringify({ project_id: "chapter", object_id: "1", kind }),
});

function setup() {
  vi.useFakeTimers();
  vi.stubGlobal("WebSocket", Socket);
  useWorkspace.getState().setUser({ id: "account", name: "成员", email: "member@example.test", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("team-one");
  const client = new QueryClient();
  const refresh = vi.spyOn(client, "invalidateQueries").mockResolvedValue();
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  const hook = renderHook(() => useCollaboration("chapter"), { wrapper });
  return { ...hook, client, refresh, socket: Socket.instances.at(-1)! };
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  Socket.instances = [];
  useWorkspace.getState().reset();
});

it("coalesces a batch of collaboration events without cancelling active reads or polling tasks", async () => {
  const { refresh, socket } = setup();
  act(() => {
    socket.onopen?.();
    // Real project events, including the task kinds emitted by prefill/analysis/export.
    for (let n = 0; n < 20; n++) socket.onmessage?.(notification(["page", "prefill", "analysis", "export"][n % 4]));
  });
  expect(refresh).not.toHaveBeenCalled();
  await act(async () => vi.advanceTimersByTimeAsync(80));
  expect(refresh).toHaveBeenCalledTimes(1);
  expect(refresh.mock.calls[0][1]).toEqual({ cancelRefetch: false });
  const predicate = refresh.mock.calls[0][0]!.predicate!;
  expect(predicate({ queryKey: ["task-runs", "account", "team", 1] } as never)).toBe(false);
  expect(predicate({ queryKey: ["task-run-detail", "account", "team", 1] } as never)).toBe(false);
  expect(predicate({ queryKey: ["task-result-discovery", "account", "team", 1] } as never)).toBe(false);
  expect(predicate({ queryKey: ["task-output", "account", "team", 1, "prefill", "1"] } as never)).toBe(false);
  expect(predicate({ queryKey: ["me"] } as never)).toBe(false);
  expect(predicate({ queryKey: ["asset-url", "image", "cover"] } as never)).toBe(false);
  expect(predicate({ queryKey: ["asset-ratio", "image"] } as never)).toBe(false);
  expect(predicate({ queryKey: ["progress", "chapter"] } as never)).toBe(true);
});
it("refreshes content for a task notification instead of dropping the event", async () => {
  const { refresh, socket } = setup();
  act(() => socket.onmessage?.(notification("prefill")));
  await act(async () => vi.advanceTimersByTimeAsync(80));
  expect(refresh).toHaveBeenCalledTimes(1);
  const predicate = refresh.mock.calls[0][0]!.predicate!;
  expect(predicate({ queryKey: ["task-runs", "account", "team", 1] } as never)).toBe(false);
  expect(predicate({ queryKey: ["progress", "chapter"] } as never)).toBe(true);
});

it("defers an early websocket result so the initiating HTTP command keeps its overwrite choice", async () => {
  const { client, socket } = setup();
  vi.useRealTimers();
  useWorkspace.setState({ draftHydrationReady: true });
  const source: Source = { id: "source", page_id: "page", raw: "已有原文", x: 0.2, y: 0.3, position_type: "inside", order: 1 };
  const detail: PageDetail = {
    page: { id: "page", project_id: "chapter", name: "page.jpg", display_name: "本页", kind: "image", order_key: 1, asset_id: "asset" },
    sources: [source],
  };
  const task: AnalysisTask = {
    id: "task", queued_at: "2026-10-19T00:00:00Z", project_id: "chapter", page_id: "page", status: "succeeded",
    captured_sources: [source], result: { items: [{ item_key: "source", source_id: "source", order: 1, content: "重新提取的原文", x:0.2,y:0.3,position_type:"inside", translation: "" }] },
  };
  const sent = { actorId: "account", teamId: "team-one", identity: useWorkspace.getState().identityVersion, projectId: "chapter", pageId: "page" };
  const context = { userId: sent.actorId, teamId: sent.teamId, identityVersion: sent.identity, projectId: sent.projectId };
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify(detail)));
  client.setQueryData(["page", "page"], detail);
  let finish!: () => void;
  const mutation = client.getMutationCache().build(client, {
    mutationKey: ["page-automation", "analysis"],
    mutationFn: async (_input: typeof sent) => {
      await new Promise<void>(resolve => { finish = resolve; });
      return receiveAutomationResult(client, "analysis", task, context, { overwrite: true, drafts: {} });
    },
  });
  const work = mutation.execute(sent);
  await act(async () => {});
  expect(finish).toBeDefined();
  await act(async () => { socket.onmessage?.({ data: JSON.stringify({ kind: "analysis_result", project_id: "chapter", object_id: task.id, task }) }); });
  expect(fetch).not.toHaveBeenCalled();
  expect(useWorkspace.getState().receivedResults).toEqual({});
  expect(useWorkspace.getState().drafts).toEqual({});
  await act(async () => { finish(); expect(await work).toBe(1); });
  expect(useWorkspace.getState().drafts[sourceDraftKey(source.id, sent.actorId)]).toEqual({ content: "重新提取的原文" });
  expect(useWorkspace.getState().receivedResults["account:team-one:analysis:task:2026-10-19T00:00:00Z"]).toEqual({ received: true });
});

it("queues one final read for changes that arrive during a refresh", async () => {
  const { refresh, socket } = setup();
  let finish!: () => void;
  refresh.mockImplementationOnce(() => new Promise<void>(resolve => { finish = resolve; }));
  act(() => socket.onmessage?.());
  await act(async () => vi.advanceTimersByTimeAsync(80));
  act(() => { for (let n = 0; n < 15; n++) socket.onmessage?.(); });
  await act(async () => vi.advanceTimersByTimeAsync(200));
  expect(refresh).toHaveBeenCalledTimes(1);
  await act(async () => finish());
  await act(async () => vi.advanceTimersByTimeAsync(80));
  expect(refresh).toHaveBeenCalledTimes(2);
});

it("drops queued refreshes when leaving the project", async () => {
  const { refresh, socket, unmount } = setup();
  act(() => socket.onmessage?.());
  unmount();
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect(refresh).not.toHaveBeenCalled();
});
it.each(["team", "account"])("reconnects the same project after changing %s and ignores the old socket", async (scope) => {
  const { refresh, socket, result } = setup();
  act(() => socket.onopen?.());
  await act(async () => vi.advanceTimersByTimeAsync(80));
  refresh.mockClear();
  act(() => {
    if (scope === "team") useWorkspace.getState().setActiveTeam("team-two");
    else useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, id: "other-account" });
  });
  const replacement = Socket.instances.at(-1)!;
  expect(replacement).not.toBe(socket);
  expect(result.current).toBe(false);
  act(() => { socket.onopen?.(); socket.onmessage?.(); socket.onerror?.(); socket.onclose?.({ code: 1008 }); });
  await act(async () => vi.advanceTimersByTimeAsync(100));
  expect(refresh).not.toHaveBeenCalled();
  expect(result.current).toBe(false);
  act(() => replacement.onopen?.());
  expect(result.current).toBe(true);
  act(() => socket.onclose?.({ code: 1000 }));
  expect(result.current).toBe(true);
  await act(async () => vi.advanceTimersByTimeAsync(1100));
  expect(Socket.instances).toHaveLength(2);
});
it("closes collaboration when the account expires without reconnecting", async () => {
  const { socket, result } = setup();
  act(() => socket.onopen?.());
  act(() => useWorkspace.getState().setUser(null));
  expect(result.current).toBe(false);
  await act(async () => vi.advanceTimersByTimeAsync(2000));
  expect(Socket.instances).toHaveLength(1);
});

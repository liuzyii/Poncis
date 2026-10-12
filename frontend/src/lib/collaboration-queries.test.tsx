import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { useCollaboration } from "./queries";
import { useWorkspace } from "./store";

class Socket {
  static instances: Socket[] = [];
  onopen?: () => void;
  onmessage?: () => void;
  onclose?: (event: { code: number }) => void;
  onerror?: () => void;
  constructor() { Socket.instances.push(this); }
  close() { this.onclose?.({ code: 1000 }); }
}

function setup() {
  vi.useFakeTimers();
  vi.stubGlobal("WebSocket", Socket);
  useWorkspace.getState().setUser({ id: "account", name: "成员", email: "member@example.test", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("team-one");
  const client = new QueryClient();
  const refresh = vi.spyOn(client, "invalidateQueries").mockResolvedValue();
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  const hook = renderHook(() => useCollaboration("chapter"), { wrapper });
  return { ...hook, refresh, socket: Socket.instances.at(-1)! };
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
  act(() => { socket.onopen?.(); for (let n = 0; n < 20; n++) socket.onmessage?.(); });
  expect(refresh).not.toHaveBeenCalled();
  await act(async () => vi.advanceTimersByTimeAsync(80));
  expect(refresh).toHaveBeenCalledTimes(1);
  expect(refresh.mock.calls[0][1]).toEqual({ cancelRefetch: false });
  const predicate = refresh.mock.calls[0][0]!.predicate!;
  expect(predicate({ queryKey: ["task", "prefill", "1"] } as never)).toBe(false);
  expect(predicate({ queryKey: ["me"] } as never)).toBe(false);
  expect(predicate({ queryKey: ["asset-url", "image", "cover"] } as never)).toBe(false);
  expect(predicate({ queryKey: ["asset-ratio", "image"] } as never)).toBe(false);
  expect(predicate({ queryKey: ["progress", "chapter"] } as never)).toBe(true);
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

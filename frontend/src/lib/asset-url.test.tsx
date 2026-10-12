import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { useAssetURL } from "./asset-url";

const clients: QueryClient[] = [];
const now = new Date("2026-10-12T10:00:00Z");
const cachedURL = "https://preview.example.invalid/page.jpg?signature=cached";

function setup(expiresIn: number, variant: "original" | "cover" = "cover") {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(now);
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: 15_000, retry: false } } });
  clients.push(client);
  client.setQueryData(variant === "cover" ? ["asset-url", "501", "cover"] : ["asset-url", "501"], {
    url: cachedURL,
    expires_at: new Date(now.getTime() + expiresIn).toISOString(),
  });
  const fetcher = vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({
    url: "https://preview.example.invalid/page.jpg?signature=renewed",
    expires_at: new Date(Date.now() + 15 * 60_000).toISOString(),
  })));
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  return { client, fetcher, wrapper };
}

afterEach(() => {
  for (const client of clients.splice(0)) client.clear();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

it("reuses the same thumbnail signature after returning to the project beyond the business cache stale time", () => {
  const { wrapper, fetcher } = setup(15 * 60_000);
  const first = renderHook(() => useAssetURL("501", "cover"), { wrapper });
  expect(first.result.current.data?.url).toBe(cachedURL);
  first.unmount();
  vi.setSystemTime(new Date(now.getTime() + 60_000));
  const returned = renderHook(() => useAssetURL("501", "cover"), { wrapper });
  expect(returned.result.current.data?.url).toBe(cachedURL);
  expect(fetcher).not.toHaveBeenCalled();
});

it("renews a cached thumbnail before its signed URL expires", async () => {
  const { wrapper, fetcher } = setup(20_000);
  const { result } = renderHook(() => useAssetURL("501", "cover"), { wrapper });
  await waitFor(() => expect(result.current.data?.url).toContain("signature=renewed"));
  expect(fetcher).toHaveBeenCalledOnce();
  expect(fetcher.mock.calls[0][0]).toBe("/api/assets/501/access?variant=cover");
});

it("does not renew an offscreen asset until enabled and uses the existing original-image cache identity", async () => {
  const { wrapper, fetcher } = setup(60_000, "original");
  const { result, rerender } = renderHook(({ enabled }) => useAssetURL("501", "original", enabled), {
    wrapper, initialProps: { enabled: false },
  });
  vi.setSystemTime(new Date(now.getTime() + 90_000));
  expect(fetcher).not.toHaveBeenCalled();
  rerender({ enabled: true });
  await waitFor(() => expect(result.current.data?.url).toContain("signature=renewed"));
  expect(fetcher).toHaveBeenCalledOnce();
  expect(fetcher.mock.calls[0][0]).toBe("/api/assets/501/access");
  expect(fetcher.mock.calls[0][1]?.signal).toBeInstanceOf(AbortSignal);
});

it("renews a visible asset at the expiry margin while the page stays open", async () => {
  const { wrapper, fetcher } = setup(45_000);
  vi.useRealTimers();
  vi.useFakeTimers();
  vi.setSystemTime(now);
  renderHook(() => useAssetURL("501", "cover"), { wrapper });
  await act(async () => { await vi.advanceTimersByTimeAsync(14_000); });
  expect(fetcher).not.toHaveBeenCalled();
  await act(async () => { await vi.advanceTimersByTimeAsync(1_000); });
  expect(fetcher).toHaveBeenCalledOnce();
});

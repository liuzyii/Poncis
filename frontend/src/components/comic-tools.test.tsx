import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ComicTools } from "./comic-tools";
import { NoticeProvider } from "./ui";
import { sourceDraftKey, useWorkspace } from "../lib/store";
import type { AnalysisTask, Page, PageDetail, Source } from "../lib/types";

const page: Page = {
  id: "file",
  project_id: "project",
  name: "page.jpg",
  display_name: "page",
  kind: "image",
  order_key: 1,
  asset_id: "asset",
};
const source = (id: string, raw = ""): Source => ({
  id,
  page_id: "file",
  raw,
  x: null,
  y: null,
  position_type: null,
  order: 1,
});
const task = (sources: Source[]): AnalysisTask => ({
  id: "task",
  queued_at: "2026-10-19T00:00:00Z",
  project_id: "project",
  page_id: "file",
  status: "succeeded",
  captured_sources: structuredClone(sources),
  result: {
    items: sources.map((value) => ({
      item_key: value.id,
      source_id: value.id,
      content: `提取${value.id}`,
      order: value.order,
      x: value.x ?? undefined,
      y: value.y ?? undefined,
      position_type: value.position_type ?? undefined,
      translation: "",
    })),
  },
});
afterEach(() => vi.useRealTimers());
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.setState({
    user: {
      id: "actor",
      name: "用户",
      email: "a@b.c",
      admin: false,
      disabled: false,
      is_placeholder: false,
    },
    activeTeamId: "team",
    draftHydrationReady: true,
  });
});
function mount(sources: Source[], file: Page = page) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  client.setQueryData<PageDetail>(["page", "file"], { page: file, sources });
  render(
    <QueryClientProvider client={client}>
      <NoticeProvider>
        <ComicTools projectId="project" pageId="file" file={file} />
      </NoticeProvider>
    </QueryClientProvider>,
  );
}

it("keeps the original overwrite choice and draft baseline while a running receipt is polled", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const sources = [source("first", "旧原文"), { ...source("second", "另一条原文"), order: 2 }];
  const result = task(sources);
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/file/analysis") return new Response(JSON.stringify({ ...result, status: "running", result: null }));
    if (path === "/api/analysis-tasks/task") return new Promise<Response>(resolve => { finish = resolve; });
    if (path === "/api/pages/file") return new Response(JSON.stringify({ page, sources }));
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  mount(sources);
  fireEvent.click(screen.getByRole("checkbox", { name: "替换已有输入" }));
  fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  await act(async () => vi.advanceTimersByTimeAsync(0));
  expect((screen.getByRole("button", { name: "原文提取" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByText("没有需要补充的内容。")).toBeNull();
  act(() => useWorkspace.getState().setDraft(sourceDraftKey("second", "actor"), { content: "请求期间输入" }));
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect(finish).toBeDefined();
  await act(async () => finish(new Response(JSON.stringify(result))));
  await act(async () => vi.advanceTimersByTimeAsync(0));
  expect(useWorkspace.getState().drafts[sourceDraftKey("first", "actor")]?.content).toBe("提取first");
  expect(useWorkspace.getState().drafts[sourceDraftKey("second", "actor")]?.content).toBe("请求期间输入");
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
});

it("sends a page recognition request and turns results into ordinary drafts", async () => {
  const sources = [source("empty"), { ...source("filled", "已有原文"), order: 2 }];
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (path === "/api/pages/file/analysis") {
      expect(options?.method).toBe("POST");
      return new Response(JSON.stringify(task(sources)));
    }
    if (path === "/api/pages/file")
      return new Response(JSON.stringify({ page, sources }));
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  mount(sources);
  fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  const post = fetch.mock.calls.find(([path]) => path === "/api/pages/file/analysis")!;
  expect(JSON.parse(post[1]!.body as string)).toEqual({
    page_id: "file",
  });
  await waitFor(() =>
    expect(useWorkspace.getState().drafts[sourceDraftKey("empty", "actor")]?.content).toBe("提取empty"),
  );
});

it("uses the checked overwrite policy for saved filled entries after their positions are swapped", async () => {
  const sources = [
    { ...source("4", "旧原文4"), order: 2, x: 0.7, y: 0.3 },
    { ...source("5", "旧原文5"), order: 1, x: 0.2, y: 0.4 },
  ];
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path) => {
    if (path === "/api/pages/file/analysis") {
      const value = task(sources);
      value.result!.items.reverse();
      return new Response(JSON.stringify(value));
    }
    if (path === "/api/pages/file") return new Response(JSON.stringify({ page, sources }));
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  mount(sources);
  fireEvent.click(screen.getByRole("checkbox", { name: "替换已有输入" }));
  fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  await waitFor(() => expect(useWorkspace.getState().drafts[sourceDraftKey("4", "actor")]?.content).toBe("提取4"));
  expect(useWorkspace.getState().drafts[sourceDraftKey("5", "actor")]?.content).toBe("提取5");
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
});

it("disables extraction for a page without an original image", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  mount([], { ...page, asset_id: null });
  expect((screen.getByRole("button", { name: "原文提取" }) as HTMLButtonElement).disabled).toBe(true);
  expect(fetch).not.toHaveBeenCalled();
});

it("provides one extraction action even when the page has no entries", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  mount([]);
  expect(screen.getAllByRole("button")).toHaveLength(1);
  expect((screen.getByRole("button", { name: "原文提取" }) as HTMLButtonElement).disabled).toBe(false);
  expect(screen.queryByRole("button", { name: "自动标记" })).toBeNull();
  expect(screen.queryByRole("button", { name: "标记并提取原文" })).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it("keeps input typed while the analysis request is in flight", async () => {
  const sources = [source("empty")];
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path) => {
    if (path === "/api/pages/file/analysis")
      return new Promise<Response>(resolve => { finish = resolve; });
    if (path === "/api/pages/file")
      return new Response(JSON.stringify({ page, sources }));
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  mount(sources);
  fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.getState().setDraft(sourceDraftKey("empty", "actor"), { content: "请求期间输入" }));
  await act(async () => finish(new Response(JSON.stringify(task(sources)))));
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  expect(useWorkspace.getState().drafts[sourceDraftKey("empty", "actor")]).toEqual({ content: "请求期间输入" });
});

it("ignores a late analysis receipt from the previous login identity", async () => {
  const sources = [source("empty")];
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path) => {
    if (path === "/api/pages/file/analysis")
      return new Promise<Response>(resolve => { finish = resolve; });
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  mount(sources);
  fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.setState(state => ({ identityVersion: state.identityVersion + 1 })));
  await act(async () => finish(new Response(JSON.stringify(task(sources)))));
  expect(fetch).toHaveBeenCalledOnce();
  expect(useWorkspace.getState().drafts).toEqual({});
});

it("reports unread originals in a short notice instead of treating partial extraction as complete", async () => {
  const sources = [source("first"), { ...source("last"), order: 2 }];
  vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/file/analysis") {
      const result = task(sources);
      result.result!.items[1].content = "";
      return new Response(JSON.stringify(result));
    }
    if (path === "/api/pages/file") return new Response(JSON.stringify({ page, sources }));
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  mount(sources);
  fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  await screen.findByText("已补充 1 条，1 条未能识别。");
  expect(screen.queryByText("没有需要补充的内容。")).toBeNull();
  expect(useWorkspace.getState().drafts[sourceDraftKey("last", "actor")]).toBeUndefined();
});

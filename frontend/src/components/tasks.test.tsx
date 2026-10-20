import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "./ui";
import { ExportDialog, PrefillButton } from "./tasks";
import { draftKey, useWorkspace } from "../lib/store";
import { pageAutomationPending } from "../lib/task-queries";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ children, params, ...props }: {
    children: React.ReactNode;
    params?: { projectId?: string; fileId?: string };
  }) => <a {...props} href={`/projects/${params?.projectId || ""}`}>{children}</a>,
}));

const scrollIntoView = Object.getOwnPropertyDescriptor(Element.prototype, "scrollIntoView");
const hasPointerCapture = Object.getOwnPropertyDescriptor(Element.prototype, "hasPointerCapture");
beforeAll(() => {
  Object.defineProperty(Element.prototype, "scrollIntoView", { configurable: true, value: vi.fn() });
  Object.defineProperty(Element.prototype, "hasPointerCapture", { configurable: true, value: () => false });
});
afterAll(() => {
  if (scrollIntoView) Object.defineProperty(Element.prototype, "scrollIntoView", scrollIntoView);
  else delete (Element.prototype as Partial<Element>).scrollIntoView;
  if (hasPointerCapture) Object.defineProperty(Element.prototype, "hasPointerCapture", hasPointerCapture);
  else delete (Element.prototype as Partial<Element>).hasPointerCapture;
});
const user = {
  id: "member",
  name: "成员",
  email: "member@example.test",
  admin: false,
  disabled: false,
  is_placeholder: false,
};
function mount(content: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } },
  });
  return {
    ...render(
      <QueryClientProvider client={client}>
        <NoticeProvider>{content}</NoticeProvider>
      </QueryClientProvider>,
    ),
    client,
  };
}
beforeEach(() => {
  vi.restoreAllMocks();
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser(user);
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers(); });

it("creates an export with the current format and proofread-only mode", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    const url = String(path);
    if (url.startsWith("/api/projects/project/exports") && !options?.method)
      return new Response("[]");
    if (url === "/api/projects/project/exports" && options?.method === "POST")
      return new Response(JSON.stringify({ task_id: "task" }));
    if (url.startsWith("/api/tasks"))
      return new Response(JSON.stringify({ items: [], total: 0, active_count: 0 }));
    throw new Error(`Unexpected request: ${url}`);
  });
  mount(<ExportDialog projectId="project" open onOpenChange={vi.fn()} />);
  const user = userEvent.setup();
  const format = screen.getByRole("combobox", { name: "导出格式" });
  await user.click(format);
  await user.click(await screen.findByRole("option", { name: /LabelPlus/ }));
  const mode = screen.getByRole("combobox", { name: "译文" });
  await user.click(mode);
  await user.click(await screen.findByRole("option", { name: "已校对" }));
  fireEvent.click(screen.getByRole("button", { name: "创建导出" }));
  await waitFor(() =>
    expect(fetch.mock.calls.some(([path, options]) =>
      path === "/api/projects/project/exports" && options?.method === "POST",
    )).toBe(true),
  );
  expect(fetch).toHaveBeenCalledWith("/api/projects/project/exports", expect.objectContaining({
    method: "POST",
    body: JSON.stringify({ format: "labelplus", mode: "proofread_only" }),
  }));
});

it("translates one page from saved originals without an idempotency key or version", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(JSON.stringify({
      id: "task",
      project_id: "project",
      page_id: "page",
      status: "queued",
      queued_at: "2026-10-20T00:00:00Z",
      result: null,
    })),
  );
  mount(<PrefillButton projectId="project" pageId="page" />);
  fireEvent.click(screen.getByRole("button", { name: "预填缺项" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  expect(fetch).toHaveBeenCalledWith("/api/pages/page/prefill", expect.objectContaining({
    method: "POST",
    body: JSON.stringify({}),
  }));
  expect((fetch.mock.calls[0][1]?.headers as Headers).has("Idempotency-Key")).toBe(false);
});

it("keeps prefill busy for a running receipt and applies the eventual typed result", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  const source = { id: "source", page_id: "page", raw: "保存済み", order: 1, x: null, y: null, position_type: null };
  const task = { id: "task", project_id: "project", page_id: "page", queued_at: "2026-10-20T00:00:00Z" };
  vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/pages/page/prefill") return new Response(JSON.stringify({ ...task, status: "running", result: null }));
    if (path === "/api/prefill-tasks/task") return new Response(JSON.stringify({ ...task, status: "succeeded",
      captured_sources: [source], captured_translations: { source: null },
      result: { items: [{ item_key: "source", source_id: "source", translation: "已保存" }] },
    }));
    if (path === "/api/pages/page") return new Response(JSON.stringify({ page: { id: "page", project_id: "project", kind: "text" }, sources: [source] }));
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  mount(<PrefillButton projectId="project" pageId="page" />);
  fireEvent.click(screen.getByRole("button", { name: "预填缺项" }));
  await act(async () => vi.advanceTimersByTimeAsync(0));
  expect((screen.getByRole("button", { name: "预填缺项" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByText("没有需要补充的译文。")).toBeNull();
  await act(async () => vi.advanceTimersByTimeAsync(1000));
  expect(useWorkspace.getState().drafts[draftKey("source", "member")]?.content).toBe("已保存");
});

it("defers prefill recovery only for the current login and ignores its late reply after a new login", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const view = mount(<PrefillButton projectId="project" pageId="page" />);
  fireEvent.click(screen.getByRole("button", { name: "预填缺项" }));
  await waitFor(() => expect(finish).toBeDefined());
  expect(pageAutomationPending(view.client, "prefill", "project", "page")).toBe(true);
  act(() => useWorkspace.setState(state => ({ identityVersion: state.identityVersion + 1 })));
  expect(pageAutomationPending(view.client, "prefill", "project", "page")).toBe(false);
  await act(async () => finish(new Response(JSON.stringify({
    id: "old-login-task", status: "succeeded", page_id: "page", project_id: "project",
    queued_at: "2026-10-20T00:00:00Z", result: { items: [] },
  }))));
  await waitFor(() => expect(view.client.getMutationCache().getAll()[0].state.status).toBe("error"));
  expect(fetch).toHaveBeenCalledOnce();
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(screen.queryByText("没有需要补充的译文。")).toBeNull();
  expect(screen.queryByRole("status")).toBeNull();
});

it("credits an old export to its original team without closing or notifying the new team's dialog", async () => {
  let finish!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (String(path).startsWith("/api/tasks"))
      return new Response(JSON.stringify({ items: [], total: 0, active_count: 0 }));
    if (path === "/api/projects/project/exports" && options?.method === "POST")
      return new Promise(resolve => { finish = resolve; });
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  const created = vi.fn(), changed = vi.fn();
  const view = mount(<ExportDialog projectId="project" open onCreated={created} onOpenChange={changed} />);
  view.client.setQueryData(["exports", "member", "team", "project"], []);
  view.client.setQueryData(["exports", "member", "next-team", "project"], []);
  fireEvent.click(screen.getByRole("button", { name: "创建导出" }));
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.getState().setActiveTeam("next-team"));
  await act(async () => finish(new Response(JSON.stringify({ task_id: "old-team-task" }))));
  await waitFor(() => expect(view.client.getQueryState(["exports", "member", "team", "project"])?.isInvalidated).toBe(true));
  expect(view.client.getQueryState(["exports", "member", "next-team", "project"])?.isInvalidated).toBe(false);
  expect(created).not.toHaveBeenCalled();
  expect(changed).not.toHaveBeenCalled();
  expect(screen.queryByText("导出任务已提交")).toBeNull();
});

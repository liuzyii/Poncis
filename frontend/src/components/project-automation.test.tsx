import { StrictMode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ProjectAutomation } from "./project-automation";
import { NoticeProvider } from "./ui";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";

const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
const permissions = ["translation.prefill", "source.edit", "translation.edit", "project.manage"];
beforeEach(() => {
  sessionStorage.clear(); useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "601", name: "翻译", email: "test@example.invalid", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("301");
});
afterEach(() => vi.restoreAllMocks());
function show(grants = permissions, strict = false) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const content = <QueryClientProvider client={client}><NoticeProvider><ProjectAutomation projectId="101" projectSetId="201" permissions={grants} hasImages ready/></NoticeProvider></QueryClientProvider>;
  return render(strict ? <StrictMode>{content}</StrictMode> : content);
}
function menu(name: string) {
  fireEvent.click(screen.getByRole("button", { name: "自动化" }));
  return screen.getByRole("menuitem", { name });
}
it("submits one entire-project snapshot in StrictMode and prevents duplicate admission", async () => {
  let finish!: (response: Response) => void;
  let admitted = false;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (options?.method === "POST") {
      expect(path).toBe("/api/projects/101/analysis");
      expect(JSON.parse(options.body as string)).toEqual({});
      admitted = true;
      return new Promise(resolve => { finish = resolve; });
    }
    return json({ items: [], total: admitted ? 2 : 0, active_count: admitted ? 1 : 0 });
  });
  show(permissions, true); fireEvent.click(menu("批量原文提取"));
  await waitFor(() => expect(finish).toBeDefined());
  expect(screen.queryByRole("menu")).toBeNull();
  const again = menu("批量原文提取");
  expect((again as HTMLButtonElement).disabled).toBe(true); fireEvent.click(again);
  await act(async () => finish(json({ task_ids: ["901", "902"] })));
  expect(screen.getByText(/已安排 2 页原文初始化/)).toBeTruthy();
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
  await waitFor(() => expect((screen.getByRole("menuitem", { name: "批量原文提取" }) as HTMLButtonElement).disabled).toBe(true));
});

it("includes translation drafts in the prompt without including unrelated project drafts", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) =>
    json(options?.method === "POST" ? { task_ids: ["task"] } : { items: [], total: 0, active_count: 0 }));
  useWorkspace.getState().registerPage({ userId: "601", teamId: "301", projectId: "101", pageId: "page", sourceIds: ["source"] });
  useWorkspace.getState().registerPage({ userId: "601", teamId: "301", projectId: "other", pageId: "other-page", sourceIds: ["other-source"] });
  useWorkspace.getState().setDraft(draftKey("source", "601"), { content: "未保存译文" });
  useWorkspace.getState().setDraft(sourceDraftKey("other-source", "601"), { content: "其他项目" });
  show(); fireEvent.click(menu("批量原文提取"));
  const pages = await screen.findByRole("list", { name: "未保存草稿的页面" });
  expect(pages.textContent).toBe("项目 101页面 page");
  fireEvent.click(screen.getByRole("button", { name: "返回" }));
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(0);
});
it("retries a new submission after an uncertain response and ignores it after switching teams", async () => {
  let finish!: (response: Response) => void;
  const submissions: boolean[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (options?.method !== "POST") return json({ items: [], total: 0, active_count: 0 });
    expect(path).toBe("/api/projects/101/analysis");
    submissions.push(new Headers(options.headers).has("Idempotency-Key"));
    if (submissions.length === 1) throw new Error("network interrupted");
    return new Promise(resolve => { finish = resolve; });
  });
  show(); fireEvent.click(menu("批量原文提取"));
  await screen.findByText("network interrupted");
  fireEvent.click(menu("批量原文提取"));
  await waitFor(() => expect(finish).toBeDefined());
  await act(async () => useWorkspace.getState().setActiveTeam("302"));
  await act(async () => finish(json({ task_ids: ["901"] })));
  expect(submissions).toEqual([false, false]);
  expect(screen.queryByText(/已安排/)).toBeNull();
});
it("keeps translation-only roles from editing source text and provides a clear missing-original message", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => json({ error: { code: "no_saved_original_text", message: "Original input is empty" } }, 400));
  show(["translation.prefill", "translation.edit", "project.manage"]);
  const extraction = menu("术语提取");
  expect(screen.queryByRole("menuitem", { name: "原文提取" })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: "批量原文提取" })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: "预填缺项" })).toBeNull();
  fireEvent.click(extraction);
  await screen.findByText("本话没有可提取的已保存原文，请先提取或填写原文并保存。");
});
it.each([
  [400, "project_page_limit_exceeded", "Too many input pages", "项目页数超过批量处理上限，请按页面分别执行自动化。"],
  [409, "conflict", "File version changed", "页面状态已变更，请重新载入后再试。"],
])("explains project-analysis rejection %s in context", async (status, code, message, expected) => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => json({ error: { code, message } }, status));
  show(); fireEvent.click(menu("批量原文提取"));
  await screen.findByText(expected);
});

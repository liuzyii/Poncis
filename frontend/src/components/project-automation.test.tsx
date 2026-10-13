import { StrictMode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ProjectAutomation } from "./project-automation";
import { NoticeProvider } from "./ui";
import { useWorkspace } from "../lib/store";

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
  const content = <QueryClientProvider client={client}><NoticeProvider><ProjectAutomation projectId="101" targetId="701" permissions={grants} hasImages ready/></NoticeProvider></QueryClientProvider>;
  return render(strict ? <StrictMode>{content}</StrictMode> : content);
}
function menu(name: string) {
  fireEvent.click(screen.getByRole("button", { name: "自动化" }));
  return screen.getByRole("menuitem", { name });
}
it("submits one entire-project snapshot in StrictMode and prevents duplicate admission", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (options?.method === "POST") {
      expect(path).toBe("/api/projects/101/analysis");
      expect(JSON.parse(options.body as string)).toEqual({ mode: "both", overwrite: false });
      expect(new Headers(options.headers).get("Idempotency-Key")).toBeTruthy();
      expect(screen.queryByRole("menu")).toBeNull();
      return new Promise(resolve => { finish = resolve; });
    }
    return json({ id: "901", project_id: "101", status: "running" });
  });
  show(permissions, true); fireEvent.click(menu("批量标记并提取原文"));
  await waitFor(() => expect(finish).toBeDefined());
  const again = menu("批量标记并提取原文");
  expect((again as HTMLButtonElement).disabled).toBe(true); fireEvent.click(again);
  await act(async () => finish(json({ task_ids: ["901", "902"] })));
  await waitFor(() => expect(useWorkspace.getState().tasks.map(task => task.id)).toEqual(["901", "902"]));
  expect(screen.getByText(/已安排 2 页批量标记并提取原文/)).toBeTruthy();
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
  expect((screen.getByRole("menuitem", { name: "批量标记并提取原文" }) as HTMLButtonElement).disabled).toBe(true);
});
it("reuses the operation key after an uncertain response, while a changed team receives no stale feedback", async () => {
  let count = 0, finish!: (response: Response) => void;
  const keys: string[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    keys.push(new Headers(options?.headers).get("Idempotency-Key")!);
    if (++count === 1) throw new Error("network interrupted");
    return new Promise(resolve => { finish = resolve; });
  });
  show(); fireEvent.click(menu("批量标记并提取原文"));
  await screen.findByText("network interrupted");
  fireEvent.click(menu("批量标记并提取原文"));
  await waitFor(() => expect(finish).toBeDefined());
  await act(async () => useWorkspace.getState().setActiveTeam("302"));
  await act(async () => finish(json({ task_ids: ["901"] })));
  expect(keys[0]).toBe(keys[1]);
  expect(screen.queryByText(/已安排/)).toBeNull();
});
it("keeps translation-only roles from editing source text and provides a clear missing-original message", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(json({ error: { code: "no_saved_original_text", message: "Original input is empty" } }, 400));
  show(["translation.prefill", "translation.edit", "project.manage"]);
  const extraction = menu("术语提取");
  expect(screen.queryByRole("menuitem", { name: "原文提取" })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: "批量标记并提取原文" })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: "预填缺项" })).toBeNull();
  fireEvent.click(extraction);
  await screen.findByText("本话没有可提取的已保存原文，请先提取或填写原文并保存。");
});
it.each([
  [400, "project_page_limit_exceeded", "Too many input pages", "项目页数超过批量处理上限，请按页面分别执行自动化。"],
  [409, "conflict", "File version changed", "页面状态已变更，请重新载入后再试。"],
  [409, "request_key_reused", "Different input", "操作内容已变更，请刷新页面后重试。"],
])("explains project-analysis rejection %s in context", async (status, code, message, expected) => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(json({ error: { code, message } }, status));
  show(); fireEvent.click(menu("批量标记并提取原文"));
  await screen.findByText(expected);
  expect(useWorkspace.getState().tasks).toHaveLength(0);
});
it("explains only whole-project operations on pointer hover and keyboard focus", () => {
  show(); menu("批量标记并提取原文");
  expect(screen.getAllByRole("menuitem").map(item => item.textContent)).toEqual(["批量标记并提取原文", "术语提取"]);
  expect(screen.queryByRole("menuitem", { name: "原文提取" })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: "自动打标" })).toBeNull();
  expect(screen.getByRole("tooltip").textContent).toContain("搜索筛选不影响处理范围");
  const terms = screen.getByRole("menuitem", { name: "术语提取" });
  fireEvent.pointerEnter(terms.parentElement!);
  expect(screen.getByRole("tooltip").textContent).toContain("已保存的当前原文");
  expect(screen.getByRole("tooltip").textContent).toContain("共享术语表");
  fireEvent.focus(screen.getByRole("menuitem", { name: "批量标记并提取原文" }));
  expect(screen.getByRole("tooltip").textContent).toContain("不生成译文");
});

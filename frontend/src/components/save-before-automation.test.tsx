import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { draftKey, useWorkspace } from "../lib/store";
import type { PageSaveSnapshot } from "../lib/page-drafts";
import type { Page, Project } from "../lib/types";
import { useSaveBeforeAutomation } from "./save-before-automation";

const saves = vi.hoisted(() => vi.fn());
vi.mock("../lib/page-drafts", async original => ({
  ...await original<typeof import("../lib/page-drafts")>(),
  savePageSnapshot: saves,
}));
const execute = vi.fn();
function Control({ projectId = "project" }: { projectId?: string }) {
  const before = useSaveBeforeAutomation([projectId]);
  return <><button onClick={() => void before.run([projectId], execute)}>原文提取</button>{before.dialog}</>;
}
function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  client.setQueryData(["projects", "team"], [{ id: "project", name: "测试项目" }] as Project[]);
  client.setQueryData(["pages", "project"], [{ id: "page-1", display_name: "第一页" }, { id: "page-2", display_name: "第二页" }] as Page[]);
  render(<QueryClientProvider client={client}><Control/></QueryClientProvider>);
}
function draft(pageId: string, projectId = "project") {
  const sourceId = `source-${pageId}`;
  useWorkspace.getState().registerPage({ userId: "actor", teamId: "team", projectId, pageId, sourceIds: [sourceId] });
  useWorkspace.getState().setDraft(draftKey(sourceId, "actor"), { content: "草稿" });
}
function settleSave(snapshot: PageSaveSnapshot) {
  for (const [key, sent] of Object.entries(snapshot.manual)) {
    if (JSON.stringify(useWorkspace.getState().drafts[key]) === JSON.stringify(sent))
      useWorkspace.getState().clearDraft(key);
  }
}
beforeEach(() => {
  vi.restoreAllMocks(); saves.mockReset(); execute.mockReset();
  useWorkspace.getState().reset();
  useWorkspace.setState({ user: { id: "actor", name: "用户", email: "a@b.test", admin: false, disabled: false, is_placeholder: false }, activeTeamId: "team", draftHydrationReady: true });
});

it("runs directly when only unrelated projects have drafts", async () => {
  draft("other", "other-project");
  const fetch = vi.spyOn(globalThis, "fetch");
  mount(); fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  expect(execute).toHaveBeenCalledOnce();
  expect(saves).not.toHaveBeenCalled();
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("lists only project and page names from cache and returns without saving", () => {
  draft("page-1"); draft("page-2"); draft("other", "other-project");
  const before = useWorkspace.getState().drafts, fetch = vi.spyOn(globalThis, "fetch");
  mount(); fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  expect(screen.getByRole("list", { name: "未保存草稿的页面" }).textContent).toBe("测试项目第一页第二页");
  fireEvent.click(screen.getByRole("button", { name: "返回" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(useWorkspace.getState().drafts).toBe(before);
  expect(execute).not.toHaveBeenCalled();
  expect(saves).not.toHaveBeenCalled();
  expect(fetch).not.toHaveBeenCalled();
});

it("waits for each page save before executing once", async () => {
  draft("page-1"); draft("page-2");
  const finish: (() => void)[] = [];
  saves.mockImplementation((_client, snapshot: PageSaveSnapshot) => new Promise<void>(resolve => finish.push(() => { settleSave(snapshot); resolve(); })));
  mount(); fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  fireEvent.click(screen.getByRole("button", { name: "保存并执行" }));
  await waitFor(() => expect(saves).toHaveBeenCalledTimes(1));
  expect(saves.mock.calls[0][1].scope.pageId).toBe("page-1");
  expect(execute).not.toHaveBeenCalled();
  await act(async () => finish[0]());
  await waitFor(() => expect(saves).toHaveBeenCalledTimes(2));
  expect(saves.mock.calls[1][1].scope.pageId).toBe("page-2");
  expect(execute).not.toHaveBeenCalled();
  await act(async () => finish[1]());
  await waitFor(() => expect(execute).toHaveBeenCalledOnce());
  expect(screen.queryByRole("dialog")).toBeNull();
});

it.each(["new page", "new input"]) ("keeps the save dialog open when %s arrives during saving, then executes after the next save", async change => {
  draft("page-1");
  let finish!: () => void;
  saves.mockImplementationOnce((_client, snapshot: PageSaveSnapshot) => new Promise<void>(resolve => {
    finish = () => { settleSave(snapshot); resolve(); };
  }));
  mount(); fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  fireEvent.click(screen.getByRole("button", { name: "保存并执行" }));
  await waitFor(() => expect(finish).toBeDefined());
  act(() => {
    if (change === "new page") draft("page-2");
    else useWorkspace.getState().setDraft(draftKey("source-page-1", "actor"), { content: "保存期间新输入" });
  });
  await act(async () => finish());
  expect((await screen.findByRole("alert")).textContent).toContain("仍有未保存的页面，请保存后再执行。");
  expect(execute).not.toHaveBeenCalled();
  expect(screen.getByRole("dialog", { name: "存在未保存的页面" })).toBeTruthy();
  saves.mockImplementation(async (_client, snapshot: PageSaveSnapshot) => settleSave(snapshot));
  fireEvent.click(screen.getByRole("button", { name: "保存并执行" }));
  await waitFor(() => expect(execute).toHaveBeenCalledOnce());
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(useWorkspace.getState().drafts).toEqual({});
});

it("uses the existing save error display without starting automation", async () => {
  draft("page-1"); saves.mockRejectedValue(new Error("请修正本页原文"));
  mount(); fireEvent.click(screen.getByRole("button", { name: "原文提取" }));
  fireEvent.click(screen.getByRole("button", { name: "保存并执行" }));
  expect((await screen.findByRole("alert")).textContent).toContain("请修正本页原文");
  expect(execute).not.toHaveBeenCalled();
  expect(useWorkspace.getState().drafts[draftKey("source-page-1", "actor")]).toEqual({ content: "草稿" });
});

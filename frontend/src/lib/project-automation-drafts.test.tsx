import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useProjectAutomationDrafts } from "./automation-drafts";
import { pendingPages, useWorkspace } from "./store";
import type { AnalysisTask } from "./types";

const task: AnalysisTask = { id: "task", project_id: "project", file_id: "closed-page", file_version_id: "version", target_id: "target",
  status: "awaiting_save", error: null, source_set_version: 1, captured_sources: [], captured_translations: {},
  result: { items: [{ item_key: "new", content: "识别结果", x: 0.3, y: 0.4, position_type: "inside", translation: "" }] },
  arguments: { file_version_id: "version", source_set_version: 1, mode: "both", overwrite: true } };
const key = "actor:team:project:closed-page:version:analysis:task";
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.setState({ user: { id: "actor", name: "成员", email: "actor@example.invalid", admin: false, disabled: false, is_placeholder: false },
    activeTeamId: "team", drafts: {}, automationDrafts: {}, termDrafts: {}, pageScopes: {},
    tasks: [{ id: task.id, projectId: "project", fileId: task.file_id!, kind: "analysis", title: "识别" }] });
});
afterEach(() => vi.restoreAllMocks());

it("indexes unopened-page results using only task metadata and keeps edits when a receipt is observed again", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["task", "analysis", task.id], task);
  vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("不应读取资产或页面"));
  const view = renderHook(() => useProjectAutomationDrafts("project", "target"), {
    wrapper: ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  });
  await waitFor(() => expect(pendingPages(useWorkspace.getState(), "actor", "team", "project")).toEqual([
    expect.objectContaining({ fileId: "closed-page", sourceIds: ["automation:task:new"] }),
  ]));
  act(() => {
    const current = useWorkspace.getState().automationDrafts[key];
    useWorkspace.getState().setAutomationDraft(key, { ...current, result: { items: [{ ...current.result.items[0], content: "人工修改" }] } });
    client.setQueryData(["task", "analysis", task.id], structuredClone(task));
  });
  expect(useWorkspace.getState().automationDrafts[key].result.items[0].content).toBe("人工修改");
  expect(fetch).not.toHaveBeenCalled();
  act(() => {
    client.setQueryData(["task", "analysis", task.id], { ...task, status: "succeeded", applied_items: { new: "source" } });
    useWorkspace.getState().setAutomationDraft(key, null);
  });
  expect(useWorkspace.getState().automationDrafts[key]).toBeUndefined();
  view.unmount(); client.clear();
});

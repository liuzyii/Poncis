import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ClearPageSources } from "./clear-page-sources";
import { NoticeProvider } from "./ui";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { Page, PageDetail, Source } from "../lib/types";

const page: Page = {
  id: "file",
  project_id: "project",
  name: "image.jpg",
  display_name: "image",
  kind: "image",
  order_key: 1,
  asset_id: "asset",
};
const source: Source = {
  id: "source",
  page_id: "file",
  order: 1,
  raw: "原文",
  x: 0.2,
  y: 0.3,
  position_type: "inside",
};
const onRefresh = vi.fn(), onCleared = vi.fn();
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({
    id: "actor",
    name: "成员",
    email: "actor@example.test",
    admin: false,
    disabled: false,
    is_placeholder: false,
  });
  useWorkspace.getState().setActiveTeam("team");
  onRefresh.mockReset().mockResolvedValue(undefined);
  onCleared.mockReset();
  vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("Unexpected request"));
});
afterEach(() => vi.restoreAllMocks());

function mount(changes: Partial<{ sources: Source[]; editable: boolean; disabled: boolean; hasEntries: boolean }> = {}) {
  const props = {
    projectId: "project",
    pageId: "file",
    sources: [source],
    editable: true,
    disabled: false,
    hasEntries: true,
    onRefresh,
    onCleared,
    ...changes,
  };
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } },
  });
  client.setQueryData<PageDetail>(["page", "file"], { page, sources: [source] });
  const content = (values: typeof props) => (
    <QueryClientProvider client={client}>
      <NoticeProvider><ClearPageSources {...values} /></NoticeProvider>
    </QueryClientProvider>
  );
  const view = render(content(props));
  return { ...view, client };
}
function confirm() {
  fireEvent.click(screen.getByRole("button", { name: "清空本页条目" }));
  fireEvent.click(screen.getByRole("button", { name: "确认清空" }));
}

it("requires a second confirmation and cancelling preserves drafts", () => {
  mount();
  fireEvent.click(screen.getByRole("button", { name: "清空本页条目" }));
  expect(screen.getByText(/本页全部原文、标记及对应译文/)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(fetch).not.toHaveBeenCalled();
});

it("clears the confirmed page entries and drops only their drafts", async () => {
  const query = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  query.setQueryData<PageDetail>(["page", "file"], { page, sources: [source] });
  useWorkspace.getState().setDraft(sourceDraftKey(source.id, "actor"), { content: "草稿" });
  useWorkspace.getState().setDraft(draftKey(source.id, "actor"), { content: "译文草稿" });
  const view = mount(), invalidate = vi.spyOn(view.client, "invalidateQueries");
  vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify({ removed_ids: [source.id] })));
  confirm();
  await waitFor(() => expect(onCleared).toHaveBeenCalledOnce());
  for (const key of ["recent-projects", "project-statistics"])
    expect(invalidate).toHaveBeenCalledWith({ queryKey: [key, ...(key === "recent-projects" ? [] : ["project"])] });
  expect(fetch).toHaveBeenCalledOnce();
  expect(fetch).toHaveBeenCalledWith("/api/pages/file/clear-sources", expect.objectContaining({
    method: "POST",
    body: JSON.stringify({ sources: [{ id: source.id }] }),
  }));
  expect(useWorkspace.getState().drafts).toEqual({});
});

it("disables clearing when empty or unavailable", () => {
  mount({ hasEntries: false });
  expect((screen.getByRole("button", { name: "清空本页条目" }) as HTMLButtonElement).disabled).toBe(true);
  expect(fetch).not.toHaveBeenCalled();
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import { projectPageSources, restoreSourceDraft } from "../lib/page-drafts";
import type { PageDetail, Source } from "../lib/types";
import { DeleteSource } from "./delete-source";
const source: Source = { id: "source", page_id: "page", order: 1, raw: "原文", x: .2, y: .3, position_type: "inside" };
const scope = { userId: "actor", teamId: "team", projectId: "project", pageId: "page", sourceIds: [source.id] };
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "actor", name: "用户", email: "a@b.c", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => vi.restoreAllMocks());
function mount(disabled = false) {
  const client = new QueryClient();
  client.setQueryData<PageDetail>(["page", "page"], {
    page: { id: "page", project_id: "project", name: "1.jpg", display_name: "1", kind: "image", order_key: 1, asset_id: null }, sources: [source],
  });
  render(<QueryClientProvider client={client}><DeleteSource source={source} number={1} disabled={disabled}/></QueryClientProvider>);
  return client;
}
it("removes only the local entry and restores its unsaved text without a request", () => {
  const fetch = vi.spyOn(globalThis, "fetch"), client = mount();
  useWorkspace.getState().setDraft(sourceDraftKey(source.id, "actor"), { content: "修改后的原文" });
  useWorkspace.getState().setDraft(draftKey(source.id, "actor"), { content: "修改后的译文" });
  fireEvent.click(screen.getByRole("button", { name: "删除第 1 条" }));
  expect(projectPageSources([source], useWorkspace.getState().drafts, "actor", "page")).toEqual([]);
  expect(client.getQueryData<PageDetail>(["page", "page"])?.sources).toEqual([source]);
  restoreSourceDraft(scope, source.id, [source]);
  expect(projectPageSources([source], useWorkspace.getState().drafts, "actor", "page")[0].raw).toBe("修改后的原文");
  expect(useWorkspace.getState().drafts[draftKey(source.id, "actor")].content).toBe("修改后的译文");
  expect(fetch).not.toHaveBeenCalled();
});
it("cannot remove an entry while the page is saving", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  mount(true);
  fireEvent.click(screen.getByRole("button", { name: "删除第 1 条" }));
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(fetch).not.toHaveBeenCalled();
});

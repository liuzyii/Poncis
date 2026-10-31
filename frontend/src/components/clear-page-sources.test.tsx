import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ClearPageSources } from "./clear-page-sources";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import { projectPageSources, revertPageDrafts } from "../lib/page-drafts";
import type { Source } from "../lib/types";
const source: Source = { id: "source", page_id: "page", order: 1, raw: "原文", x: .2, y: .3, position_type: "inside" };
const scope = { userId: "actor", teamId: "team", projectId: "project", pageId: "page", sourceIds: [source.id] };
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "actor", name: "用户", email: "a@b.c", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => vi.restoreAllMocks());
function mount(sources = [source]) {
  render(<ClearPageSources projectId="project" pageId="page" sources={sources} editable disabled={false}/>);
}
it("cancelling a clear preserves the page", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  mount();
  fireEvent.click(screen.getByRole("button", { name: "清空本页条目" }));
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(fetch).not.toHaveBeenCalled();
});
it("clears locally and full-page revert restores saved entries", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  useWorkspace.getState().setDraft(draftKey("other-page", "actor"), { content: "其他页" });
  mount();
  fireEvent.click(screen.getByRole("button", { name: "清空本页条目" }));
  fireEvent.click(screen.getByRole("button", { name: "确认清空" }));
  expect(useWorkspace.getState().drafts[sourceDraftKey(source.id, "actor")]?.deleted).toBe(true);
  expect(projectPageSources([source], useWorkspace.getState().drafts, "actor", "page")).toEqual([]);
  revertPageDrafts(scope);
  expect(projectPageSources([source], useWorkspace.getState().drafts, "actor", "page")).toEqual([source]);
  expect(useWorkspace.getState().drafts[draftKey("other-page", "actor")]).toBeDefined();
  expect(fetch).not.toHaveBeenCalled();
});
it("disables clearing an empty page", () => {
  mount([]);
  expect((screen.getByRole("button", { name: "清空本页条目" }) as HTMLButtonElement).disabled).toBe(true);
});

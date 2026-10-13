import { expect, it, vi } from "vitest";
import { draftKey, sourceDraftKey, flushDraftPersistence, pendingPages, retryDraftPersistence, useWorkspace, type PageDraftScope } from "./store";
import * as persistence from "./draft-persistence";
import type { Task, User } from "./types";
const account: User = { id: "alice", name: "甲", email: "a@example.test", admin: false, disabled: false, is_placeholder: false };
const scope: PageDraftScope = { userId: "alice", teamId: "team", projectId: "project", fileId: "file", versionId: "version", targetId: "target", sourceIds: ["source"] };
const task: Task = { id: "task", status: "awaiting_save", error: null, project_id: "project", file_id: "file", file_version_id: "version", target_id: "target", source_set_version: 3 };
async function login(user = account) { useWorkspace.getState().setUser(user); await flushDraftPersistence(); }

it("restores all editable draft kinds and page membership after a refresh, without relying on a query cache", async () => {
  await login(); const state = useWorkspace.getState(); state.registerPage(scope);
  state.setDraft(sourceDraftKey("source", "alice"), { content: "原文\r\n😀", baseVersion: 3, sourceChanges: { x: .25, y: .75 }, sourceOrderInput: "5" });
  state.setDraft(draftKey("source", "target", "alice"), { content: "译文", baseVersion: 4 });
  state.setAutomationDraft("alice:team:project:file:version:analysis:task", { kind: "analysis", task, result: { items: [{ item_key: "new", content: "人工编辑的自动化候选", translation: "" }] } });
  state.setTermDraft("terms", { key: "terms", userId: "alice", teamId: "team", projectId: "project", fileId: "file", versionId: "version", baseId: "bank",
    proposals: [{ candidateId: "stable", source: "東京", target: "", tip: "候选备注" }], receipt: { base_id: "bank", proposals: [], existed: 0, filtered: 0, cached: false, conflicts: [] } });
  state.setFormDraft("project:metadata", { value: { name: "未保存名称", version: 6 }, baseline: { name: "原名称", version: 6 }, revision: 1 });
  await flushDraftPersistence(); const before = useWorkspace.getState();
  expect(before.draftPersistenceStatus).toBe("saved");
  state.reset(); expect(useWorkspace.getState().drafts).toEqual({}); await login();
  const after = useWorkspace.getState();
  for (const kind of ["drafts", "automationDrafts", "termDrafts", "formDrafts", "pageScopes"] as const) expect(after[kind]).toEqual(before[kind]);
  expect(pendingPages(after, "alice", "team", "project")).toEqual([scope]);
  expect(pendingPages(after, "alice", "other-team", "project")).toEqual([]);
});

it("merges edits made during recovery without restoring a draft explicitly deleted during recovery", async () => {
  await login(); const state = useWorkspace.getState();
  state.setDraft("keep", { content: "stored", baseVersion: 1 }); state.setDraft("delete", { content: "stored", baseVersion: 1 }); await flushDraftPersistence();
  state.reset(); state.setUser(account); expect(useWorkspace.getState().draftHydrationReady).toBe(false);
  state.setDraft("keep", { content: "typed while loading", baseVersion: 1 }); state.clearDraft("delete");
  await flushDraftPersistence(); expect(useWorkspace.getState().drafts).toEqual({ keep: { content: "typed while loading", baseVersion: 1 } });
});

it("keeps accounts isolated and ignores recovery that completes after the identity has changed", async () => {
  await login(); useWorkspace.getState().setDraft("a", { content: "甲草稿", baseVersion: 1 }); await flushDraftPersistence();
  useWorkspace.getState().reset(); useWorkspace.getState().setUser(account);
  useWorkspace.getState().setUser({ ...account, id: "bob" }); await flushDraftPersistence();
  expect(useWorkspace.getState().drafts).toEqual({});
  useWorkspace.getState().setDraft("b", { content: "乙草稿", baseVersion: 1 }); await flushDraftPersistence();
  await login(); expect(useWorkspace.getState().drafts).toEqual({ a: { content: "甲草稿", baseVersion: 1 } });
});

it("keeps the last queued keystroke through immediate logout and account switching", async () => {
  await login(); const state = useWorkspace.getState();
  state.setDraft("draft", { content: "退出前最后一次输入", baseVersion: 2 });
  state.reset(); state.setUser({ ...account, id: "bob" }); await flushDraftPersistence();
  expect(useWorkspace.getState().drafts).toEqual({});
  await login(); expect(useWorkspace.getState().drafts.draft.content).toBe("退出前最后一次输入");
});

it("normalizes a page's initially unknown target and keeps project-wide terminology out of page counts", async () => {
  await login(); const state = useWorkspace.getState();
  state.registerPage({ ...scope, targetId: "", sourceIds: ["virtual"] });
  state.registerPage(scope); state.registerPage({ ...scope, targetId: "", sourceIds: ["third"] });
  state.setDraft(sourceDraftKey("virtual", "alice"), { content: "草稿", baseVersion: 1 });
  expect(Object.values(useWorkspace.getState().pageScopes)).toHaveLength(1);
  expect(pendingPages(useWorkspace.getState(), "alice", "team", "project")).toEqual([{ ...scope, sourceIds: ["virtual", "source", "third"] }]);
  state.clearDraft(sourceDraftKey("virtual", "alice"));
  state.setTermDraft("project-terms", { key: "project-terms", userId: "alice", teamId: "team", projectId: "project", fileId: "", versionId: "", baseId: "bank",
    proposals: [{ source: "東京", target: "", tip: "" }], receipt: { base_id: "bank", proposals: [], existed: 0, filtered: 0, cached: false, conflicts: [] } });
  expect(pendingPages(useWorkspace.getState(), "alice", "team", "project")).toEqual([]);
});

it("registers synthetic sources and includes closed-page automation and terms in pending pages", async () => {
  await login(); const state = useWorkspace.getState(), virtual = "automation:task:new";
  state.registerPage(scope); state.registerPage({ ...scope, sourceIds: [virtual] });
  state.setDraft(sourceDraftKey(virtual, "alice"), { content: "local virtual edit", baseVersion: 0 });
  expect(pendingPages(useWorkspace.getState(), "alice", "team", "project")[0].sourceIds).toEqual(["source", virtual]);
  state.setAutomationDraft("alice:team:project:closed:closed-version:prefill:closed-task", { kind: "prefill", task: { ...task, id: "closed-task", file_id: "closed", file_version_id: "closed-version" }, result: { items: [] } });
  expect(pendingPages(useWorkspace.getState(), "alice", "team", "project").map(page => page.fileId)).toEqual(["file", "closed"]);
});

it("reports browser write failures without losing current edits or silently clearing the warning on an unrelated successful write", async () => {
  await login(); const state = useWorkspace.getState(); state.setDraft("old", { content: "persisted", baseVersion: 1 }); await flushDraftPersistence();
  const failed = vi.spyOn(persistence, "writeBrowserDrafts").mockRejectedValueOnce(new DOMException("full", "QuotaExceededError"));
  state.clearDraft("old"); await flushDraftPersistence();
  expect(useWorkspace.getState().draftPersistenceStatus).toBe("error"); expect(useWorkspace.getState().draftPersistenceError).toContain("可能无法恢复");
  state.setDraft("new", { content: "仍在内存", baseVersion: 2 }); await flushDraftPersistence();
  expect(useWorkspace.getState().draftPersistenceStatus).toBe("error"); expect(useWorkspace.getState().drafts.new.content).toBe("仍在内存");
  failed.mockRestore(); await retryDraftPersistence(); expect(useWorkspace.getState().draftPersistenceError).toBeNull();
  state.reset(); await login(); expect(useWorkspace.getState().drafts).toEqual({ new: { content: "仍在内存", baseVersion: 2 } });
});

it("retries failed recovery and preserves input typed while browser storage was unavailable", async () => {
  await login(); const state = useWorkspace.getState(); state.setDraft("stored", { content: "已有草稿", baseVersion: 1 }); await flushDraftPersistence(); state.reset();
  const failure = vi.spyOn(persistence, "readBrowserDrafts").mockRejectedValueOnce(new Error("blocked"));
  state.setUser(account); await flushDraftPersistence(); expect(useWorkspace.getState().draftPersistenceError).toContain("恢复失败");
  state.setDraft("new", { content: "恢复失败后输入", baseVersion: 1 }); failure.mockRestore(); await retryDraftPersistence();
  expect(useWorkspace.getState().drafts).toEqual({ stored: { content: "已有草稿", baseVersion: 1 }, new: { content: "恢复失败后输入", baseVersion: 1 } });
  expect(useWorkspace.getState().draftPersistenceError).toBeNull();
});

it("clears browser drafts only on an explicit discard and retains accepted task navigation history", async () => {
  await login(); const state = useWorkspace.getState(); state.setDraft("draft", { content: "pending", baseVersion: 1 });
  state.addTasks([{ id: "accepted", kind: "analysis", projectId: "project", title: "识别" }]); await flushDraftPersistence();
  await state.clearUserDrafts(); state.reset(); await login();
  expect(useWorkspace.getState().drafts).toEqual({}); expect(useWorkspace.getState().tasks.map(row => row.id)).toEqual(["accepted"]);
});

it("marks the latest keystroke as pending browser durability until its transaction commits", async () => {
  await login(); useWorkspace.getState().setDraft("draft", { content: "one", baseVersion: 1 });
  expect(useWorkspace.getState().draftPersistenceStatus).toBe("saving");
  useWorkspace.getState().setDraft("draft", { content: "two", baseVersion: 1 });
  expect(useWorkspace.getState().draftPersistenceStatus).toBe("saving"); await flushDraftPersistence();
  expect(useWorkspace.getState().draftPersistenceStatus).toBe("saved");
  useWorkspace.getState().reset(); await login(); expect(useWorkspace.getState().drafts.draft.content).toBe("two");
});

it("gives a duplicated tab a new workspace when another tab holds its inherited Web Lock", async () => {
  await login(); const state = useWorkspace.getState(); state.setDraft("draft", { content: "original tab", baseVersion: 1 }); await flushDraftPersistence();
  const originalId = sessionStorage.getItem("poncis.draft-workspace")!, held = new Set([`poncis-drafts:${originalId}`]);
  vi.stubGlobal("navigator", { locks: { request: (name: string, _options: unknown, callback: (lock: { name: string } | null) => unknown) =>
    Promise.resolve().then(async () => {
      if (held.has(name)) return callback(null);
      held.add(name);
      try { return await callback({ name }); } finally { held.delete(name); }
    }) } });
  try {
    state.reset(); await login();
    const independent = sessionStorage.getItem("poncis.draft-workspace")!;
    expect(independent).not.toBe(originalId); expect(useWorkspace.getState().drafts.draft.content).toBe("original tab");
    state.setDraft("draft", { content: "duplicate tab", baseVersion: 1 }); await flushDraftPersistence();
    expect((await persistence.readBrowserDrafts("alice", originalId)).drafts.draft.content).toBe("original tab");
    expect((await persistence.readBrowserDrafts("alice", independent)).drafts.draft.content).toBe("duplicate tab");
  } finally { vi.unstubAllGlobals(); }
});

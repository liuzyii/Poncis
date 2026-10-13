import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { draftKey, useWorkspace, flushDraftPersistence } from "./store";
import type { User } from "./types";
beforeEach(() => { sessionStorage.clear(); localStorage.clear(); useWorkspace.getState().reset(); });
afterEach(() => vi.restoreAllMocks());
it("keeps comic zoom in twenty-point steps from 100 to 200 and resets to 100", () => {
  const state = useWorkspace.getState();
  expect(state.zoom).toBe(100);
  for (const value of [100, 120, 140, 160, 180, 200]) {
    state.setZoom(value);
    expect(useWorkspace.getState().zoom).toBe(value);
  }
  state.setZoom(50);
  expect(useWorkspace.getState().zoom).toBe(100);
  state.setZoom(130);
  expect(useWorkspace.getState().zoom).toBe(140);
  state.setZoom(240);
  expect(useWorkspace.getState().zoom).toBe(200);
  state.setZoom(160);
  state.reset();
  expect(useWorkspace.getState().zoom).toBe(100);
});
it("does not erase a newer draft when an earlier save response arrives", () => {
  const key = draftKey("source", "target", "member");
  useWorkspace
    .getState()
    .setDraft(key, { content: "先保存的内容", baseVersion: 1 });
  useWorkspace
    .getState()
    .setDraft(key, { content: "请求中又输入的内容", baseVersion: 1 });
  useWorkspace.getState().clearDraft(key, "先保存的内容");
  expect(useWorkspace.getState().drafts[key].content).toBe(
    "请求中又输入的内容",
  );
});
it("isolates drafts by source, target language and contributor", () => {
  const state = useWorkspace.getState();
  state.setDraft(draftKey("source", "zh", "one"), {
    content: "中文",
    baseVersion: 1,
  });
  state.setDraft(draftKey("source", "en", "one"), {
    content: "English",
    baseVersion: 2,
  });
  state.setDraft(draftKey("source", "zh", "two"), {
    content: "另一位成员",
    baseVersion: 3,
  });
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(3);
});
it("switches team context while retaining separately keyed unsaved drafts",()=>{
 const state=useWorkspace.getState();state.setActiveTeam("one");state.selectSource("one-source");
 const key=draftKey("one-source","one-target","member");state.setDraft(key,{content:"未保存",baseVersion:1});
 state.setActiveTeam("two");expect(useWorkspace.getState().selectedSource).toBeNull();
 expect(useWorkspace.getState().activeTeamId).toBe("two");expect(useWorkspace.getState().drafts[key].content).toBe("未保存");
 state.reset();expect(useWorkspace.getState().activeTeamId).toBe("");expect(useWorkspace.getState().drafts).toEqual({});
});
const accountA: User = { id: "account-a", name: "甲", email: "a@example.test", admin: false, disabled: false, is_placeholder: false };
const accountB: User = { ...accountA, id: "account-b", name: "乙", email: "b@example.test" };
it("restores the selected real team and the account's drafts in a new browser tab", async () => {
  const state = useWorkspace.getState(); state.setUser(accountA); state.setActiveTeam("real-team");
  state.setDraft("source", { content: "未保存", baseVersion: 1 }); await flushDraftPersistence(); state.reset(); sessionStorage.clear();
  useWorkspace.getState().setUser(accountA);
  expect(useWorkspace.getState().activeTeamId).toBe("real-team");
  await flushDraftPersistence();
  expect(useWorkspace.getState().drafts.source.content).toBe("未保存");
});
it("keeps last team selections separate between accounts", () => {
  useWorkspace.getState().setUser(accountA); useWorkspace.getState().setActiveTeam("team-a");
  useWorkspace.getState().setUser(accountB); expect(useWorkspace.getState().activeTeamId).toBe("");
  useWorkspace.getState().setActiveTeam("team-b"); useWorkspace.getState().setUser(accountA);
  expect(useWorkspace.getState().activeTeamId).toBe("team-a");
});
it("retains all five thousand ordered receipts, deduplicates replay and restores the account's full batch", () => {
  const tasks = Array.from({ length: 5000 }, (_, index) => ({
    id: String(index + 1), projectId: "chapter", targetId: "target", kind: "prefill" as const, title: "预填项目",
  }));
  useWorkspace.getState().setUser(accountA);
  useWorkspace.getState().addTasks(tasks);
  useWorkspace.getState().addTasks(tasks);
  const tracked = useWorkspace.getState().tasks;
  expect(tracked).toHaveLength(5000);
  expect(tracked[0]).toMatchObject({ id: "1", batchId: "1", batchOrder: 0 });
  expect(tracked[4999]).toMatchObject({ id: "5000", batchId: "1", batchOrder: 4999 });
  useWorkspace.getState().setUser(accountB);
  expect(useWorkspace.getState().tasks).toEqual([]);
  useWorkspace.getState().setUser(accountA);
  expect(useWorkspace.getState().tasks).toEqual(tracked);
});
it("keeps accepted tasks in memory when browser storage is full", () => {
  useWorkspace.getState().setUser(accountA);
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("quota", "QuotaExceededError"); });
  useWorkspace.getState().addTasks([{ id: "accepted", kind: "analysis", title: "识别原文", projectId: "chapter" }]);
  expect(useWorkspace.getState().tasks.map(task => task.id)).toEqual(["accepted"]);
});
it("clears an expired identity in memory while keeping its own remembered team and tasks", () => {
  const state = useWorkspace.getState();
  state.setUser(accountA); state.setActiveTeam("team-a"); state.setZoom(180);
  state.selectSource("source"); state.setDraft("source", { content: "草稿", baseVersion: 1 });
  state.addTasks([{ id: "accepted", kind: "analysis", title: "识别原文", projectId: "chapter" }]);
  state.setUser(null);
  expect(useWorkspace.getState()).toMatchObject({ user: null, activeTeamId: "", drafts: {}, tasks: [], selectedSource: null, zoom: 100 });
  state.setUser(accountA);
  expect(useWorkspace.getState().activeTeamId).toBe("team-a");
  expect(useWorkspace.getState().tasks.map(task => task.id)).toEqual(["accepted"]);
});
it("still resets identity when browser storage cannot be cleared", () => {
  const state = useWorkspace.getState();
  state.setUser(accountA); state.setActiveTeam("team-a"); state.selectSource("source");
  state.setDraft("source", { content: "草稿", baseVersion: 1 });
  vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => { throw new DOMException("blocked", "SecurityError"); });
  expect(() => state.reset()).not.toThrow();
  expect(useWorkspace.getState()).toMatchObject({ user: null, activeTeamId: "", drafts: {}, tasks: [], selectedSource: null, zoom: 100 });
});
it("deduplicates repeated receipts inside one response before assigning batch page order", () => {
  const first = { id: "one", kind: "analysis" as const, title: "识别原文", projectId: "chapter" };
  const second = { ...first, id: "two" };
  useWorkspace.getState().addTasks([first, { ...first }, second]);
  expect(useWorkspace.getState().tasks).toEqual([
    { ...first, batchId: "one", batchOrder: 0 },
    { ...second, batchId: "one", batchOrder: 1 },
  ]);
});

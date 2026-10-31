import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { draftKey, useWorkspace } from "./store";
import type { User } from "./types";
beforeEach(() => { sessionStorage.clear(); localStorage.clear(); useWorkspace.getState().reset(); });
afterEach(() => vi.restoreAllMocks());
it("keeps comic zoom in twenty-point steps from 100 to 200 and resets to 100", () => {
  const state = useWorkspace.getState();
  expect(state.zoom).toBe(100);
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
it("switches team context while retaining separately keyed unsaved drafts",()=>{
 const state=useWorkspace.getState();state.setActiveTeam("one");state.selectSource("one-source");
 const key=draftKey("one-source", "member");state.setDraft(key,{content:"未保存"});
 state.setActiveTeam("two");expect(useWorkspace.getState().selectedSource).toBeNull();
 expect(useWorkspace.getState().activeTeamId).toBe("two");expect(useWorkspace.getState().drafts[key].content).toBe("未保存");
 state.reset();expect(useWorkspace.getState().activeTeamId).toBe("");expect(useWorkspace.getState().drafts).toEqual({});
});
const accountA: User = { id: "account-a", name: "甲", email: "a@example.test", admin: false, disabled: false, is_placeholder: false };
const accountB: User = { ...accountA, id: "account-b", name: "乙", email: "b@example.test" };
it("restores the last team in a new tab while keeping account selections separate", () => {
  useWorkspace.getState().setUser(accountA); useWorkspace.getState().setActiveTeam("team-a");
  useWorkspace.getState().setUser(accountB); expect(useWorkspace.getState().activeTeamId).toBe("");
  useWorkspace.getState().setActiveTeam("team-b"); useWorkspace.getState().setUser(accountA);
  expect(useWorkspace.getState().activeTeamId).toBe("team-a");
  useWorkspace.getState().reset(); sessionStorage.clear();
  useWorkspace.getState().setUser(accountB);
  expect(useWorkspace.getState().activeTeamId).toBe("team-b");
});

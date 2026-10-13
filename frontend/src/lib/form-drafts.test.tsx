import { act, renderHook } from "@testing-library/react";
import { expect, it } from "vitest";
import { useFormDraft } from "./form-drafts";
import { flushDraftPersistence, useWorkspace } from "./store";
import type { User } from "./types";
const user: User = { id: "alice", name: "甲", email: "a@example.test", disabled: false, admin: false, is_placeholder: false };
const initial = { name: "原名", description: "原说明", version: 3 };
async function login() { useWorkspace.getState().setUser(user); await flushDraftPersistence(); }

it("follows clean server metadata, freezes a dirty baseline and keeps complete emoji input", async () => {
  await login();
  const { result, rerender } = renderHook(({ baseline }) => useFormDraft("project:p:metadata", baseline), { initialProps: { baseline: initial } });
  rerender({ baseline: { ...initial, name: "远端更名", version: 4 } }); expect(result.current.value.name).toBe("远端更名");
  act(() => result.current.setValue(value => ({ ...value, name: "本地😀\n输入" })));
  rerender({ baseline: { name: "另一个远端", description: "已变", version: 5 } });
  expect(result.current.value).toEqual({ ...initial, name: "本地😀\n输入", version: 4 });
  expect(result.current.dirty).toBe(true);
  expect(useWorkspace.getState().formDrafts["project:p:metadata"].baseline.version).toBe(4);
});

it("accepts saved fields while preserving edits typed during the request, without flashing an old baseline", async () => {
  await login(); const { result } = renderHook(() => useFormDraft("project:p:metadata", initial));
  act(() => result.current.setValue({ ...initial, name: "发送名称" }));
  const sent = structuredClone(result.current.value);
  act(() => result.current.setValue(value => ({ ...value, description: "请求期间输入" })));
  act(() => result.current.accept({ ...sent, name: "已确认名称", version: 4 }, sent));
  expect(result.current.value).toEqual({ name: "已确认名称", description: "请求期间输入", version: 4 });
  expect(result.current.dirty).toBe(true);
  const second = structuredClone(result.current.value);
  act(() => result.current.accept({ ...second, version: 5 }, second));
  expect(result.current.value).toEqual({ ...second, version: 5 }); expect(result.current.dirty).toBe(false);
  expect(useWorkspace.getState().formDrafts["project:p:metadata"]).toBeUndefined();
});

it("restores the same account form across remount and memory restart, isolates other accounts, and supports explicit reset", async () => {
  await login(); const form = renderHook(() => useFormDraft("project:p:metadata", initial));
  act(() => form.result.current.setValue(value => ({ ...value, description: "保留的输入" })));
  await flushDraftPersistence(); form.unmount();
  useWorkspace.getState().reset(); await login();
  const restored = renderHook(() => useFormDraft("project:p:metadata", { ...initial, version: 7 }));
  expect(restored.result.current.value.description).toBe("保留的输入"); expect(restored.result.current.value.version).toBe(3);
  await act(async () => { useWorkspace.getState().setUser({ ...user, id: "bob" }); await flushDraftPersistence(); });
  expect(restored.result.current.value.description).toBe("原说明"); expect(restored.result.current.dirty).toBe(false);
  await act(async () => { useWorkspace.getState().setUser(user); await flushDraftPersistence(); });
  expect(restored.result.current.value.description).toBe("保留的输入");
  act(() => restored.result.current.reset({ ...initial, name: "最新基线", version: 9 }));
  expect(restored.result.current.value.name).toBe("最新基线"); expect(restored.result.current.dirty).toBe(false);
});

it("does not let a response captured under an old account clear a new account's form", async () => {
  await login(); const { result } = renderHook(() => useFormDraft("form", initial));
  act(() => result.current.setValue({ ...initial, name: "甲草稿" })); const accept = result.current.accept, sent = result.current.value;
  await act(async () => { useWorkspace.getState().setUser({ ...user, id: "bob" }); await flushDraftPersistence(); });
  act(() => result.current.setValue({ ...initial, name: "乙草稿" }));
  act(() => accept(sent, sent)); expect(result.current.value.name).toBe("乙草稿");
});

it("confirms an old resource after navigation without modifying the new form or resurrecting saved work", async () => {
  await login();
  const { result, rerender } = renderHook(({ key }) => useFormDraft(key, initial), { initialProps: { key: "project:one" } });
  act(() => result.current.setValue({ ...initial, name: "提交项目一" }));
  const acceptFirst = result.current.accept, sent = structuredClone(result.current.value);
  rerender({ key: "project:two" }); act(() => result.current.setValue({ ...initial, name: "项目二继续输入" }));
  act(() => acceptFirst({ ...sent, version: 4 }, sent));
  expect(result.current.value.name).toBe("项目二继续输入");
  expect(useWorkspace.getState().formDrafts["project:one"]).toBeUndefined();
  expect(useWorkspace.getState().formDrafts["project:two"].value.name).toBe("项目二继续输入");
});

it("preserves input reverted to the old baseline while a save is pending", async () => {
  await login(); const { result } = renderHook(() => useFormDraft("project:p:metadata", initial));
  act(() => result.current.setValue({ ...initial, name: "提交名称" }));
  const sent = structuredClone(result.current.value), accept = result.current.accept;
  let finish!: () => void;
  act(() => { finish = result.current.beginSave(); });
  act(() => result.current.setValue(initial));
  expect(result.current.value).toEqual(initial);
  expect(result.current.dirty).toBe(false);
  expect(useWorkspace.getState().formDrafts["project:p:metadata"]).toBeTruthy();
  act(() => { accept({ ...sent, version: 4 }, sent); finish(); });
  expect(result.current.value).toEqual({ ...initial, version: 4 });
  expect(result.current.dirty).toBe(true);
  expect(useWorkspace.getState().formDrafts["project:p:metadata"].baseline).toEqual({ ...sent, version: 4 });
});

it("settles failed old-resource saves without leaving clean records or touching a newly opened form", async () => {
  await login();
  const { result, rerender } = renderHook(({ key }) => useFormDraft(key, initial), { initialProps: { key: "project:one" } });
  act(() => result.current.setValue({ ...initial, name: "提交项目一" }));
  let finish!: () => void;
  act(() => { finish = result.current.beginSave(); });
  act(() => result.current.setValue(initial));
  rerender({ key: "project:two" }); act(() => result.current.setValue({ ...initial, name: "项目二草稿" }));
  act(() => { finish(); finish(); });
  expect(useWorkspace.getState().formDrafts["project:one"]).toBeUndefined();
  expect(result.current.value.name).toBe("项目二草稿");
});

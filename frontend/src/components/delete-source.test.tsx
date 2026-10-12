import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";
import { DeleteSource } from "./delete-source";
import { NoticeProvider } from "./ui";

const source: Source = { id: "source-2", file_version_id: "page", order_key: 2, content: "消す原文",
  x: 0.5, y: 0.4, position_type: "inside", line_break_after: null, requirement: "required",
  archived: false, version: 4, text_version: 2 };
const originalKey = sourceDraftKey(source.id, "member"), translationKey = draftKey(source.id, "target", "member");
const survivingKey = draftKey("source-3", "target", "member");
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "member", name: "成员", email: "member@example.test",
    admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setDraft(originalKey, { content: "原文草稿", baseVersion: 4 });
  useWorkspace.getState().setDraft(translationKey, { content: "待删除译文", baseVersion: 1 });
  useWorkspace.getState().setDraft(survivingKey, { content: "第三条的草稿", baseVersion: 1 });
  useWorkspace.getState().selectSource(source.id);
});
afterEach(() => vi.restoreAllMocks());
function setup() {
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  const onDeleted = vi.fn(), onRefresh = vi.fn();
  const subject = (current: Source) => <QueryClientProvider client={client}><NoticeProvider>
    <DeleteSource source={current} number={2} onDeleted={onDeleted} onRefresh={onRefresh}/>
  </NoticeProvider></QueryClientProvider>;
  const view = render(subject(source));
  return { onDeleted, onRefresh, update: (current: Source) => view.rerender(subject(current)) };
}
function open() { fireEvent.click(screen.getByRole("button", { name: "删除第 2 条" })); }
it("keeps the next account's source draft and selection after an old deletion completes",async()=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 const {onDeleted}=setup();
 open();fireEvent.click(screen.getByRole("button",{name:"确认删除"}));
 await waitFor(()=>expect(finish).toBeDefined());
 const nextKey=sourceDraftKey(source.id,"other");
 act(()=>{
  useWorkspace.getState().setUser({id:"other",name:"新成员",email:"other@example.test",admin:false,disabled:false,is_placeholder:false});
  useWorkspace.getState().setDraft(nextKey,{content:"新成员草稿",baseVersion:4});
  useWorkspace.getState().selectSource(source.id);
 });
 await act(async()=>finish(new Response(JSON.stringify({...source,archived:true,version:5}))));
 expect(useWorkspace.getState().drafts[nextKey]).toEqual({content:"新成员草稿",baseVersion:4});
 expect(useWorkspace.getState().selectedSource).toBe(source.id);
 expect(onDeleted).not.toHaveBeenCalled();
});

it("requires confirmation and leaves all drafts and the selection untouched when cancelled", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const { onDeleted } = setup();
  open();
  expect(screen.getByRole("dialog", { name: "删除第 2 条？" })).toBeTruthy();
  expect(screen.getByText("本条尚未保存的草稿也会移除。")).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(onDeleted).not.toHaveBeenCalled();
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(3);
  expect(useWorkspace.getState().selectedSource).toBe(source.id);
});

it("deletes the captured version and clears only that source's drafts after success", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const { onDeleted } = setup();
  open(); fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(finish).toBeDefined());
  expect(useWorkspace.getState().drafts[originalKey]).toBeTruthy();
  expect((screen.getByRole("button", { name: "取消" }) as HTMLButtonElement).disabled).toBe(true);
  const removed = { ...source, archived: true, version: 5 };
  await act(async () => finish(new Response(JSON.stringify(removed))));
  await waitFor(() => expect(onDeleted).toHaveBeenCalledWith(removed));
  expect(fetch).toHaveBeenCalledOnce();
  expect(fetch.mock.calls[0][0]).toBe("/api/sources/source-2");
  expect(fetch.mock.calls[0][1]?.method).toBe("PATCH");
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ archived: true, expected_version: 4 });
  expect(useWorkspace.getState().drafts).toEqual({ [survivingKey]: { content: "第三条的草稿", baseVersion: 1 } });
  expect(useWorkspace.getState().selectedSource).toBeNull();
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

it("preserves drafts on a conflict and requires a fresh confirmation after refresh", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response('{"error":{"code":"conflict","message":"changed"}}', { status: 409 }));
  const view = setup();
  open(); fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(view.onRefresh).toHaveBeenCalledOnce());
  view.update({ ...source, content: "别人的修改", version: 5 });
  expect(screen.getByText("条目已被修改，请取消并重新确认。")).toBeTruthy();
  expect((screen.getByRole("button", { name: "确认删除" }) as HTMLButtonElement).disabled).toBe(true);
  expect(view.onDeleted).not.toHaveBeenCalled();
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(3);
  expect(useWorkspace.getState().selectedSource).toBe(source.id);
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  fetch.mockResolvedValue(new Response(JSON.stringify({ ...source, archived: true, version: 6 })));
  open(); fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(view.onDeleted).toHaveBeenCalledOnce());
  expect(JSON.parse(fetch.mock.calls[1][1]?.body as string).expected_version).toBe(5);
});

it("blocks a stale confirmation before a request if another member changes the source", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const view = setup();
  open(); view.update({ ...source, version: 5 });
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  expect(fetch).not.toHaveBeenCalled();
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(3);
});

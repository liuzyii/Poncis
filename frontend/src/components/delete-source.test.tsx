import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { Page, PageDetail, Source } from "../lib/types";
import { DeleteSource } from "./delete-source";
import { NoticeProvider } from "./ui";

const page: Page = { id: "file", project_id: "project", name: "image.jpg", display_name: "image",
  kind: "image", order_key: 1, asset_id: "asset" };
const source: Source = { id: "source-2", page_id: "file", order: 2, raw: "消す原文",
  x: 0.5, y: 0.4, position_type: "inside" };
const originalKey = sourceDraftKey(source.id, "member"), translationKey = draftKey(source.id, "member");
const survivingKey = draftKey("source-3", "member");
const noContent = () => new Response(null, { status: 204 });
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "member", name: "成员", email: "member@example.test",
    admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setDraft(originalKey, { content: "原文草稿" });
  useWorkspace.getState().setDraft(translationKey, { content: "待删除译文" });
  useWorkspace.getState().setDraft(survivingKey, { content: "第三条的草稿" });
  useWorkspace.getState().selectSource(source.id);
});
afterEach(() => vi.restoreAllMocks());
function setup() {
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  client.setQueryData<PageDetail>(["page", "file"], { page, sources: [source] });
  const onRefresh = vi.fn().mockResolvedValue(undefined);
  const subject = (current: Source) => <QueryClientProvider client={client}><NoticeProvider>
    <DeleteSource source={current} number={2} onRefresh={onRefresh}/>
  </NoticeProvider></QueryClientProvider>;
  const view = render(subject(source));
  return { client, onRefresh, update: (current: Source) => view.rerender(subject(current)) };
}
function open() { fireEvent.click(screen.getByRole("button", { name: "删除第 2 条" })); }
it("keeps the next account's source draft and selection after an old deletion completes",async()=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 const {onRefresh}=setup();
 open();fireEvent.click(screen.getByRole("button",{name:"确认删除"}));
 await waitFor(()=>expect(finish).toBeDefined());
 const nextKey=sourceDraftKey(source.id,"other");
 act(()=>{
  useWorkspace.getState().setUser({id:"other",name:"新成员",email:"other@example.test",admin:false,disabled:false,is_placeholder:false});
  useWorkspace.getState().setDraft(nextKey,{content:"新成员草稿"});
  useWorkspace.getState().selectSource(source.id);
 });
 await act(async()=>finish(noContent()));
 expect(useWorkspace.getState().drafts[nextKey]).toEqual({content:"新成员草稿"});
 expect(useWorkspace.getState().selectedSource).toBe(source.id);
 expect(onRefresh).not.toHaveBeenCalled();
});

it("requires confirmation and leaves all drafts and the selection untouched when cancelled", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const { onRefresh } = setup();
  open();
  expect(screen.getByRole("dialog", { name: "删除第 2 条？" })).toBeTruthy();
  expect(screen.getByText("本条尚未保存的草稿也会移除。")).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(onRefresh).not.toHaveBeenCalled();
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(3);
  expect(useWorkspace.getState().selectedSource).toBe(source.id);
});

it("deletes the captured source and clears only that source's drafts after success", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const { client, onRefresh } = setup();
  const invalidate = vi.spyOn(client, "invalidateQueries");
  open(); fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(finish).toBeDefined());
  expect(useWorkspace.getState().drafts[originalKey]).toBeTruthy();
  expect((screen.getByRole("button", { name: "取消" }) as HTMLButtonElement).disabled).toBe(true);
  await act(async () => finish(noContent()));
  await waitFor(() => expect(onRefresh).toHaveBeenCalledOnce());
  expect(invalidate).toHaveBeenCalledWith({ queryKey: ["recent-projects"] });
  expect(fetch).toHaveBeenCalledOnce();
  expect(fetch.mock.calls[0][0]).toBe("/api/sources/source-2");
  expect(fetch.mock.calls[0][1]?.method).toBe("DELETE");
  expect(fetch.mock.calls[0][1]?.body).toBeUndefined();
  expect(useWorkspace.getState().drafts).toEqual({ [survivingKey]: { content: "第三条的草稿" } });
  expect(useWorkspace.getState().selectedSource).toBeNull();
  expect(client.getQueryData<PageDetail>(["page", "file"])?.sources).toEqual([]);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

it("preserves drafts on a conflict and requires a fresh confirmation after refresh", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response('{"error":{"code":"conflict","message":"changed"}}', { status: 409 }));
  const view = setup();
  open(); fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(view.onRefresh).toHaveBeenCalledOnce());
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(3);
  expect(useWorkspace.getState().selectedSource).toBe(source.id);
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  fetch.mockResolvedValue(noContent());
  open(); fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(view.onRefresh).toHaveBeenCalledTimes(2));
  expect(fetch.mock.calls[1][1]?.method).toBe("DELETE");
});

it("deletes the captured source identity after the props refresh", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(
    () => new Promise((resolve) => { finish = resolve; }),
  );
  const view = setup();
  open();
  view.update({ ...source, raw: "刷新后的原文" });
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(finish).toBeDefined());
  expect(fetch).toHaveBeenCalledWith(
    "/api/sources/source-2",
    expect.objectContaining({ method: "DELETE" }),
  );
  await act(async () => finish(noContent()));
  await waitFor(() => expect(view.onRefresh).toHaveBeenCalledOnce());
  expect(Object.keys(useWorkspace.getState().drafts)).toHaveLength(1);
});

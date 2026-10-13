import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { api } from "../lib/api";
import { sourceDraftKey, useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";
import { maxContentCharacters } from "../lib/text";
import { NoticeProvider } from "./ui";
import { SourceInput } from "./source-input";

const source: Source = { id: "source", file_version_id: "version", content: "あ…", order_key: 3,
  x: 0.3, y: 0.4, position_type: "inside", requirement: "required",
  archived: false, version: 1, text_version: 1 };
const key = sourceDraftKey("source", "member");
const scrollIntoView = Object.getOwnPropertyDescriptor(Element.prototype, "scrollIntoView");
beforeAll(() => {
  Object.defineProperty(Element.prototype, "scrollIntoView", { configurable: true, value: vi.fn() });
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
});
afterAll(() => {
  if (scrollIntoView) Object.defineProperty(Element.prototype, "scrollIntoView", scrollIntoView);
  else delete (Element.prototype as Partial<Element>).scrollIntoView;
  vi.unstubAllGlobals();
});
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "member", name: "成员", email: "member@example.test",
    admin: false, disabled: false, is_placeholder: false });
});
afterEach(() => vi.restoreAllMocks());

function setup(editable = true, fileKind = "image") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  client.setQueryData(["file", "file"], { sources: [source] });
  function Subject() {
    const query = useQuery({ queryKey: ["file", "file"], queryFn: () => api<{ sources: Source[] }>("/files/file") });
    return <SourceInput source={query.data!.sources[0]} number={1} fileKind={fileKind} editable={editable}
      onSaved={out => { client.setQueryData(["file", "file"], { sources: [out] }); }}
      onRefresh={() => client.invalidateQueries({ queryKey: ["file", "file"] })}/>;
  }
  render(<QueryClientProvider client={client}><NoticeProvider><Subject/></NoticeProvider></QueryClientProvider>);
  return client;
}
function original() { return screen.getByRole("textbox", { name: "原文 · 第 1 条" }) as HTMLTextAreaElement; }
it.each(["中", "𠮷"])("saves 1,000 %s original characters without truncating supplementary characters or whitespace", async character => {
  const content = ` \n${character.repeat(maxContentCharacters - 4)}\n `;
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...source, content, version: 2 })));
  setup(true, "text");
  expect(original().maxLength).toBe(-1);
  fireEvent.change(original(), { target: { value: content } });
  expect(original().value).toBe(content);
  expect(screen.queryByRole("alert")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "保存原文" }));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toBeUndefined());
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string).content).toBe(content);
});
it("preserves an oversized original draft with an accurate character count and blocks button and shortcut saves", () => {
  const fetch = vi.spyOn(globalThis, "fetch"), content = "𠮷".repeat(maxContentCharacters + 1);
  setup();
  fireEvent.change(original(), { target: { value: content } });
  expect(screen.getByRole("alert").textContent).toContain("原文最多允许 1,000 个字符，当前有 1,001 个");
  expect(original().getAttribute("aria-invalid")).toBe("true");
  expect((screen.getByRole("button", { name: "保存原文" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.keyDown(original(), { key: "Enter", ctrlKey: true });
  expect(fetch).not.toHaveBeenCalled();
  expect(useWorkspace.getState().drafts[key].content).toBe(content);
});
it("saves multiline text exactly as entered without a separate line-ending control", async () => {
  const content = "第一行\n\n第三行\n";
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...source, content, version: 2 })));
  setup(true, "text");
  expect(screen.queryByRole("checkbox")).toBeNull();
  fireEvent.change(original(), { target: { value: content } });
  fireEvent.click(screen.getByRole("button", { name: "保存原文" }));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toBeUndefined());
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ expected_version: 1, content });
});
it("does not announce an old account's save after its asynchronous page refresh finishes",async()=>{
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({...source,content:"已提交",version:2})));
 let finish!:()=>void;
 const onSaved=vi.fn(()=>new Promise<void>(resolve=>{finish=resolve;})),client=new QueryClient();
 render(<QueryClientProvider client={client}><NoticeProvider><SourceInput source={source} number={1} fileKind="image" editable onSaved={onSaved} onRefresh={vi.fn()}/></NoticeProvider></QueryClientProvider>);
 fireEvent.change(original(),{target:{value:"已提交"}});
 fireEvent.click(screen.getByRole("button",{name:"保存原文"}));
 await waitFor(()=>expect(finish).toBeDefined());
 act(()=>useWorkspace.getState().setUser({id:"other",name:"新成员",email:"other@example.test",admin:false,disabled:false,is_placeholder:false}));
 await act(async()=>finish());
 expect(screen.queryByText("原文已保存。")).toBeNull();
});
it("ignores an old account's save receipt instead of overwriting the next account's original draft",async()=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 const client=setup();
 fireEvent.change(original(),{target:{value:"旧账号原文草稿"}});
 fireEvent.click(screen.getByRole("button",{name:"保存原文"}));
 await waitFor(()=>expect(finish).toBeDefined());
 const nextKey=sourceDraftKey("source","other");
 act(()=>{
  useWorkspace.getState().setUser({id:"other",name:"新账号",email:"other@example.test",admin:false,disabled:false,is_placeholder:false});
  useWorkspace.getState().setDraft(nextKey,{content:"新账号原文草稿",baseVersion:3});
  client.setQueryData(["file","file"],{sources:[{...source,version:3}]});
 });
 await act(async()=>finish(new Response(JSON.stringify({...source,content:"旧账号原文草稿",version:2}))));
 expect(useWorkspace.getState().drafts[nextKey]).toEqual({content:"新账号原文草稿",baseVersion:3});
 expect(client.getQueryData<{sources:Source[]}>(["file","file"])?.sources[0].version).toBe(3);
});
function type() { return screen.getByRole("combobox", { name: "标记类型 · 第 1 条" }) as HTMLButtonElement; }
async function chooseType(position: "inside" | "outside") {
  const user = userEvent.setup();
  type().focus();
  await user.keyboard("{Enter}");
  await screen.findByRole("listbox");
  await user.keyboard(position === "inside" ? "{Home}{Enter}" : "{End}{Enter}");
  await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
}

it("retains the numeric order control and saves its change without touching original text or marker coordinates", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...source, order_key: 5, version: 2 })));
  setup();
  fireEvent.change(screen.getByRole("spinbutton", { name: "条目顺序 · 第 1 条" }), { target: { value: "5" } });
  fireEvent.click(screen.getByRole("button", { name: "保存原文" }));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toBeUndefined());
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ expected_version: 1, content: source.content, order_key: 5 });
  expect(original().value).toBe(source.content);
});

it("corrects recognized text and marker type inline without replaying coordinates or unchanged metadata", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...source, content: "修正した原文", position_type: "outside", version: 2, text_version: 2 })));
  setup();
  fireEvent.change(original(), { target: { value: "修正した原文" } });
  await chooseType("outside");
  fireEvent.click(screen.getByRole("button", { name: "保存原文" }));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toBeUndefined());
  expect(fetch).toHaveBeenCalledOnce();
  expect(fetch.mock.calls[0][0]).toBe("/api/sources/source");
  expect(fetch.mock.calls[0][1]?.method).toBe("PATCH");
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ expected_version: 1, content: "修正した原文", position_type: "outside" });
  await waitFor(() => expect(original().value).toBe("修正した原文"));
  expect(type().textContent).toBe("框外");
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("retains text and metadata edited during a save, including reverting the marker type to its old value", async () => {
  let finish!: (value: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  setup();
  fireEvent.change(original(), { target: { value: "送信中" } });
  await chooseType("outside");
  fireEvent.click(screen.getByRole("button", { name: "保存原文" }));
  await waitFor(() => expect(finish).toBeDefined());
  fireEvent.change(original(), { target: { value: "まだ編集中" } });
  await chooseType("inside");
  finish(new Response(JSON.stringify({ ...source, content: "送信中", position_type: "outside", version: 2, text_version: 2 })));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toEqual({ content: "まだ編集中", baseVersion: 2, sourceChanges: { position_type: "inside" } }));
  expect(original().value).toBe("まだ編集中");
  expect(type().textContent).toBe("框内");
});

it("dismisses the marker menu with Escape without changing its draft or sending a save", async () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const user = userEvent.setup();
  setup();
  type().focus();
  await user.keyboard("{Enter}");
  await screen.findByRole("listbox");
  await user.keyboard("{End}{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(type()));
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(type().textContent).toBe("框内");
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
  expect(fetch).not.toHaveBeenCalled();
});

it("preserves a draft after a source conflict and rebases explicitly without sending old marker coordinates", async () => {
  const versions: number[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_url, options) => {
    if (options?.method === "PATCH") {
      const input = JSON.parse(options.body as string);
      versions.push(input.expected_version);
      expect(input.x).toBeUndefined(); expect(input.y).toBeUndefined();
      if (input.expected_version === 1) return new Response('{"error":{"code":"conflict","message":"changed"}}', { status: 409 });
      return new Response(JSON.stringify({ ...source, content: input.content, x: 0.6, version: 3, text_version: 3 }));
    }
    return new Response(JSON.stringify({ sources: [{ ...source, content: "模型更新后的原文", x: 0.6, version: 2, text_version: 2 }] }));
  });
  setup();
  fireEvent.change(original(), { target: { value: "人工草稿" } });
  fireEvent.click(screen.getByRole("button", { name: "保存原文" }));
  await screen.findByText("模型更新后的原文");
  expect(original().value).toBe("人工草稿");
  expect(useWorkspace.getState().drafts[key].baseVersion).toBe(1);
  expect((screen.getByRole("button", { name: "保存原文" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "保留原文草稿，以最新版本继续编辑" }));
  fireEvent.click(screen.getByRole("button", { name: "保存原文" }));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toBeUndefined());
  expect(versions).toEqual([1, 2]);
});

it("keeps an invalid raw order typed after a 409 and restores the stored order on undo", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_url, options) => {
    if (options?.method === "PATCH")
      return new Response('{"error":{"code":"conflict","message":"changed"}}', { status: 409 });
    return new Response(JSON.stringify({ sources: [{ ...source, content: "模型更新后的原文", version: 2 }] }));
  });
  setup();
  const order = screen.getByRole("spinbutton", { name: "条目顺序 · 第 1 条" }) as HTMLInputElement;
  fireEvent.change(order, { target: { value: "5" } });
  fireEvent.click(screen.getByRole("button", { name: "保存原文" }));
  await screen.findByText("模型更新后的原文");
  expect(useWorkspace.getState().drafts[key].sourceOrderInput).toBe("5");
  fireEvent.change(order, { target: { value: "" } });
  expect(order.value).toBe("");
  expect(order.getAttribute("aria-invalid")).toBe("true");
  expect(useWorkspace.getState().drafts[key].sourceOrderInput).toBe("");
  expect(useWorkspace.getState().drafts[key].content).toBe(source.content);
  fireEvent.click(screen.getByRole("button", { name: "撤销第 1 条原文草稿" }));
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
  expect(order.value).toBe("1");
  expect(order.getAttribute("aria-invalid")).toBeNull();
});

it("shows incoming model or collaborator changes without overwriting the unsaved original", async () => {
  const client = setup();
  fireEvent.change(original(), { target: { value: "人工正在修改" } });
  await act(async () => { client.setQueryData(["file", "file"], { sources: [{ ...source, content: "新识别原文", version: 2 }] }); });
  await screen.findByText("原文或标记已被修改");
  expect(original().value).toBe("人工正在修改");
  expect(useWorkspace.getState().drafts[key].baseVersion).toBe(1);
});

it("keeps historical or unauthorized originals read only", () => {
  setup(false);
  expect(original().disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "保存原文" })).toBeNull();
  expect(screen.queryByRole("combobox", { name: "标记类型 · 第 1 条" })).toBeNull();
});

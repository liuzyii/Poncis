import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { api } from "../lib/api";
import { draftKey, useWorkspace } from "../lib/store";
import type { Source, Translation } from "../lib/types";
import { maxContentCharacters } from "../lib/text";
import { TranslationInput } from "../components/translation-editor";

const source: Source = {
  id: "source", file_version_id: "version", order_key: 1, content: "原文",
  x: 0.3, y: 0.4, position_type: "inside",
  requirement: "required", archived: false, text_version: 1, version: 1,
};
const record: Translation = {
  id: "translation", source_id: "source", target_id: "target",
  contributor_id: "member", content: "旧译文", selected: false,
  source_text_version: 1, version: 1, updated_at: null,
};
const key = draftKey("source", "target", "member");
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({
    id: "member", name: "成员", email: "test@example.test", admin: false,
    disabled: false, is_placeholder: false,
  });
});
afterEach(() => vi.restoreAllMocks());

function setup(options: {
  initial?: Translation | null; proofreading?: boolean; loading?: boolean;
  targetId?: string; textVersion?: number;
} = {}) {
  const initial = options.initial === undefined ? record : options.initial;
  const targetId = options.targetId ?? "target";
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity }, mutations: { retry: false },
    },
  });
  client.setQueryData(["translations", "source", targetId], initial ? [initial] : []);
  function Subject() {
    const query = useQuery({
      queryKey: ["translations", "source", targetId],
      queryFn: () => api<Translation[]>(`/sources/source/translations?target_id=${targetId}`),
    });
    return <TranslationInput source={{ ...source, text_version: options.textVersion ?? 1 }}
      targetId={targetId} record={query.data?.[0]}
      editable canSelect={!!options.proofreading} loading={options.loading}
      number={1} />;
  }
  render(<QueryClientProvider client={client}><NoticeProvider><Subject /></NoticeProvider></QueryClientProvider>);
  return client;
}

it.each(["中", "𠮷"])("saves a 1,000-character %s translation with its original whitespace intact", async character => {
  const content = ` \n${character.repeat(maxContentCharacters - 4)}\n `;
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...record, content, version: 2 })));
  setup();
  const input = screen.getByRole("textbox") as HTMLTextAreaElement;
  expect(input.maxLength).toBe(-1);
  fireEvent.change(input, { target: { value: content } });
  expect(input.value).toBe(content);
  expect(screen.queryByRole("alert")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toBeUndefined());
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ target_id: "target", content });
});

it("keeps an oversized translation draft and blocks its button and shortcut with a character-count explanation", () => {
  const fetch = vi.spyOn(globalThis, "fetch"), content = "𠮷".repeat(maxContentCharacters + 1);
  setup();
  const input = screen.getByRole("textbox") as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: content } });
  expect(screen.getByRole("alert").textContent).toContain("译文最多允许 1,000 个字符，当前有 1,001 个");
  expect(input.getAttribute("aria-invalid")).toBe("true");
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.keyDown(input, { key: "Enter", metaKey: true });
  expect(fetch).not.toHaveBeenCalled();
  expect(useWorkspace.getState().drafts[key].content).toBe(content);
});

it("retains the old text typed back during a save and sends it with the acknowledged version next", async () => {
  let finish!: (response: Response) => void;
  const writes: unknown[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    const body = JSON.parse(options!.body as string);
    writes.push(body);
    if (writes.length === 1) return new Promise<Response>(resolve => { finish = resolve; });
    return new Response(JSON.stringify({ ...record, content: body.content, version: 3 }));
  });
  setup({ proofreading: true });
  const input = screen.getByRole("textbox") as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "请求中的译文" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(finish).toBeDefined());
  fireEvent.change(input, { target: { value: record.content } });
  await act(async () => { finish(new Response(JSON.stringify({ ...record, content: "请求中的译文", version: 2 }))); });
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toEqual({ content: record.content, baseVersion: 2 }));
  expect(input.value).toBe(record.content);
  expect((screen.getByRole("checkbox", { name: "第 1 条校对完成" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toBeUndefined());
  expect(writes).toEqual([
    { target_id: "target", content: "请求中的译文" },
    { target_id: "target", content: record.content },
  ]);
});

it("retains clearing a first translation while its creation is pending", async () => {
  let finish!: (response: Response) => void;
  const writes: unknown[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    const body = JSON.parse(options!.body as string);
    writes.push(body);
    if (writes.length === 1) return new Promise<Response>(resolve => { finish = resolve; });
    return new Response(JSON.stringify({ ...record, content: body.content, version: 2 }));
  });
  setup({ initial: null });
  const input = screen.getByRole("textbox") as HTMLTextAreaElement;
  expect(input.value).toBe("");
  expect(screen.queryByText("待填写")).toBeNull();
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  fireEvent.change(input, { target: { value: "首次译文" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(finish).toBeDefined());
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
  expect(input.disabled).toBe(false);
  fireEvent.change(input, { target: { value: "" } });
  await act(async () => { finish(new Response(JSON.stringify({ ...record, content: "首次译文", version: 1 }))); });
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toEqual({ content: "", baseVersion: 1 }));
  expect(input.value).toBe("");
  fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1]).toEqual({ target_id: "target", content: "" });
});

it("preserves a proofreader reverting a peer's text during a shared save under the active account draft identity", async () => {
  let finish!: (response: Response) => void;
  const peer = { ...record, contributor_id: "peer" };
  const calls: { path: string; method?: string; body: unknown }[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    const body = JSON.parse(options!.body as string);
    calls.push({ path: String(path), method: options?.method, body });
    if (calls.length === 1) return new Promise<Response>(resolve => { finish = resolve; });
    return new Response(JSON.stringify({ ...peer, content: body.content, version: 3 }));
  });
  setup({ initial: peer, proofreading: true });
  const input = screen.getByRole("textbox") as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "校对中的译文" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(finish).toBeDefined());
  fireEvent.change(input, { target: { value: peer.content } });
  await act(async () => { finish(new Response(JSON.stringify({ ...peer, content: "校对中的译文", version: 2 }))); });
  await waitFor(() => expect(useWorkspace.getState().drafts[key])
    .toEqual({ content: peer.content, baseVersion: 2 }));
  expect(useWorkspace.getState().drafts[draftKey("source", "target", "peer")]).toBeUndefined();
  fireEvent.keyDown(input, { key: "Enter", metaKey: true });
  await waitFor(() => expect(calls).toHaveLength(2));
  expect(calls[1]).toEqual({ path: "/api/sources/source/translation", method: "PUT",
    body: { target_id: "target", content: peer.content } });
});

it("saves directly over newer server data without a conflict choice", async () => {
  const writes: unknown[]=[];
  const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(async (_path,options)=>{
    const body=JSON.parse(options!.body as string);writes.push(body);
    return new Response(JSON.stringify({...record,content:body.content,version:3}));
  });
  const client=setup();
  const input=screen.getByRole("textbox") as HTMLTextAreaElement;
  fireEvent.change(input,{target:{value:"后保存的正文"}});
  act(()=>client.setQueryData(["translations","source","target"],[{...record,content:"先保存的正文",version:2}]));
  expect(input.value).toBe("后保存的正文");
  expect((screen.getByRole("button",{name:"保存"}) as HTMLButtonElement).disabled).toBe(false);
  expect(screen.queryByText("这句话刚刚被修改过")).toBeNull();
  fireEvent.keyDown(input,{key:"Enter",ctrlKey:true});
  await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
  await waitFor(()=>expect(useWorkspace.getState().drafts[key]).toBeUndefined());
  expect(writes).toEqual([{target_id:"target",content:"后保存的正文"}]);
  expect(client.getQueryData<Translation[]>(["translations","source","target"])).toEqual([{...record,content:"后保存的正文",version:3}]);
});

it.each([false, true])("keeps newer collaborative text when the save receipt arrives late, preserving new input: %s", async continued => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(resolve => { finish = resolve; }));
  const client = setup({ proofreading: true }), progressKey = ["progress", "project", "target"];
  client.setQueryData(progressKey, { selected_count: 0 });
  const input = screen.getByRole("textbox") as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "已提交的译文" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ target_id: "target", content: "已提交的译文" });
  if (continued) fireEvent.change(input, { target: { value: "请求期间继续输入" } });
  const newer = { ...record, contributor_id: "peer", content: "另一成员之后保存的译文", selected: true, version: 3 };
  act(() => client.setQueryData(["translations", "source", "target"], [newer]));
  await waitFor(() => expect(screen.getByRole("checkbox", { name: "第 1 条校对完成" }).getAttribute("aria-checked")).toBe("true"));
  expect(input.value).toBe(continued ? "请求期间继续输入" : "已提交的译文");
  await act(async () => finish(new Response(JSON.stringify({ ...record, content: "已提交的译文", version: 2 }))));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toEqual(continued
    ? { content: "请求期间继续输入", baseVersion: 2 } : undefined));
  expect(input.value).toBe(continued ? "请求期间继续输入" : newer.content);
  expect(client.getQueryData(["translations", "source", "target"])).toEqual([newer]);
  expect(client.getQueryState(progressKey)?.isInvalidated).toBe(true);
  expect(fetch).toHaveBeenCalledOnce();
});

it("keeps the pending save control and rejects discarding or submitting the same draft twice", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(resolve => { finish = resolve; }));
  setup();
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "请求中的译文" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(finish).toBeDefined());
  const save = screen.getByRole("button", { name: "保存" }) as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  const undo = screen.getByRole("button", { name: "撤销第 1 条草稿" }) as HTMLButtonElement;
  expect(undo.disabled).toBe(true);
  fireEvent.click(undo);
  fireEvent.click(save);
  fireEvent.keyDown(screen.getByRole("textbox"), { key: "Enter", ctrlKey: true });
  await act(async () => {});
  expect(fetch).toHaveBeenCalledOnce();
  expect(useWorkspace.getState().drafts[key]?.content).toBe("请求中的译文");
  await act(async () => { finish(new Response(JSON.stringify({ ...record, content: "请求中的译文", version: 2 }))); });
});

it("still clears a clean revert when there is no pending request", () => {
  setup();
  const input = screen.getByRole("textbox");
  fireEvent.change(input, { target: { value: "临时改动" } });
  fireEvent.change(input, { target: { value: record.content } });
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
  expect((input as HTMLTextAreaElement).value).toBe(record.content);
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
});

it("allows unchanged translation to be saved after the original text changes", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...record, source_text_version: 2, version: 2 })));
  setup({ textVersion: 2 });
  const save = screen.getByRole("button", { name: "保存" }) as HTMLButtonElement;
  expect(save.disabled).toBe(false);
  fireEvent.click(save);
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ target_id: "target", content: record.content });
  await waitFor(() => expect(screen.queryByRole("button", { name: "保存" })).toBeNull());
});

it.each([{ loading: true }, { targetId: "" }])("does not save from disabled input when %j", async options => {
  const fetch = vi.spyOn(globalThis, "fetch");
  setup({ ...options, textVersion: 2 });
  const input = screen.getByRole("textbox");
  expect((input as HTMLTextAreaElement).disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
  fireEvent.keyDown(input, { key: "Enter", metaKey: true });
  await act(async () => {});
  expect(fetch).not.toHaveBeenCalled();
});

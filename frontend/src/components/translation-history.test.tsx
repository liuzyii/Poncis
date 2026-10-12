import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useWorkspace } from "../lib/store";
import type { Source, Translation, TranslationHistory } from "../lib/types";
import { SourceNotes } from "./source-notes";
import { TranslationHistoryPanel } from "./translation-history";
import { NoticeProvider } from "./ui";

const record: Translation = { id: "translation", source_id: "source", target_id: "target", contributor_id: "member",
  content: "当前译文", selected: false, source_text_version: 1, version: 2, updated_at: null };
const history = (current: Translation): TranslationHistory => ({ id: `revision-${current.id}`, translation_id: current.id,
  content: "历史译文", selected: false, translation_version: 1, editor_name: "成员", recorded_at: "2026-10-10T00:00:00Z", occurred_at: null });
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "member", name: "成员", email: "member@example.invalid", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => vi.restoreAllMocks());

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  const restored = vi.fn(), key = ["translations", record.source_id, record.target_id], progressKey = ["progress", "project", "target"];
  client.setQueryData(key, [record]); client.setQueryData(progressKey, { selected_count: 0 });
  const content = (current: Translation) => {
    client.setQueryData(["translation-history", current.id, current.version], [history(current)]);
    return <QueryClientProvider client={client}><NoticeProvider><TranslationHistoryPanel record={current} writable onRestored={restored} /></NoticeProvider></QueryClientProvider>;
  };
  const view = render(content(record));
  return { ...view, client, key, progressKey, restored, change: (current: Translation) => view.rerender(content(current)) };
}

it.each(["team", "resource", "unmount", "account"] as const)("keeps late history restores out of the changed %s interface while refreshing only the original actor's resource", async changed => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(resolve => { finish = resolve; }));
  const view = mount();
  fireEvent.click(screen.getByRole("button", { name: "恢复" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ history_id: "revision-translation", expected_version: 2 });
  if (changed === "unmount") view.unmount();
  else if (changed === "resource") view.change({ ...record, id: "next", source_id: "next-source" });
  else act(() => {
    if (changed === "account") useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, id: "next-member" });
    else useWorkspace.getState().setActiveTeam("next-team");
  });
  await act(async () => finish(new Response(JSON.stringify({ ...record, content: "历史译文", version: 3 }))));
  expect(view.restored).not.toHaveBeenCalled();
  expect(screen.queryByText("历史内容已恢复，并保留了这次修改记录。")).toBeNull();
  expect(view.client.getQueryData(view.key)).toEqual([record]);
  expect(view.client.getQueryState(view.key)?.isInvalidated).toBe(changed !== "account");
  expect(view.client.getQueryState(view.progressKey)?.isInvalidated).toBe(changed !== "account");
});

it("allows restoring a new resource while the previous resource's request remains pending", async () => {
  const requests = new Map<string, (response: Response) => void>();
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(path => new Promise<Response>(resolve => { requests.set(String(path), resolve); }));
  const view = mount(), next = { ...record, id: "next", source_id: "next-source" };
  fireEvent.click(screen.getByRole("button", { name: "恢复" }));
  await waitFor(() => expect(requests.has("/api/translations/translation/restore")).toBe(true));
  view.change(next);
  fireEvent.click(screen.getByRole("button", { name: "恢复" }));
  await waitFor(() => expect(requests.has("/api/translations/next/restore")).toBe(true));
  const updated = { ...next, content: "历史译文", version: 3 };
  await act(async () => requests.get("/api/translations/next/restore")!(new Response(JSON.stringify(updated))));
  expect(view.restored).toHaveBeenCalledExactlyOnceWith(updated);
  await act(async () => requests.get("/api/translations/translation/restore")!(new Response(JSON.stringify({ ...record, version: 3 }))));
  expect(view.restored).toHaveBeenCalledOnce();
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(2);
});

it.each([false, true])("updates the real notes panel after restoring history, preserving a newer collaborative result: %s", async advanced => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation((path, options) => {
    if (options?.method === "POST") return new Promise<Response>(resolve => { finish = resolve; });
    return Promise.resolve(new Response(JSON.stringify(String(path).includes("/translations/") ? [history(record)] : [])));
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  const key = ["translations", record.source_id, record.target_id], progressKey = ["progress", "project", "target"];
  const source: Source = { id: record.source_id, file_version_id: "file-version", order_key: 1, content: "原文",
    x: null, y: null, position_type: null, line_break_after: null, requirement: "required", archived: false, text_version: 1, version: 1 };
  client.setQueryData(key, [record]);
  client.setQueryData(progressKey, { selected_count: 0 });
  function ConnectedNotes() {
    const { data } = useQuery<Translation[]>({ queryKey: key, queryFn: async () => [record], enabled: false });
    return <><output aria-label="当前保存的译文">{data?.[0].content}</output>
      <SourceNotes source={source} targetId={record.target_id} editable={false} translation={data?.[0]} translationEditable /></>;
  }
  render(<QueryClientProvider client={client}><NoticeProvider><ConnectedNotes /></NoticeProvider></QueryClientProvider>);
  fireEvent.click(screen.getByText("译文修改记录"));
  fireEvent.click(await screen.findByRole("button", { name: "恢复" }));
  await waitFor(() => expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1));
  const restored = { ...record, content: "历史译文", version: 3 };
  const newer = { ...record, content: "成员刚保存的新译文", selected: true, version: 4 };
  if (advanced) {
    act(() => client.setQueryData(key, [newer]));
    await waitFor(() => expect(screen.getByLabelText("当前保存的译文").textContent).toBe(newer.content));
  }
  await act(async () => finish(new Response(JSON.stringify(restored))));
  const expected = advanced ? newer : restored;
  await waitFor(() => expect(screen.getByLabelText("当前保存的译文").textContent).toBe(expected.content));
  expect(client.getQueryData(key)).toEqual([expected]);
  expect(client.getQueryState(progressKey)?.isInvalidated).toBe(true);
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
});

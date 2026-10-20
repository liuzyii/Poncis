import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useWorkspace } from "../lib/store";
import type { PageDetail, Source, Translation } from "../lib/types";
import { SourceNotes } from "./source-notes";
import { TranslationHistoryPanel } from "./translation-history";
import { NoticeProvider } from "./ui";

const current: Translation = {
  id: "3",
  source_id: "source",
  content: "当前译文",
  created_by: "member",
  creator_name: "成员",
  created_at: "2026-10-10T00:00:00Z",
};
const older: Translation = {
  id: "2",
  source_id: "source",
  content: "历史译文",
  created_by: "member",
  creator_name: "成员",
  created_at: null,
};
const records = [current, older];
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "member", name: "成员", email: "member@example.invalid", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => vi.restoreAllMocks());

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  const restored = vi.fn(), historyKey = ["source-translations", current.source_id],
    progressKey = ["progress", "project"],
    source: Source = { id: current.source_id, page_id: "page", order: 1, raw: "原文",
      x: null, y: null, position_type: null, translation: current };
  client.setQueryData<PageDetail>(["page", "page"], {
    page: { id: "page", project_id: "project", name: "page.jpg", display_name: "page", kind: "image", order_key: 1, asset_id: null },
    sources: [source],
  });
  client.setQueryData(historyKey, records);
  client.setQueryData(progressKey, { proofread_count: 0 });
  const content = (record: Translation) =>
    <QueryClientProvider client={client}><NoticeProvider><TranslationHistoryPanel record={record} writable onRestored={restored} /></NoticeProvider></QueryClientProvider>;
  const view = render(content(current));
  return { ...view, client, historyKey, progressKey, restored, change: (record: Translation) => view.rerender(content(record)) };
}

it.each(["team", "resource", "unmount", "account", "identity"] as const)("keeps late history restores out of the changed %s interface while refreshing only the original actor's resource", async changed => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation((_path, options) =>
    options?.method === "POST"
      ? new Promise<Response>(resolve => { finish = resolve; })
      : Promise.resolve(new Response(String(_path).includes("/comments") || String(_path).includes("/proofs") ? "[]" : JSON.stringify(records))));
  const view = mount();
  const invalidate = vi.spyOn(view.client, "invalidateQueries");
  const history = screen.getByRole("list", { name: "译文修改记录" });
  fireEvent.click(within(history).getByRole("button", { name: "恢复" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  expect(fetch.mock.calls[0][0]).toBe("/api/sources/source/translations/2/restore");
  expect(fetch.mock.calls[0][1]?.method).toBe("POST");
  if (changed === "unmount") view.unmount();
  else if (changed === "resource") view.change({ ...current, id: "9", source_id: "next-source" });
  else act(() => {
    if (changed === "account") useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, id: "next-member" });
    else if (changed === "identity") {
      const account = useWorkspace.getState().user!;
      useWorkspace.getState().setUser(null);
      useWorkspace.getState().setUser(account);
    } else useWorkspace.getState().setActiveTeam("next-team");
  });
  await act(async () => finish(new Response(JSON.stringify({ ...current, id: "4", content: "历史译文" }))));
  expect(view.restored).not.toHaveBeenCalled();
  expect(screen.queryByText("历史内容已恢复，并保留了这次修改记录。")).toBeNull();
  expect(view.client.getQueryData<PageDetail>(["page", "page"])?.sources[0].translation).toEqual(current);
  if (changed === "account" || changed === "identity") {
    expect(invalidate).not.toHaveBeenCalledWith({ queryKey: view.historyKey });
    expect(invalidate).not.toHaveBeenCalledWith({ queryKey: ["progress"] });
    expect(invalidate).not.toHaveBeenCalledWith({ queryKey: ["recent-projects"] });
  } else {
    await waitFor(() =>
      expect(invalidate).toHaveBeenCalledWith({ queryKey: view.historyKey }),
    );
    await waitFor(() =>
      expect(invalidate).toHaveBeenCalledWith({ queryKey: ["progress"] }),
    );
    await waitFor(() =>
      expect(invalidate).toHaveBeenCalledWith({ queryKey: ["recent-projects"] }),
    );
  }
});

it("allows restoring a new resource while the previous resource's request remains pending", async () => {
  const requests = new Map<string, (response: Response) => void>();
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation((path, options) => {
    if (options?.method === "POST")
      return new Promise<Response>(resolve => { requests.set(String(path), resolve); });
    const url=String(path);
    return Promise.resolve(new Response(url.includes("/comments") || url.includes("/proofs") ? "[]" : JSON.stringify(records)));
  });
  const view = mount(), next = { ...current, id: "9", source_id: "next-source" };
  fireEvent.click(within(screen.getByRole("list", { name: "译文修改记录" })).getByRole("button", { name: "恢复" }));
  await waitFor(() => expect(requests.has("/api/sources/source/translations/2/restore")).toBe(true));
  view.client.setQueryData(["source-translations", "next-source"], [next, { ...older, id: "8", source_id: "next-source" }]);
  view.change(next);
  fireEvent.click(within(screen.getByRole("list", { name: "译文修改记录" })).getByRole("button", { name: "恢复" }));
  await waitFor(() => expect(requests.has("/api/sources/next-source/translations/8/restore")).toBe(true));
  const updated = { ...next, id: "10", content: "历史译文" };
  await act(async () => requests.get("/api/sources/next-source/translations/8/restore")!(new Response(JSON.stringify(updated))));
  expect(view.restored).toHaveBeenCalledExactlyOnceWith(updated);
  await act(async () => requests.get("/api/sources/source/translations/2/restore")!(new Response(JSON.stringify({ ...current, id: "4" }))));
  expect(view.restored).toHaveBeenCalledOnce();
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(2);
});

it("updates the page-embedded translation with the restored record", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation((_path, options) => {
    if (options?.method === "POST") return new Promise<Response>(resolve => { finish = resolve; });
    const url=String(_path);
    return Promise.resolve(new Response(url.includes("/comments") || url.includes("/proofs") ? "[]" : JSON.stringify(records)));
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  const historyKey = ["source-translations", current.source_id];
  const source: Source = { id: current.source_id, page_id: "page", order: 1, raw: "原文",
    x: null, y: null, position_type: null, translation: current };
  client.setQueryData<PageDetail>(["page", "page"], { page: { id: "page", project_id: "project", name: "page.jpg", display_name: "page", kind: "image", order_key: 1, asset_id: null }, sources: [source] });
  client.setQueryData(historyKey, records);
  render(<QueryClientProvider client={client}><NoticeProvider>
    <SourceNotes source={source} editable={false} translation={current} translationEditable proofEditable />
  </NoticeProvider></QueryClientProvider>);
  const invalidate = vi.spyOn(client, "invalidateQueries");
  fireEvent.click(screen.getByText("译文修改记录"));
  const history = await screen.findByRole("list", { name: "译文修改记录" });
  const rows = within(history).getAllByRole("listitem");
  expect(within(rows[0]).getByText("当前")).toBeTruthy();
  expect(within(rows[0]).queryByRole("button",{name:"恢复"})).toBeNull();
  expect(rows[1].querySelector("time")).toBeNull();
  expect(within(rows[1]).getByText("成员")).toBeTruthy();
  fireEvent.click(within(rows[1]).getByRole("button", { name: "恢复" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  const restored = { ...older, id: "4", content: "恢复的译文", created_at: "2026-10-11T00:00:00Z" };
  await act(async () => finish(new Response(JSON.stringify(restored))));
  await waitFor(() => expect(client.getQueryData<PageDetail>(["page", "page"])?.sources[0].translation).toEqual(restored));
  await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: historyKey }));
  expect(within(screen.getByRole("list", { name: "译文修改记录" })).getAllByRole("listitem")).toHaveLength(2);
});

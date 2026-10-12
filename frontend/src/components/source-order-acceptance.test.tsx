import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { sourceDraftKey, useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";
import { SourceInput } from "./source-input";
import { NoticeProvider } from "./ui";

const source: Source = { id: "order-source", file_version_id: "version", content: "原文", order_key: 3,
  x: 0.3, y: 0.4, position_type: "inside", line_break_after: null, requirement: "required",
  archived: false, version: 1, text_version: 1 };
const key = sourceDraftKey(source.id, "order-member");
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "order-member", name: "成员", email: "order@example.test",
    admin: false, disabled: false, is_placeholder: false });
});
afterEach(() => vi.restoreAllMocks());

function setup(initial = source) {
  const onSaved = vi.fn(), onRefresh = vi.fn();
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  const subject = (value: Source) => <QueryClientProvider client={client}><NoticeProvider>
    <SourceInput source={value} number={1} fileKind="image" editable onSaved={onSaved} onRefresh={onRefresh}/>
  </NoticeProvider></QueryClientProvider>;
  const view = render(subject(initial));
  return { ...view, show: (value: Source) => view.rerender(subject(value)), onSaved };
}
function order() { return screen.getByRole("spinbutton", { name: "条目顺序 · 第 1 条" }) as HTMLInputElement; }
function original() { return screen.getByRole("textbox", { name: "原文 · 第 1 条" }) as HTMLTextAreaElement; }
function save() { return screen.getByRole("button", { name: "保存原文" }) as HTMLButtonElement; }

it.each(["", "0", "-2", "2.5", "9007199254740992"])(
  "blocks both save paths for order %j, preserves text, and resumes after correction", async invalid => {
    const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...source, content: "草稿", order_key: 5, version: 2 })));
    setup();
    fireEvent.change(original(), { target: { value: "草稿" } });
    fireEvent.change(order(), { target: { value: invalid } });
    expect(save().disabled).toBe(true);
    fireEvent.click(save());
    fireEvent.keyDown(original(), { key: "Enter", ctrlKey: true });
    fireEvent.keyDown(original(), { key: "Enter", metaKey: true });
    await act(async () => {});
    expect(fetch).not.toHaveBeenCalled();
    expect(original().value).toBe("草稿");
    expect(order().value).toBe(invalid);
    expect(order().getAttribute("aria-invalid")).toBe("true");
    fireEvent.change(order(), { target: { value: "5" } });
    expect(save().disabled).toBe(false);
    fireEvent.click(save());
    await waitFor(() => expect(useWorkspace.getState().drafts[key]).toBeUndefined());
    expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ expected_version: 1, content: "草稿", order_key: 5 });
  },
);

it("retains an empty order draft across closing and reopening the inline editor", () => {
  const view = setup();
  fireEvent.change(original(), { target: { value: "未保存的原文" } });
  fireEvent.change(order(), { target: { value: "" } });
  view.unmount();
  setup();
  expect(order().value).toBe("");
  expect(original().value).toBe("未保存的原文");
  expect(save().disabled).toBe(true);
});

it.each(["", "7", "3"])("preserves a newer order %j while an older save is in flight", async next => {
  let finish!: (value: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const view = setup();
  fireEvent.change(order(), { target: { value: "5" } });
  fireEvent.click(save());
  await waitFor(() => expect(finish).toBeDefined());
  fireEvent.change(order(), { target: { value: next } });
  finish(new Response(JSON.stringify({ ...source, order_key: 5, version: 2 })));
  await waitFor(() => expect(view.onSaved).toHaveBeenCalled());
  view.show({ ...source, order_key: 5, version: 2 });
  expect(order().value).toBe(next);
  expect(useWorkspace.getState().drafts[key]?.baseVersion).toBe(2);
  expect(save().disabled).toBe(next === "");
});

it.each([0, -1])("lets legacy order %j receive a text-only correction without resubmitting its order", async legacyOrder => {
  const legacy = { ...source, order_key: legacyOrder };
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...legacy, content: "修正", version: 2 })));
  setup(legacy);
  expect(order().value).toBe("1");
  fireEvent.change(original(), { target: { value: "修正" } });
  expect(save().disabled).toBe(false);
  fireEvent.click(save());
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toBeUndefined());
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ expected_version: 1, content: "修正" });
});

it("shows the displayed position instead of the legacy storage key and treats returning to it as no change", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  setup({ ...source, order_key: 30 });
  expect(order().value).toBe("1");
  fireEvent.change(order(), { target: { value: "5" } });
  expect(save().disabled).toBe(false);
  fireEvent.change(order(), { target: { value: "1" } });
  expect(save().disabled).toBe(true);
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
  fireEvent.click(save());
  expect(fetch).not.toHaveBeenCalled();
});

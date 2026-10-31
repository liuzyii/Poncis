import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { sourceDraftKey, useWorkspace } from "../lib/store";
import { maxContentCharacters } from "../lib/text";
import type { Source } from "../lib/types";
import { NoticeProvider } from "./ui";
import { SourceInput } from "./source-input";

const source: Source = {
  id: "source",
  page_id: "file",
  order: 3,
  raw: "あ…",
  x: 0.3,
  y: 0.4,
  position_type: "inside",
};
const key = sourceDraftKey("source", "member");

const scrollIntoView = Object.getOwnPropertyDescriptor(Element.prototype, "scrollIntoView");
beforeAll(() => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  Object.defineProperty(Element.prototype, "scrollIntoView", { configurable: true, value: vi.fn() });
});
afterAll(() => {
  if (scrollIntoView) Object.defineProperty(Element.prototype, "scrollIntoView", scrollIntoView);
  else delete (Element.prototype as Partial<Element>).scrollIntoView;
  vi.unstubAllGlobals();
});
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({
    id: "member",
    name: "成员",
    email: "member@example.test",
    admin: false,
    disabled: false,
    is_placeholder: false,
  });
  vi.restoreAllMocks();
});

function setup(editable = true, fileKind = "image", onSavePage = vi.fn()) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <NoticeProvider>
        <SourceInput source={source} number={1} fileKind={fileKind} editable={editable} onSavePage={onSavePage} />
      </NoticeProvider>
    </QueryClientProvider>,
  );
  const original = screen.getByRole("textbox", { name: "原文 · 第 1 条" }) as HTMLTextAreaElement;
  return { client, original, onSavePage };
}

it("keeps a multiline original as a local draft and saves only through the page action", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const onSavePage = vi.fn();
  const { original } = setup(true, "text", onSavePage);
  const content = "第一行\n\n第三行\n";
  fireEvent.change(original, { target: { value: content } });
  expect(useWorkspace.getState().drafts[key]).toMatchObject({ content });
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.keyDown(original, { key: "Enter", ctrlKey: true });
  expect(onSavePage).toHaveBeenCalledOnce();
});

it("preserves an oversized original draft and shows the character error", () => {
  const { original } = setup(true, "text");
  const content = "𠮷".repeat(maxContentCharacters + 1);
  fireEvent.change(original, { target: { value: content } });
  expect(screen.getByRole("alert").textContent).toContain("原文最多允许 1,000 个字符，当前有 1,001 个");
  expect(original.getAttribute("aria-invalid")).toBe("true");
  expect(useWorkspace.getState().drafts[key].content).toBe(content);
});

it("keeps text, marker and corrected order in the same draft", async () => {
  const user = userEvent.setup();
  const { original } = setup();
  const marker = screen.getByRole("combobox", { name: "标记类型 · 第 1 条" });
  marker.focus();
  await user.keyboard("{Enter}");
  await screen.findByRole("listbox");
  await user.keyboard("{ArrowDown}{Enter}");
  const order = screen.getByRole("spinbutton", { name: "条目顺序 · 第 1 条" });
  fireEvent.change(original, { target: { value: "草稿原文" } });
  fireEvent.change(order, { target: { value: "0" } });
  expect(order.getAttribute("aria-invalid")).toBe("true");
  expect(useWorkspace.getState().drafts[key].sourceOrderInput).toBe("0");
  fireEvent.change(order, { target: { value: "7" } });
  expect(order.getAttribute("aria-invalid")).toBeNull();
  expect(original.value).toBe("草稿原文");
  expect(useWorkspace.getState().drafts[key]).toMatchObject({
    content: "草稿原文",
    sourceChanges: { position_type: "outside" },
    sourceOrderInput: "7",
  });
});

it("does not accept direct typing when the entry is read-only", () => {
  const { original } = setup(false);
  expect(original.disabled).toBe(true);
});

it("keeps a discovered source identity and its pending order when its text is edited", () => {
  useWorkspace.getState().setDraft(key, { content: "草稿原文", newSource: { ...source, raw: "" }, sourceChanges: { order: 2 } });
  const { original } = setup();
  fireEvent.change(original, { target: { value: "继续编辑" } });
  expect(useWorkspace.getState().drafts[key]).toMatchObject({ content: "继续编辑", newSource: { id: source.id }, sourceChanges: { order: 2 } });
});

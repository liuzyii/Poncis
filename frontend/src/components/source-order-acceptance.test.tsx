import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { sourceDraftKey, useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";
import { SourceInput } from "./source-input";
import { NoticeProvider } from "./ui";

const source: Source = {
  id: "order-source",
  page_id: "file",
  order: 3,
  raw: "原文",
  x: 0.3,
  y: 0.4,
  position_type: "inside",
};
const key = sourceDraftKey(source.id, "order-member");
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({
    id: "order-member",
    name: "成员",
    email: "order@example.test",
    admin: false,
    disabled: false,
    is_placeholder: false,
  });
  vi.restoreAllMocks();
});

function setup() {
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <NoticeProvider>
        <SourceInput source={source} number={1} fileKind="image" editable onSaveEntry={vi.fn()} />
      </NoticeProvider>
    </QueryClientProvider>,
  );
}
const order = () => screen.getByRole("spinbutton", { name: "条目顺序 · 第 1 条" }) as HTMLInputElement;

it.each(["", "0", "-2", "1e2", "2.5", "9007199254740992"])(
  "keeps invalid order %j in the draft and marks the field invalid",
  (invalid) => {
    setup();
    fireEvent.change(order(), { target: { value: invalid } });
    expect(order().value).toBe(invalid);
    expect(order().getAttribute("aria-invalid")).toBe("true");
    expect(useWorkspace.getState().drafts[key].sourceOrderInput).toBe(invalid);
  },
);

it("keeps a corrected order and the original text in the same draft", () => {
  setup();
  fireEvent.change(screen.getByRole("textbox", { name: "原文 · 第 1 条" }), { target: { value: "草稿" } });
  fireEvent.change(order(), { target: { value: "5" } });
  expect(order().getAttribute("aria-invalid")).toBeNull();
  expect(useWorkspace.getState().drafts[key]).toMatchObject({
    content: "草稿",
    sourceOrderInput: "5",
  });
});

import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NewSourceDialog } from "./new-source-dialog";
import { useWorkspace } from "../lib/store";
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "member", name: "成员", email: "m@e.test", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => vi.restoreAllMocks());
function mount(order = 5, x = .4, y = .5) {
  const onAdded = vi.fn(), onClose = vi.fn();
  return { ...render(<NewSourceDialog source={{ x, y }} pageId="page" fileKind="image" order={order} onAdded={onAdded} onClose={onClose}/>), onAdded, onClose };
}
it("adds a local source from the recovered form without submitting it", () => {
  const fetch = vi.spyOn(globalThis, "fetch"), first = mount();
  fireEvent.change(screen.getByLabelText("原文"), { target: { value: "未保存の原文" } });
  fireEvent.change(screen.getByRole("spinbutton", { name: "条目顺序" }), { target: { value: "3" } });
  first.unmount();
  const second = mount(9, .8, .9);
  fireEvent.click(screen.getByRole("button", { name: "添加到草稿" }));
  expect(second.onAdded).toHaveBeenCalledWith(expect.objectContaining({
    id: expect.stringMatching(/^new:/), page_id: "page", raw: "未保存の原文", order: 3, position_type: "inside", x: .4, y: .5,
  }));
  expect(second.onClose).toHaveBeenCalledOnce();
  expect(fetch).not.toHaveBeenCalled();
});
it("cancels the pending form without adding an entry", () => {
  const first = mount();
  fireEvent.change(screen.getByLabelText("原文"), { target: { value: "取消的原文" } });
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(first.onAdded).not.toHaveBeenCalled();
  first.unmount();
  mount();
  expect((screen.getByLabelText("原文") as HTMLTextAreaElement).value).toBe("");
});
it("rounds coordinates and rejects an order outside the page", () => {
  const view = mount(1, .123456789, .987654321);
  fireEvent.change(screen.getByRole("spinbutton", { name: "条目顺序" }), { target: { value: "2" } });
  expect((screen.getByRole("button", { name: "添加到草稿" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.change(screen.getByRole("spinbutton", { name: "条目顺序" }), { target: { value: "1" } });
  fireEvent.click(screen.getByRole("button", { name: "添加到草稿" }));
  expect(view.onAdded).toHaveBeenCalledWith(expect.objectContaining({ x: .1235, y: .9877 }));
});

import { useState } from "react";
import { act, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ActionMenu } from "./action-menu";

afterEach(() => vi.restoreAllMocks());

function sample() {
  return <><ActionMenu>{close => <>
    <button role="menuitem" disabled>暂不可用</button>
    <button role="menuitem">项目信息</button>
    <button role="menuitem" aria-disabled="true">无权限</button>
    <button role="menuitem" onClick={close}>预填缺项</button>
    <a role="menuitem" href="#settings" onClick={close}>项目设置</a>
  </>}</ActionMenu><button>下一个控件</button></>;
}

it("menu opens on the first enabled item and supports arrows, Home, End and Escape", async () => {
  const user = userEvent.setup();
  render(sample());
  const trigger = screen.getByRole("button", { name: "更多操作" });
  await user.click(trigger);
  const first = screen.getByRole("menuitem", { name: "项目信息" }),
    second = screen.getByRole("menuitem", { name: "预填缺项" }),
    last = screen.getByRole("menuitem", { name: "项目设置" });
  expect(document.activeElement).toBe(first);
  await user.keyboard("{ArrowDown}");
  expect(document.activeElement).toBe(second);
  await user.keyboard("{End}");
  expect(document.activeElement).toBe(last);
  await user.keyboard("{ArrowDown}");
  expect(document.activeElement).toBe(first);
  await user.keyboard("{ArrowUp}");
  expect(document.activeElement).toBe(last);
  await user.keyboard("{Home}{Escape}");
  expect(document.activeElement).toBe(trigger);
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByRole("menu")).toBeNull();
});

it("menu trigger ArrowUp opens the last item and ArrowDown opens the first", async () => {
  const user = userEvent.setup();
  render(sample());
  screen.getByRole("button", { name: "更多操作" }).focus();
  await user.keyboard("{ArrowUp}");
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "项目设置" }));
  await user.keyboard("{Escape}{ArrowDown}");
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "项目信息" }));
});

it.each([false, true])("menu closes naturally on Tab (shift=%s) without trapping focus", async shift => {
  const user = userEvent.setup();
  render(sample());
  const trigger = screen.getByRole("button", { name: "更多操作" });
  await user.click(trigger);
  await user.tab({ shift });
  expect(screen.queryByRole("menu")).toBeNull();
  expect(document.activeElement).toBe(shift ? trigger : screen.getByRole("button", { name: "下一个控件" }));
});

it("menu outside pointer dismissal preserves the outside control's focus", async () => {
  const user = userEvent.setup();
  render(sample());
  await user.click(screen.getByRole("button", { name: "更多操作" }));
  const outside = screen.getByRole("button", { name: "下一个控件" });
  await user.click(outside);
  expect(screen.queryByRole("menu")).toBeNull();
  expect(document.activeElement).toBe(outside);
});

it("keeps an action's progress when its menu closes and reopens", async () => {
  let finish!: () => void;
  function PendingAction({ close }: { close: () => void }) {
    const [label, setLabel] = useState("执行");
    return <button role="menuitem" disabled={label === "处理中"} onClick={() => {
      setLabel("处理中");
      finish = () => setLabel("已完成");
      close();
    }}>{label}</button>;
  }
  const user = userEvent.setup();
  render(<ActionMenu>{close => <PendingAction close={close} />}</ActionMenu>);
  await user.click(screen.getByRole("button", { name: "更多操作" }));
  const action = screen.getByRole("menuitem", { name: "执行" });
  fireEvent.click(action);
  expect(screen.queryByRole("menuitem")).toBeNull();
  await user.click(screen.getByRole("button", { name: "更多操作" }));
  expect((screen.getByRole("menuitem", { name: "处理中" }) as HTMLButtonElement).disabled).toBe(true);
  act(() => finish());
  expect(screen.getByRole("menuitem", { name: "已完成" })).toBeTruthy();
});

function menuGeometry(viewportWidth: number, anchorLeft: number, naturalWidth = 200) {
  const geometry = { viewportWidth, anchorLeft, naturalWidth };
  vi.spyOn(document.documentElement, "clientWidth", "get").mockImplementation(() => geometry.viewportWidth);
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    let left = geometry.anchorLeft, width = 130;
    if (this.classList.contains("action-menu-popup")) {
      left += parseFloat(this.style.left) || 0;
      width = Math.min(geometry.naturalWidth, parseFloat(this.style.maxWidth) || geometry.naturalWidth);
    }
    return { x: left, y: 80, left, right: left + width, width, top: 80, bottom: 116, height: 36, toJSON: () => ({}) };
  });
  return geometry;
}

it.each([[392, 201, 200], [184, 2, 280]])("keeps the open menu inside a %i px viewport", (width, left, naturalWidth) => {
  menuGeometry(width, left, naturalWidth);
  render(sample());
  fireEvent.click(screen.getByRole("button", { name: "更多操作" }));
  const menu = screen.getByRole("menu");
  expect(menu.getBoundingClientRect().left).toBeGreaterThanOrEqual(0);
  expect(menu.getBoundingClientRect().right).toBeLessThanOrEqual(width);
  expect(document.activeElement).toBe(screen.getByRole("menuitem", { name: "项目信息" }));
});

it("keeps focus and avoids overflow after resizing and reopening", () => {
  const geometry = menuGeometry(392, 201);
  render(sample());
  const trigger = screen.getByRole("button", { name: "更多操作" });
  fireEvent.click(trigger);
  const menu = screen.getByRole("menu"), action = screen.getByRole("menuitem", { name: "预填缺项" });
  action.focus();
  geometry.viewportWidth = 560;
  fireEvent(window, new Event("resize"));
  expect(menu.getBoundingClientRect().right).toBeLessThanOrEqual(560);
  expect(document.activeElement).toBe(action);
  fireEvent.keyDown(menu, { key: "Escape" });
  geometry.viewportWidth = 392;
  geometry.anchorLeft = 28;
  fireEvent.click(trigger);
  expect(screen.getByRole("menu").getBoundingClientRect().right).toBeLessThanOrEqual(392);
});

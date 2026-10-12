import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { AutomationHelp } from "./automation-help";
import { Button } from "./ui";

const description = "只处理当前页，保留已有内容和人工草稿，不自动保存。";
function show(disabled = false) {
  const execute = vi.fn();
  const view = render(<AutomationHelp label="自动翻译" description={description} disabled={disabled}>
    {id => <Button disabled={disabled} aria-describedby={id} onClick={execute}>自动翻译</Button>}
  </AutomationHelp>);
  return { ...view, execute, button: screen.getByRole("button", { name: "自动翻译" }) };
}

it("shows full help on hover and permits moving onto the explanation without executing the command", async () => {
  const { button, execute } = show();
  expect(screen.queryByRole("tooltip")).toBeNull();
  fireEvent.pointerEnter(button.parentElement!);
  const tooltip = screen.getByRole("tooltip");
  expect(tooltip.textContent).toContain(description);
  expect(button.getAttribute("aria-describedby")).toBe(tooltip.id);
  expect(tooltip.parentElement).toBe(document.body);
  fireEvent.pointerLeave(button.parentElement!);
  fireEvent.pointerEnter(tooltip);
  await act(async () => new Promise(resolve => setTimeout(resolve, 180)));
  expect(screen.getByRole("tooltip")).toBe(tooltip);
  fireEvent.pointerLeave(tooltip);
  await waitFor(() => expect(screen.queryByRole("tooltip")).toBeNull());
  expect(execute).not.toHaveBeenCalled();
});

it("uses the command's existing keyboard focus and closes help with Escape or blur", async () => {
  const { button, execute } = show(), user = userEvent.setup();
  await user.tab();
  expect(document.activeElement).toBe(button);
  expect(screen.getByRole("tooltip").textContent).toContain(description);
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("tooltip")).toBeNull();
  expect(document.activeElement).toBe(button);
  fireEvent.blur(button);
  fireEvent.focus(button);
  expect(screen.getByRole("tooltip")).toBeTruthy();
  fireEvent.blur(button);
  expect(screen.queryByRole("tooltip")).toBeNull();
  expect(execute).not.toHaveBeenCalled();
});

it("makes a disabled command's explanation keyboard readable while preserving disabled execution", async () => {
  const { button, execute } = show(true), user = userEvent.setup();
  const help = screen.getByRole("group", { name: "自动翻译说明" });
  await user.tab();
  expect(document.activeElement).toBe(help);
  expect(screen.getByRole("tooltip").textContent).toContain(description);
  expect(help.getAttribute("aria-describedby")).toBe(button.getAttribute("aria-describedby"));
  await user.keyboard("{Enter} ");
  fireEvent.click(button);
  expect(execute).not.toHaveBeenCalled();
  expect((button as HTMLButtonElement).disabled).toBe(true);
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("tooltip")).toBeNull();
});

it.each([false, true])("shows only the hovered explanation while another command keeps keyboard focus (disabled: %s)", async disabled => {
  const execute = vi.fn(), user = userEvent.setup();
  render(<>
    <AutomationHelp label="自动标记" description="只更新已有标记。" disabled={disabled}>
      {id => <Button disabled={disabled} aria-describedby={id} onClick={execute}>自动标记</Button>}
    </AutomationHelp>
    <AutomationHelp label="原文提取" description="只处理当前页原文。">
      {id => <Button aria-describedby={id} onClick={execute}>原文提取</Button>}
    </AutomationHelp>
  </>);
  await user.tab();
  const focused = document.activeElement;
  expect(focused).toBe(disabled ? screen.getByRole("group", { name: "自动标记说明" }) : screen.getByRole("button", { name: "自动标记" }));
  expect(screen.getByRole("tooltip").textContent).toContain("只更新已有标记。");
  fireEvent.pointerEnter(screen.getByRole("button", { name: "原文提取" }).parentElement!);
  expect(document.activeElement).toBe(focused);
  expect(screen.getAllByRole("tooltip")).toHaveLength(1);
  expect(screen.getByRole("tooltip").textContent).toContain("只处理当前页原文。");
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("tooltip")).toBeNull();
  expect(document.activeElement).toBe(focused);
  expect(execute).not.toHaveBeenCalled();
});

it("keeps explanation placement inside the viewport when the command is near the lower right edge", () => {
  const bounds = vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
    return this.getAttribute("role") === "tooltip"
      ? new DOMRect(0, 0, 320, 100) : new DOMRect(990, 720, 34, 40);
  });
  try {
    const { button } = show();
    fireEvent.pointerEnter(button.parentElement!);
    const tooltip = screen.getByRole("tooltip");
    expect(tooltip.style.left).toBe("692px");
    expect(tooltip.style.top).toBe("612px");
  } finally { bounds.mockRestore(); }
});

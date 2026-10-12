import { useState } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, expect, it, vi } from "vitest";
import { Dialog } from "./ui";
import { Select } from "./select";

const scrollIntoView = Object.getOwnPropertyDescriptor(Element.prototype, "scrollIntoView");
beforeAll(() => {
  Object.defineProperty(Element.prototype, "scrollIntoView", { configurable: true, value: vi.fn() });
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
});
afterEach(() => vi.clearAllMocks());
afterAll(() => {
  if (scrollIntoView) Object.defineProperty(Element.prototype, "scrollIntoView", scrollIntoView);
  else delete (Element.prototype as Partial<Element>).scrollIntoView;
  vi.unstubAllGlobals();
});

const options = [{ value: "a", label: "Alpha" }, { value: "b", label: "Beta", disabled: true }, { value: "c", label: "Gamma" }];
function Controlled({ onChange = () => {} }: { onChange?: (value: string) => void }) {
  const [value, setValue] = useState("a");
  return <Select aria-label="选择作品" value={value} onValueChange={next => { setValue(next); onChange(next); }} options={options} />;
}

it("opens a portal menu and skips disabled options with the keyboard", async () => {
  const onChange = vi.fn(), user = userEvent.setup();
  const { container } = render(<Controlled onChange={onChange} />);
  const trigger = screen.getByRole("combobox", { name: "选择作品" });
  trigger.focus();
  await user.keyboard("{ArrowDown}");
  const menu = await screen.findByRole("listbox");
  expect(container.contains(menu)).toBe(false);
  expect(screen.getByRole("option", { name: "Beta" }).getAttribute("aria-disabled")).toBe("true");
  await user.keyboard("{ArrowDown}{Enter}");
  await waitFor(() => expect(onChange).toHaveBeenCalledWith("c"));
  expect(trigger.textContent).toBe("Gamma");
  expect(screen.queryByRole("listbox")).toBeNull();
});

it("restores trigger focus on Escape without changing the value", async () => {
  const onChange = vi.fn(), user = userEvent.setup();
  render(<Controlled onChange={onChange} />);
  const trigger = screen.getByRole("combobox", { name: "选择作品" });
  trigger.focus();
  await user.keyboard("{Enter}");
  await screen.findByRole("listbox");
  await user.keyboard("{End}{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(trigger.textContent).toBe("Alpha");
  expect(onChange).not.toHaveBeenCalled();
});

it("supports typeahead selection", async () => {
  const onChange = vi.fn(), user = userEvent.setup();
  render(<Controlled onChange={onChange} />);
  screen.getByRole("combobox", { name: "选择作品" }).focus();
  await user.keyboard("{Enter}g");
  await waitFor(() => expect(document.activeElement?.textContent).toBe("Gamma"));
  await user.keyboard("{Enter}");
  await waitFor(() => expect(onChange).toHaveBeenCalledWith("c"));
});

it("keeps disabled or empty selectors closed and displays a placeholder", () => {
  const onChange = vi.fn();
  render(<>
    <Select aria-label="继承语言" value="a" onValueChange={onChange} options={options} disabled />
    <Select aria-label="暂无资源" value="" onValueChange={onChange} options={[]} placeholder="暂无项目" />
  </>);
  for (const name of ["继承语言", "暂无资源"]) {
    const trigger = screen.getByRole("combobox", { name }) as HTMLButtonElement;
    expect(trigger.disabled).toBe(true);
    fireEvent.click(trigger);
  }
  expect(screen.getByRole("combobox", { name: "暂无资源" }).textContent).toBe("暂无项目");
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(onChange).not.toHaveBeenCalled();
});

it("preserves form values and never submits the form when opening", async () => {
  const onSubmit = vi.fn(event => event.preventDefault()), user = userEvent.setup();
  const { container } = render(<form onSubmit={onSubmit}>
    <Select aria-label="原文语言" name="source_language" value="ja" onValueChange={() => {}}
      options={[{ value: "ja", label: "日语" }]} required />
  </form>);
  expect(new FormData(container.querySelector("form")!).get("source_language")).toBe("ja");
  screen.getByRole("combobox", { name: "原文语言" }).focus();
  await user.keyboard("{Enter}{Escape}");
  expect(onSubmit).not.toHaveBeenCalled();
});

it("keeps the containing dialog open when Escape dismisses its menu", async () => {
  const onOpenChange = vi.fn(), user = userEvent.setup();
  render(<Dialog open onOpenChange={onOpenChange} title="项目设置"><Controlled /></Dialog>);
  screen.getByRole("combobox", { name: "选择作品" }).focus();
  await user.keyboard("{Enter}");
  await screen.findByRole("listbox");
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
  expect(screen.getByRole("dialog", { name: "项目设置" })).toBeTruthy();
  expect(onOpenChange).not.toHaveBeenCalled();
});

it("can choose the last of 43 options in a dialog without closing the dialog", async () => {
  const user = userEvent.setup(), onOpenChange = vi.fn();
  function LongMenu() {
    const [value, setValue] = useState("1");
    return <Dialog open onOpenChange={onOpenChange} title="选择成员">
      <Select aria-label="成员" value={value} onValueChange={setValue}
        options={Array.from({ length: 43 }, (_, index) => ({ value: String(index + 1), label: `成员 ${index + 1}` }))} />
    </Dialog>;
  }
  render(<LongMenu />);
  const trigger = screen.getByRole("combobox", { name: "成员" });
  const dialog = screen.getByRole("dialog", { name: "选择成员" });
  trigger.focus();
  await user.keyboard("{Enter}");
  const menu = await screen.findByRole("listbox");
  expect(screen.getAllByRole("option")).toHaveLength(43);
  expect(dialog.contains(menu)).toBe(false);
  await user.keyboard("{End}{Enter}");
  await waitFor(() => expect(trigger.textContent).toBe("成员 43"));
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(screen.getByRole("dialog", { name: "选择成员" })).toBeTruthy();
  expect(onOpenChange).not.toHaveBeenCalled();
  await waitFor(() => expect(document.activeElement).toBe(trigger));
});

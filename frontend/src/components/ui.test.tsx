import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { Button, IconButton, Tooltip } from "./ui";

it("keeps icon actions named and non-submitting and prevents busy actions from executing", async () => {
  const submit = vi.fn(event => event.preventDefault()), execute = vi.fn(), user = userEvent.setup();
  render(<form onSubmit={submit}>
    <IconButton tooltip="执行动作" onClick={execute}>执行</IconButton>
    <IconButton tooltip="处理中的动作" busy onClick={execute}>处理中</IconButton>
  </form>);
  const button = screen.getByRole("button", { name: "执行动作" });
  await user.hover(button);
  expect(document.getElementById(button.getAttribute("aria-describedby")!)?.textContent).toBe("执行动作");
  await user.click(button);
  expect(execute).toHaveBeenCalledOnce();
  expect(submit).not.toHaveBeenCalled();
  const busy = screen.getByRole("button", { name: "处理中的动作" }) as HTMLButtonElement;
  expect(busy.disabled).toBe(true);
  expect(busy.getAttribute("aria-busy")).toBe("true");
  await user.click(busy);
  expect(execute).toHaveBeenCalledOnce();
  expect(submit).not.toHaveBeenCalled();
});

it("shares a keyboard-accessible tooltip without replacing the control's existing description",async()=>{
  const execute=vi.fn(),user=userEvent.setup();
  render(<div style={{ overflow: "hidden" }}><p id="upload-help">支持图片和文本</p><Tooltip text="可一次选择多个文件上传">
    <Button type="button" aria-describedby="upload-help" onClick={execute}>上传</Button>
  </Tooltip></div>);
  const button=screen.getByRole("button",{name:"上传"});
  await user.tab();
  const tooltip=screen.getByRole("tooltip");
  expect(button.getAttribute("aria-describedby")).toBe(`upload-help ${tooltip.id}`);
  expect(tooltip.textContent).toBe("可一次选择多个文件上传");
  expect(tooltip.parentElement).toBe(document.body);
  expect(button.hasAttribute("title")).toBe(false);
  expect(document.activeElement).toBe(button);
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("tooltip")).toBeNull();
  await user.unhover(button);
  await user.hover(button);
  expect(screen.getByRole("tooltip").textContent).toBe("可一次选择多个文件上传");
  await user.click(button);
  expect(execute).toHaveBeenCalledOnce();
});

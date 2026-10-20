import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { TeamSwitcher } from "./team-switcher";

const teams = [
  { id: "one", name: "本机开发组", description: "", version: 1, join_policy: "approval" as const },
  { id: "two", name: "另一翻译组", description: "", version: 1, join_policy: "approval" as const },
];

it("opens the team dialog with Enter and switches using normal Tab navigation", async () => {
  const change = vi.fn(), user = userEvent.setup();
  render(<TeamSwitcher current={teams[0]} teams={teams} onChange={change} />);
  const trigger = screen.getByRole("button", { name: "切换团队：本机开发组" });
  trigger.focus();
  await user.keyboard("{Enter}");
  const dialog = await screen.findByRole("dialog", { name: "切换团队" });
  const list = within(dialog).getByRole("list", { name: "选择团队" });
  const current = within(list).getByRole("button", { name: "本机开发组" }),
    other = within(list).getByRole("button", { name: "另一翻译组" });
  expect(within(list).getAllByRole("button")).toHaveLength(2);
  expect(current.getAttribute("aria-current")).toBe("true");
  expect(other.hasAttribute("aria-current")).toBe(false);
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(screen.queryByRole("option")).toBeNull();
  expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "关闭弹窗" }));
  await user.tab();
  expect(document.activeElement).toBe(current);
  await user.tab();
  expect(document.activeElement).toBe(other);
  await user.keyboard("{Enter}");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(change).toHaveBeenCalledExactlyOnceWith("two");
});

it("opens with Space and closes a current-team choice without changing teams", async () => {
  const change = vi.fn(), user = userEvent.setup();
  render(<TeamSwitcher current={teams[0]} teams={teams} onChange={change} />);
  const trigger = screen.getByRole("button", { name: "切换团队：本机开发组" });
  trigger.focus();
  await user.keyboard(" ");
  const dialog = await screen.findByRole("dialog", { name: "切换团队" });
  await user.click(within(dialog).getByRole("button", { name: "本机开发组" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(change).not.toHaveBeenCalled();
});

it.each(["Escape", "close button", "overlay"] as const)("dismisses through %s without switching and restores trigger focus", async method => {
  const change = vi.fn(), user = userEvent.setup();
  render(<TeamSwitcher current={teams[0]} teams={teams} onChange={change} />);
  const trigger = screen.getByRole("button", { name: "切换团队：本机开发组" });
  await user.click(trigger);
  const dialog = await screen.findByRole("dialog", { name: "切换团队" });
  if (method === "Escape") await user.keyboard("{Escape}");
  else if (method === "close button") await user.click(within(dialog).getByRole("button", { name: "关闭弹窗" }));
  else await user.click(document.querySelector<HTMLElement>(".dialog-overlay")!);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(change).not.toHaveBeenCalled();
});

it("keeps complete long names reachable on the trigger and every team button", async () => {
  const current = { ...teams[0], name: "来自远方的日语文学与漫画联合翻译团队" },
    other = { ...teams[1], name: "另一支专注欧美漫画与文学的联合翻译团队" }, user = userEvent.setup();
  render(<TeamSwitcher current={current} teams={[current, other]} onChange={() => {}} />);
  const trigger = screen.getByRole("button", { name: "切换团队：" + current.name });
  expect(within(trigger).getByText("当前团队")).toBeTruthy();
  expect(trigger.querySelector("strong")?.getAttribute("title")).toBe(current.name);
  await user.click(trigger);
  const dialog = await screen.findByRole("dialog", { name: "切换团队" });
  for (const team of [current, other]) {
    const choice = within(dialog).getByRole("button", { name: team.name });
    expect(choice.querySelector("[title]")?.getAttribute("title")).toBe(team.name);
  }
});

it("keeps a single-team entry disabled and quiet", async () => {
  const change = vi.fn(), user = userEvent.setup();
  render(<TeamSwitcher current={teams[0]} teams={[teams[0]]} onChange={change} />);
  const trigger = screen.getByRole("button", { name: "切换团队：本机开发组" }) as HTMLButtonElement;
  expect(trigger.disabled).toBe(true);
  await user.click(trigger);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(change).not.toHaveBeenCalled();
});

it("closes when the current team changes externally without issuing another switch", async () => {
  const change = vi.fn(), user = userEvent.setup();
  const view = render(<TeamSwitcher current={teams[0]} teams={teams} onChange={change} />);
  await user.click(screen.getByRole("button", { name: "切换团队：本机开发组" }));
  await screen.findByRole("dialog", { name: "切换团队" });
  view.rerender(<TeamSwitcher current={teams[1]} teams={teams} onChange={change} />);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  const trigger = screen.getByRole("button", { name: "切换团队：另一翻译组" });
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(trigger.querySelector("strong")?.getAttribute("title")).toBe("另一翻译组");
  expect(change).not.toHaveBeenCalled();
});

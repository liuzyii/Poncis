import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace } from "../lib/store";
import type { User } from "../lib/types";
import { SiteAdminPage } from "./site-admin";
import { SettingsPage } from "./settings";

vi.mock("@tanstack/react-router", () => ({ useNavigate: () => vi.fn(), useSearch: () => ({}) }));
const admin: User = { id: "1", name: "管理员", email: "admin@example.invalid", disabled: false, admin: true, is_placeholder: false };
const member: User = { ...admin, id: "2", name: "伙伴", email: "other@example.invalid", admin: false };
const stopped: User = { ...member, id: "3", name: "暂停伙伴", email: "paused@example.invalid", disabled: true };
const placeholder: User = { ...member, id: "4", name: "归档账号", email: "placeholder@example.invalid", is_placeholder: true };
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });

beforeEach(() => {
  sessionStorage.clear();useWorkspace.getState().reset();
  useWorkspace.getState().setUser(admin);useWorkspace.getState().setActiveTeam("301");
});
afterEach(() => vi.restoreAllMocks());
function mount(page: React.ReactNode = <SiteAdminPage />) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  return { ...render(<QueryClientProvider client={client}><NoticeProvider>{page}</NoticeProvider></QueryClientProvider>), client };
}
function accounts(patch?: (user: User) => Promise<Response>) {
  let users = [admin, member, stopped, placeholder];
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    const route = String(path);
    if (route.startsWith("/api/users?") && (!options?.method || options.method === "GET")) return json(users);
    if (route.startsWith("/api/users/") && options?.method === "PATCH") {
      const id = route.split("/").at(-1), body = JSON.parse(options.body as string), user = users.find(value => value.id === id)!;
      if (patch) return patch(user);
      const updated = { ...user, ...(body.disabled !== undefined ? { disabled: body.disabled } : {}), ...(body.admin !== undefined ? { admin: body.admin } : {}) };
      users = users.map(value => value.id === id ? updated : value);
      return json(updated);
    }
    if (route === "/api/users" && options?.method === "POST") {
      const body = JSON.parse(options.body as string), user = { ...member, id: "5", name: body.name, email: body.email };
      users.push(user);return json(user, 201);
    }
    throw new Error(`Unexpected request: ${route}`);
  });
}
function accountRow(name: string) {
  return screen.getByText(name, { selector: "strong" }).closest<HTMLElement>('[role="row"]')!;
}
function chooseAction(row: HTMLElement, name: string) {
  fireEvent.click(within(row).getByRole("button", { name: "管理" }));
  fireEvent.click(within(row).getByRole("menuitem", { name }));
}
function writes(fetch: ReturnType<typeof accounts>) {
  return fetch.mock.calls.filter(([, options]) => (options as RequestInit | undefined)?.method === "PATCH");
}

it("blocks a non-administrator's direct page without reading or showing site accounts", () => {
  useWorkspace.getState().setUser(member);
  const fetch = vi.spyOn(globalThis, "fetch");
  const { client } = mount();
  client.setQueryData(["users", member.id], [admin, stopped]);
  expect(screen.getByRole("alert").textContent).toBe("权限不足，仅站点管理员可访问。");
  expect(screen.queryByRole("table")).toBeNull();
  expect(screen.queryByRole("button", { name: "创建账号" })).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it("shows a searchable site-wide account list with self and placeholder actions protected", async () => {
  accounts();mount();
  await screen.findByText("4 个账号");
  expect(screen.getByRole("heading", { level: 1, name: "站点管理" })).toBeTruthy();
  const own = within(accountRow(admin.name)), archived = within(accountRow(placeholder.name));
  expect(own.getByRole("button", { name: "修改我的密码" })).toBeTruthy();
  expect(own.queryByRole("button", { name: "重置密码" })).toBeNull();
  expect(archived.getByText("不可登录")).toBeTruthy();
  expect(archived.queryAllByRole("button")).toHaveLength(0);
  fireEvent.change(screen.getByRole("searchbox", { name: "搜索账号" }), { target: { value: "OTHER@EXAMPLE" } });
  expect(screen.getByText("1 个账号")).toBeTruthy();
  expect(screen.getByRole("table", { name: "站点账号" })).toBeTruthy();
  expect(screen.queryByText(stopped.name, { selector: "strong" })).toBeNull();
  fireEvent.change(screen.getByRole("searchbox", { name: "搜索账号" }), { target: { value: "no-such-account" } });
  expect(screen.getByText("没有找到账号。")).toBeTruthy();
});

it("shows the account and impact in a cancellable confirmation before sending one disable PATCH", async () => {
  const fetch = accounts();mount();await screen.findByText("4 个账号");
  chooseAction(accountRow(member.name), "停用账号");
  let dialog = screen.getByRole("dialog", { name: "停用 伙伴" });
  expect(within(dialog).getByText(member.email)).toBeTruthy();
  expect(within(dialog).getByText(/原文、译文与修改记录会保留/)).toBeTruthy();
  expect(writes(fetch)).toHaveLength(0);
  fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
  expect(screen.queryByRole("dialog")).toBeNull();expect(writes(fetch)).toHaveLength(0);
  chooseAction(accountRow(member.name), "停用账号");
  dialog = screen.getByRole("dialog", { name: "停用 伙伴" });
  fireEvent.click(within(dialog).getByRole("button", { name: "确认停用" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes(fetch)).toHaveLength(1);
  expect(writes(fetch)[0][0]).toBe("/api/users/2");
  expect(JSON.parse((writes(fetch)[0][1] as RequestInit).body as string)).toEqual({ disabled: true });
  await waitFor(() => expect(within(accountRow(member.name)).getByText("已停用")).toBeTruthy());
});

it("keeps a failed disable confirmation open for retry with no local account-state change", async () => {
  accounts(() => Promise.resolve(json({ error: { message: "操作未完成" } }, 500)));mount();await screen.findByText("4 个账号");
  const row = accountRow(member.name);
  chooseAction(row, "停用账号");
  fireEvent.click(screen.getByRole("button", { name: "确认停用" }));
  const dialog = await screen.findByRole("dialog", { name: "停用 伙伴" });
  await within(dialog).findByRole("alert");
  expect(within(row).getByText("正常")).toBeTruthy();
  expect((within(dialog).getByRole("button", { name: "确认停用" }) as HTMLButtonElement).disabled).toBe(false);
});

it("restores a disabled account through the existing enable action", async () => {
  const fetch = accounts();mount();await screen.findByText("4 个账号");
  chooseAction(accountRow(stopped.name), "启用账号");
  await waitFor(() => expect(within(accountRow(stopped.name)).getByText("正常")).toBeTruthy());
  expect(writes(fetch)[0][0]).toBe("/api/users/3");
  expect(JSON.parse((writes(fetch)[0][1] as RequestInit).body as string)).toEqual({ disabled: false });
});

it("promotes an ordinary account after confirmation and shows its current site identity", async () => {
  const fetch = accounts();mount();await screen.findByText("4 个账号");
  const row = accountRow(member.name);
  expect(within(accountRow(admin.name)).queryByRole("button", { name: "管理" })).toBeNull();
  expect(within(accountRow(stopped.name)).getByRole("button", { name: "管理" })).toBeTruthy();
  chooseAction(row, "提拔为站点管理员");
  let dialog = screen.getByRole("dialog", { name: "提拔 伙伴" });
  expect(within(dialog).getByText(member.email)).toBeTruthy();
  expect(within(dialog).getByText(/调整团队管理员的角色/)).toBeTruthy();
  expect(writes(fetch)).toHaveLength(0);
  fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
  expect(screen.queryByRole("dialog")).toBeNull();expect(writes(fetch)).toHaveLength(0);
  chooseAction(row, "提拔为站点管理员");
  dialog = screen.getByRole("dialog", { name: "提拔 伙伴" });
  fireEvent.click(within(dialog).getByRole("button", { name: "确认提拔" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes(fetch)).toHaveLength(1);
  expect(writes(fetch)[0][0]).toBe("/api/users/2");
  expect(JSON.parse((writes(fetch)[0][1] as RequestInit).body as string)).toEqual({ admin: true });
  await waitFor(() => expect(within(accountRow(member.name)).getByText("站点管理员")).toBeTruthy());
  fireEvent.click(within(accountRow(member.name)).getByRole("button", { name: "管理" }));
  expect(within(accountRow(member.name)).queryByRole("menuitem", { name: "提拔为站点管理员" })).toBeNull();
});

it("keeps a failed promotion open and leaves the account ordinary", async () => {
  accounts(() => Promise.resolve(json({ error: { message: "操作未完成" } }, 500)));mount();await screen.findByText("4 个账号");
  const row = accountRow(member.name);
  chooseAction(row, "提拔为站点管理员");
  fireEvent.click(screen.getByRole("button", { name: "确认提拔" }));
  const dialog = await screen.findByRole("dialog", { name: "提拔 伙伴" });
  await within(dialog).findByRole("alert");
  expect(within(row).getByText("普通账号")).toBeTruthy();
  expect((within(dialog).getByRole("button", { name: "确认提拔" }) as HTMLButtonElement).disabled).toBe(false);
});

it("ignores a late promotion after the login identity changes", async () => {
  let finish!: (response: Response) => void;
  accounts(() => new Promise<Response>(resolve => { finish = resolve; }));mount();await screen.findByText("4 个账号");
  chooseAction(accountRow(member.name), "提拔为站点管理员");
  fireEvent.click(screen.getByRole("button", { name: "确认提拔" }));
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.setState(state => ({ identityVersion: state.identityVersion + 1 })));
  await act(async () => finish(json({ ...member, admin: true })));
  expect(screen.queryByText("已将 伙伴 设为站点管理员。")).toBeNull();
  expect(within(accountRow(member.name)).getByText("普通账号")).toBeTruthy();
});

it("reuses account creation on the separate page and sends only the existing create contract", async () => {
  const fetch = accounts();mount();await screen.findByText("4 个账号");
  fireEvent.click(screen.getByRole("button", { name: "创建账号" }));
  const dialog = screen.getByRole("dialog", { name: "为伙伴创建一个账号" });
  fireEvent.change(within(dialog).getByLabelText("显示名称"), { target: { value: "新伙伴" } });
  fireEvent.change(within(dialog).getByLabelText("登录邮箱"), { target: { value: "new@example.invalid" } });
  fireEvent.change(within(dialog).getByLabelText("初始密码"), { target: { value: "valid-password" } });
  expect(fetch.mock.calls.some(([, options]) => options?.method === "POST")).toBe(false);
  fireEvent.click(within(dialog).getByRole("button", { name: "创建账号" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  const request = fetch.mock.calls.find(([, options]) => options?.method === "POST")!;
  expect(request[0]).toBe("/api/users");
  expect(JSON.parse(request[1]!.body as string)).toEqual({ name: "新伙伴", email: "new@example.invalid", password: "valid-password", admin: false });
});

it("retains the existing password reset flow and only submits the target's password", async () => {
  const fetch = accounts();mount();await screen.findByText("4 个账号");
  fireEvent.click(within(accountRow(member.name)).getByRole("button", { name: "重置密码" }));
  const dialog = screen.getByRole("dialog", { name: "重置 伙伴 的密码" });
  fireEvent.change(within(dialog).getByLabelText(/^新密码/), { target: { value: "replacement-pass" } });
  expect(writes(fetch)).toHaveLength(0);
  fireEvent.click(within(dialog).getByRole("button", { name: "确认重置" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes(fetch)[0][0]).toBe("/api/users/2");
  expect(JSON.parse((writes(fetch)[0][1] as RequestInit).body as string)).toEqual({ password: "replacement-pass" });
});

it.each([
  { password: "", error: "请输入密码。" },
  { password: "short", error: "密码长度应为 6 到 16 个字符。" },
  { password: "a".repeat(17), error: "密码长度应为 6 到 16 个字符。" },
  { password: "译".repeat(16), error: "密码只允许英文字母、数字和常见半角符号，不含空格。" },
  { password: "🙂".repeat(6), error: "密码只允许英文字母、数字和常见半角符号，不含空格。" },
  { password: "  password12  ", error: "密码只允许英文字母、数字和常见半角符号，不含空格。" },
  { password: "pass word12", error: "密码只允许英文字母、数字和常见半角符号，不含空格。" },
])("blocks an invalid administrator reset password before PATCH", async ({ password, error }) => {
  const fetch = accounts();mount();await screen.findByText("4 个账号");
  fireEvent.click(within(accountRow(member.name)).getByRole("button", { name: "重置密码" }));
  const dialog = within(screen.getByRole("dialog", { name: "重置 伙伴 的密码" }));
  fireEvent.change(dialog.getByLabelText("新密码"), { target: { value: password } });
  fireEvent.submit(dialog.getByRole("button", { name: "确认重置" }).closest("form")!);
  expect(dialog.getByLabelText("新密码").getAttribute("aria-invalid")).toBe("true");
  expect(writes(fetch)).toHaveLength(0);
  expect(dialog.getByText(error)).toBeTruthy();
});

it("accepts and preserves a 16-character administrator reset password with ampersands", async () => {
  const fetch = accounts();mount();await screen.findByText("4 个账号");
  fireEvent.click(within(accountRow(member.name)).getByRole("button", { name: "重置密码" }));
  const dialog = within(screen.getByRole("dialog", { name: "重置 伙伴 的密码" })), password = "Pass&word1234567";
  fireEvent.change(dialog.getByLabelText("新密码"), { target: { value: password } });
  fireEvent.submit(dialog.getByRole("button", { name: "确认重置" }).closest("form")!);
  await waitFor(() => expect(writes(fetch)).toHaveLength(1));
  expect(JSON.parse((writes(fetch)[0][1] as RequestInit).body as string)).toEqual({ password });
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

it("blocks a late account list after switching to a non-administrator", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  mount();await waitFor(() => expect(finish).toBeDefined());
  await act(async () => useWorkspace.getState().setUser(member));
  expect(screen.getByRole("alert")).toBeTruthy();
  await act(async () => finish(json([admin, stopped])));
  expect(screen.queryByRole("table")).toBeNull();
  expect(fetch.mock.calls.some(([, options]) => options?.method === "PATCH")).toBe(false);
});

it("keeps account/team/requests settings while removing the old site-account tab for administrators", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/me") return json(admin);
    if (String(path).startsWith("/api/me/team")) return json(null);
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  mount(<SettingsPage />);
  const menu = await screen.findByRole("navigation", { name: "设置分类" });
  expect(within(menu).getAllByRole("button").map(button => button.textContent)).toEqual(["账号", "当前团队", "加入与邀请"]);
  expect(screen.queryByText("管理员账号")).toBeNull();
  expect(within(menu).getByRole("button", { name: "账号" }).getAttribute("aria-current")).toBe("true");
  expect(fetch.mock.calls.some(([path]) => String(path).startsWith("/api/users"))).toBe(false);
});

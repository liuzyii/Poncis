import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, afterEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace } from "../lib/store";
import type { ScopeAccess, Team } from "../lib/types";
import { AccountSettings, TeamSettings, LeaveGroupDialog, DeleteRoleDialog } from "./settings";
import { AdminAccounts } from "./site-admin";

const mocks = vi.hoisted(() => ({ navigate: vi.fn() }));
vi.mock("@tanstack/react-router", () => ({ useNavigate: () => mocks.navigate }));
const team: Team = { id: "team", name: "测试团队", description: "团队说明", version: 7 };
const access: ScopeAccess = { permissions: ["project.read", "project.manage"], management_level: 400, membership: null };
beforeEach(() => {
  mocks.navigate.mockReset();
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({ id: "", team_id: "team", policy: "closed", version: 0 })));
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "member", name: "成员", email: "member@example.test", disabled: false, admin: false, is_placeholder: false });
});
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });
function setup(children: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(children, { wrapper: ({ children }) => <QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider> });
}
it("blocks a programmatic team metadata write for a reader or a stale version",()=>{
 const fetch=vi.spyOn(globalThis,"fetch"),view=setup(<TeamSettings team={team} access={{...access,permissions:["project.read"]}}/>);
 fireEvent.submit(screen.getByLabelText("团队名称").closest("form")!);
 view.rerender(<TeamSettings team={{...team,version:8}} access={access}/>);
 fireEvent.submit(screen.getByLabelText("团队名称").closest("form")!);
 expect(fetch.mock.calls.some(([,options])=>options?.method==="PATCH")).toBe(false);
});
it.each(["leave","role"] as const)("ignores a late %s destructive-action receipt after switching accounts",async kind=>{
 let finish!:(response:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;})),complete=vi.fn(),close=vi.fn();
 setup(kind==="leave"?<LeaveGroupDialog kind="teams" id="team" membershipVersion={3} onClose={close} onLeft={complete}/>:<DeleteRoleDialog roleId="role" name="角色" version={4} onClose={close} onDeleted={complete}/>);
 fireEvent.click(screen.getByRole("button",{name:kind==="leave"?"确认退出":"确认删除"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 fireEvent.click(screen.getByRole("button",{name:"关闭弹窗"}));expect(close).not.toHaveBeenCalled();
 act(()=>useWorkspace.getState().setUser({...useWorkspace.getState().user!,id:"next"}));
 await act(async()=>finish(new Response(null,{status:204})));
 expect(complete).not.toHaveBeenCalled();
 expect(screen.queryByText(/已退出该团队|角色「角色」已删除/)).toBeNull();
});
it("does not restore an old account when its profile save finishes after an identity change",async()=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 setup(<AccountSettings/>);
 fireEvent.change(screen.getByLabelText("显示名称"),{target:{value:"旧账号的新名字"}});
 fireEvent.click(screen.getByRole("button",{name:"保存资料"}));
 await waitFor(()=>expect(finish).toBeDefined());
 act(()=>useWorkspace.getState().setUser({id:"other",name:"新账号",email:"new@example.test",admin:false,disabled:false,is_placeholder:false}));
 await act(async()=>finish(new Response(JSON.stringify({id:"member",name:"旧账号的新名字",email:"member@example.test",admin:false}))));
 expect(useWorkspace.getState().user?.id).toBe("other");
 expect(screen.getByDisplayValue("新账号")).toBeTruthy();
 expect(screen.queryByText("账号资料已更新。")).toBeNull();
});
it("clears password inputs on an identity change and ignores the old password-change receipt",async()=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 setup(<AccountSettings/>);
 fireEvent.change(screen.getByLabelText("当前密码"),{target:{value:"old-password"}});
 fireEvent.change(screen.getByLabelText(/^新密码/),{target:{value:"new-pass-long"}});
 fireEvent.change(screen.getByLabelText("再输入一次"),{target:{value:"new-pass-long"}});
 fireEvent.click(screen.getByRole("button",{name:"显示新密码"}));
 expect((screen.getByLabelText(/^新密码/) as HTMLInputElement).type).toBe("text");
 fireEvent.click(screen.getByRole("button",{name:"修改密码并重新登录"}));
 await waitFor(()=>expect(finish).toBeDefined());
 act(()=>useWorkspace.getState().setUser({id:"other",name:"新账号",email:"new@example.test",admin:false,disabled:false,is_placeholder:false}));
 expect((screen.getByLabelText("当前密码") as HTMLInputElement).value).toBe("");
 expect((screen.getByLabelText(/^新密码/) as HTMLInputElement).value).toBe("");
 expect((screen.getByLabelText(/^新密码/) as HTMLInputElement).type).toBe("password");
 await act(async()=>finish(new Response(null,{status:204})));
 expect(useWorkspace.getState().user?.id).toBe("other");
 expect(mocks.navigate).not.toHaveBeenCalled();
});
it("rejects an invalid login address before saving profile data",()=>{
 const fetch=vi.spyOn(globalThis,"fetch");
 setup(<AccountSettings/>);
 const email=screen.getByLabelText("登录邮箱");
 fireEvent.change(email,{target:{value:"not-an-email"}});
 const form=email.closest("form")!;
 fireEvent.change(within(form).getByLabelText("当前密码"),{target:{value:"x"}});
 fireEvent.submit(form);
 expect(fetch).not.toHaveBeenCalled();
 expect(within(form).getByText("请输入有效的邮箱地址。")).toBeTruthy();
 expect(email.getAttribute("aria-invalid")).toBe("true");
});
it.each([" ","名".repeat(101),"🙂".repeat(101)])("rejects a blank or oversized display name even with programmatic submission: %s",(value)=>{
 const fetch=vi.spyOn(globalThis,"fetch");
 setup(<AccountSettings/>);
 const name=screen.getByLabelText("显示名称");
 fireEvent.change(name,{target:{value}});
 fireEvent.submit(name.closest("form")!);
 expect(fetch).not.toHaveBeenCalled();
 expect(name.getAttribute("aria-invalid")).toBe("true");
});
it.each(["short","x".repeat(17)])("rejects a new password outside the character bounds: %s",(value)=>{
 const fetch=vi.spyOn(globalThis,"fetch");
 setup(<AccountSettings/>);
 fireEvent.change(screen.getByLabelText("当前密码"),{target:{value:"x"}});
 fireEvent.change(screen.getByLabelText(/^新密码/),{target:{value}});
 fireEvent.change(screen.getByLabelText("再输入一次"),{target:{value}});
 fireEvent.submit(screen.getByLabelText(/^新密码/).closest("form")!);
 expect(fetch).not.toHaveBeenCalled();
 expect(screen.getByText("密码长度应为 6 到 16 个字符。")).toBeTruthy();
});
it("explains a confirmation mismatch and does not submit a password change",()=>{
 const fetch=vi.spyOn(globalThis,"fetch");
 setup(<AccountSettings/>);
 fireEvent.change(screen.getByLabelText("当前密码"),{target:{value:"x"}});
 fireEvent.change(screen.getByLabelText(/^新密码/),{target:{value:"new-pass-long"}});
 fireEvent.change(screen.getByLabelText("再输入一次"),{target:{value:"different-password"}});
 fireEvent.click(screen.getByRole("button",{name:"修改密码并重新登录"}));
 expect(fetch).not.toHaveBeenCalled();
 expect(screen.getByText("两次输入的新密码不一致。")).toBeTruthy();
});
it("accepts a short existing password and preserves spaces when changing it",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(null,{status:204}));
 setup(<AccountSettings/>);
 fireEvent.change(screen.getByLabelText("当前密码"),{target:{value:" x "}});
 fireEvent.change(screen.getByLabelText(/^新密码/),{target:{value:"new-pass-long"}});
 fireEvent.change(screen.getByLabelText("再输入一次"),{target:{value:"new-pass-long"}});
 fireEvent.click(screen.getByRole("button",{name:"修改密码并重新登录"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({current_password:" x ",password:"new-pass-long"});
 await waitFor(()=>expect(mocks.navigate).toHaveBeenCalledWith({to:"/login",replace:true}));
});
it("keeps email confirmation and password-change credentials independent",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(async(_path,options)=>{
   const body=JSON.parse(options!.body as string);
   return new Response(JSON.stringify({...useWorkspace.getState().user!,name:body.name,email:body.email}));
 });
 setup(<AccountSettings/>);
 const passwordForm=screen.getByLabelText(/^新密码/).closest("form")!;
 fireEvent.change(within(passwordForm).getByLabelText("当前密码"),{target:{value:"for-password-change"}});
 const email=screen.getByLabelText("登录邮箱");
 fireEvent.change(email,{target:{value:"changed@example.test"}});
 const profileForm=email.closest("form")!;
 const confirmation=within(profileForm).getByLabelText("当前密码") as HTMLInputElement;
 expect(confirmation.value).toBe("");
 fireEvent.submit(profileForm);
 expect(fetch).not.toHaveBeenCalled();
 fireEvent.change(confirmation,{target:{value:" email-password "}});
 fireEvent.click(within(profileForm).getByRole("button",{name:"保存资料"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({name:"成员",email:"changed@example.test",current_password:" email-password "});
 await screen.findByText("账号资料已更新。");
 expect((within(passwordForm).getByLabelText("当前密码") as HTMLInputElement).value).toBe("for-password-change");
});
it.each(["123456","1234567890123456","Abc&12"])("accepts a new password at the length boundaries or with an ampersand: %s",async(value)=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(null,{status:204}));
 setup(<AccountSettings/>);
 fireEvent.change(screen.getByLabelText("当前密码"),{target:{value:"current"}});
 for(const label of [/^新密码/,"再输入一次"])fireEvent.change(screen.getByLabelText(label),{target:{value}});
 const submit=screen.getByRole("button",{name:"修改密码并重新登录"}) as HTMLButtonElement;
 expect(submit.disabled).toBe(false);
 expect((screen.getByLabelText(/^新密码/) as HTMLInputElement).minLength).toBe(-1);
 expect((screen.getByLabelText(/^新密码/) as HTMLInputElement).maxLength).toBe(-1);
 fireEvent.click(submit);
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect(JSON.parse(fetch.mock.calls[0][1]!.body as string).password).toBe(value);
});
it.each(["春夏秋冬风雨","🌸".repeat(6),"🌸".repeat(16)," pass1","pass1 ","pa ss1"])("rejects non-ASCII characters and spaces in a new password without issuing an API request: %s",(value)=>{
 const fetch=vi.spyOn(globalThis,"fetch");
 setup(<AccountSettings/>);
 fireEvent.change(screen.getByLabelText("当前密码"),{target:{value:" x "}});
 fireEvent.change(screen.getByLabelText(/^新密码/),{target:{value}});
 fireEvent.change(screen.getByLabelText("再输入一次"),{target:{value}});
 fireEvent.submit(screen.getByLabelText(/^新密码/).closest("form")!);
 expect(fetch).not.toHaveBeenCalled();
 expect(screen.getByLabelText(/^新密码/).getAttribute("aria-invalid")).toBe("true");
 expect(screen.getByText("密码只允许英文字母、数字和常见半角符号，不含空格。")).toBeTruthy();
});
it("rejects an oversized current password before a programmatic password-change submission",()=>{
 const fetch=vi.spyOn(globalThis,"fetch");
 setup(<AccountSettings/>);
 fireEvent.change(screen.getByLabelText("当前密码"),{target:{value:"字".repeat(342)}});
 fireEvent.change(screen.getByLabelText(/^新密码/),{target:{value:"new-pass-long"}});
 fireEvent.change(screen.getByLabelText("再输入一次"),{target:{value:"new-pass-long"}});
 fireEvent.submit(screen.getByLabelText(/^新密码/).closest("form")!);
 expect(fetch).not.toHaveBeenCalled();
 expect(screen.getByText("密码过长，请检查输入。")).toBeTruthy();
});
it("explains only granted capabilities without internal codes or management numbers", () => {
  setup(<TeamSettings team={team} access={access}/>);
  const summary=within(screen.getByRole("region",{name:"我的权限"}));
  expect(summary.getByText("查看项目")).toBeTruthy();
  expect(summary.getByText("管理团队与项目")).toBeTruthy();
  expect(summary.queryByText("新建项目")).toBeNull();
  expect(summary.queryByText(/project\.|400|管理等级|有效权限/)).toBeNull();
});
it("groups the standard team permissions into reading, editing and management", () => {
  setup(<TeamSettings team={team} access={{ ...access, permissions: ["project.read", "file.read", "source.edit", "translation.edit", "translation.select", "project.manage", "members.manage"] }} />);
  const summary = within(screen.getByRole("region", { name: "我的权限" }));
  for (const label of ["查看", "编辑", "管理", "查看原稿", "编辑原文", "编辑译文", "校对译文", "管理团队与项目", "成员与角色"]) expect(summary.getByText(label)).toBeTruthy();
  expect(summary.queryByText("查看团队文件")).toBeNull();
  expect(summary.queryByText("管理各话")).toBeNull();
});
it("shows a clear empty permission state",()=>{
  setup(<TeamSettings team={team} access={{...access,permissions:[]}}/>);
  expect(within(screen.getByRole("region",{name:"我的权限"})).getByText("暂无团队权限")).toBeTruthy();
});
it("allows an authorized team metadata change with the displayed version and scope", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (options?.method === "PATCH") return new Response(JSON.stringify({ ...team, name: "新的团队名", version: 8 }));
    return new Response(JSON.stringify(String(path).includes("access") ? access : team));
  });
  setup(<TeamSettings team={team} access={access} />);
  fireEvent.change(screen.getByDisplayValue("测试团队"), { target: { value: "新的团队名" } });
  fireEvent.click(screen.getByRole("button", { name: /保存/ }));
  await waitFor(() => expect(fetch.mock.calls.some(([, options]) => options?.method === "PATCH")).toBe(true));
  const [path, options] = fetch.mock.calls.find(([, options]) => options?.method === "PATCH")!;
  expect(path).toBe("/api/teams/team");
  expect(JSON.parse(options!.body as string)).toMatchObject({ name: "新的团队名", expected_version: 7 });
});
it("shows team metadata without a write action for a read-only member", () => {
  setup(<TeamSettings team={team} access={{ ...access, permissions: ["project.read"], management_level: 100 }} />);
  const input = screen.getByDisplayValue("测试团队") as HTMLInputElement;
  expect(input.disabled || input.readOnly).toBe(true);
  const button = screen.queryByRole("button", { name: /保存/ }) as HTMLButtonElement | null;
  expect(button === null || button.disabled).toBe(true);
});
it("does not query global accounts for an ordinary user", async () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  setup(<AdminAccounts />);
  await waitFor(() => expect(screen.queryByRole("button", { name: /重置密码/ })).toBeNull());
  expect(fetch.mock.calls.some(([path]) => String(path).startsWith("/api/users"))).toBe(false);
});
it("requires confirmation before leaving and sends only one's own membership version", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(null, { status: 204 }));
  const onLeft = vi.fn();
  setup(<LeaveGroupDialog kind="teams" id="team" membershipVersion={3} onClose={vi.fn()} onLeft={onLeft} />);
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: /确认退出/ }));
  await waitFor(() => expect(onLeft).toHaveBeenCalledOnce());
  expect(fetch.mock.calls[0][0]).toBe("/api/teams/team/leave");
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ expected_version: 3 });
});
it("requires confirmation before deleting a role with the displayed version", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(null, { status: 204 }));
  const onDeleted = vi.fn();
  setup(<DeleteRoleDialog roleId="role" name="自定义角色" version={4} onClose={vi.fn()} onDeleted={onDeleted} />);
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: /确认删除/ }));
  await waitFor(() => expect(onDeleted).toHaveBeenCalledOnce());
  expect(fetch.mock.calls[0][0]).toBe("/api/roles/role");
  expect(fetch.mock.calls[0][1]?.method).toBe("DELETE");
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ expected_version: 4 });
});
it("keeps a team draft when a newer server version arrives and requires explicit reload", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...team, version: 9 })));
  const view = setup(<TeamSettings team={team} access={access} />);
  fireEvent.change(screen.getByDisplayValue(team.name), { target: { value: "尚未保存的名称" } });
  view.rerender(<TeamSettings team={{ ...team, name: "远端最新名称", version: 8 }} access={access} />);
  expect(screen.getByDisplayValue("尚未保存的名称")).toBeTruthy();
  expect((screen.getByRole("button", { name: /^保存/ }) as HTMLButtonElement).disabled).toBe(true);
  expect(fetch.mock.calls.some(([, options]) => options?.method === "PATCH")).toBe(false);
  fireEvent.click(screen.getByRole("button", { name: /载入最新设置/ }));
  fireEvent.change(screen.getByDisplayValue("远端最新名称"), { target: { value: "核对后的名称" } });
  fireEvent.click(screen.getByRole("button", { name: /^保存/ }));
  await waitFor(() => expect(fetch.mock.calls.some(([, options]) => options?.method === "PATCH")).toBe(true));
  const [, options] = fetch.mock.calls.find(([, options]) => options?.method === "PATCH")!;
  expect(JSON.parse(options!.body as string)).toMatchObject({ expected_version: 8, name: "核对后的名称" });
});
it("shows one's account ID exactly for invitations without an account lookup", () => {
  const user = { ...useWorkspace.getState().user!, id: "1234567890123456789" };
  useWorkspace.getState().setUser(user);
  setup(<AccountSettings />);
  const identity = within(screen.getByRole("region", { name: "账号 ID" }));
  expect(identity.getByText(user.id).tagName).toBe("CODE");
  expect(identity.getByRole("button", { name: "复制 ID" })).toBeTruthy();
  expect(vi.mocked(fetch)).not.toHaveBeenCalled();
});

it("copies the current account ID and confirms success without writing account data", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  setup(<AccountSettings />);
  fireEvent.click(screen.getByRole("button", { name: "复制 ID" }));
  await screen.findByText("账号 ID 已复制。");
  expect(writeText).toHaveBeenCalledExactlyOnceWith("member");
  expect(vi.mocked(fetch)).not.toHaveBeenCalled();
});

it("keeps the ID selectable and explains how to copy it when the clipboard is unavailable", async () => {
  const writeText = vi.fn().mockRejectedValue(new Error("Clipboard unavailable"));
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  setup(<AccountSettings />);
  fireEvent.click(screen.getByRole("button", { name: "复制 ID" }));
  await screen.findByText("复制失败，请手动选择账号 ID。");
  expect(screen.queryByText("账号 ID 已复制。")).toBeNull();
  expect(vi.mocked(fetch)).not.toHaveBeenCalled();
});

it("shows and copies only the active account ID after an account switch", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  setup(<AccountSettings />);
  act(() => useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, id: "987654321012345678", name: "另一账号", email: "second@example.test" }));
  const identity = within(screen.getByRole("region", { name: "账号 ID" }));
  expect(identity.queryByText("member")).toBeNull();
  expect(identity.getByText("987654321012345678")).toBeTruthy();
  fireEvent.click(identity.getByRole("button", { name: "复制 ID" }));
  await screen.findByText("账号 ID 已复制。");
  expect(writeText).toHaveBeenCalledExactlyOnceWith("987654321012345678");
});

it("does not report an earlier account's clipboard result after switching accounts", async () => {
  let complete!: () => void;
  const writeText = vi.fn(() => new Promise<void>(resolve => { complete = resolve; }));
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  setup(<AccountSettings />);
  fireEvent.click(screen.getByRole("button", { name: "复制 ID" }));
  act(() => useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, id: "other" }));
  await act(async () => { complete(); });
  expect(screen.queryByText("账号 ID 已复制。")).toBeNull();
  expect(within(screen.getByRole("region", { name: "账号 ID" })).getByText("other")).toBeTruthy();
});

it("keeps newer account input while an earlier profile save is acknowledged", async () => {
  let finish!: (response: Response) => void;
  vi.mocked(fetch).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  setup(<AccountSettings />);
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "第一次提交" } });
  fireEvent.click(screen.getByRole("button", { name: "保存资料" }));
  await waitFor(() => expect(finish).toBeDefined());
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "请求期间的新输入" } });
  await act(async () => finish(new Response(JSON.stringify({ ...useWorkspace.getState().user!, name: "第一次提交" }))));
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("请求期间的新输入");
  expect(useWorkspace.getState().user?.name).toBe("第一次提交");
  await waitFor(()=>expect((screen.getByRole("button", { name: "保存资料" }) as HTMLButtonElement).disabled).toBe(false));
});

it("retains a return to the previous account name while its submitted change is pending",async()=>{
  let finish!:(response:Response)=>void;
  vi.mocked(fetch).mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
  setup(<AccountSettings/>);
  fireEvent.change(screen.getByLabelText("显示名称"),{target:{value:"已经提交的新名称"}});
  fireEvent.click(screen.getByRole("button",{name:"保存资料"}));
  await waitFor(()=>expect(finish).toBeDefined());
  fireEvent.change(screen.getByLabelText("显示名称"),{target:{value:"成员"}});
  await act(async()=>finish(new Response(JSON.stringify({...useWorkspace.getState().user!,name:"已经提交的新名称"}))));
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("成员");
  expect(useWorkspace.getState().user?.name).toBe("已经提交的新名称");
  await waitFor(()=>expect((screen.getByRole("button",{name:"保存资料"}) as HTMLButtonElement).disabled).toBe(false));
});

it("acknowledges a submitted team after switching teams without consuming the other team draft",async()=>{
  let finish!:(response:Response)=>void;
  vi.mocked(fetch).mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
  act(()=>useWorkspace.getState().setActiveTeam(team.id));
  const view=setup(<TeamSettings team={team} access={access}/>);
  fireEvent.change(screen.getByLabelText("团队名称"),{target:{value:"原团队已提交"}});
  fireEvent.click(screen.getByRole("button",{name:"保存团队资料"}));
  await waitFor(()=>expect(finish).toBeDefined());
  act(()=>useWorkspace.getState().setActiveTeam("other-team"));
  view.rerender(<TeamSettings team={{...team,id:"other-team",name:"另一个团队"}} access={access}/>);
  fireEvent.change(screen.getByLabelText("团队名称"),{target:{value:"新团队待保存"}});
  await act(async()=>finish(new Response(JSON.stringify({...team,name:"原团队已提交",version:8}))));
  expect((screen.getByLabelText("团队名称") as HTMLInputElement).value).toBe("新团队待保存");
  act(()=>useWorkspace.getState().setActiveTeam(team.id));
  view.rerender(<TeamSettings team={{...team,name:"原团队已提交",version:8}} access={access}/>);
  expect((screen.getByLabelText("团队名称") as HTMLInputElement).value).toBe("原团队已提交");
  expect((screen.getByRole("button",{name:"保存团队资料"}) as HTMLButtonElement).disabled).toBe(true);
});

it("adopts background account updates while clean and retains edited fields while dirty", () => {
  setup(<AccountSettings />);
  act(() => useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, name: "后台名称" }));
  expect(screen.getByDisplayValue("后台名称")).toBeTruthy();
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "待保存的名称" } });
  act(() => useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, name: "再次更新" }));
  expect(screen.getByDisplayValue("待保存的名称")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "撤销修改" }));
  expect(screen.getByDisplayValue("再次更新")).toBeTruthy();
});

it("restores safe account text after leaving while password input remains transient", () => {
  const first = setup(<AccountSettings />);
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "可恢复的草稿" } });
  fireEvent.change(screen.getByLabelText("当前密码"), { target: { value: "password-only-in-memory" } });
  first.unmount();
  setup(<AccountSettings />);
  expect(screen.getByDisplayValue("可恢复的草稿")).toBeTruthy();
  expect((screen.getByLabelText("当前密码") as HTMLInputElement).value).toBe("");
});

it("adopts a newer team snapshot automatically when no local edits exist", () => {
  const view = setup(<TeamSettings team={team} access={access} />);
  view.rerender(<TeamSettings team={{ ...team, name: "最新团队", version: 8 }} access={access} />);
  expect(screen.getByDisplayValue("最新团队")).toBeTruthy();
  expect(screen.queryByText("团队资料已被其他人修改")).toBeNull();
  expect((screen.getByRole("button", { name: "保存团队资料" }) as HTMLButtonElement).disabled).toBe(true);
});

it("acknowledges a submitted account draft after leaving without closing or notifying the new form",async()=>{
  let finish!:(response:Response)=>void;
  vi.mocked(fetch).mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
  const first=setup(<AccountSettings/>);
  fireEvent.change(screen.getByLabelText("显示名称"),{target:{value:"离页前已提交"}});
  fireEvent.click(screen.getByRole("button",{name:"保存资料"}));
  await waitFor(()=>expect(finish).toBeDefined());
  first.unmount();
  setup(<AccountSettings/>);
  expect(screen.getByDisplayValue("离页前已提交")).toBeTruthy();
  await act(async()=>finish(new Response(JSON.stringify({...useWorkspace.getState().user!,name:"离页前已提交"}))));
  await waitFor(()=>expect((screen.getByRole("button",{name:"保存资料"}) as HTMLButtonElement).disabled).toBe(true));
  expect(screen.getByDisplayValue("离页前已提交")).toBeTruthy();
  expect(screen.queryByText("账号资料已更新。")).toBeNull();
});

it("acknowledges an account profile after switching teams because the profile is shared",async()=>{
  let finish!:(response:Response)=>void;
  vi.mocked(fetch).mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
  setup(<AccountSettings/>);
  fireEvent.change(screen.getByLabelText("显示名称"),{target:{value:"账号新名称"}});
  fireEvent.click(screen.getByRole("button",{name:"保存资料"}));
  await waitFor(()=>expect(finish).toBeDefined());
  act(()=>useWorkspace.getState().setActiveTeam("another-team"));
  await act(async()=>finish(new Response(JSON.stringify({...useWorkspace.getState().user!,name:"账号新名称"}))));
  expect(useWorkspace.getState().user?.name).toBe("账号新名称");
  await waitFor(()=>expect((screen.getByRole("button",{name:"保存资料"}) as HTMLButtonElement).disabled).toBe(true));
});

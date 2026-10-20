import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { CreateTeamDialog } from "./create-team";
import { CreateAccount } from "./create-account";
import { NoticeProvider } from "./ui";
import { useWorkspace } from "../lib/store";

beforeEach(()=>{
 useWorkspace.getState().reset();
 useWorkspace.getState().setUser({id:"admin",name:"管理员",email:"admin@example.test",admin:true,disabled:false,is_placeholder:false});
});
afterEach(()=>vi.restoreAllMocks());
it.each(["","   "])("blocks an empty team name through programmatic submission: %s",name=>{
 const fetch=vi.spyOn(globalThis,"fetch"),client=new QueryClient();
 render(<QueryClientProvider client={client}><NoticeProvider><CreateTeamDialog open onOpenChange={vi.fn()}/></NoticeProvider></QueryClientProvider>);
 const input=screen.getByLabelText("团队名称");fireEvent.change(input,{target:{value:name}});fireEvent.submit(input.closest("form")!);
 expect(fetch).not.toHaveBeenCalled();
});
it("keeps team creation inputs and dialog close actions disabled until the result arrives",async()=>{
 let finish!:(value:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;})),client=new QueryClient(),close=vi.fn();
 render(<QueryClientProvider client={client}><NoticeProvider><CreateTeamDialog open onOpenChange={close}/></NoticeProvider></QueryClientProvider>);
 fireEvent.change(screen.getByLabelText("团队名称"),{target:{value:"新团队"}});fireEvent.click(screen.getByRole("button",{name:"新建团队"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect((screen.getByLabelText("团队名称") as HTMLInputElement).disabled).toBe(true);
 expect((screen.getByLabelText("团队说明（选填）") as HTMLTextAreaElement).disabled).toBe(true);
 fireEvent.click(screen.getByRole("button",{name:"取消"}));fireEvent.click(screen.getByRole("button",{name:"关闭弹窗"}));
 expect(close).not.toHaveBeenCalled();
 await act(async()=>finish(new Response(JSON.stringify({id:"created",name:"新团队"}))));
 expect(close).toHaveBeenCalledWith(false);
});
it.each(["team","account"] as const)("ignores a late %s creation receipt after changing accounts",async kind=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 const onOpenChange=vi.fn(),client=new QueryClient({defaultOptions:{mutations:{retry:false}}});
 render(<QueryClientProvider client={client}><NoticeProvider>{kind==="team"
  ?<CreateTeamDialog open onOpenChange={onOpenChange}/>:<CreateAccount open onOpenChange={onOpenChange}/>}</NoticeProvider></QueryClientProvider>);
 const dialog=within(screen.getByRole("dialog"));
 if(kind==="team")fireEvent.change(dialog.getByLabelText("团队名称"),{target:{value:"新团队"}});
 else {
  fireEvent.change(dialog.getByLabelText("显示名称"),{target:{value:"新成员"}});
  fireEvent.change(dialog.getByLabelText("登录邮箱"),{target:{value:"new@example.test"}});
  fireEvent.change(dialog.getByLabelText("初始密码"),{target:{value:"valid-password"}});
 }
 fireEvent.submit(dialog.getByRole("button",{name:kind==="team"?"新建团队":"创建账号"}).closest("form")!);
 await waitFor(()=>expect(finish).toBeDefined());
 act(()=>{
  useWorkspace.getState().setUser({id:"other",name:"另一个管理员",email:"other@example.test",admin:true,disabled:false,is_placeholder:false});
  useWorkspace.getState().setActiveTeam("other-team");
 });
 await act(async()=>finish(new Response(JSON.stringify({id:"created",name:"已创建"}))));
 expect(useWorkspace.getState().user?.id).toBe("other");
 expect(useWorkspace.getState().activeTeamId).toBe("other-team");
 expect(onOpenChange).not.toHaveBeenCalled();
 expect(screen.queryByText(/已建立|账号已创建/)).toBeNull();
 if(kind==="account")expect((dialog.getByLabelText("初始密码") as HTMLInputElement).value).toBe("");
});

it.each(["team","account"] as const)("ignores a late %s creation receipt after the login identity changes",async kind=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 const onOpenChange=vi.fn(),client=new QueryClient({defaultOptions:{mutations:{retry:false}}});
 render(<QueryClientProvider client={client}><NoticeProvider>{kind==="team"
  ?<CreateTeamDialog open onOpenChange={onOpenChange}/>:<CreateAccount open onOpenChange={onOpenChange}/>}</NoticeProvider></QueryClientProvider>);
 const dialog=within(screen.getByRole("dialog"));
 useWorkspace.getState().setActiveTeam("existing-team");
 if(kind==="team")fireEvent.change(dialog.getByLabelText("团队名称"),{target:{value:"新团队"}});
 else {
  fireEvent.change(dialog.getByLabelText("显示名称"),{target:{value:"新成员"}});
  fireEvent.change(dialog.getByLabelText("登录邮箱"),{target:{value:"new@example.test"}});
  fireEvent.change(dialog.getByLabelText("初始密码"),{target:{value:"valid-password"}});
 }
 fireEvent.submit(dialog.getByRole("button",{name:kind==="team"?"新建团队":"创建账号"}).closest("form")!);
 await waitFor(()=>expect(finish).toBeDefined());
 act(()=>useWorkspace.setState(state=>({identityVersion:state.identityVersion+1})));
 await act(async()=>finish(new Response(JSON.stringify({id:"created",name:"已创建"}))));
 expect(useWorkspace.getState().activeTeamId).toBe("existing-team");
 expect(onOpenChange).not.toHaveBeenCalled();
 expect(screen.queryByText(/已建立|账号已创建/)).toBeNull();
});

it.each([
 { name: "", email: "new@example.test", password: "valid-password", field: "显示名称" },
 { name: "   ", email: "new@example.test", password: "valid-password", field: "显示名称" },
 { name: "新成员", email: "broken@", password: "valid-password", field: "登录邮箱" },
 { name: "新成员", email: "new..member@example.test", password: "valid-password", field: "登录邮箱" },
 { name: "新成员", email: "new@example.test", password: "", field: "初始密码" },
 { name: "新成员", email: "new@example.test", password: "short", field: "初始密码" },
 { name: "新成员", email: "new@example.test", password: "a".repeat(17), field: "初始密码" },
 { name: "新成员", email: "new@example.test", password: "译".repeat(16), field: "初始密码" },
 { name: "新成员", email: "new@example.test", password: "🙂".repeat(6), field: "初始密码" },
 { name: "新成员", email: "new@example.test", password: "  password12  ", field: "初始密码" },
 { name: "新成员", email: "new@example.test", password: "pass word12", field: "初始密码" },
])("blocks account creation before the API when $field is invalid", fields => {
 const fetch = vi.spyOn(globalThis, "fetch"), client = new QueryClient();
 render(<QueryClientProvider client={client}><NoticeProvider><CreateAccount open onOpenChange={vi.fn()} /></NoticeProvider></QueryClientProvider>);
 const dialog = within(screen.getByRole("dialog"));
 fireEvent.change(dialog.getByLabelText("显示名称"), { target: { value: fields.name } });
 fireEvent.change(dialog.getByLabelText("登录邮箱"), { target: { value: fields.email } });
 fireEvent.change(dialog.getByLabelText("初始密码"), { target: { value: fields.password } });
 fireEvent.submit(dialog.getByRole("button", { name: "创建账号" }).closest("form")!);
 expect(dialog.getByLabelText(fields.field).getAttribute("aria-invalid")).toBe("true");
 expect(fetch).not.toHaveBeenCalled();
});

it.each(["Pass&word123", "a".repeat(16), "abcdef"])("accepts a valid initial password and preserves its exact characters", async password => {
 const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ id: "created" }), { status: 201 }));
 const onOpenChange = vi.fn(), client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
 render(<QueryClientProvider client={client}><NoticeProvider><CreateAccount open onOpenChange={onOpenChange} /></NoticeProvider></QueryClientProvider>);
 const dialog = within(screen.getByRole("dialog"));
 fireEvent.change(dialog.getByLabelText("显示名称"), { target: { value: "  新成员  " } });
 fireEvent.change(dialog.getByLabelText("登录邮箱"), { target: { value: " new@example.test " } });
 fireEvent.change(dialog.getByLabelText("初始密码"), { target: { value: password } });
 fireEvent.submit(dialog.getByRole("button", { name: "创建账号" }).closest("form")!);
 await waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
 expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ name: "新成员", email: "new@example.test", password, admin: false });
 await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
});

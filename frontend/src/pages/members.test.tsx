import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace } from "../lib/store";
import type { Membership, Project, Role, ScopeAccess } from "../lib/types";
import { MembersPage } from "./members";

const scrollIntoView = Object.getOwnPropertyDescriptor(Element.prototype, "scrollIntoView");
beforeAll(() => {
  Object.defineProperty(Element.prototype, "scrollIntoView", { configurable: true, value: vi.fn() });
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
});
afterAll(() => {
  if (scrollIntoView) Object.defineProperty(Element.prototype, "scrollIntoView", scrollIntoView);
  else delete (Element.prototype as Partial<Element>).scrollIntoView;
  vi.unstubAllGlobals();
});
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "manager", name: "管理员", email: "manager@example.test", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => vi.restoreAllMocks());

const project: Project = { id: "chapter", team_id: "team", project_set_id: "work", name: "第一话", description: "", source_language: "ja", status: "active", version: 1, created_at: "2026-10-11T00:00:00Z" };
const roles: Role[] = [
  { id: "owner", name: "创建者", permissions: ["project.read", "members.manage"], management_level: 900, template_code: "creator", version: 1 },
  { id: "reader", name: "阅读者", permissions: ["project.read"], management_level: 100, template_code: "reader", version: 1 },
  { id: "custom", name: "特约翻译", permissions: ["project.read", "translation.edit", "translation.select", "file.export"], management_level: 200, template_code: null, version: 3 },
  { id: "higher", name: "上级管理", permissions: ["members.manage"], management_level: 950, template_code: null, version: 1 },
];
const memberships: Membership[] = [
  { id: "own", user_id: "manager", role_id: "owner", active: true, version: 1, team_id: null, project_id: "chapter" },
  { id: "peer", user_id: "peer-user", role_id: "reader", active: true, version: 4, team_id: null, project_id: "chapter" },
];
function setup(canManage = true, level = 900, { siteAdmin = false, teamRole }: { siteAdmin?: boolean; teamRole?: Role } = {}) {
  if (siteAdmin) useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, admin: true });
  const scopedRoles = teamRole ? [...roles, teamRole] : roles;
  const scopedMemberships = teamRole ? memberships.map(member => ({ ...member, role_id: teamRole.id })) : memberships;
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  client.setQueryData(["projects", "team"], [project]);
  client.setQueryData(["teams"], [{ id: "team", name: "当前团队", description: "", version: 1 }, { id: "other-team", name: "其他团队", description: "", version: 1 }]);
  client.setQueryData(["project", "chapter"], { project, targets: [], permissions: ["project.read"] });
  for (const [kind, id] of [["projects", "chapter"], ["teams", "team"]]) {
    client.setQueryData(["members", kind, id], scopedMemberships);
    client.setQueryData(["roles", kind, id], scopedRoles);
    client.setQueryData(["member-profiles", kind, id], [{ id: "peer-user", name: "翻译伙伴", email: "translator@example.test", disabled: false, is_placeholder: false }]);
    client.setQueryData(["access", kind, id], {
      permissions: canManage ? ["project.read", "members.manage", "translation.edit", "translation.select"] : ["project.read"],
      management_level: canManage ? level : 0, membership: scopedMemberships[0],
    } satisfies ScopeAccess);
  }
  client.setQueryData(["contributors", "chapter"], [{ user_id: "peer-user", name: "实际编辑者", email: "editor@example.test", disabled: false, is_placeholder: false, last_edited_at: "2026-10-11T06:30:00Z", role_name: "特约翻译", team_active: true, membership: null }]);
  render(<QueryClientProvider client={client}><NoticeProvider><MembersPage /></NoticeProvider></QueryClientProvider>);
  return client;
}

it("does not close a new team's removal confirmation when an earlier team's write finishes",async()=>{
 let finish!:(response:Response)=>void;
 const client=setup(),fetch=vi.spyOn(globalThis,"fetch").mockImplementation(async(_url,options)=>{
  if(options?.method==="PUT")return new Promise<Response>(resolve=>{finish=resolve;});
  return new Response(JSON.stringify([]));
 });
 for(const key of ["members","roles","member-profiles","access"]){
  client.setQueryData([key,"teams","other-team"],client.getQueryData([key,"teams","team"]));
 }
 fireEvent.click(screen.getByRole("button",{name:"移出团队"}));
 fireEvent.click(screen.getByRole("button",{name:"确认移出"}));
 await waitFor(()=>expect(fetch.mock.calls.some(([,options])=>options?.method==="PUT")).toBe(true));
 act(()=>useWorkspace.getState().setActiveTeam("other-team"));
 await waitFor(()=>expect(screen.queryByRole("dialog",{name:"移出团队"})).toBeNull());
 fireEvent.click(screen.getByRole("button",{name:"移出团队"}));
 await act(async()=>finish(new Response(null,{status:204})));
 expect(screen.getByRole("dialog",{name:"移出团队"})).toBeTruthy();
});

it("does not close a new removal confirmation after the login identity changes",async()=>{
 let finish!:(response:Response)=>void;
 setup();const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(async(_url,options)=>{
  if(options?.method==="PUT")return new Promise<Response>(resolve=>{finish=resolve;});
  return new Response(JSON.stringify([]));
 });
 fireEvent.click(screen.getByRole("button",{name:"移出团队"}));
 fireEvent.click(screen.getByRole("button",{name:"确认移出"}));
 await waitFor(()=>expect(fetch.mock.calls.some(([,options])=>options?.method==="PUT")).toBe(true));
 act(()=>useWorkspace.setState(state=>({identityVersion:state.identityVersion+1})));
 await waitFor(()=>expect(screen.queryByRole("dialog",{name:"移出团队"})).toBeNull());
 fireEvent.click(screen.getByRole("button",{name:"移出团队"}));
 await act(async()=>finish(new Response(null,{status:204})));
 expect(screen.getByRole("dialog",{name:"移出团队"})).toBeTruthy();
});

it("uses shared scope selectors and limits the team selector to the active team", async () => {
  const user = userEvent.setup();
  setup();
  const scope = screen.getByRole("combobox", { name: "成员作用域" });
  scope.focus();
  await user.keyboard("{Enter}{End}{Enter}");
  const resource = screen.getByRole("combobox", { name: "当前项目或团队" });
  await waitFor(() => expect(resource.textContent).toBe("当前团队"));
  resource.focus();
  await user.keyboard("{Enter}");
  expect(screen.getByRole("option", { name: "当前团队" })).toBeTruthy();
  expect(screen.queryByRole("option", { name: "其他团队" })).toBeNull();
  expect(screen.queryByText(/项目角色优先于团队继承权限/)).toBeNull();
});

it("keeps scope controls and the existing search in one responsive toolbar with compact secondary actions", () => {
  setup();
  const controls = screen.getByRole("combobox", { name: "成员作用域" }).closest<HTMLElement>(".members-controls")!;
  expect(within(controls).getByRole("combobox", { name: "当前项目或团队" })).toBeTruthy();
  expect(within(controls).getByRole("searchbox", { name: "搜索成员" })).toBeTruthy();
  const invite = screen.getByRole("button", { name: "邀请" });
  expect(invite.closest("header")).toBeNull();
  expect(invite.closest(".members-context-controls")).toBe(screen.getByRole("combobox", { name: "成员作用域" }).closest(".members-context-controls"));
  const search = screen.getByRole("searchbox", { name: "搜索成员" });
  expect(invite.compareDocumentPosition(search) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
  expect(invite.closest(".members-context-controls")!.compareDocumentPosition(screen.getByRole("tablist", { name: "成员与角色" })) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
  fireEvent.click(screen.getByRole("tab", { name: "角色与权限" }));
  const customRole = screen.getByRole("button", { name: "自定义角色" });
  expect(screen.queryByRole("button", { name: "邀请" })).toBeNull();
  expect(customRole.closest(".members-context-controls")).toBe(screen.getByRole("combobox", { name: "当前项目或团队" }).closest(".members-context-controls"));
});

it("keeps all four team cells under their matching headers and retains mobile status and management content", () => {
  setup();
  const table = screen.getByRole("table", { name: "团队成员" });
  expect(within(table).getAllByRole("columnheader").map(header => header.textContent)).toEqual(["翻译伙伴", "角色", "状态", "成员管理"]);
  const row = within(table).getByText("翻译伙伴", { selector: "strong" }).closest<HTMLElement>('[role="row"]')!;
  const cells = within(row).getAllByRole("cell");
  expect(cells).toHaveLength(4);
  expect(within(cells[0]).getByText("translator@example.test")).toBeTruthy();
  expect(within(cells[1]).getByRole("combobox", { name: "修改 翻译伙伴 的角色" })).toBeTruthy();
  expect(within(cells[2]).getByText("活跃")).toBeTruthy();
  expect(within(cells[3]).getByRole("button", { name: "移出团队" })).toBeTruthy();
});

it("keeps role grant boundaries and sends the observed membership version", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) =>
    new Response(JSON.stringify(options?.method === "PUT" ? memberships[1] : memberships)));
  const user = userEvent.setup();
  setup();
  const role = screen.getByRole("combobox", { name: "修改 翻译伙伴 的角色" });
  role.focus();
  await user.keyboard("{Enter}");
  expect(screen.queryByRole("option", { name: "创建者" })).toBeNull();
  expect(screen.queryByRole("option", { name: "上级管理" })).toBeNull();
  await user.keyboard("{End}{Enter}");
  await waitFor(() => expect(fetch.mock.calls.some(([, options]) => options?.method === "PUT")).toBe(true));
  const [path, options] = fetch.mock.calls.find(([, options]) => options?.method === "PUT")!;
  expect(path).toBe("/api/teams/team/members");
  expect(JSON.parse(options!.body as string)).toEqual({ user_id: "peer-user", role_id: "custom", active: true, expected_version: 4 });
  expect(screen.queryByRole("combobox", { name: "修改 管理员 的角色" })).toBeNull();
});

it("shows concise cards with expandable named capabilities and retains custom role actions", () => {
  setup();
  fireEvent.click(screen.getByRole("tab", { name: "角色与权限" }));
  const card = screen.getByRole("heading", { name: "特约翻译" }).closest("article")!;
  expect(card.textContent).not.toContain("管理级别");
  expect(within(card.querySelector(".role-comparison") as HTMLElement).getAllByText("允许")).toHaveLength(2);
  const details = card.querySelector("details")!;
  expect(details.querySelector("summary")?.textContent).toBe("完整权限4 项");
  expect(details.open).toBe(false);
  fireEvent.click(within(card).getByText("完整权限"));
  expect(details.open).toBe(true);
  expect(within(details).getByText("导出文件")).toBeTruthy();
  expect(within(card).getByRole("button", { name: "编辑角色 特约翻译" })).toBeTruthy();
  expect(within(card).getByRole("button", { name: "删除角色 特约翻译" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "编辑角色 上级管理" })).toBeNull();
  fireEvent.click(within(card).getByRole("button", { name: "编辑角色 特约翻译" }));
  expect(screen.getByRole("dialog", { name: "调整自定义角色" })).toBeTruthy();
});

it("does not expose member or role writes to a reader", () => {
  setup(false);
  expect((screen.getByRole("button", { name: "邀请" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByRole("combobox", { name: /修改 .* 的角色/ })).toBeNull();
  fireEvent.click(screen.getByRole("tab", { name: "角色与权限" }));
  expect((screen.getByRole("button", { name: "自定义角色" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByRole("button", { name: /编辑角色|删除角色/ })).toBeNull();
});

it.each([false, true])("uses site administrator authority instead of the local team role level (site admin: %s)", siteAdmin => {
  const teamRole: Role = { id: "teamadmin", name: "团队管理员", permissions: ["project.read", "members.manage"], management_level: 400, template_code: "teamadmin", version: 1 };
  setup(true, 400, { siteAdmin, teamRole });
  const role = screen.queryByRole("combobox", { name: "修改 翻译伙伴 的角色" });
  expect(!!role).toBe(siteAdmin);
  expect(!!screen.queryByRole("button", { name: "移出团队" })).toBe(siteAdmin);
  expect(screen.queryByRole("combobox", { name: "修改 管理员 的角色" })).toBeNull();
});

it("searches the scoped member name without loading the administrator account list", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  setup();
  fireEvent.change(screen.getByRole("searchbox", { name: "搜索成员" }), { target: { value: "翻译伙伴" } });
  expect(screen.getByText("翻译伙伴", { selector: "strong" })).toBeTruthy();
  expect(screen.queryByText("管理员")).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it("marks creator as a special role and omits it even for a site administrator", async () => {
  setup(true, 1000);
  useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, admin: true });
  fireEvent.click(screen.getByRole("tab", { name: "角色与权限" }));
  expect(screen.getByText("特殊角色 · 不可分配")).toBeTruthy();
  fireEvent.click(screen.getByRole("tab", { name: "成员" }));
  fireEvent.click(screen.getByRole("button", { name: "邀请" }));
  expect(screen.getByLabelText("账号 ID 或邮箱")).toBeTruthy();
  expect(screen.queryByRole("combobox", { name: "选择账号" })).toBeNull();
  const user = userEvent.setup();
  screen.getByRole("combobox", { name: "分配角色" }).focus();
  await user.keyboard("{Enter}");
  expect(screen.queryByRole("option", { name: "创建者" })).toBeNull();
});

it("shows actual project editors with inherited roles and no project invitation workflow", async () => {
  const user = userEvent.setup();
  setup();
  screen.getByRole("combobox", { name: "成员作用域" }).focus();
  await user.keyboard("{Enter}{Home}{Enter}");
  await screen.findByText("实际编辑者", { selector: "strong" });
  expect(screen.getByText("特约翻译")).toBeTruthy();
  expect(screen.getByText("editor@example.test")).toBeTruthy();
  expect(screen.queryByText("ID peer-user")).toBeNull();
  expect(screen.queryByText("翻译伙伴", { selector: "strong" })).toBeNull();
  expect(screen.queryByRole("button", { name: "邀请" })).toBeNull();
  expect(screen.queryByRole("tab", { name: "邀请与申请" })).toBeNull();
  expect(screen.queryByRole("combobox", { name: /修改 .* 的角色/ })).toBeNull();
  const table = screen.getByRole("table", { name: "项目编辑成员" });
  expect(within(table).getAllByRole("columnheader").map(header => header.textContent)).toEqual(["翻译伙伴", "角色", "最近编辑", "状态"]);
  const row = within(table).getByText("实际编辑者", { selector: "strong" }).closest<HTMLElement>('[role="row"]')!;
  const cells = within(row).getAllByRole("cell");
  expect(cells).toHaveLength(4);
  expect(within(cells[0]).getByText("editor@example.test")).toBeTruthy();
  expect(within(cells[1]).getByText("特约翻译")).toBeTruthy();
  expect(cells[2].querySelector("time")?.getAttribute("dateTime")).toBe("2026-10-11T06:30:00Z");
  expect(within(cells[3]).getByText("活跃")).toBeTruthy();
});

it("keeps site account actions out of team management and confirms removal of team membership", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify(memberships)));
  setup(true, 1000);
  expect(screen.queryByRole("button", { name: "创建账号" })).toBeNull();
  expect(screen.queryByRole("button", { name: "停用" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "移出团队" }));
  expect(screen.getByRole("dialog", { name: "移出团队" })).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "确认移出" }));
  await waitFor(() => expect(fetch.mock.calls.some(([, options]) => options?.method === "PUT")).toBe(true));
  const [path, options] = fetch.mock.calls.find(([, options]) => options?.method === "PUT")!;
  expect(path).toBe("/api/teams/team/members");
  expect(JSON.parse(options!.body as string)).toEqual({ user_id: "peer-user", role_id: "reader", active: false, expected_version: 4 });
  expect(fetch.mock.calls.some(([path]) => String(path).startsWith("/api/users"))).toBe(false);
});

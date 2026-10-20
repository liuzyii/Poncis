import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, act, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "./ui";
import { useWorkspace } from "../lib/store";
import type { JoinSettings, MembershipRequest, ProjectSet, Role, Team } from "../lib/types";
import { useMyTeam, useProjects } from "../lib/queries";
import { AuthLayout } from "./shell";
import { InvitationForm, JoinPolicyControl, RequestDecisionActions, ScopeRequestsPanel, JoinGroupForm, MembershipInbox } from "./membership-requests";

const router = vi.hoisted(() => ({ navigate: vi.fn() }));
vi.mock("@tanstack/react-router", () => ({
  useLocation: () => ({ pathname: "/settings" }),
  useNavigate: () => router.navigate,
  useParams: () => ({}),
  Outlet: () => null,
  Link: ({ to, activeOptions: _options, activeProps: _active, children, ...props }: any) => <a href={to} {...props}>{children}</a>,
}));

const settings: JoinSettings = { team_id: "team", policy: "closed", version: 0 };
const role: Role = { id: "role", name: "成员", permissions: ["project.read"], management_level: 100, version: 1, template_code: null };
const invite: MembershipRequest = { id: "request", kind: "invitation", team_id: "team", user_id: "member", created_by: "inviter", role_id: "role", status: "pending", version: 1, created_at: "2026-01-01T00:00:00Z", expires_at: "2099-01-01T00:00:00Z", decided_at: null, user_name: "成员", creator_name: "伙伴", scope_name: "团队", role_name: "成员" };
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
beforeEach(() => { localStorage.clear(); useWorkspace.getState().reset(); useWorkspace.getState().setUser({ id: "member", name: "成员", email: "member@example.test", admin: false, disabled: false, is_placeholder: false }); });
afterEach(() => vi.restoreAllMocks());
function setup(children: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const view = render(children, { wrapper: ({ children }) => <QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider> });
  return { client, ...view };
}
it("does not copy a previous team's late join-policy receipt into the newly viewed team",async()=>{
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(async(path,options)=>{
  if(options?.method==="PUT")return new Promise(resolve=>{finish=resolve;});
  return new Response(JSON.stringify({...settings,team_id:String(path).includes("other-team")?"other-team":"team"}));
 });
 const {client,rerender}=setup(<JoinPolicyControl kind="teams" id="team" editable/>);
 await waitFor(()=>expect((screen.getByRole("radio",{name:/接受加入申请/}) as HTMLInputElement).disabled).toBe(false));
 fireEvent.click(screen.getByRole("radio",{name:/接受加入申请/}));
 fireEvent.click(screen.getByRole("button",{name:"保存加入方式"}));
 await waitFor(()=>expect(finish).toBeDefined());
 rerender(<JoinPolicyControl kind="teams" id="other-team" editable/>);
 await waitFor(()=>expect((screen.getByRole("radio",{name:/接受加入申请/}) as HTMLInputElement).disabled).toBe(false));
 await act(async()=>finish(new Response(JSON.stringify({...settings,policy:"approval",version:1}))));
 expect(client.getQueryData<JoinSettings>(["join-settings","teams","other-team"])).toMatchObject({team_id:"other-team",policy:"closed",version:0});
 expect((screen.getByRole("radio",{name:/只有管理员/}) as HTMLInputElement).checked).toBe(true);
 expect(screen.queryByText("已开放申请。")).toBeNull();
});
it("waits for joining settings before enabling writes", async () => {
  let resolve!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(r => { resolve = r; }));
  setup(<JoinPolicyControl kind="teams" id="team" editable />);
  expect((screen.getByRole("radio", { name: /接受加入申请/ }) as HTMLInputElement).disabled).toBe(true);
  await act(async () => { resolve(new Response(JSON.stringify(settings))); });
  await waitFor(() => expect((screen.getByRole("radio", { name: /接受加入申请/ }) as HTMLInputElement).disabled).toBe(false));
});
it("uses the observed version when enabling applications", async () => {
  let latest = settings;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => { if (options?.method === "PUT") latest = { ...settings, version: 1, policy: "approval" }; return new Response(JSON.stringify(latest)); });
  setup(<JoinPolicyControl kind="teams" id="team" editable />);
  await waitFor(() => expect((screen.getByRole("radio", { name: /接受加入申请/ }) as HTMLInputElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("radio", { name: /接受加入申请/ }));
  fireEvent.click(screen.getByRole("button", { name: "保存加入方式" }));
  await waitFor(() => expect(fetch.mock.calls.some(([, o]) => o?.method === "PUT")).toBe(true));
  const [path, options] = fetch.mock.calls.find(([, o]) => o?.method === "PUT")!;
  expect(path).toBe("/api/teams/team/join-settings");
  expect(JSON.parse(options!.body as string)).toEqual({ policy: "approval", expected_version: 0 });
});
it("requires explicit recovery after an external policy change", async () => {
  let latest = settings;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify(latest)));
  const { client } = setup(<JoinPolicyControl kind="teams" id="team" editable />);
  await waitFor(() => expect((screen.getByRole("radio", { name: /接受加入申请/ }) as HTMLInputElement).disabled).toBe(false));
  latest = { ...settings, version: 2 };
  act(() => { client.setQueryData(["join-settings", "teams", "team"], latest); });
  await waitFor(() => expect((screen.getByRole("radio", { name: /接受加入申请/ }) as HTMLInputElement).disabled).toBe(true));
  fireEvent.click(screen.getByRole("button", { name: /载入最新加入设置/ }));
  await waitFor(() => expect((screen.getByRole("radio", { name: /接受加入申请/ }) as HTMLInputElement).disabled).toBe(false));
  fireEvent.click(screen.getByRole("radio", { name: /接受加入申请/ }));
  fireEvent.click(screen.getByRole("button", { name: "保存加入方式" }));
  await waitFor(() => expect(fetch.mock.calls.some(([, o]) => o?.method === "PUT")).toBe(true));
  const [, options] = fetch.mock.calls.find(([, o]) => o?.method === "PUT")!;
  expect(JSON.parse(options!.body as string).expected_version).toBe(2);
});
it("allows recipients to accept invitations and sends the current request version", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({ ...invite, status: "accepted", version: 2 })));
  const onChanged = vi.fn();
  setup(<RequestDecisionActions view="personal" request={invite} onChanged={onChanged} />);
  expect(screen.queryByRole("button", { name: "撤回" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "接受" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ decision: "accept", expected_version: 1 });
});
it("approves an application as a reader without assigning a role in the client", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({ ...invite, status: "accepted" })));
  setup(<RequestDecisionActions view="team" request={{ ...invite, kind: "application", user_id: "applicant", created_by: "applicant", role_id: null }} canManage onChanged={vi.fn()} />);
  expect(screen.queryByRole("combobox", { name: "接受时授予的角色" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "批准" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ decision: "accept", expected_version: 1 });
});
it("does not allow a manager to approve their own application", () => {
  setup(<RequestDecisionActions view="team" request={{ ...invite, kind: "application", created_by: "member" }} canManage onChanged={vi.fn()} />);
  expect(screen.queryByRole("button", { name: "批准" })).toBeNull();
});
it("refreshes a raced application decision and displays its actual conflict", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({ error: { code: "request_decided", message: "Already decided" } }), { status: 409 }));
  const onChanged = vi.fn();
  setup(<RequestDecisionActions view="team" request={{ ...invite, kind: "application", user_id: "applicant", created_by: "applicant" }} canManage onChanged={onChanged} />);
  fireEvent.click(screen.getByRole("button", { name: "批准" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(screen.getByText("这条请求已经被处理过了。")).toBeTruthy();
});
it("never fetches scoped requests or shows invitation actions without manager permission", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  setup(<ScopeRequestsPanel kind="teams" id="team" roles={[role]} canManage={false} />);
  expect(screen.queryByRole("button", { name: "发出邀请" })).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});
it.each([
  { label: "no available roles", roles: [] },
  { label: "only the non-assignable creator role", roles: [{ ...role, id: "creator", name: "创建者", template_code: "creator" }] },
])("blocks invitation submission with $label", ({ roles }) => {
  const fetch = vi.spyOn(globalThis, "fetch");
  setup(<InvitationForm id="team" roles={roles} />);
  const input = screen.getByLabelText(/^账号 ID 或邮箱/);
  fireEvent.change(input, { target: { value: "partner@example.invalid" } });
  expect((screen.getByRole("combobox", { name: "分配角色" }) as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "发出邀请" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(input.closest("form")!);
  expect(fetch).not.toHaveBeenCalled();
});
it("clears an invitation form when moving to another scope", () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("[]"));
  const { rerender } = setup(<ScopeRequestsPanel kind="teams" id="team" roles={[role]} canManage />);
  fireEvent.change(screen.getByLabelText(/^账号 ID 或邮箱/), { target: { value: "old-account" } });
  rerender(<ScopeRequestsPanel kind="teams" id="other" roles={[role]} canManage />);
  expect((screen.getByLabelText(/^账号 ID 或邮箱/) as HTMLInputElement).value).toBe("");
});
it("shows invitation progress, prevents duplicate sends, and completes only after the server accepts", async () => {
  let resolve!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(done => { resolve = done; }));
  const onSent = vi.fn();
  setup(<InvitationForm id="team" roles={[role]} onSent={onSent} />);
  const input = screen.getByLabelText(/^账号 ID 或邮箱/) as HTMLInputElement;
  fireEvent.change(input, { target: { value: " partner@example.test " } });
  const user = userEvent.setup();
  screen.getByRole("combobox", { name: "分配角色" }).focus();
  await user.keyboard("{Enter}{Home}{Enter}");
  fireEvent.click(screen.getByRole("button", { name: "发出邀请" }));
  const sending = await screen.findByRole("button", { name: "正在发出…" });
  expect(sending.getAttribute("aria-busy")).toBe("true");
  expect((sending as HTMLButtonElement).disabled).toBe(true);
  expect(input.disabled).toBe(true);
  expect((screen.getByRole("combobox", { name: "分配角色" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(input.closest("form")!);
  expect(fetch).toHaveBeenCalledOnce();
  expect(onSent).not.toHaveBeenCalled();
  expect(fetch.mock.calls[0][0]).toBe("/api/teams/team/invitations");
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ account: "partner@example.test", role_id: "role" });
  await act(async () => { resolve(new Response(JSON.stringify(invite))); });
  await waitFor(() => expect(onSent).toHaveBeenCalledOnce());
  expect(await screen.findByText("邀请已发出。")).toBeTruthy();
  expect(input.value).toBe("");
  expect(input.disabled).toBe(false);
  expect(screen.getByRole("button", { name: "发出邀请" }).getAttribute("aria-busy")).toBe("false");
});
it("keeps the invitation account and role available for retry when sending fails", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({ error: { code: "invalid", message: "无法发出邀请" } }), { status: 400 }));
  const onSent = vi.fn();
  setup(<InvitationForm id="team" roles={[role]} onSent={onSent} />);
  const input = screen.getByLabelText(/^账号 ID 或邮箱/) as HTMLInputElement;
  fireEvent.change(input, { target: { value: "partner@example.test" } });
  const user = userEvent.setup();
  screen.getByRole("combobox", { name: "分配角色" }).focus();
  await user.keyboard("{Enter}{Home}{Enter}");
  fireEvent.click(screen.getByRole("button", { name: "发出邀请" }));
  await screen.findByRole("alert");
  expect(onSent).not.toHaveBeenCalled();
  expect(input.value).toBe("partner@example.test");
  expect(input.disabled).toBe(false);
  expect(screen.getByRole("combobox", { name: "分配角色" }).textContent).toBe("成员");
  expect((screen.getByRole("button", { name: "发出邀请" }) as HTMLButtonElement).disabled).toBe(false);
});
it("discards old join information when the target changes", async () => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({ id: "team", kind: "team", name: "第一组", policy: "approval" })));
  setup(<JoinGroupForm />);
  fireEvent.change(screen.getByLabelText("团队 ID"), { target: { value: "team" } });
  fireEvent.click(screen.getByRole("button", { name: "查看" }));
  await screen.findByText(/第一组/);
  fireEvent.change(screen.getByLabelText("团队 ID"), { target: { value: "other" } });
  await waitFor(() => expect(screen.queryByText(/第一组/)).toBeNull());
  expect(screen.queryByRole("button", { name: "申请加入" })).toBeNull();
});

it.each(["account", "team"])("ignores a late invitation after changing the %s context", async change => {
  let finish!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const onSent = vi.fn(), view = setup(<InvitationForm id="team" roles={[role]} onSent={onSent} />);
  fireEvent.change(screen.getByLabelText(/^账号 ID 或邮箱/), { target: { value: "previous@example.test" } });
  const keyboard = userEvent.setup();
  screen.getByRole("combobox", { name: "分配角色" }).focus();
  await keyboard.keyboard("{Enter}{Home}{Enter}");
  fireEvent.click(screen.getByRole("button", { name: "发出邀请" }));
  await waitFor(() => expect(finish).toBeDefined());
  if (change === "team") view.rerender(<InvitationForm id="other-team" roles={[role]} onSent={onSent} />);
  else act(() => useWorkspace.getState().setUser({ id: "other", name: "另一位成员", email: "other@example.test", admin: false, disabled: false, is_placeholder: false }));
  fireEvent.change(screen.getByLabelText(/^账号 ID 或邮箱/), { target: { value: "next@example.test" } });
  await act(async () => finish(new Response(JSON.stringify(invite))));
  expect((screen.getByLabelText(/^账号 ID 或邮箱/) as HTMLInputElement).value).toBe("next@example.test");
  expect(onSent).not.toHaveBeenCalled();
  expect(screen.queryByText("邀请已发出。")).toBeNull();
});

it("preserves the new account's join target when an earlier application finishes", async () => {
  let finish!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => options?.method === "POST"
    ? new Promise(resolve => { finish = resolve; })
    : new Response(JSON.stringify({ id: "team", kind: "team", name: "第一组", policy: "approval" })));
  setup(<JoinGroupForm />);
  fireEvent.change(screen.getByLabelText("团队 ID"), { target: { value: "team" } });
  fireEvent.click(screen.getByRole("button", { name: "查看" }));
  await screen.findByText("第一组");
  fireEvent.click(screen.getByRole("button", { name: "申请加入" }));
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.getState().setUser({ id: "other", name: "另一位成员", email: "other@example.test", admin: false, disabled: false, is_placeholder: false }));
  fireEvent.change(screen.getByLabelText("团队 ID"), { target: { value: "next-team" } });
  await act(async () => finish(new Response(JSON.stringify({ ...invite, kind: "application" }))));
  expect((screen.getByLabelText("团队 ID") as HTMLInputElement).value).toBe("next-team");
  expect(screen.queryByText("申请已提交，等待管理员处理。")).toBeNull();
});

it("separates invitations and applications with explicit history headings and keeps expired cleanup available", async () => {
  vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify([
    {...invite, scope_name:"待加入的团队"},
    {...invite, id:"accepted",scope_name:"已加入的团队",status:"accepted"},
    {...invite, id:"expired",scope_name:"过期邀请",expires_at:"2020-01-01T00:00:00Z"},
    {...invite, id:"application",kind:"application",scope_name:"申请中的团队",created_by:"member"},
    {...invite, id:"rejected",kind:"application",scope_name:"申请被拒的团队",status:"rejected",created_by:"member"},
  ])));
  setup(<MembershipInbox/>);
  await screen.findByText("待加入的团队");
  const invitations = screen.getByRole("region", { name: "收到的邀请" });
  const applications = screen.getByRole("region", { name: "我的申请" });
  expect(within(invitations).getByText("待加入的团队")).toBeTruthy();
  expect(within(applications).getByText("申请中的团队")).toBeTruthy();
  const history = screen.getByText("历史邀请").closest("details")!;
  expect(history.open).toBe(false);
  fireEvent.click(history.querySelector("summary")!);
  expect(history.open).toBe(true);
  expect(within(history).getByText("已加入的团队")).toBeTruthy();
  expect(within(history).getByText("处理时间")).toBeTruthy();
  expect(screen.getByText("历史申请")).toBeTruthy();
  const expired = within(invitations).getByText("过期邀请").closest(".request-row") as HTMLElement;
  expect(within(expired).queryByRole("button", { name: "接受" })).toBeNull();
  expect(within(expired).getByRole("button", { name: "拒绝" })).toBeTruthy();
  expect(screen.queryByText("邀请我")).toBeNull();
  expect(screen.queryByRole("button", { name: "复制标识" })).toBeNull();
});

it("excludes outgoing team invitations from the personal inbox even when cached data includes them", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify([
    { ...invite, id: "outgoing", user_id: "moyer", created_by: "member", scope_name: "发给他人的团队邀请" },
    { ...invite, id: "old-outgoing", user_id: "moyer", created_by: "member", scope_name: "历史发给他人的邀请", status: "withdrawn" },
    { ...invite, id: "received", user_id: "member", created_by: "member", scope_name: "自己是主体的邀请" },
    { ...invite, id: "application", kind: "application", user_id: "member", created_by: "member", scope_name: "本人申请的团队" },
    { ...invite, id: "other-application", kind: "application", user_id: "other", created_by: "member", scope_name: "其他人的申请" },
  ])));
  setup(<MembershipInbox />);
  const received = await screen.findByText("自己是主体的邀请");
  const row = received.closest(".request-row") as HTMLElement;
  expect(within(row).getByRole("button", { name: "接受" })).toBeTruthy();
  expect(within(row).getByRole("button", { name: "拒绝" })).toBeTruthy();
  expect(within(row).queryByRole("button", { name: "撤回" })).toBeNull();
  expect(within(row).getByText("成员")).toBeTruthy();
  expect(within(row).queryByText(/邀请人/)).toBeNull();
  expect(within(row).queryByText("伙伴")).toBeNull();
  expect(screen.getByText("本人申请的团队")).toBeTruthy();
  expect(screen.queryByText("发给他人的团队邀请")).toBeNull();
  expect(screen.queryByText("历史发给他人的邀请")).toBeNull();
  expect(screen.queryByText("其他人的申请")).toBeNull();
  expect(screen.queryByText("历史邀请")).toBeNull();
});

it.each([
  { view: "team" as const, kind: "invitation" as const, mine: false, created: true, manager: true, actions: ["撤回"] },
  { view: "team" as const, kind: "invitation" as const, mine: false, created: false, manager: true, actions: ["撤回"] },
  { view: "team" as const, kind: "invitation" as const, mine: true, created: true, manager: true, actions: ["撤回"] },
  { view: "team" as const, kind: "invitation" as const, mine: false, created: true, manager: false, actions: [] },
  { view: "personal" as const, kind: "invitation" as const, mine: true, created: false, manager: false, actions: ["接受", "拒绝"] },
  { view: "personal" as const, kind: "invitation" as const, mine: true, created: true, manager: true, actions: ["接受", "拒绝"] },
  { view: "team" as const, kind: "application" as const, mine: false, created: false, manager: true, actions: ["批准", "拒绝"] },
  { view: "personal" as const, kind: "application" as const, mine: true, created: true, manager: false, actions: ["撤回"] },
  { view: "personal" as const, kind: "application" as const, mine: true, created: false, manager: true, actions: ["撤回"] },
  { view: "personal" as const, kind: "application" as const, mine: false, created: true, manager: false, actions: [] },
  { view: "team" as const, kind: "application" as const, mine: true, created: true, manager: true, actions: [] },
])("shows only $view $kind actions for recipient=$mine creator=$created manager=$manager", ({ view, kind, mine, created, manager, actions }) => {
  setup(<RequestDecisionActions view={view} request={{ ...invite, kind, user_id: mine ? "member" : "other", created_by: created ? "member" : "creator" }} canManage={manager} onChanged={vi.fn()} />);
  for (const label of ["接受", "批准", "拒绝", "撤回"]) {
    expect(!!screen.queryByRole("button", { name: label })).toBe(actions.includes(label));
  }
});

it("renders team invitation and application records in their own headed lists", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify([
    { ...invite, user_id: "other", created_by: "member", user_name: "被邀请者" },
    { ...invite, id: "application", kind: "application", user_id: "applicant", created_by: "applicant", user_name: "申请人" },
    { ...invite, id: "past", user_id: "old", status: "withdrawn", user_name: "历史邀请成员" },
    { ...invite, id: "past-application", kind: "application", user_id: "old-applicant", status: "accepted", user_name: "历史申请成员" },
  ])));
  setup(<ScopeRequestsPanel kind="teams" id="team" roles={[role]} canManage />);
  const outgoing = await screen.findByRole("region", { name: "已发出的邀请" });
  const incoming = screen.getByRole("region", { name: "待审批申请" });
  expect(within(outgoing).queryByRole("button", { name: "拒绝" })).toBeNull();
  expect(within(outgoing).getByRole("button", { name: "撤回" })).toBeTruthy();
  const metadata = within(outgoing).getByText("被邀请者").closest(".request-row")!.querySelector(".request-meta")!;
  expect(metadata.children[0].textContent).toBe("成员");
  expect(metadata.children[1].textContent).toBe("邀请人：伙伴");
  expect(within(incoming).getByRole("button", { name: "批准" })).toBeTruthy();
  expect(within(incoming).getByRole("button", { name: "拒绝" })).toBeTruthy();
  expect(within(incoming).queryByRole("button", { name: "撤回" })).toBeNull();
  expect(within(incoming).getByText("申请人").closest(".request-row")!.querySelector(".request-meta")!.textContent).not.toContain("申请加入");
  expect(within(outgoing).getByText("历史邀请")).toBeTruthy();
  expect(within(incoming).getByText("历史申请")).toBeTruthy();
});

it.each([
  { view: "personal" as const, kind: "invitation" as const, action: "拒绝", decision: "reject", mine: true },
  { view: "personal" as const, kind: "application" as const, action: "撤回", decision: "withdraw", mine: true },
  { view: "team" as const, kind: "invitation" as const, action: "撤回", decision: "withdraw", mine: false },
  { view: "team" as const, kind: "application" as const, action: "拒绝", decision: "reject", mine: false },
])("requires a second confirmation for $view $kind $action and cancels without a write", async ({ view, kind, action, decision, mine }) => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ ...invite, status: decision === "reject" ? "rejected" : "withdrawn" })));
  const onChanged = vi.fn();
  setup(<RequestDecisionActions view={view} request={{ ...invite, kind, user_id: mine ? "member" : "other", created_by: "member" }} canManage onChanged={onChanged} />);
  fireEvent.click(screen.getByRole("button", { name: action }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText(view === "personal" ? "团队" : "成员")).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(fetch).not.toHaveBeenCalled();
  expect(onChanged).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: action }));
  fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: `确认${action}` }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(fetch).toHaveBeenCalledOnce();
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ decision, expected_version: 1 });
  expect(screen.queryByRole("dialog")).toBeNull();
});

it.each(["account", "team", "version"])("drops a rejection confirmation when its %s changes", async change => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const { rerender } = setup(<RequestDecisionActions view="personal" request={{ ...invite, created_by: "member" }} onChanged={vi.fn()} />);
  fireEvent.click(screen.getByRole("button", { name: "拒绝" }));
  await screen.findByRole("dialog");
  if (change === "account") act(() => useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, id: "other" }));
  else if (change === "team") act(() => useWorkspace.getState().setActiveTeam("other-team"));
  else rerender(<RequestDecisionActions view="personal" request={{ ...invite, created_by: "member", version: 2 }} onChanged={vi.fn()} />);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(fetch).not.toHaveBeenCalled();
});

it("ignores a confirmed withdrawal receipt after the active team changes", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(resolve => { finish = resolve; }));
  const onChanged = vi.fn();
  setup(<RequestDecisionActions view="team" request={{ ...invite, user_id: "other" }} canManage onChanged={onChanged} />);
  fireEvent.click(screen.getByRole("button", { name: "撤回" }));
  fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "确认撤回" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  act(() => useWorkspace.getState().setActiveTeam("other-team"));
  await act(async () => finish(new Response(JSON.stringify({ ...invite, status: "withdrawn" }))));
  expect(onChanged).not.toHaveBeenCalled();
  expect(screen.queryByText("已撤回。")).toBeNull();
});

it("ignores a decision receipt after the login identity changes", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(resolve => { finish = resolve; }));
  const onChanged = vi.fn();
  setup(<RequestDecisionActions view="personal" request={invite} onChanged={onChanged} />);
  fireEvent.click(screen.getByRole("button", { name: "接受" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  act(() => useWorkspace.setState(state => ({ identityVersion: state.identityVersion + 1 })));
  await act(async () => finish(new Response(JSON.stringify({ ...invite, status: "accepted" }))));
  expect(onChanged).not.toHaveBeenCalled();
  expect(screen.queryByText("已加入。")).toBeNull();
});

it("does not show cached invitation actions after an inbox read fails", async () => {
  const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(async()=>new Response(JSON.stringify([{...invite,scope_name:"缓存邀请"}])));
  const {client}=setup(<MembershipInbox/>);
  await screen.findByText("缓存邀请");
  fetch.mockResolvedValue(new Response(JSON.stringify({error:{code:"unavailable",message:"暂时无法读取"}}),{status:503}));
  await act(async()=>{await client.invalidateQueries({queryKey:["my-membership-requests"]});});
  await waitFor(()=>expect(screen.queryByText("缓存邀请")).toBeNull());
  expect(screen.queryByRole("button",{name:"接受"})).toBeNull();
});

function MembershipWorkspaceProbe() {
  const team = useMyTeam(), projects = useProjects();
  return <>
    <output aria-label="读取的团队">{team.data?.name || "无团队"}</output>
    <output aria-label="读取的项目">{projects.data?.map(project => project.name).join("、") || "无项目"}</output>
  </>;
}

function joinedWorkspace({ existingTeam = false, decisionStatus = 200, delayed = false } = {}) {
  const account = { ...useWorkspace.getState().user! };
  const oldTeam: Team = { id: "old-team", name: "原有团队", description: "", version: 1, join_policy: "approval" };
  const newTeam: Team = { id: "team", name: "新加入团队", description: "", version: 1, join_policy: "approval" };
  let joined = false;
  let reply: (response: Response) => void = () => { throw new Error("No decision is pending"); };
  const finish = () => {
    if (decisionStatus === 200) joined = true;
    reply(decisionStatus === 200
      ? new Response(JSON.stringify({ ...invite, status: "accepted", version: 2 }))
      : new Response(JSON.stringify({ error: { code: "inviter_revoked", message: "Invitation no longer valid" } }), { status: decisionStatus }));
  };
  const teams = () => useWorkspace.getState().user?.id !== account.id ? [] : [
    ...(existingTeam ? [oldTeam] : []), ...(joined ? [newTeam] : []),
  ];
  const works = (teamId: string): ProjectSet[] => teams().some(team => team.id === teamId) ? [
    { id: `${teamId}-work`, team_id: teamId, name: "可读取作品", description: "", source_language: "ja", target_language: "zh-CN", version: 1 },
    ...(teamId === newTeam.id ? [{ id: "second-work", team_id: teamId, name: "另一作品", description: "", source_language: "ja", target_language: "zh-CN", version: 1 }] : []),
  ] : [];
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    const url = new URL(String(path), "http://localhost");
    if (url.pathname === "/api/me") return new Response(JSON.stringify(useWorkspace.getState().user));
    if (url.pathname === "/api/teams") return new Response(JSON.stringify(teams()));
    if (url.pathname === "/api/me/team") {
      const id = url.searchParams.get("team_id");
      return new Response(JSON.stringify(id ? teams().find(team => team.id === id) || null : teams()[0] || null));
    }
    if (url.pathname === "/api/me/membership-requests") return new Response(JSON.stringify(
      useWorkspace.getState().user?.id !== account.id || joined ? [] : [invite],
    ));
    if (url.pathname === "/api/project-sets") return new Response(JSON.stringify(works(url.searchParams.get("team_id") || "")));
    if (url.pathname === "/api/projects") {
      const teamId = url.searchParams.get("team_id") || "";
      return new Response(JSON.stringify(teams().some(team => team.id === teamId) ? [{ id: `${teamId}-chapter`, name: `${teamId === newTeam.id ? "新团队" : "原团队"}第一话`, team_id: teamId }] : []));
    }
    if (url.pathname === "/api/me/recent-projects") return new Response("[]");
    if (url.pathname === "/api/membership-requests/request/decision" && options?.method === "POST") {
      return new Promise<Response>(resolve => { reply = resolve; if (!delayed) finish(); });
    }
    throw new Error(`Unexpected fixture request: ${url.pathname}`);
  });
  if (existingTeam) useWorkspace.getState().setActiveTeam(oldTeam.id);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  client.setQueryData(["members", "teams", "team"], []);
  client.setQueryData(["member-profiles", "teams", "team"], []);
  client.setQueryData(["access", "teams", "team"], { permissions: [] });
  client.setQueryData(["project", "team-chapter"], { permissions: ["project.read"] });
  client.setQueryData(["project-set", "team-work"], { permissions: ["project.read"] });
  client.setQueryData(["translations", "unrelated-source", "target"], ["keep this cache"]);
  render(<QueryClientProvider client={client}><NoticeProvider>
    <AuthLayout /><MembershipInbox /><MembershipWorkspaceProbe />
  </NoticeProvider></QueryClientProvider>);
  return { client, fetch, finish };
}

it("refreshes real team queries after the first accepted invitation so Shell selects the team and its works", async () => {
  const { client, fetch } = joinedWorkspace();
  await screen.findByRole("button", { name: "切换团队：我的工作空间" });
  await screen.findByRole("button", { name: "接受" });
  await waitFor(() => expect(client.getQueryData(["my-team", ""])).toBeNull());
  expect(useWorkspace.getState().activeTeamId).toBe("");
  fireEvent.click(screen.getByRole("button", { name: "接受" }));
  await screen.findByText("已加入。");
  await waitFor(() => expect(useWorkspace.getState().activeTeamId).toBe("team"));
  await screen.findByRole("button", { name: "切换团队：新加入团队" });
  await waitFor(() => expect(screen.getByLabelText("读取的团队").textContent).toBe("新加入团队"));
  await waitFor(() => expect(screen.getByLabelText("读取的项目").textContent).toBe("新团队第一话"));
  expect(within(screen.getByRole("navigation", { name: "主导航" })).getByRole("link", { name: "项目集" }).textContent).toBe("项目集");
  expect(fetch.mock.calls.filter(([path]) => new URL(String(path), "http://localhost").pathname === "/api/teams")).toHaveLength(2);
  for (const key of ["members", "member-profiles", "access"]) expect(client.getQueryState([key, "teams", "team"])?.isInvalidated).toBe(true);
  expect(client.getQueryState(["project", "team-chapter"])?.isInvalidated).toBe(true);
  expect(client.getQueryState(["project-set", "team-work"])?.isInvalidated).toBe(true);
  expect(client.getQueryData(["translations", "unrelated-source", "target"])).toEqual(["keep this cache"]);
  expect(client.getQueryState(["translations", "unrelated-source", "target"])?.isInvalidated).toBe(false);
});

it("refreshes joined teams while Shell preserves an existing active team", async () => {
  const { client } = joinedWorkspace({ existingTeam: true });
  await screen.findByRole("button", { name: "切换团队：原有团队" });
  fireEvent.click(await screen.findByRole("button", { name: "接受" }));
  await screen.findByText("已加入。");
  await waitFor(() => expect(client.getQueryData<Team[]>(["teams"])?.map(team => team.id)).toEqual(["old-team", "team"]));
  expect(useWorkspace.getState().activeTeamId).toBe("old-team");
  expect(screen.getByRole("button", { name: "切换团队：原有团队" })).toBeTruthy();
  await waitFor(() => expect(screen.getByLabelText("读取的项目").textContent).toBe("原团队第一话"));
});

it.each([403, 409])("keeps the empty workspace on failed invitation acceptance (%s) without refreshing membership caches", async decisionStatus => {
  const { client, fetch } = joinedWorkspace({ decisionStatus });
  await screen.findByRole("button", { name: "切换团队：我的工作空间" });
  fireEvent.click(await screen.findByRole("button", { name: "接受" }));
  await screen.findByText("原邀请者已不再具备授予该角色的权限，请联系当前管理员。");
  expect(useWorkspace.getState().activeTeamId).toBe("");
  expect(screen.queryByText("已加入。")).toBeNull();
  expect(client.getQueryData(["teams"])).toEqual([]);
  expect(client.getQueryState(["access", "teams", "team"])?.isInvalidated).toBe(false);
  expect(fetch.mock.calls.filter(([path]) => new URL(String(path), "http://localhost").pathname === "/api/teams")).toHaveLength(1);
});

it("ignores an accepted invitation's delayed refresh after the Shell account changes", async () => {
  const { client, fetch, finish } = joinedWorkspace({ delayed: true });
  await screen.findByRole("button", { name: "切换团队：我的工作空间" });
  fireEvent.click(await screen.findByRole("button", { name: "接受" }));
  await waitFor(() => expect(fetch.mock.calls.some(([, options]) => options?.method === "POST")).toBe(true));
  const other = { ...useWorkspace.getState().user!, id: "other-account", name: "另一成员", email: "other@example.test" };
  act(() => { useWorkspace.getState().setUser(other); client.setQueryData(["me"], other); });
  await waitFor(() => expect(client.getQueryData(["my-membership-requests", other.id])).toEqual([]));
  const readsBeforeReceipt = fetch.mock.calls.filter(([, options]) => options?.method === "GET").length;
  await act(async () => { finish(); });
  expect(useWorkspace.getState().user?.id).toBe(other.id);
  expect(useWorkspace.getState().activeTeamId).toBe("");
  expect(screen.queryByText("已加入。")).toBeNull();
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "GET")).toHaveLength(readsBeforeReceipt);
  expect(client.getQueryState(["access", "teams", "team"])?.isInvalidated).toBe(false);
});

it.each([200, 409])("captures the decision actor before a persistent action component observes another account (%s)", async status => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(resolve => { finish = resolve; }));
  const onChanged = vi.fn();
  setup(<RequestDecisionActions view="personal" request={invite} onChanged={onChanged} />);
  fireEvent.click(screen.getByRole("button", { name: "接受" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  act(() => useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, id: "other-account" }));
  await act(async () => { finish(status === 200
    ? new Response(JSON.stringify({ ...invite, status: "accepted" }))
    : new Response(JSON.stringify({ error: { code: "request_decided", message: "Already decided" } }), { status })); });
  expect(onChanged).not.toHaveBeenCalled();
  expect(screen.queryByText("已加入。")).toBeNull();
});

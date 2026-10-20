import { cloneElement, isValidElement, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AuthLayout } from "../components/shell";
import { NoticeProvider } from "../components/ui";
import { useWorkspace } from "../lib/store";
import type { MembershipRequest, Team, User } from "../lib/types";
import { TeamOverviewPage } from "./team-overview";
import { ProjectSetsPage } from "./project-sets";
import { ProjectPage } from "./projects";
import { MembersPage } from "./members";
import { SettingsPage } from "./settings";

const route = vi.hoisted(() => ({ pathname: "/overview", search: {} as { panel?: string }, projectId: "", page: null as ReactNode, navigate: vi.fn() }));
vi.mock("@tanstack/react-router", () => ({
  useLocation: () => ({ pathname: route.pathname }),
  useNavigate: () => route.navigate,
  useSearch: () => route.search,
  useParams: () => ({ projectId: route.projectId }),
  Outlet: () => isValidElement(route.page) ? cloneElement(route.page) : route.page,
  Link: ({ to, params, search, activeProps: _active, activeOptions: _options, children, ...props }: {
    to: string; params?: Record<string, string>; search?: Record<string, string>; activeProps?: unknown; activeOptions?: unknown; children: ReactNode;
  }) => <a {...props} href={Object.entries(params || {}).reduce((url, [key, value]) => url.replace(`$${key}`, value), to)
    + (search ? `?${new URLSearchParams(search)}` : "")}>{children}</a>,
}));
vi.mock("../lib/queries", async importOriginal => ({ ...await importOriginal<typeof import("../lib/queries")>(), useCollaboration: () => false }));

const account: User = { id: "8001", name: "刚注册的用户", email: "new@example.invalid", admin: false, disabled: false, is_placeholder: false };
const team: Team = { id: "8101", name: "我的新团队", description: "", version: 1, join_policy: "approval" };
const request: MembershipRequest = { id: "8201", kind: "application", team_id: team.id, user_id: account.id, created_by: account.id,
  role_id: null, status: "pending", version: 1, created_at: "2026-10-11T00:00:00Z", expires_at: "2030-10-11T00:00:00Z",
  decided_at: null, user_name: account.name, creator_name: account.name, scope_name: team.name, role_name: null };
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });

beforeEach(() => {
  localStorage.clear(); sessionStorage.clear(); useWorkspace.getState().reset();
  route.pathname = "/overview"; route.search = {}; route.projectId = ""; route.navigate.mockReset();
});
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

function setup(page: ReactNode, { pathname = "/overview", panel, policy = "approval" }: {
  pathname?: string; panel?: string; policy?: "approval" | "closed";
} = {}) {
  route.pathname = pathname; route.search = panel ? { panel } : {}; route.page = page;
  let created = false, applied = false;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    const url = new URL(String(path), location.origin);
    if (url.pathname === "/api/me") return json(account);
    if (url.pathname === "/api/teams") {
      if (options?.method === "POST") { created = true; return json(team, 201); }
      return json(created ? [team] : []);
    }
    if (url.pathname === "/api/me/team") return json(created ? team : null);
    if (url.pathname === "/api/me/recent-projects") return json([]);
    if (url.pathname === "/api/me/membership-requests") return json(applied ? [request] : []);
    if (url.pathname === `/api/teams/${team.id}/join-info`) return json({ id: team.id, name: team.name, kind: "team", policy });
    if (url.pathname === `/api/teams/${team.id}/applications` && options?.method === "POST") { applied = true; return json(request, 201); }
    if (created && ["/api/projects", "/api/project-sets", `/api/teams/${team.id}/members`].includes(url.pathname)) return json([]);
    return json({ error: { code: "forbidden", message: "Not a team member" } }, 403);
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  const content = () => <QueryClientProvider client={client}><NoticeProvider><AuthLayout /></NoticeProvider></QueryClientProvider>;
  const view = render(content());
  return { ...view, fetch, client, redraw: () => view.rerender(content()) };
}
const paths = (fetch: ReturnType<typeof setup>["fetch"]) => fetch.mock.calls.map(([path]) => new URL(String(path), location.origin).pathname);

it("finishes the fresh account's overview with join and creation entries without requesting team content", async () => {
  const { fetch } = setup(<TeamOverviewPage />);
  await screen.findByRole("heading", { name: "尚未加入团队" });
  expect(useWorkspace.getState().activeTeamId).toBe("");
  expect(within(screen.getByRole("link", { name: "账号与团队设置" })).getByText("尚未加入团队")).toBeTruthy();
  expect(screen.getByRole("link", { name: "加入与邀请" }).getAttribute("href")).toBe("/settings?panel=requests");
  expect(screen.getByRole("button", { name: "建立团队" })).toBeTruthy();
  expect(screen.queryByRole("region", { name: "团队概要" })).toBeNull();
  expect(paths(fetch).sort()).toEqual(["/api/me", "/api/me/team", "/api/teams"].sort());
  expect(route.navigate).not.toHaveBeenCalled();
});

it("keeps project creation unavailable until a team exists and does not fetch an all-team project list", async () => {
  const { fetch } = setup(<ProjectSetsPage />, { pathname: "/projects" });
  await screen.findByRole("heading", { name: "暂无项目集" });
  await waitFor(() => expect(useWorkspace.getState().user?.id).toBe(account.id));
  expect((screen.getByRole("button", { name: "新建项目集" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByRole("button", { name: "建立团队" })).toBeTruthy();
  expect(paths(fetch).some(path => path === "/api/projects" || path === "/api/project-sets")).toBe(false);
});

it("allows no team membership actions and directs the empty members screen to the personal inbox", async () => {
  const { fetch } = setup(<MembersPage />, { pathname: "/members" });
  await screen.findByRole("heading", { name: "尚未加入团队" });
  await waitFor(() => expect(useWorkspace.getState().user?.id).toBe(account.id));
  expect((screen.getByRole("button", { name: "邀请" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByRole("link", { name: "加入与邀请" }).getAttribute("href")).toBe("/settings?panel=requests");
  fireEvent.click(screen.getByRole("tab", { name: "角色与权限" }));
  expect((screen.getByRole("button", { name: "自定义角色" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("tab", { name: "邀请与申请" }));
  expect(screen.queryByRole("button", { name: "发出邀请" })).toBeNull();
  expect(paths(fetch).some(path => /\/(members|roles|member-profiles|access|projects)$/.test(path))).toBe(false);
});

it("keeps one's ID, profile and password settings available without a team", async () => {
  const { fetch } = setup(<SettingsPage />, { pathname: "/settings" });
  const identity = await screen.findByRole("region", { name: "账号 ID" });
  await waitFor(() => expect(within(identity).getByText(account.id)).toBeTruthy());
  expect(screen.getByLabelText("显示名称")).toBeTruthy();
  expect(screen.getByLabelText(/^登录邮箱/)).toBeTruthy();
  expect(screen.getByRole("button", { name: "修改密码并重新登录" })).toBeTruthy();
  expect(paths(fetch).some(path => path.endsWith("/access"))).toBe(false);
});

it("opens a direct personal requests link and lets a teamless account submit an approval request", async () => {
  const { fetch } = setup(<SettingsPage />, { pathname: "/settings", panel: "requests" });
  await screen.findByRole("heading", { name: "申请加入团队" });
  fireEvent.change(screen.getByLabelText("团队 ID"), { target: { value: team.id } });
  fireEvent.click(screen.getByRole("button", { name: "查看" }));
  await screen.findByText("提交申请，管理员批准后以读者身份加入。");
  fireEvent.click(screen.getByRole("button", { name: "申请加入" }));
  await screen.findByText("申请已提交，等待管理员处理。");
  const applications = within(screen.getByRole("region", { name: "我的申请" }));
  await waitFor(() => expect(applications.getByText(team.name)).toBeTruthy());
  expect(applications.getByRole("button", { name: "撤回" })).toBeTruthy();
  expect(applications.queryByRole("button", { name: "接受" })).toBeNull();
  expect(useWorkspace.getState().activeTeamId).toBe("");
  expect(paths(fetch).filter(path => path.endsWith("/applications"))).toHaveLength(1);
  expect(paths(fetch).some(path => /\/(projects|project-sets|members|access)$/.test(path))).toBe(false);
});

it("does not offer an application for an invitation-only team", async () => {
  const { fetch } = setup(<SettingsPage />, { pathname: "/settings", panel: "requests", policy: "closed" });
  await screen.findByRole("heading", { name: "申请加入团队" });
  fireEvent.change(screen.getByLabelText("团队 ID"), { target: { value: team.id } });
  fireEvent.click(screen.getByRole("button", { name: "查看" }));
  await screen.findByText("仅限管理员邀请，请联系管理员。");
  expect((screen.getByRole("button", { name: "申请加入" }) as HTMLButtonElement).disabled).toBe(true);
  expect(paths(fetch).some(path => path.endsWith("/applications"))).toBe(false);
});

it("shows the teamless settings panel without reading a missing scope and allows creation", async () => {
  const { fetch } = setup(<SettingsPage />, { pathname: "/settings", panel: "team" });
  await screen.findByText("当前账号还没有加入任何团队。");
  expect(screen.getByRole("button", { name: "新建团队" })).toBeTruthy();
  expect(paths(fetch).some(path => path.endsWith("/access") || path.endsWith("/join-settings"))).toBe(false);
});

it("refreshes the workspace after its first team is created and switches to that team's overview", async () => {
  const { fetch, client } = setup(<TeamOverviewPage />);
  await screen.findByRole("heading", { name: "尚未加入团队" });
  fireEvent.click(screen.getByRole("button", { name: "建立团队" }));
  const dialog = within(await screen.findByRole("dialog", { name: "新建团队" }));
  fireEvent.change(dialog.getByLabelText("团队名称"), { target: { value: team.name } });
  fireEvent.click(dialog.getByRole("button", { name: "新建团队" }));
  await screen.findByRole("heading", { name: team.name });
  await waitFor(() => expect(client.getQueryData(["teams"])).toEqual([team]));
  expect(useWorkspace.getState().activeTeamId).toBe(team.id);
  expect(screen.queryByRole("heading", { name: "尚未加入团队" })).toBeNull();
  expect(within(screen.getByRole("link", { name: "账号与团队设置" })).getByText("翻译组成员")).toBeTruthy();
  const content = fetch.mock.calls.filter(([path]) => ["/api/projects", "/api/project-sets"].includes(new URL(String(path), location.origin).pathname));
  expect(content).toHaveLength(2);
  expect(content.every(([path]) => new URL(String(path), location.origin).searchParams.get("team_id") === team.id)).toBe(true);
});

it("does not adopt a foreign team or display content after an unauthorized direct project visit", async () => {
  route.projectId = "8301";
  const { client } = setup(<ProjectPage />, { pathname: "/projects/8301" });
  await screen.findByText("当前账号没有这项操作的权限。");
  expect(useWorkspace.getState().activeTeamId).toBe("");
  expect(screen.queryByRole("button", { name: "上传" })).toBeNull();
  expect(screen.queryByRole("link", { name: "导出" })).toBeNull();
  expect(client.getQueryData(["project", "8301"])).toBeUndefined();
});

it("defaults invalid settings panels to account and follows a valid search change", async () => {
  const { redraw } = setup(<SettingsPage />, { pathname: "/settings", panel: "admins" });
  await screen.findByRole("region", { name: "账号 ID" });
  act(() => { route.search = { panel: "requests" }; redraw(); });
  await screen.findByRole("heading", { name: "申请加入团队" });
  expect(screen.queryByRole("region", { name: "账号 ID" })).toBeNull();
});

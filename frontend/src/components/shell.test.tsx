import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AuthLayout } from "./shell";
import { flushDraftPersistence, useWorkspace } from "../lib/store";
import { api, ApiError, sessionExpiredEvent } from "../lib/api";

const fixture = vi.hoisted(() => ({
  pathname: "/projects",
  user: { id: "reader", name: "读者", email: "reader@example.test", admin: false, disabled: false, is_placeholder: false },
  team: { id: "team", name: "翻译组" },
  teams: [{ id: "team", name: "翻译组" }],
  works: [{ id: "work", team_id: "team", name: "作品" }],
  chapters: [],
  route: {} as { projectId?: string; projectSetId?: string },
  project: {} as { isSuccess?: boolean; isFetching?: boolean; error?: Error; data?: { project: { team_id: string } } },
  projectSet: {} as { isSuccess?: boolean; isFetching?: boolean; error?: Error; data?: { project_set: { team_id: string } } },
  navigate: vi.fn(),
  meError: undefined as Error | undefined,
}));

vi.mock("../lib/queries", () => ({
  useMe: () => ({ data: fixture.user, error: fixture.meError, isError: !!fixture.meError }),
  useMyTeam: () => ({ data: fixture.team }),
  useTeams: () => ({ isSuccess: true, data: fixture.teams }),
  useProjectSets: () => ({ data: fixture.works }),
  useProjects: () => ({ data: fixture.chapters }),
  useRecentProjects: () => ({ isSuccess: true, data: fixture.chapters }),
  useProject: () => fixture.project,
  useProjectSet: () => fixture.projectSet,
}));

vi.mock("@tanstack/react-router", () => ({
  useLocation: () => ({ pathname: fixture.pathname }),
  useNavigate: () => fixture.navigate,
  useParams: () => fixture.route,
  Outlet: () => null,
  Link: ({ to, search: _search, activeOptions: _options, activeProps, children, className, ...props }: any) => (
    <a href={to} className={className || (fixture.pathname.startsWith(to) ? activeProps?.className : undefined)} {...props}>
      {children}
    </a>
  ),
}));

beforeEach(async () => {
  localStorage.clear(); sessionStorage.clear();
  fixture.user.admin = false;
  fixture.user.name = "读者";
  fixture.user.id = "reader";
  fixture.meError = undefined;
  fixture.pathname = "/projects";
  fixture.teams = [fixture.team];
  fixture.navigate.mockReset();
  fixture.route = {}; fixture.project = {}; fixture.projectSet = {};
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser(fixture.user);
  await flushDraftPersistence();
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => vi.restoreAllMocks());

it("cancels and clears the previous account's cached resources before adopting a changed cookie identity", async () => {
  useWorkspace.getState().setUser({ ...fixture.user, id: "old", name: "旧账号", admin: true });
  const client = new QueryClient();
  client.setQueryData(["project", "101"], { permissions: ["project.manage"] });
  let signal!: AbortSignal;
  const request = client.fetchQuery({ queryKey: ["old-account-read"], queryFn: ({ signal: incoming }) => {
    signal = incoming;
    return new Promise(() => {});
  } }).catch(() => undefined);
  render(<QueryClientProvider client={client}><AuthLayout /></QueryClientProvider>);
  await waitFor(() => expect(useWorkspace.getState().user?.id).toBe("reader"));
  expect(signal.aborted).toBe(true);
  expect(client.getQueryData(["project", "101"])).toBeUndefined();
  expect(client.getQueryData(["me"])).toEqual(fixture.user);
  expect(screen.queryByRole("link", { name: "站点管理" })).toBeNull();
  await request;
});

it("expires a rejected session before cached me data can restore the old account", async () => {
  useWorkspace.getState().setUser(fixture.user);
  useWorkspace.getState().setDraft("old-draft", { content: "未保存" });
  const client = new QueryClient();
  client.setQueryData(["project", "101"], { name: "旧项目" });
  fixture.meError = new ApiError(401, "unauthorized", "expired");
  render(<QueryClientProvider client={client}><AuthLayout /></QueryClientProvider>);
  await waitFor(() => expect(useWorkspace.getState().user).toBeNull());
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(client.getQueryData(["project", "101"])).toBeUndefined();
  expect(fixture.navigate).toHaveBeenCalledExactlyOnceWith({ to: "/login", search: { returnTo: "/projects" }, replace: true });
  expect(screen.queryByRole("navigation", { name: "主导航" })).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
});
it("immediately leaves the workspace after an ordinary request's 401 and rejects cached identity restoration", async () => {
  useWorkspace.getState().setDraft("old-draft", { content: "未保存" });
  const client = new QueryClient();
  client.setQueryData(["me"], fixture.user);
  client.setQueryData(["project", "101"], { name: "旧项目" });
  const view = render(<QueryClientProvider client={client}><AuthLayout /></QueryClientProvider>);
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(null, { status: 401 }));
  await act(async () => {
    await expect(api("/projects/101/edits", { method: "POST", body: {} })).rejects.toMatchObject({ status: 401 });
  });
  expect(useWorkspace.getState().user).toBeNull();
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(client.getQueryData(["me"])).toBeUndefined();
  expect(client.getQueryData(["project", "101"])).toBeUndefined();
  expect(fixture.navigate).toHaveBeenCalledExactlyOnceWith({ to: "/login", search: { returnTo: "/projects" }, replace: true });
  // A stale successful /me value cannot re-adopt the identity while navigation commits.
  fixture.user = { ...fixture.user };
  view.rerender(<QueryClientProvider client={client}><AuthLayout /></QueryClientProvider>);
  expect(useWorkspace.getState().user).toBeNull();
  expect(screen.queryByRole("navigation", { name: "主导航" })).toBeNull();
  expect(screen.getByText("正在转到登录页…")).toBeTruthy();
});
it("ignores a session-expired event from an earlier login identity", () => {
  render(<QueryClientProvider client={new QueryClient()}><AuthLayout /></QueryClientProvider>);
  const identityVersion = useWorkspace.getState().identityVersion;
  act(() => window.dispatchEvent(new CustomEvent(sessionExpiredEvent, { detail: identityVersion - 1 })));
  expect(useWorkspace.getState().user?.id).toBe("reader");
  expect(fixture.navigate).not.toHaveBeenCalled();
  expect(screen.getByRole("navigation", { name: "主导航" })).toBeTruthy();
});
it("redirects an anonymous initial visit without displaying a session-expired error", async () => {
  fixture.meError = new ApiError(401, "unauthorized", "Session expired or invalid", "/me");
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><AuthLayout /></QueryClientProvider>);
  await waitFor(() => expect(fixture.navigate).toHaveBeenCalledExactlyOnceWith({ to: "/login", search: { returnTo: "/projects" }, replace: true }));
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.queryByRole("navigation", { name: "主导航" })).toBeNull();
  expect(useWorkspace.getState().user).toBeNull();
  expect(screen.getByText("正在转到登录页…")).toBeTruthy();
});
it("moves focus into mobile navigation and restores it on Escape while keeping the page inert",()=>{
 render(<QueryClientProvider client={new QueryClient()}><AuthLayout/></QueryClientProvider>);
 const trigger=screen.getByRole("button",{name:"展开导航"});
 fireEvent.click(trigger);
 expect(trigger.getAttribute("aria-expanded")).toBe("true");
 const close=within(document.getElementById("workspace-navigation")!).getByRole("button",{name:"关闭导航"});
 expect(document.activeElement).toBe(close);
 expect(screen.getByRole("main").hasAttribute("inert")).toBe(true);
 fireEvent.keyDown(close,{key:"Escape"});
 expect(trigger.getAttribute("aria-expanded")).toBe("false");
 expect(document.activeElement).toBe(trigger);
 expect(screen.getByRole("main").hasAttribute("inert")).toBe(false);
});

it.each(["/projects", "/project-sets/work", "/project-sets/work/terms", "/project-sets/work/settings", "/projects/chapter/settings", "/projects/chapter/exports"])(
  "keeps one work navigation entry active on %s, with terms inside the work",
  (pathname) => {
    fixture.pathname = pathname;
    render(<QueryClientProvider client={new QueryClient()}><AuthLayout /></QueryClientProvider>);
    const navigation = within(screen.getByRole("navigation", { name: "主导航" }));
    expect(navigation.getAllByRole("link")).toHaveLength(5);
    const works = navigation.getAllByRole("link", { name: /^项目集/ });
    expect(works).toHaveLength(1);
    expect(works[0].getAttribute("href")).toBe("/projects");
    expect(works[0].classList.contains("active")).toBe(true);
    expect(works[0].textContent).toBe("项目集");
    expect(works[0].querySelector("small")).toBeNull();
    expect(navigation.queryByRole("link", { name: /术语/ })).toBeNull();
    expect(navigation.queryByRole("link", { name: "导出" })).toBeNull();
  },
);

it.each([true, false])("shows the separate site administration entry only for admin=%s", admin => {
  fixture.user.admin = admin;
  fixture.pathname = "/site-admin";
  render(<QueryClientProvider client={new QueryClient()}><AuthLayout /></QueryClientProvider>);
  const navigation = within(screen.getByRole("navigation", { name: "主导航" }));
  expect(navigation.getAllByRole("link").map(link => link.getAttribute("href"))).toEqual(
    admin ? ["/overview", "/projects", "/tasks", "/members", "/site-admin", "/settings"] : ["/overview", "/projects", "/tasks", "/members", "/settings"],
  );
  if (admin) expect(navigation.getByRole("link", { name: "站点管理" }).classList.contains("active")).toBe(true);
  else expect(navigation.queryByRole("link", { name: "站点管理" })).toBeNull();
});

it("places the active overview before project sets without selecting the work navigation", () => {
  fixture.pathname = "/overview";
  render(<QueryClientProvider client={new QueryClient()}><AuthLayout /></QueryClientProvider>);
  const navigation = within(screen.getByRole("navigation", { name: "主导航" }));
  expect(navigation.getAllByRole("link")[0].getAttribute("href")).toBe("/overview");
  expect(navigation.getByRole("link", { name: "概览" }).classList.contains("active")).toBe(true);
  expect(navigation.getByRole("link", { name: /^项目集/ }).classList.contains("active")).toBe(false);
});

it("opens the newly selected team's overview after switching from a project page", async () => {
  fixture.teams = [fixture.team, { id: "other", name: "另一翻译组" }];
  fixture.pathname = "/projects/chapter";
  render(<QueryClientProvider client={new QueryClient()}><AuthLayout /></QueryClientProvider>);
  fireEvent.click(screen.getByRole("button", { name: "切换团队：翻译组" }));
  const dialog = await screen.findByRole("dialog", { name: "切换团队" });
  fireEvent.click(within(dialog).getByRole("button", { name: "另一翻译组" }));
  await waitFor(() => expect(useWorkspace.getState().activeTeamId).toBe("other"));
  expect(fixture.navigate).toHaveBeenCalledExactlyOnceWith({ to: "/overview" });
});

it.each(["project", "project-set"] as const)("preserves an explicit team switch while an old %s route and its late lookup remain mounted", async kind => {
  fixture.teams = [fixture.team, { id: "other", name: "另一翻译组" }];
  fixture.pathname = kind === "project" ? "/projects/chapter" : "/project-sets/work";
  fixture.route = kind === "project" ? { projectId: "chapter" } : { projectSetId: "work" };
  const authorized = () => {
    if (kind === "project") fixture.project = { isSuccess: true, data: { project: { team_id: "team" } } };
    else fixture.projectSet = { isSuccess: true, data: { project_set: { team_id: "team" } } };
  };
  authorized();
  let finishNavigation!: () => void;
  fixture.navigate.mockImplementation(() => new Promise<void>(resolve => { finishNavigation = resolve; }));
  const client = new QueryClient(), view = render(<QueryClientProvider client={client}><AuthLayout /></QueryClientProvider>);
  const redraw = () => view.rerender(<QueryClientProvider client={client}><AuthLayout /></QueryClientProvider>);
  fireEvent.click(screen.getByRole("button", { name: "切换团队：翻译组" }));
  fireEvent.click(within(await screen.findByRole("dialog", { name: "切换团队" })).getByRole("button", { name: "另一翻译组" }));
  await waitFor(() => expect(useWorkspace.getState().activeTeamId).toBe("other"));
  expect(fixture.navigate).toHaveBeenCalledExactlyOnceWith({ to: "/overview" });
  // A refetch finishing before the navigation commits still belongs to the route being left.
  act(() => {
    if (kind === "project") fixture.project = { ...fixture.project, isFetching: true };
    else fixture.projectSet = { ...fixture.projectSet, isFetching: true };
    redraw();
  });
  act(() => { authorized(); redraw(); });
  expect(useWorkspace.getState().activeTeamId).toBe("other");
  fixture.pathname = "/overview"; fixture.route = {}; fixture.project = {}; fixture.projectSet = {};
  act(redraw);
  await act(async () => finishNavigation());
  expect(useWorkspace.getState().activeTeamId).toBe("other");
  // The suppression ends with the old route: a later authorized direct visit adopts its owner again.
  fixture.pathname = kind === "project" ? "/projects/chapter" : "/project-sets/work";
  fixture.route = kind === "project" ? { projectId: "chapter" } : { projectSetId: "work" };
  authorized(); act(redraw);
  await waitFor(() => expect(useWorkspace.getState().activeTeamId).toBe("team"));
});

it("switches directly between overview teams and still adopts a later authorized project link", async () => {
  fixture.pathname = "/overview";
  fixture.teams = [fixture.team, { id: "other", name: "另一翻译组" }];
  const client = new QueryClient(), view = render(<QueryClientProvider client={client}><AuthLayout /></QueryClientProvider>);
  fireEvent.click(screen.getByRole("button", { name: "切换团队：翻译组" }));
  fireEvent.click(within(await screen.findByRole("dialog", { name: "切换团队" })).getByRole("button", { name: "另一翻译组" }));
  await waitFor(() => expect(useWorkspace.getState().activeTeamId).toBe("other"));
  fixture.pathname = "/projects/chapter"; fixture.route = { projectId: "chapter" };
  fixture.project = { isSuccess: true, isFetching: true, data: { project: { team_id: "team" } } };
  const redraw = () => view.rerender(<QueryClientProvider client={client}><AuthLayout /></QueryClientProvider>);
  act(redraw);
  expect(useWorkspace.getState().activeTeamId).toBe("other");
  fixture.project = { ...fixture.project, isFetching: false, error: new Error("权限不足") }; act(redraw);
  expect(useWorkspace.getState().activeTeamId).toBe("other");
  fixture.project = { isSuccess: true, data: { project: { team_id: "team" } } }; act(redraw);
  await waitFor(() => expect(useWorkspace.getState().activeTeamId).toBe("team"));
});

it.each([true, false])("shows an accurate sidebar identity and preserves the complete long name for admin=%s", admin => {
  fixture.user.admin = admin;
  fixture.user.name = "专注日语文学与漫画翻译的长名称成员";
  render(<QueryClientProvider client={new QueryClient()}><AuthLayout /></QueryClientProvider>);
  const account = screen.getByRole("link", { name: "账号与团队设置" });
  expect(account.querySelector("strong")?.getAttribute("title")).toBe(fixture.user.name);
  expect(within(account).getByText(fixture.user.name)).toBeTruthy();
  expect(within(account).getByText(admin ? "站点管理员" : "翻译组成员")).toBeTruthy();
  expect(within(account).queryByText("工作空间管理员")).toBeNull();
  expect(screen.getByRole("button", { name: "退出登录" }).classList.contains("sidebar-logout")).toBe(true);
});

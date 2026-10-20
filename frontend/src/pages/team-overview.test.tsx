import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace } from "../lib/store";
import type { Membership, Project, ProjectSet, Team } from "../lib/types";
import { TeamOverviewPage } from "./team-overview";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, params, children, ...props }: any) => <a href={Object.entries(params || {}).reduce(
    (url, [key, value]) => url.replace(`$${key}`, String(value)), to)} {...props}>{children}</a>,
}));

const team: Team = { id: "100", name: "来自远方的漫画与文学联合翻译团队", description: "一起整理新的故事。", version: 1, join_policy: "approval" };
const set: ProjectSet = { id: "200", team_id: team.id, name: "东京故事", description: "", source_language: "ja", target_language: "zh-TW", version: 1 };
const project = (id: string, created_at: string, status = "active"): Project => ({
  id, team_id: team.id, project_set_id: set.id, name: `第 ${id} 话`, description: "", source_language: "ja", status, created_at, version: 1,
});
const member = (id: string, active = true): Membership => ({ id, user_id: id, team_id: team.id, project_id: null, role_id: "reader", active, version: 1 });

beforeEach(() => {
  localStorage.clear();
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "reader", name: "读者", email: "reader@example.invalid", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam(team.id);
});
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

function setup(options: { projects?: Project[]; team?: Team | null; members?: Membership[] | null; sets?: ProjectSet[] } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  client.setQueryData(["my-team", team.id], options.team === undefined ? team : options.team);
  client.setQueryData(["projects", team.id], options.projects || []);
  client.setQueryData(["project-sets", team.id], options.sets || [set]);
  if (options.members !== null) client.setQueryData(["members", "teams", team.id], options.members || [member("one"), member("two", false)]);
  render(<QueryClientProvider client={client}><NoticeProvider><TeamOverviewPage /></NoticeProvider></QueryClientProvider>);
  return client;
}

it("shows active members and visible project totals with work ordered by creation rather than personal edits", () => {
  const old = { ...project("1", "2026-10-01T00:00:00Z"), last_edited_at: "2026-10-11T23:00:00Z" };
  setup({ projects: [old, project("2", "2026-10-10T00:00:00Z", "completed"), project("3", "2026-10-09T00:00:00Z"),
    project("4", "2026-10-11T00:00:00Z", "archived"), { ...project("5", "2026-10-11T12:00:00Z"), team_id: "foreign" }],
    sets: [set, { ...set, id: "foreign-set", team_id: "foreign" }] });
  expect(screen.getByRole("heading", { name: team.name, level: 1 })).toBeTruthy();
  expect(within(screen.getByRole("region", { name: "当前团队" })).getByRole("heading", { name: team.name })).toBeTruthy();
  const values = Array.from(screen.getByRole("region", { name: "团队概要" }).querySelectorAll("dd")).map(value => value.textContent);
  expect(values).toEqual(["1", "1", "4"]);
  const recent = within(screen.getByRole("region", { name: "最新项目" }));
  expect(recent.getAllByRole("heading", { level: 3 }).map(heading => heading.textContent)).toEqual(["第 2 话", "第 3 话", "第 1 话"]);
  expect(recent.getAllByRole("link").filter(link => link.getAttribute("href")?.startsWith("/projects/")).map(link => link.getAttribute("href")))
    .toEqual(["/projects/2", "/projects/3", "/projects/1"]);
  expect(recent.getByRole("link", { name: /全部项目集/ })).toBeTruthy();
  expect(recent.queryByText("第 4 话")).toBeNull();
  expect(screen.queryByText("第 5 话")).toBeNull();
});

it("limits recent work to the six newest nonarchived projects without mutating shared query data", () => {
  const projects = Array.from({ length: 8 }, (_, index) => project(String(index + 1), `2026-10-${String(index + 1).padStart(2, "0")}T00:00:00Z`));
  const client = setup({ projects });
  expect(within(screen.getByRole("region", { name: "最新项目" })).getAllByRole("heading", { level: 3 }).map(heading => heading.textContent))
    .toEqual(["第 8 话", "第 7 话", "第 6 话", "第 5 话", "第 4 话", "第 3 话"]);
  expect(client.getQueryData<Project[]>(["projects", team.id])?.map(p => p.id)).toEqual(["1", "2", "3", "4", "5", "6", "7", "8"]);
});

it.each([true, false])("keeps the full team ID selectable and handles clipboard success=%s", async success => {
  const writeText = success ? vi.fn().mockResolvedValue(undefined) : vi.fn().mockRejectedValue(new Error("Clipboard unavailable"));
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  setup();
  fireEvent.click(screen.getByRole("button", { name: "复制团队 ID" }));
  await screen.findByText(success ? "团队 ID 已复制。" : "复制失败，请手动选择团队 ID。");
  expect(writeText).toHaveBeenCalledExactlyOnceWith(team.id);
  expect(screen.getByText(team.id).classList.contains("team-overview-id-value")).toBe(true);
});

it("does not display the previous team's delayed clipboard notice after a team switch", async () => {
  let complete!: () => void;
  vi.stubGlobal("navigator", { clipboard: { writeText: vi.fn(() => new Promise<void>(resolve => { complete = resolve; })) } });
  const client = setup();
  fireEvent.click(screen.getByRole("button", { name: "复制团队 ID" }));
  const second: Team = { ...team, id: "101", name: "另一团队" };
  client.setQueryData(["my-team", second.id], second);
  client.setQueryData(["projects", second.id], []);
  client.setQueryData(["project-sets", second.id], []);
  client.setQueryData(["members", "teams", second.id], []);
  act(() => useWorkspace.getState().setActiveTeam(second.id));
  await screen.findByRole("heading", { name: second.name });
  await act(async () => { complete(); });
  expect(screen.queryByText("团队 ID 已复制。")).toBeNull();
});

it("keeps other overview sections available while member totals load and allows a failed read to retry", async () => {
  let complete!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementationOnce(() => new Promise<Response>(resolve => { complete = resolve; }))
    .mockResolvedValue(new Response(JSON.stringify([member("one"), member("two")])));
  setup({ members: null, projects: [project("1", "2026-10-01T00:00:00Z")] });
  const summary = screen.getByRole("region", { name: "团队概要" });
  expect(summary.querySelector("dd")?.textContent).toBe("—");
  expect(screen.getByRole("heading", { name: "第 1 话" })).toBeTruthy();
  await act(async () => { complete(new Response(JSON.stringify({ error: { message: "成员读取失败" } }), { status: 500 })); });
  await screen.findByText("服务出现错误，请稍后重试。");
  expect(screen.queryByText("成员读取失败")).toBeNull();
  fireEvent.click(within(summary).getByRole("button", { name: "重新加载" }));
  await waitFor(() => expect(summary.querySelector("dd")?.textContent).toBe("2"));
  expect(fetch.mock.calls.every(([path]) => String(path).startsWith("/api/teams/100/members?"))).toBe(true);
});

it("switches all displayed data with the selected team and does not reveal a previous team's cached projects", async () => {
  const client = setup({ projects: [project("1", "2026-10-01T00:00:00Z")] });
  const second: Team = { ...team, id: "101", name: "另一团队" };
  client.setQueryData(["my-team", second.id], second);
  client.setQueryData(["projects", second.id], []);
  client.setQueryData(["project-sets", second.id], []);
  client.setQueryData(["members", "teams", second.id], [member("three")]);
  act(() => useWorkspace.getState().setActiveTeam(second.id));
  await screen.findByRole("heading", { name: second.name });
  expect(screen.queryByRole("heading", { name: team.name })).toBeNull();
  expect(screen.queryByRole("heading", { name: "第 1 话" })).toBeNull();
  expect(Array.from(screen.getByRole("region", { name: "团队概要" }).querySelectorAll("dd")).map(value => value.textContent)).toEqual(["1", "0", "0"]);
});

it("loads the newly selected team's overview immediately and ignores the previous team's late requests", async () => {
  const second: Team = { ...team, id: "101", name: "新选择团队" };
  const newSet: ProjectSet = { ...set, id: "201", team_id: second.id, name: "新团队作品" };
  const newProject: Project = { ...project("301", "2026-10-11T00:00:00Z"), team_id: second.id, project_set_id: newSet.id, name: "新团队第一话" };
  const delayed = new Map<string, (value: Response) => void>(), signals: AbortSignal[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    const url = new URL(String(path), "http://localhost");
    if (url.searchParams.get("team_id") === team.id) {
      signals.push(options?.signal as AbortSignal);
      return new Promise<Response>(resolve => { delayed.set(url.pathname, resolve); });
    }
    const payload = url.pathname === "/api/me/team" ? second : url.pathname === "/api/projects" ? [newProject] :
      url.pathname === "/api/project-sets" ? [newSet] : [{ ...member("new-member"), team_id: second.id }];
    return new Response(JSON.stringify(payload));
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  render(<QueryClientProvider client={client}><NoticeProvider><TeamOverviewPage /></NoticeProvider></QueryClientProvider>);
  await waitFor(() => expect(delayed.size).toBe(3));
  act(() => useWorkspace.getState().setActiveTeam(second.id));
  await screen.findByRole("heading", { name: second.name });
  await screen.findByRole("heading", { name: newProject.name });
  await waitFor(() => expect(Array.from(screen.getByRole("region", { name: "团队概要" }).querySelectorAll("dd")).map(value => value.textContent)).toEqual(["1", "1", "1"]));
  expect(signals).toHaveLength(3);
  expect(signals.every(signal => signal.aborted)).toBe(true);
  await act(async () => {
    delayed.get("/api/me/team")!(new Response(JSON.stringify(team)));
    delayed.get("/api/projects")!(new Response(JSON.stringify([project("old", "2026-10-01T00:00:00Z")])));
    delayed.get("/api/project-sets")!(new Response(JSON.stringify([set])));
  });
  expect(screen.queryByRole("heading", { name: team.name })).toBeNull();
  expect(screen.queryByRole("heading", { name: "第 old 话" })).toBeNull();
  expect(screen.getByRole("heading", { name: second.name })).toBeTruthy();
  expect(screen.getByRole("heading", { name: newProject.name })).toBeTruthy();
  expect(useWorkspace.getState().activeTeamId).toBe(second.id);
});

it("shows an empty team entry without requesting a member list or inventing statistics", () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("Unexpected request"));
  setup({ team: null });
  expect(screen.getByText("尚未加入团队")).toBeTruthy();
  expect(screen.getByRole("button", { name: "建立团队" })).toBeTruthy();
  expect(screen.queryByRole("region", { name: "团队概要" })).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

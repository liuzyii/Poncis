import { StrictMode, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace } from "../lib/store";
import type { ExportListItem, Project, ProjectDetail, User } from "../lib/types";
import { ExportsPage } from "./exports";

const router = vi.hoisted(() => ({ projectId: "101", navigate: vi.fn() }));
vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectId: router.projectId }),
  useNavigate: () => router.navigate,
  Link: ({ to, params, children, ...props }: { to: string; params?: Record<string, string>; children: ReactNode }) =>
    <a {...props} href={Object.entries(params || {}).reduce((url, [key, value]) => url.replace(`$${key}`, value), to)}>{children}</a>,
}));

const account = (id = "601", admin = false): User => ({ id, name: "测试成员", email: `${id}@example.invalid`, admin, disabled: false, is_placeholder: false });
const chapter: Project = { id: "101", team_id: "301", project_set_id: "201", name: "第十话", description: "", source_language: "ja", status: "active", created_at: "2026-10-11T08:00:00Z", version: 1 };
const secondChapter: Project = { ...chapter, id: "102", name: "第十一话" };
const detail = (project: Project, permissions: string[]): ProjectDetail => ({ project, permissions });
const exportItem = (changes: Partial<ExportListItem> = {}): ExportListItem => ({
  queued_at: "2026-10-11T09:00:00Z",
  id: "801", project_id: "101", project_name: "第十话", project_set_name: "合成作品", created_by: "601", created_by_name: "创建成员",
  mode: "draft", format: "zip", status: "succeeded",
  artifact_asset_id: "901", artifact_name: "第十话.zip", size_bytes: 2048, available: true, ...changes,
});
const json = (value: unknown, status = 200, nextCursor?: string) => new Response(JSON.stringify(value), {
  status, headers: nextCursor ? { "X-Next-Cursor": nextCursor } : undefined,
});
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}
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
  sessionStorage.clear(); localStorage.clear(); useWorkspace.getState().reset();
  useWorkspace.getState().setUser(account()); useWorkspace.getState().setActiveTeam("301");
  router.projectId = "101"; router.navigate.mockReset();
});
afterEach(() => vi.restoreAllMocks());

type Handler = (url: URL, options: RequestInit | undefined) => Response | Promise<Response> | undefined;
function mount({ records = [exportItem()], permissions = ["project.read", "file.read", "file.export"], handler, strict = false }: {
  records?: ExportListItem[]; permissions?: string[]; handler?: Handler; strict?: boolean;
} = {}) {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    const url = new URL(String(path), location.origin), custom = handler?.(url, options);
    if (custom !== undefined) return custom;
    if (url.pathname === "/api/projects/101") return json(detail(chapter, permissions));
    if (url.pathname === "/api/projects/102") return json(detail(secondChapter, permissions));
    if (/^\/api\/projects\/\d+\/exports$/.test(url.pathname)) return json(records);
    throw new Error(`Unexpected request: ${options?.method || "GET"} ${url.pathname}${url.search}`);
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  const page = <QueryClientProvider client={client}><NoticeProvider><ExportsPage /></NoticeProvider></QueryClientProvider>;
  const view = render(strict ? <StrictMode>{page}</StrictMode> : page);
  return { ...view, fetch, client };
}
function exportRow(artifactName: string) {
  return screen.getByText(artifactName).closest<HTMLElement>("tr, [role='row']")!;
}
const requests = (fetch: ReturnType<typeof mount>["fetch"], pathname: string) =>
  fetch.mock.calls.filter(([path]) => new URL(String(path), location.origin).pathname === pathname);

it("finishes a teamless account's direct project export visit with its authorization result instead of loading forever", async () => {
  useWorkspace.getState().setActiveTeam("");
  const { fetch } = mount({ handler: url => url.pathname === "/api/projects/101"
    ? json({ error: { code: "forbidden", message: "Not a team member" } }, 403) : undefined });
  await screen.findByText("当前账号没有这项操作的权限。");
  expect(screen.queryByRole("button", { name: "创建导出" })).toBeNull();
  expect(screen.queryByText("第十话.zip")).toBeNull();
  expect(requests(fetch, "/api/projects/101")).toHaveLength(1);
  expect(requests(fetch, "/api/projects/101/exports")).toHaveLength(0);
  expect(useWorkspace.getState().activeTeamId).toBe("");
});

it("reads the project's shared export history from the server even with an empty local task history", async () => {
  const { fetch } = mount({ records: [exportItem({ created_by: "602", created_by_name: "另一成员", format: "labelplus", artifact_name: "第十话.txt", mode: "proofread_only" })] });
  await screen.findByText("第十话.txt");
    const row = exportRow("第十话.txt");
  expect(row.textContent).toContain("另一成员");
  expect(within(row).getByText("txt")).toBeTruthy();
  expect(row.textContent).not.toContain("LabelPlus");
  expect(row.textContent).toContain("已校对译文");
  expect(within(screen.getByRole("table", { name: "导出记录" })).getAllByRole("columnheader").map(header => header.textContent))
    .toEqual(["文件", "创建人", "格式", "大小", "状态", "操作"]);
  expect(row.textContent).toContain("2 KiB");
  expect(row.textContent).toContain("已完成");
  expect(within(row).getByText(/2026/).getAttribute("datetime")).toBe("2026-10-11T09:00:00Z");
  const history = requests(fetch, "/api/projects/101/exports");
  expect(history).toHaveLength(1);
  expect(new URL(String(history[0][0]), location.origin).searchParams.get("limit")).toBe("50");
  expect(screen.getByRole("link", { name: "第十话" }).getAttribute("href")).toBe("/projects/101");
  expect(screen.queryByRole("combobox")).toBeNull();
  expect(requests(fetch, "/api/projects")).toHaveLength(0);
  expect(requests(fetch, "/api/project-sets")).toHaveLength(0);
  expect(fetch.mock.calls.some(([path]) => /^\/api\/exports\//.test(String(path)))).toBe(false);
});

it("lets a reader download other members' available artifacts without exposing their management actions", async () => {
  const ready = exportItem({ created_by: "602", created_by_name: "另一成员" }),
    waiting = exportItem({ id: "802", created_by: "602", status: "running", available: false, artifact_asset_id: null, artifact_name: "生成中.zip", size_bytes: null }),
    expired = exportItem({ id: "803", created_by: "602", available: false, artifact_name: "已失效.zip" }),
    missingAsset = exportItem({ id: "804", created_by: "602", artifact_asset_id: null, artifact_name: "无文件.zip" });
  const clicked: HTMLAnchorElement[] = [], click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function(this: HTMLAnchorElement) {
    clicked.push(this);
    expect(this.isConnected).toBe(true);
    expect(this.getAttribute("target")).toBeNull();
    expect(this.href).toBe("https://storage.example.invalid/reader.zip");
  });
  const { fetch } = mount({ records: [ready, waiting, expired, missingAsset], permissions: ["project.read", "file.read"],
    handler: url => url.pathname === "/api/assets/901/access" ? json({ url: "https://storage.example.invalid/reader.zip", expires_at: "2026-10-12T00:00:00Z" }) : undefined });
  await screen.findByText("第十话.zip");
  const downloadable = within(exportRow("第十话.zip")).getByRole("button", { name: /下载/ });
  expect((downloadable as HTMLButtonElement).disabled).toBe(false);
  for (const artifact of ["生成中.zip", "已失效.zip", "无文件.zip"]) {
    const download = within(exportRow(artifact)).queryByRole("button", { name: /下载/ });
    expect(!download || (download as HTMLButtonElement).disabled).toBe(true);
  }
  expect(screen.queryByRole("button", { name: /删除/ })).toBeNull();
  expect(screen.queryByRole("button", { name: /取消导出/ })).toBeNull();
  expect(requests(fetch, "/api/projects/101")).toHaveLength(1);
  fireEvent.click(downloadable);
  await waitFor(() => expect(click).toHaveBeenCalledOnce());
  expect(clicked[0].isConnected).toBe(false);
  const signing = requests(fetch, "/api/assets/901/access");
  expect(signing).toHaveLength(1);
  expect(new URL(String(signing[0][0]), location.origin).searchParams.get("variant")).toBe("download");
  expect(fetch.mock.calls.every(([, options]) => options?.method === "GET")).toBe(true);
  expect((screen.getByRole("button", { name: "新建导出" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "新建导出" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(requests(fetch, "/api/projects/101/exports").every(([, options]) => options?.method === "GET")).toBe(true);
});

it.each(["account", "team"] as const)("does not download a late artifact URL after the active %s changes", async changed => {
  const signing = deferred<Response>(), click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  const { fetch } = mount({ handler: url => url.pathname === "/api/assets/901/access" ? signing.promise : undefined });
  await screen.findByText("第十话.zip");
  fireEvent.click(within(exportRow("第十话.zip")).getByRole("button", { name: /下载/ }));
  await waitFor(() => expect(requests(fetch, "/api/assets/901/access")).toHaveLength(1));
  act(() => {
    if (changed === "account") { useWorkspace.getState().setUser(account("603")); useWorkspace.getState().setActiveTeam("301"); }
    else useWorkspace.getState().setActiveTeam("302");
  });
  await act(async () => signing.resolve(json({ url: "https://storage.example.invalid/stale.zip", expires_at: "2026-10-12T00:00:00Z" })));
  expect(click).not.toHaveBeenCalled();
});

it("keeps pagination bounded to the server cursor instead of loading every page upfront", async () => {
  const { fetch } = mount({ handler: url => url.pathname === "/api/projects/101/exports"
    ? url.searchParams.get("after") === "next:801"
      ? json([exportItem({ id: "802", artifact_name: "较早.zip" })])
      : json([exportItem({ artifact_name: "最新.zip" })], 200, "next:801")
    : undefined });
  await screen.findByText("最新.zip");
  expect(requests(fetch, "/api/projects/101/exports")).toHaveLength(1);
  fireEvent.click(screen.getByRole("button", { name: "下一页" }));
  await screen.findByText("较早.zip");
  expect(screen.queryByText("最新.zip")).toBeNull();
  const pages = requests(fetch, "/api/projects/101/exports");
  expect(pages).toHaveLength(2);
  expect(new URL(String(pages[1][0]), location.origin).searchParams.get("after")).toBe("next:801");
  expect(new URL(String(pages[1][0]), location.origin).searchParams.get("limit")).toBe("50");
  expect((screen.getByRole("button", { name: "下一页" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "上一页" }));
  await screen.findByText("最新.zip");
});

it("cancels the previous project's pending history query and hides its late response when switching project and team", async () => {
  const old = deferred<Response>(), otherChapter: Project = { ...chapter, id: "103", team_id: "302", name: "另一团队项目" };
  const { fetch } = mount({ handler: url => {
    if (url.pathname === "/api/projects/101/exports") return old.promise;
    if (url.pathname === "/api/projects/103/exports") return json([exportItem({ id: "803", project_id: "103", project_name: otherChapter.name, artifact_name: "新团队.zip" })]);
    if (url.pathname === "/api/projects/103") return json(detail(otherChapter, ["project.read", "file.read"]));
    return undefined;
  } });
  await waitFor(() => expect(requests(fetch, "/api/projects/101/exports")).toHaveLength(1));
  const oldSignal = requests(fetch, "/api/projects/101/exports")[0][1]?.signal;
  expect(oldSignal?.aborted).toBe(false);
  act(() => { router.projectId = "103"; useWorkspace.getState().setActiveTeam("302"); });
  await screen.findByText("新团队.zip");
  expect(oldSignal?.aborted).toBe(true);
  await act(async () => old.resolve(json([exportItem({ artifact_name: "旧团队.zip" })])));
  expect(screen.queryByText("旧团队.zip")).toBeNull();
  expect(screen.getByText("新团队.zip")).toBeTruthy();
});

it("uses the current project route directly without a project filter or chooser", async () => {
  router.projectId = "102";
  const { fetch } = mount({ records: [exportItem({ project_id: "102", artifact_name: "第十一话.zip" })] });
  await screen.findByText("第十一话.zip");
  expect(requests(fetch, "/api/projects/101/exports")).toHaveLength(0);
  const first = requests(fetch, "/api/projects/102/exports")[0];
  expect(new URL(String(first[0]), location.origin).searchParams.has("project_id")).toBe(false);
  expect(screen.getByRole("link", { name: "第十一话" }).getAttribute("href")).toBe("/projects/102");
  fireEvent.click(screen.getByRole("button", { name: "新建导出" }));
  const dialog = await screen.findByRole("dialog", { name: "导出文件" });
  expect(within(dialog).getAllByRole("combobox")).toHaveLength(2);
  expect(within(dialog).queryByRole("combobox", { name: "导出项目" })).toBeNull();
});

it("does not read export records when project details lack file read permission", async () => {
  const { fetch } = mount({ permissions: ["project.read"] });
  await screen.findByText("当前账号没有这项操作的权限。");
  expect(requests(fetch, "/api/projects/101/exports")).toHaveLength(0);
  expect(screen.queryByRole("button", { name: "新建导出" })).toBeNull();
  expect(screen.queryByText("第十话.zip")).toBeNull();
});

it("does not reuse the old team's project history while a different team is active", async () => {
  const { fetch } = mount();
  await screen.findByText("第十话.zip");
  act(() => useWorkspace.getState().setActiveTeam("302"));
  await screen.findByText("当前账号没有这项操作的权限。");
  expect(screen.queryByText("第十话.zip")).toBeNull();
  expect(screen.queryByRole("button", { name: "新建导出" })).toBeNull();
  expect(requests(fetch, "/api/projects/101/exports")).toHaveLength(1);
});

it("shows an inaccessible project as an error without reading its export history", async () => {
  router.projectId = "999";
  const denied = () => json({ error: { code: "forbidden", message: "没有项目权限" } }, 403);
  const { fetch } = mount({ handler: url => url.pathname === "/api/projects/999" ? denied() : undefined });
  await screen.findByText("当前账号没有这项操作的权限。");
  expect(requests(fetch, "/api/projects/999/exports")).toHaveLength(0);
  expect(screen.queryByText("暂无导出记录")).toBeNull();
});

it("hides cancellation after export permission is revoked while retaining deletion of own non-running tasks", async () => {
  const { fetch } = mount({ permissions: ["project.read", "file.read"], records: [
    exportItem({ status: "running", artifact_name: "待生成.zip", available: false, artifact_asset_id: null }),
    exportItem({ id: "802", artifact_name: "已失效.zip", available: false }),
  ] });
  await screen.findByText("已失效.zip");
  await waitFor(() => expect(requests(fetch, "/api/projects/101")).toHaveLength(1));
  expect(screen.queryByRole("button", { name: "取消导出" })).toBeNull();
  const expired = exportRow("已失效.zip");
  expect(within(expired).getByRole("button", { name: "删除任务" })).toBeTruthy();
  expect(within(expired).getByText("文件已移除")).toBeTruthy();
  fireEvent.click(within(expired).getByRole("button", { name: "删除任务" }));
  expect(await screen.findByRole("dialog", { name: "删除任务？" })).toBeTruthy();
  expect(requests(fetch, "/api/exports/802").filter(([, options]) => options?.method === "DELETE")).toHaveLength(0);
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(fetch.mock.calls.every(([, options]) => options?.method === "GET")).toBe(true);
});

it("allows a site administrator with project export permission to manage another creator's export", async () => {
  useWorkspace.getState().setUser(account("601", true));
  mount({ records: [exportItem({ created_by: "602", created_by_name: "另一成员" }), exportItem({ id: "802", created_by: "602", status: "running", available: false, artifact_asset_id: null, artifact_name: "待生成.zip" })] });
  await screen.findAllByRole("button", { name: "删除任务" });
  expect(screen.getByRole("button", { name: "取消导出" })).toBeTruthy();
});

it.each(["success", "failure"] as const)("requires deletion confirmation, refreshes success and retains a failed deletion: %s", async outcome => {
  let records = [exportItem()], deletes = 0;
  const { fetch } = mount({ handler: (url, options) => {
    if (url.pathname === "/api/projects/101/exports") return json(records);
    if (url.pathname === "/api/exports/801" && options?.method === "DELETE") {
      deletes++;
      if (outcome === "failure") return json({ error: { code: "remove_failed", message: "删除未完成，请重试。" } }, 400);
      records = []; return new Response(null, { status: 204 });
    }
    return undefined;
  } });
  await screen.findByText("第十话.zip");
  fireEvent.click(await screen.findByRole("button", { name: "删除任务" }));
  const dialog = await screen.findByRole("dialog", { name: "删除任务？" });
  expect(deletes).toBe(0);
  fireEvent.click(within(dialog).getByRole("button", { name: "确认删除" }));
  if (outcome === "failure") {
    await within(dialog).findByText("删除未完成，请重试。");
    expect(within(dialog).getByText("第十话.zip")).toBeTruthy();
    expect((within(dialog).getByRole("button", { name: "确认删除" }) as HTMLButtonElement).disabled).toBe(false);
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByText("第十话.zip")).toBeTruthy();
  } else {
    await screen.findByText("暂无导出记录");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByText("第十话.zip")).toBeNull();
    expect(requests(fetch, "/api/projects/101/exports").length).toBeGreaterThan(1);
  }
  expect(deletes).toBe(1);
});

it("lets the creator cancel their pending export after checking its project export permission", async () => {
  let status: ExportListItem["status"] = "running";
  const { fetch } = mount({ permissions: ["project.read", "file.read", "file.export"], handler: (url, options) => {
    if (url.pathname === "/api/projects/101/exports") return json([exportItem({ status, artifact_name: "待生成.zip", available: false, artifact_asset_id: null, size_bytes: null })]);
    if (url.pathname === "/api/exports/801/cancel" && options?.method === "POST") { status = "cancelled"; return new Response(null, { status: 204 }); }
    return undefined;
  } });
  fireEvent.click(await screen.findByRole("button", { name: "取消导出" }));
  await screen.findByText("已取消");
  expect(requests(fetch, "/api/exports/801/cancel")).toHaveLength(1);
  expect(requests(fetch, "/api/projects/101")).toHaveLength(1);
  expect(screen.queryByRole("button", { name: "取消导出" })).toBeNull();
});

it("creates a server export in StrictMode using only format and mode and then refreshes server history", async () => {
  router.projectId = "101";
  let created = false;
  const { fetch } = mount({ strict: true, handler: (url, options) => {
    if (url.pathname === "/api/projects/101/exports" && options?.method === "POST") { created = true; return json({ task_id: "805" }, 202); }
    if (url.pathname === "/api/projects/101/exports") return json(created ? [exportItem({ id: "805", status: "queued", artifact_name: "新导出.zip", available: false, artifact_asset_id: null, size_bytes: null })] : []);
    return undefined;
  } });
  const create = await screen.findByRole("button", { name: "新建导出" });
  await waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(create);
  const dialog = await screen.findByRole("dialog", { name: "导出文件" }), user = userEvent.setup();
  for (const name of ["导出格式", "译文"]) {
    within(dialog).getByRole("combobox", { name }).focus();
    await user.keyboard("{Enter}");
    await screen.findByRole("listbox");
    await user.keyboard("{End}{Enter}");
  }
  fireEvent.click(within(dialog).getByRole("button", { name: "创建导出" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "导出文件" })).toBeNull());
  await screen.findByText("新导出.zip");
  const commands = requests(fetch, "/api/projects/101/exports").filter(([, options]) => options?.method === "POST");
  expect(commands).toHaveLength(1);
  expect(JSON.parse(commands[0][1]?.body as string)).toEqual({ format: "labelplus", mode: "proofread_only" });
  expect(new Headers(commands[0][1]?.headers).get("Idempotency-Key")).toBeNull();
  expect(requests(fetch, "/api/projects/101/exports").length).toBeGreaterThan(1);
});

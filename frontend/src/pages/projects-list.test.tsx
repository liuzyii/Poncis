import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace } from "../lib/store";
import type { Progress, ProjectDetail, ProjectFile } from "../lib/types";
import { ProjectPage } from "./projects";

const navigate = vi.hoisted(() => vi.fn());
const route = vi.hoisted(() => ({ projectId: "101" }));
const collaboration = vi.hoisted(() => vi.fn(() => true));
vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectId: route.projectId }), useNavigate: () => navigate,
  Link: ({ to, params, search, children, ...props }: any) => <a {...props} href={Object.entries(params || {}).reduce(
    (url, [key, value]) => url.replace(`$${key}`, String(value)), to) + (search ? `?${new URLSearchParams(search)}` : "")}>{children}</a>,
}));
vi.mock("../lib/queries", async importOriginal => ({ ...await importOriginal<typeof import("../lib/queries")>(), useCollaboration: collaboration }));
vi.mock("../components/file-preview", () => ({ FilePreview: ({ file, index }: { file: ProjectFile; index: number }) => <div data-testid={`preview-${file.id}`}>{index + 1} · {file.display_name}</div> }));
vi.mock("../components/tasks", async importOriginal => ({ ...await importOriginal<typeof import("../components/tasks")>(), PrefillButton: () => null, TasksPanel: () => null, ExportDialog: () => null }));

const chapter: ProjectDetail = {
  project: { id: "101", project_set_id: "201", team_id: "301", name: "第340话", description: "", source_language: "ja", tags: [], status: "active", created_at: "", version: 1 },
  targets: [{ id: "701", project_id: "101", language_code: "zh-TW", description: "", version: 1 }],
  permissions: ["project.read", "file.read", "file.edit"],
};
const page: ProjectFile = { id: "401", project_id: "101", parent_id: null, name: "i-0005.jpg", display_name: "i-0005", kind: "image", order_key: 0, active_version_id: "501", archived: false, version: 1 };
const pages: ProjectFile[] = [
  { ...page, id: "402", name: "i-0006.jpg", display_name: "i-0006", order_key: 3 },
  { ...page, id: "403", name: "archived.jpg", display_name: "archived", order_key: 4, archived: true },
  { ...page, id: "404", name: "notes.pdf", display_name: "notes", order_key: 20, kind: "attachment" },
  { ...page, id: "405", name: "i-0008.jpg", display_name: "i-0008", order_key: 10, active_version_id: null },
  { ...page, id: "406", name: "lines.txt", display_name: "lines", order_key: 5, kind: "text" },
  page,
];
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
beforeEach(() => {
  sessionStorage.clear();useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "601", name: "成员", email: "member@example.invalid", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam("301");navigate.mockReset();collaboration.mockClear();
  route.projectId = "101";
});
afterEach(() => vi.restoreAllMocks());

function mount({ detail = chapter, files = pages, fileProgress = () => Promise.resolve(json({ required_count: 0, translated_count: 0, selected_count: 0 })) }: {
  detail?: ProjectDetail;
  files?: ProjectFile[];
  fileProgress?: (fileId: string) => Promise<Response>;
} = {}) {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path) => {
    const route = String(path);
    if (route === "/api/projects/101") return json(detail);
    if (route.startsWith("/api/projects/101/files?")) return json(files);
    if (route.startsWith("/api/projects/101/progress?")) {
      const fileId = new URL(route, location.origin).searchParams.get("scope_file_id");
      return fileId ? fileProgress(fileId) : json({ required_count: 0, translated_count: 0, selected_count: 0 });
    }
    throw new Error(`Unexpected request: ${route}`);
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  const view = render(<QueryClientProvider client={client}><NoticeProvider><ProjectPage /></NoticeProvider></QueryClientProvider>);
  return { ...view, fetch, client };
}
async function openList() {
  const button = await screen.findByRole("button", { name: "文件列表" });
  fireEvent.click(button);
  return screen.getByRole("table", { name: "项目页面" });
}
it("closes the previous project's file dialog when the project route changes", async () => {
  const { client, rerender } = mount();
  const table = await openList();
  fireEvent.click(within(table).getByRole("button", { name: "管理 i-0005" }));
  expect(screen.getByRole("dialog", { name: "文件设置" })).toBeTruthy();
  act(() => {
    client.setQueryData(["project", "102"], { ...chapter, project: { ...chapter.project, id: "102", name: "另一话" },
      targets: [{ ...chapter.targets[0], id: "702", project_id: "102" }] });
    client.setQueryData(["files", "102"], []);
    client.setQueryData(["progress", "102", "702"], { required_count: 0, translated_count: 0, selected_count: 0 });
    route.projectId = "102";
  });
  rerender(<QueryClientProvider client={client}><NoticeProvider><ProjectPage /></NoticeProvider></QueryClientProvider>);
  expect(screen.getByRole("heading", { name: "另一话" })).toBeTruthy();
  expect(screen.queryByRole("dialog")).toBeNull();
});
it("keeps archived exports, overview and explicit page deletion while blocking upload, rename and automation", async () => {
  const { fetch } = mount({ detail: { ...chapter, project: { ...chapter.project, status: "archived" },
    permissions: [...chapter.permissions, "file.export", "translation.prefill", "source.edit", "project.manage"] } });
  const table = await openList();
  expect((screen.getByRole("button", { name: "上传" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByRole("link", { name: "导出" }).getAttribute("href")).toBe("/projects/101/exports");
  expect(screen.getByRole("link", { name: "概况" }).getAttribute("href")).toBe("/projects/101/settings");
  expect(screen.queryByRole("button", { name: "自动化" })).toBeNull();
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["jpg"], "new.jpg", { type: "image/jpeg" })] } });
  fireEvent.click(within(table).getByRole("button", { name: "管理 i-0005" }));
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(screen.getByLabelText("显示名称").closest("form")!);
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  expect((screen.getByRole("button", { name: "确认删除" }) as HTMLButtonElement).disabled).toBe(false);
  expect(fetch.mock.calls.every(([, options]) => !options?.method || options.method === "GET")).toBe(true);
});
it("hides cached project controls and files after access is revoked",async()=>{
 const {client,fetch}=mount();
 await screen.findByRole("heading",{name:"第340话"});
 fetch.mockImplementation(async()=>json({error:{code:"forbidden",message:"权限不足"}},403));
 await act(async()=>{await client.refetchQueries({queryKey:["project","101"],exact:true});});
 await waitFor(()=>expect(screen.queryByRole("heading",{name:"第340话"})).toBeNull());
 expect(screen.queryByRole("button",{name:"上传"})).toBeNull();
 expect(screen.queryByTestId("preview-401")).toBeNull();
 expect(screen.getByText("当前账号没有这项操作的权限。")).toBeTruthy();
});

it("keeps realtime collaboration active while leaving the title clear and grouping operations with file controls", async () => {
  mount({ detail: { ...chapter, project_set: { id: "201", team_id: "301", name: "示例作品", description: "", source_language: "ja", target_language: "zh-TW", version: 1 } } });
  const heading = await screen.findByRole("heading", { name: "第340话" });
  const header = heading.closest("header")!;
  expect(within(header).queryByRole("link")).toBeNull();
  expect(within(header).queryByRole("button")).toBeNull();
  const actions = screen.getByRole("group", { name: "页面操作" });
  const settings = within(actions).getByRole("link", { name: "概况" });
  expect(settings.getAttribute("href")).toBe("/projects/101/settings");
  expect(within(actions).getByRole("link", { name: "导出" }).closest(".project-actions")).toBe(actions);
  expect(within(actions).getByRole("link", { name: "导出" }).getAttribute("href")).toBe("/projects/101/exports");
  const search = screen.getByRole("searchbox", { name: "搜索页面" });
  expect(actions.closest(".file-toolbar")).toBe(search.closest(".file-toolbar"));
  expect(actions.compareDocumentPosition(search) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
  expect(screen.getByRole("link", { name: "示例作品" }).getAttribute("href")).toBe("/project-sets/201");
  expect(screen.queryByText("协作已连接")).toBeNull();
  expect(screen.queryByText("工作空间")).toBeNull();
  expect(collaboration).toHaveBeenCalledWith("101");
});

it("uses bigint IDs to break equal page order and hides descendants of archived folders", async () => {
  const folder = { ...page, id: "800", kind: "folder" as const, archived: true, active_version_id: null };
  mount({ files: [
    { ...page, id: "9007199254740993", name: "a.jpg", display_name: "a", order_key: 1 },
    { ...page, id: "9007199254740992", name: "z.jpg", display_name: "z", order_key: 1 },
    folder, { ...page, id: "801", name: "hidden.jpg", display_name: "hidden", parent_id: folder.id },
  ] });
  await screen.findByTestId("preview-9007199254740992");
  expect(screen.getByTestId("preview-9007199254740992").textContent).toBe("1 · z");
  expect(screen.getByTestId("preview-9007199254740993").textContent).toBe("2 · a");
  expect(screen.queryByText(/hidden.jpg/)).toBeNull();
});
function row(table: HTMLElement, name: string) {
  return within(table).getByRole("button", { name }).closest<HTMLElement>('[role="row"]')!;
}
function cells(table: HTMLElement, name: string) {
  return within(row(table, name)).getAllByRole("cell").map(cell => cell.textContent);
}

it("shows page order, filename and current translation/proofread counts without thumbnail or repeated metadata", async () => {
  const values: Record<string, Progress> = {
    "401": { required_count: 5, translated_count: 2, selected_count: 1 },
    "402": { required_count: 5, translated_count: 5, selected_count: 5 },
    "406": { required_count: 2, translated_count: 1, selected_count: 0 },
  };
  const { fetch } = mount({ fileProgress: fileId => Promise.resolve(json(values[fileId])) });
  const table = await openList();
  expect(within(table).getAllByRole("columnheader").map(header => header.textContent)).toEqual(["页序", "文件名", "翻译", "校对", "操作"]);
  await waitFor(() => expect(cells(table, "i-0005").slice(0, 4)).toEqual(["01", "i-0005", "2 / 5", "1 / 5"]));
  expect(cells(table, "i-0006").slice(0, 4)).toEqual(["02", "i-0006", "5 / 5", "5 / 5"]);
  expect(cells(table, "lines").slice(0, 4)).toEqual(["03", "lines", "1 / 2", "0 / 2"]);
  expect(cells(table, "i-0008").slice(0, 4)).toEqual(["04", "i-0008", "—", "—"]);
  expect(cells(table, "notes").slice(0, 4)).toEqual(["05", "notes", "—", "—"]);
  expect(within(table).queryByRole("img")).toBeNull();
  for (const text of ["类型", "原稿", "已有原稿", "点击进入翻译工作台", "archived.jpg"]) expect(within(table).queryByText(text)).toBeNull();
  const scoped = fetch.mock.calls.map(([path]) => new URL(String(path), location.origin)).filter(url => url.searchParams.has("scope_file_id"));
  expect(scoped.map(url => url.searchParams.get("scope_file_id")).sort()).toEqual(["401", "402", "406"]);
  expect(scoped.every(url => url.searchParams.get("target_id") === "701")).toBe(true);
  fireEvent.click(within(table).getByRole("button", { name: "i-0006" }));
  expect(navigate).toHaveBeenCalledWith({ to: "/projects/$projectId/files/$fileId", params: { projectId: "101", fileId: "402" } });
  expect(within(table).getByRole("button", { name: "管理 i-0006" })).toBeTruthy();
});

it("keeps page numbers stable in list and grid when searching instead of renumbering the result", async () => {
  mount();const table = await openList();
  fireEvent.change(screen.getByRole("searchbox", { name: "搜索页面" }), { target: { value: "i-0006" } });
  expect(within(table).getAllByRole("row")).toHaveLength(2);
  expect(cells(table, "i-0006")[0]).toBe("02");
  fireEvent.click(screen.getByRole("button", { name: "图片网格" }));
  expect(screen.getByTestId("preview-402").textContent).toBe("2 · i-0006");
});

it("does not show a fabricated zero while progress is loading and uses the editor's same scoped cache", async () => {
  let finish!: (response: Response) => void;
  const { client } = mount({ files: [page], fileProgress: () => new Promise(resolve => { finish = resolve; }) });
  const table = await openList();
  await waitFor(() => expect(finish).toBeDefined());
  expect(cells(table, page.display_name).slice(2, 4)).toEqual(["—", "—"]);
  await act(async () => finish(json({ required_count: 0, translated_count: 0, selected_count: 0, pending_recognition_count: 1 })));
  await waitFor(() => expect(cells(table, page.display_name).slice(2, 4)).toEqual(["待识别", "0 / 0"]));
  await act(async () => client.setQueryData(["progress", "101", "701", "401"], { required_count: 0, translated_count: 0, selected_count: 0, pending_recognition_count: 0 }));
  await waitFor(() => expect(cells(table, page.display_name).slice(2, 4)).toEqual(["0 / 0", "0 / 0"]));
});

it.each([true, false])("keeps reader management hidden with target=%s and only fetches progress for an available target", async (hasTarget) => {
  const { fetch } = mount({ detail: { ...chapter, targets: hasTarget ? chapter.targets : [], permissions: ["project.read", "file.read"] }, files: [page] });
  const table = await openList();
  await waitFor(() => expect(cells(table, page.display_name).slice(2, 4)).toEqual(hasTarget ? ["0 / 0", "0 / 0"] : ["—", "—"]));
  expect(within(table).queryByRole("button", { name: /管理/ })).toBeNull();
  expect(fetch.mock.calls.some(([path]) => String(path).includes("scope_file_id"))).toBe(hasTarget);
});

it("reports a failed progress read without hiding the filename or turning it into completed zero", async () => {
  mount({ files: [page], fileProgress: () => Promise.resolve(json({ error: { message: "暂时不可用" } }, 500)) });
  const table = await openList();
  await waitFor(() => expect(cells(table, page.display_name).slice(2, 4)).toEqual(["未能读取", "未能读取"]));
  expect(within(table).getByRole("button", { name: page.display_name })).toBeTruthy();
});

it("displays and searches the editable name independently of the real filename",async()=>{
 mount({files:[{...page,display_name:"自定义.封面"}]});
 const table=await openList();
 expect(within(table).getByRole("button",{name:"自定义.封面"})).toBeTruthy();
 expect(within(table).queryByText(page.name)).toBeNull();
 fireEvent.change(screen.getByRole("searchbox",{name:"搜索页面"}),{target:{value:"封面"}});
 expect(within(table).getByRole("button",{name:"自定义.封面"})).toBeTruthy();
 fireEvent.change(screen.getByRole("searchbox",{name:"搜索页面"}),{target:{value:"i-0005"}});
 expect(screen.queryByRole("button",{name:"自定义.封面"})).toBeNull();
});

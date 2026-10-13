import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Progress, ProjectDetail, ProjectFile, ProjectSet } from "../lib/types";
import { useWorkspace } from "../lib/store";
import { NoticeProvider } from "../components/ui";
import { ProjectPage, ProjectsPage } from "./projects";
import { ProjectSetsPage } from "./project-sets";

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectId: "101" }), useNavigate: () => navigate,
  Link: ({ to, params, search, children, ...props }: any) => <a {...props} href={Object.entries(params || {}).reduce((url, [key, value]) => url.replace(`$${key}`, String(value)), to) + (search ? `?${new URLSearchParams(search)}` : "")}>{children}</a>,
}));
vi.mock("../lib/queries", async importOriginal => ({ ...await importOriginal<typeof import("../lib/queries")>(), useCollaboration: () => false }));
vi.mock("../components/file-preview", () => ({ FilePreview: ({ file }: { file: ProjectFile }) => <div>{file.display_name}</div> }));
vi.mock("../components/tasks", async importOriginal => ({ ...await importOriginal<typeof import("../components/tasks")>(), PrefillButton: () => null, TasksPanel: () => null, ExportDialog: () => null }));

const work: ProjectSet = { id: "201", team_id: "301", name: "示例作品", description: "", source_language: "ja", target_language: "zh-TW", version: 1 };
const chapter: ProjectDetail = {
  project: { id: "101", project_set_id: work.id, team_id: work.team_id, name: "第340话", description: "", source_language: "ja", tags: [], status: "active", created_at: "", version: 1 },
  project_set: work, targets: [], permissions: ["project.read", "file.read", "file.edit", "source.edit"],
};
const existing: ProjectFile = { id: "401", project_id: chapter.project.id, parent_id: null, name: "old.jpg", display_name: "old", kind: "image", order_key: 41, active_version_id: "501", archived: false, version: 2 };
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });

beforeEach(() => {
  sessionStorage.clear();useWorkspace.getState().reset();
  useWorkspace.getState().setUser({ id: "601", name: "成员", email: "member@example.invalid", admin: false, disabled: false, is_placeholder: false });
  useWorkspace.getState().setActiveTeam(work.team_id);navigate.mockReset();
});
afterEach(() => vi.restoreAllMocks());
function mount(content: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  return { ...render(<QueryClientProvider client={client}><NoticeProvider>{content}</NoticeProvider></QueryClientProvider>), client };
}
function requests(uploadAsset?: (raw: File) => Promise<Response>, initial = [existing], progress?: Progress) {
  const pages = [...initial];let assetId = 700, fileId = 800 + initial.length;
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    const route = String(path), method = options?.method || "GET";
    if (route === "/api/projects/101") return json(progress ? { ...chapter, targets: [{ id: "701", project_id: chapter.project.id, language_code: "zh-TW", description: "", version: 1 }] } : chapter);
    if (route.startsWith("/api/projects/101/files") && method === "GET") return json(pages);
    if (route === "/api/projects/101/files" && method === "POST") {
      const body = JSON.parse(options?.body as string);
      if (pages.some(page => page.name === body.name)) return json({ error: { message: "真实文件名重复" } }, 409);
      const page = { ...existing, ...body, display_name: body.name.slice(0, body.name.lastIndexOf(".")), id: String(fileId++), active_version_id: null, version: 1 };
      pages.push(page);return json(page);
    }
    if (route === "/api/projects/101/assets") {
      const raw = (options?.body as FormData).get("file") as File;
      return uploadAsset ? uploadAsset(raw) : json({ id: String(assetId++) });
    }
    if (/^\/api\/files\/\d+\/versions$/.test(route)) {
      const page = pages.find(page => page.id === route.split("/")[3])!;
      page.active_version_id = "901";page.version++;
      return json({ id: "901" });
    }
    if (/^\/api\/files\/\d+\?expected_version=\d+$/.test(route) && method === "DELETE") {
      const url = new URL(route, "http://localhost"), index = pages.findIndex(page => page.id === url.pathname.split("/")[3]);
      if (index < 0) return json({ error: { code: "not_found" } }, 404);
      if (pages[index].version !== Number(url.searchParams.get("expected_version")))
        return json({ error: { code: "conflict", message: "File version changed" } }, 409);
      pages.splice(index, 1);return new Response(null, { status: 204 });
    }
    if (route.startsWith("/api/projects/101/progress")) return json(progress || { required_count: 0, translated_count: 0, selected_count: 0 });
    throw new Error(`Unexpected request: ${method} ${route}`);
  });
}
async function select(files: File[]) {
  const input = await screen.findByLabelText("选择上传文件");
  fireEvent.change(input, { target: { files } });
}
it("uses the shared upload tooltip while retaining the multiple-file picker",async()=>{
  requests();mount(<ProjectPage/>);
  await screen.findByText("old");
  const button=screen.getByRole("button",{name:"上传"}),picker=screen.getByLabelText("选择上传文件") as HTMLInputElement;
  const tooltip=document.getElementById(button.getAttribute("aria-describedby")!);
  expect(tooltip?.getAttribute("role")).toBe("tooltip");
  expect(tooltip?.classList.contains("tooltip-text")).toBe(true);
  expect(tooltip?.textContent).toBe("可一次选择多个文件上传");
  expect(button.hasAttribute("title")).toBe(false);
  expect(picker.multiple).toBe(true);
  const open=vi.spyOn(picker,"click");
  fireEvent.click(button);
  expect(open).toHaveBeenCalledOnce();
});
it("aborts a pending upload and does not create a page version after changing accounts",async()=>{
 let finish!:(value:Response)=>void;
 const fetch=requests(()=>new Promise(resolve=>{finish=resolve;}));
 mount(<ProjectPage/>);
 await screen.findByText("old");
 await select([new File(["jpeg"],"page1.jpg",{type:"image/jpeg"})]);
 await waitFor(()=>expect(finish).toBeDefined());
 const assetRequest=fetch.mock.calls.find(([path])=>path==="/api/projects/101/assets")!;
 act(()=>useWorkspace.getState().setUser({id:"other",name:"新账号",email:"other@example.test",admin:false,disabled:false,is_placeholder:false}));
 expect((assetRequest[1]?.signal as AbortSignal).aborted).toBe(true);
 await act(async()=>finish(json({id:"777"})));
 expect(fetch.mock.calls.some(([path,options])=>String(path).includes("/versions")&&options?.method==="POST")).toBe(false);
 expect(screen.queryByText("1 个文件已放进项目。")).toBeNull();
});

it("shows successful count and current page while uploading natural page order after the greatest existing order", async () => {
  const pending = new Map<string, (response: Response) => void>();
  const fetch = requests(raw => raw.name === "page10.jpg" ? Promise.resolve(json({ id: "710" })) : new Promise(resolve => pending.set(raw.name, resolve)));
  mount(<ProjectPage />);
  await screen.findByText("old");
  await select([new File(["jpeg"], "page10.jpg", { type: "image/jpeg" }), new File(["jpeg"], "page2.jpg", { type: "image/jpeg" }), new File(["jpeg"], "page1.jpg")]);
  expect(await screen.findByText("正在上传 0 / 3 · page1")).toBeTruthy();
  expect((screen.getByRole("button", { name: "上传" }) as HTMLButtonElement).disabled).toBe(true);
  await waitFor(() => expect(pending.has("page1.jpg")).toBe(true));
  await act(async () => pending.get("page1.jpg")!(json({ id: "711" })));
  expect(await screen.findByText("正在上传 1 / 3 · page2")).toBeTruthy();
  await waitFor(() => expect(pending.has("page2.jpg")).toBe(true));
  await act(async () => pending.get("page2.jpg")!(json({ id: "712" })));
  await screen.findByText("3 个文件已放进项目。");
  const writes = fetch.mock.calls.filter(([path, options]) => path === "/api/projects/101/files" && options?.method === "POST").map(([, options]) => JSON.parse(options!.body as string));
  expect(writes).toEqual([
    { name: "page1.jpg", kind: "image", order_key: 42 }, { name: "page2.jpg", kind: "image", order_key: 43 }, { name: "page10.jpg", kind: "image", order_key: 44 },
  ]);
  expect(screen.queryByText(/正在上传/)).toBeNull();
  expect((screen.getByRole("button", { name: "上传" }) as HTMLButtonElement).disabled).toBe(false);
  expect(screen.getByLabelText("选择上传文件").getAttribute("value")).not.toBeTruthy();
});

it("continues after one upload fails and reports partial success with filenames instead of leaving a disabled control", async () => {
  const fetch = requests(raw => Promise.resolve(raw.name === "01-failed.jpg" ? json({ error: { message: "网络暂时不可用" } }, 500) : json({ id: "710" })), []);
  mount(<ProjectPage />);await screen.findByText("暂无文件");
  await select([new File(["jpeg"], "01-failed.jpg", { type: "image/jpeg" }), new File(["jpeg"], "02-good.jpg", { type: "image/jpeg" })]);
  expect(await screen.findByText(/已上传 1 \/ 2 个文件。未完成：/)).toBeTruthy();
  expect(screen.getByRole("alert").textContent).toContain("01-failed：服务出现错误，请稍后重试。");
  const writes = fetch.mock.calls.filter(([path, options]) => path === "/api/projects/101/files" && options?.method === "POST").map(([, options]) => JSON.parse(options!.body as string));
  expect(writes.map(body => body.name)).toEqual(["01-failed.jpg", "02-good.jpg"]);
  expect(writes.map(body => body.order_key)).toEqual([0, 1]);
  expect(fetch.mock.calls.some(([path]) => path === "/api/files/801/versions")).toBe(true);
  expect(screen.queryByText(/正在上传/)).toBeNull();
  expect(screen.getAllByRole("button", { name: "上传" }).every(button => !(button as HTMLButtonElement).disabled)).toBe(true);
});

it("removes a newly created empty page after its asset fails so the same name can be retried at the 256-page boundary", async () => {
  let attempts = 0;
  const initial = Array.from({ length: 255 }, (_, index) => ({ ...existing, id: String(10000 + index), name: `${index}.jpg`, display_name: String(index) }));
  const fetch = requests(() => Promise.resolve(++attempts === 1 ? json({ error: { message: "上传失败" } }, 500) : json({ id: "710" })), initial);
  mount(<ProjectPage />);await screen.findByText("254");
  const raw = new File(["image"], "new.jpg", { type: "image/jpeg" });
  await select([raw]);
  await screen.findByText(/已上传 0 \/ 1 个文件/);
  expect(fetch).toHaveBeenCalledWith("/api/files/1055?expected_version=1", expect.objectContaining({ method: "DELETE" }));
  await waitFor(() => expect(screen.queryByText("new")).toBeNull());
  await select([raw]);
  await screen.findByText("1 个文件已放进项目。");
  expect(screen.getByText("new")).toBeTruthy();
  expect(attempts).toBe(2);
});

it("keeps the new original and successfully imported text when a later line fails", async () => {
  const fetch = requests(undefined, []), original = fetch.getMockImplementation()!;
  let sources = 0;
  fetch.mockImplementation(async (path, options) => {
    if (path === "/api/file-versions/901/sources") return ++sources === 1
      ? json({ id: "902" }) : json({ error: { message: "原文导入失败" } }, 500);
    return original(path, options);
  });
  mount(<ProjectPage />);await screen.findByText("暂无文件");
  const raw = new File(["one\ntwo"], "page.txt", { type: "text/plain" });
  Object.defineProperty(raw, "arrayBuffer", { value: async () => new TextEncoder().encode("one\ntwo").buffer });
  await select([raw]);
  await screen.findByText(/原稿已保存，已导入 1 \/ 2 行/);
  expect(await screen.findByText("page")).toBeTruthy();
  expect(fetch).toHaveBeenCalledWith("/api/files/800?expected_version=1", expect.objectContaining({ method: "DELETE" }));
  await select([raw]);
  await screen.findByText(/本次上传未开始.*真实文件名重复/);
  expect(sources).toBe(2);
});

it("cleans the empty page after leaving an upload without reusing its cancelled signal", async () => {
  let finish!: (response: Response) => void;
  const fetch = requests(() => new Promise(resolve => { finish = resolve; }), []);
  const view = mount(<ProjectPage />);await screen.findByText("暂无文件");
  await select([new File(["image"], "new.jpg", { type: "image/jpeg" })]);
  await waitFor(() => expect(finish).toBeDefined());
  const asset = fetch.mock.calls.find(([path]) => path === "/api/projects/101/assets")!;
  view.unmount();
  expect((asset[1]?.signal as AbortSignal).aborted).toBe(true);
  await act(async () => finish(json({ id: "710" })));
  await waitFor(() => expect(fetch).toHaveBeenCalledWith("/api/files/800?expected_version=1", expect.objectContaining({ method: "DELETE" })));
  const cleanup = fetch.mock.calls.find(([, options]) => options?.method === "DELETE")!;
  expect(cleanup[1]?.signal).toBeUndefined();
  expect(fetch.mock.calls.some(([path]) => String(path).includes("/versions"))).toBe(false);
});

it("preserves a committed original when the version response is lost", async () => {
  const fetch = requests(undefined, []), original = fetch.getMockImplementation()!;
  fetch.mockImplementation(async (path, options) => {
    const response = await original(path, options);
    if (path === "/api/files/800/versions") throw new TypeError("连接中断");
    return response;
  });
  mount(<ProjectPage />);await screen.findByText("暂无文件");
  await select([new File(["image"], "new.jpg", { type: "image/jpeg" })]);
  await screen.findByText(/已上传 0 \/ 1 个文件.*连接中断/);
  expect(await screen.findByText("new")).toBeTruthy();
  expect(fetch).toHaveBeenCalledWith("/api/files/800?expected_version=1", expect.objectContaining({ method: "DELETE" }));
});

it.each(["empty", "oversized", "duplicate", "existing", "page-limit", "invalid-text"])(
  "rejects the entire %s batch before creating any page or uploading any asset", async reason => {
    const initial = reason === "page-limit"
      ? Array.from({ length: 255 }, (_, index) => ({ ...existing, id: String(index), name: `${index}.jpg`, display_name: String(index) }))
      : [{ ...existing, id: "400", name: "folder", display_name: "目录", kind: "folder" as const, active_version_id: null },
        { ...existing, parent_id: "400", display_name: "用户修改的显示名" }];
    const fetch = requests(undefined, initial);
    mount(<ProjectPage />);
    await screen.findByText(reason === "page-limit" ? "254" : "用户修改的显示名");
    const good = new File(["image"], "new.jpg", { type: "image/jpeg" });
    const second = reason === "empty" ? new File([], "bad.jpg")
      : reason === "duplicate" ? new File(["image"], "new.jpg", { type: "image/jpeg" })
      : reason === "existing" ? new File(["image"], "old.jpg", { type: "image/jpeg" })
      : reason === "invalid-text" ? new File(["text"], "bad.txt", { type: "text/plain" })
      : new File(["image"], "other.jpg", { type: "image/jpeg" });
    if (reason === "oversized") Object.defineProperty(second, "size", { value: 16 * 1024 * 1024 + 1 });
    if (reason === "invalid-text") Object.defineProperty(second, "arrayBuffer", { value: async () => new Uint8Array([0xff]).buffer });
    await select([good, second]);
    expect(await screen.findByText(/本次上传未开始/)).toBeTruthy();
    expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(0);
    expect(screen.queryByText(/正在上传/)).toBeNull();
  },
);

it("distinguishes an empty search from an empty project without suggesting uploading more pages", async () => {
  requests();mount(<ProjectPage />);await screen.findByText("old");
  fireEvent.change(screen.getByRole("searchbox", { name: "搜索页面" }), { target: { value: "not-found" } });
  expect(screen.getByText("没有找到页面")).toBeTruthy();
  expect(screen.queryByText("上传原稿开始翻译。")).toBeNull();
  expect(screen.getAllByRole("button", { name: "上传" })).toHaveLength(1);
});

it("keeps the actual translation denominator and progress without showing a recognition count", async () => {
  requests(undefined, [existing], { required_count: 6, translated_count: 6, selected_count: 0, pending_recognition_count: 17 });
  const { client } = mount(<ProjectPage />);
  expect(await screen.findByText("6 / 6")).toBeTruthy();
  expect(screen.queryByText(/页待识别/)).toBeNull();
  expect(screen.getByRole("progressbar", { name: "已填写进度" }).getAttribute("aria-valuenow")).toBe("100");
  expect(screen.queryByText("6 / 23")).toBeNull();
  await act(async () => client.setQueryData(["progress", "101", "701"], { required_count: 6, translated_count: 6, selected_count: 0, pending_recognition_count: 0 }));
  await waitFor(() => expect(screen.queryByText(/页待识别/)).toBeNull());
  expect(screen.getByText("6 / 6")).toBeTruthy();
});

it("creates a chapter with its work's fixed languages and freezes the form until creation completes", async () => {
  let finish!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (path === "/api/project-sets/201") return json({ project_set: work, permissions: ["project.create"] });
    if (String(path).startsWith("/api/projects?")) return json([]);
    if (path === "/api/projects" && options?.method === "POST") return new Promise(resolve => { finish = resolve; });
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  mount(<ProjectsPage projectSetId="201" />);await screen.findByText("示例作品");
  fireEvent.click(screen.getByRole("button", { name: "新建项目" }));
  const form = screen.getByRole("dialog"), name = within(form).getByLabelText("项目名称");
  fireEvent.change(name, { target: { value: "  第340话  " } });
  fireEvent.click(within(form).getByRole("button", { name: "创建项目" }));
  await waitFor(() => expect(finish).toBeDefined());
  expect((name as HTMLInputElement).disabled).toBe(true);
  expect(within(form).getAllByRole("combobox").every(select => (select as HTMLButtonElement).disabled)).toBe(true);
  expect((within(form).getByRole("button", { name: "取消" }) as HTMLButtonElement).disabled).toBe(true);
  const posted = fetch.mock.calls.find(([path, options]) => path === "/api/projects" && options?.method === "POST")!;
  expect(JSON.parse(posted[1]!.body as string)).toEqual({ name: "第340话", team_id: "301", project_set_id: "201", source_language: "ja", description: "", tags: [] });
  await act(async () => finish(json(chapter.project)));
  await waitFor(() => expect(navigate).toHaveBeenCalledWith({ to: "/projects/$projectId", params: { projectId: "101" } }));
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("creates a work then opens it directly for adding its first chapter", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (String(path).startsWith("/api/project-sets?") || String(path).startsWith("/api/projects?")) return json([]);
    if (String(path).startsWith("/api/me/team")) return json({ id: "301", name: "测试团队", description: "", version: 1 });
    if (path === "/api/project-sets" && options?.method === "POST") return json(work);
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  mount(<ProjectSetsPage />);await screen.findByText("暂无项目集");
  fireEvent.click(screen.getByRole("button", { name: "新建项目集" }));
  fireEvent.change(screen.getByLabelText("项目集名称"), { target: { value: "  示例作品  " } });
  fireEvent.click(screen.getByRole("button", { name: "创建项目集" }));
  await waitFor(() => expect(navigate).toHaveBeenCalledWith({ to: "/project-sets/$projectSetId", params: { projectSetId: "201" } }));
  const posted = fetch.mock.calls.find(([path, options]) => path === "/api/project-sets" && options?.method === "POST")!;
  expect(JSON.parse(posted[1]!.body as string)).toEqual({ name: "示例作品", description: "", source_language: "ja", target_language: "zh-CN", team_id: "301" });
  expect(screen.queryByRole("dialog")).toBeNull();
});

it.each([
  ["project", "unmount"], ["work", "unmount"],
  ["project", "account"], ["work", "team"],
] as const)("does not navigate after a delayed %s creation when the form scope changes through %s", async (kind, transition) => {
  let finish!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (path === "/api/project-sets/201") return json({ project_set: work, permissions: ["project.create"] });
    if (String(path).startsWith("/api/project-sets?") || String(path).startsWith("/api/projects?")) return json([]);
    if (String(path).startsWith("/api/me/team")) return json({ id: "301", name: "测试团队", description: "", version: 1 });
    if (path === (kind === "project" ? "/api/projects" : "/api/project-sets") && options?.method === "POST") return new Promise(resolve => { finish = resolve; });
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  const view = mount(kind === "project" ? <ProjectsPage projectSetId="201" /> : <ProjectSetsPage />);
  await screen.findByText(kind === "project" ? "示例作品" : "暂无项目集");
  fireEvent.click(screen.getByRole("button", { name: kind === "project" ? "新建项目" : "新建项目集" }));
  fireEvent.change(screen.getByLabelText(kind === "project" ? "项目名称" : "项目集名称"), { target: { value: "新作品" } });
  fireEvent.click(screen.getByRole("button", { name: kind === "project" ? "创建项目" : "创建项目集" }));
  await waitFor(() => expect(finish).toBeDefined());
  if (transition === "unmount") view.unmount();
  else await act(async () => {
    if (transition === "team") useWorkspace.getState().setActiveTeam("302");
    else useWorkspace.getState().setUser({ ...useWorkspace.getState().user!, id: "602" });
  });
  await act(async () => { finish(json(kind === "project" ? chapter.project : work));await new Promise(resolve => setTimeout(resolve, 0)); });
  expect(navigate).not.toHaveBeenCalled();
});

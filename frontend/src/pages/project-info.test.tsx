import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace } from "../lib/store";
import type { ProjectDetail, ProjectStatistics } from "../lib/types";
import { ProjectInfoPage } from "./project-info";
import { ProjectPage, ProjectsPage } from "./projects";

vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectId: "101" }), useNavigate: () => vi.fn(),
  Link: ({ to, params, children, ...props }: any) => <a href={Object.entries(params || {}).reduce(
    (url, [key, value]) => url.replace(`$${key}`, String(value)), to)} {...props}>{children}</a>,
}));
vi.mock("../lib/queries", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/queries")>(), useCollaboration: () => false,
}));

const detail: ProjectDetail = {
  project: { id: "101", team_id: "102", project_set_id: "103", name: "第 01 话", description: "翻译说明",
    source_language: "ja", tags: ["连载"], status: "active", created_at: "2026-10-10T12:00:00Z", version: 7 },
  project_set: { id: "103", team_id: "102", name: "东京故事", description: "作品说明",
    source_language: "ja", target_language: "zh-TW", version: 2 },
  targets: [{ id: "104", project_id: "101", language_code: "zh-TW", description: "", version: 1 }],
  permissions: ["project.read", "project.manage"],
};
const statistics: ProjectStatistics = {
  page_count: 18, source_count: 146, translated_count: 140, selected_count: 136,
  source_characters: 1234, translation_characters: 2345, storage_bytes: 3 * 1024 * 1024,
  unmeasured_assets: 0,
};

const scrollIntoView = Object.getOwnPropertyDescriptor(Element.prototype, "scrollIntoView");
const hasPointerCapture = Object.getOwnPropertyDescriptor(Element.prototype, "hasPointerCapture");
beforeAll(() => {
  Object.defineProperty(Element.prototype, "scrollIntoView", { configurable: true, value: vi.fn() });
  Object.defineProperty(Element.prototype, "hasPointerCapture", { configurable: true, value: () => false });
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
});
afterAll(() => {
  if (scrollIntoView) Object.defineProperty(Element.prototype, "scrollIntoView", scrollIntoView);
  else delete (Element.prototype as Partial<Element>).scrollIntoView;
  if (hasPointerCapture) Object.defineProperty(Element.prototype, "hasPointerCapture", hasPointerCapture);
  else delete (Element.prototype as Partial<Element>).hasPointerCapture;
  vi.unstubAllGlobals();
});

beforeEach(() => useWorkspace.getState().reset());
afterEach(() => vi.restoreAllMocks());

function setup(initial = detail, page: "info" | "files" | "chapters" = "info", initialStatistics: ProjectStatistics | null = statistics) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  client.setQueryData(["project", "101"], initial);
  if (page === "info" && initialStatistics !== null) client.setQueryData(["project-statistics", "101"], initialStatistics);
  if (page === "files") {
    client.setQueryData(["files", "101"], []);
    client.setQueryData(["progress", "101", "104"], { required_count: 0, translated_count: 0, selected_count: 0 });
  }
  if (page === "chapters") {
    useWorkspace.getState().setActiveTeam("102");
    client.setQueryData(["project-set", "103"], { project_set: detail.project_set, permissions: ["project.create"] });
    client.setQueryData(["projects", "102"], []);
  }
  render(<QueryClientProvider client={client}><NoticeProvider>
    {page === "chapters" ? <ProjectsPage projectSetId="103"/> : page === "files" ? <ProjectPage/> : <ProjectInfoPage/>}
  </NoticeProvider></QueryClientProvider>);
  return client;
}
function mockReads(server = () => detail) {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (path === "/api/projects/101" && options?.method === "GET") return new Response(JSON.stringify(server()));
    if (path === "/api/projects/101/statistics" && options?.method === "GET") return new Response(JSON.stringify(statistics));
    throw new Error(`Unexpected project information request: ${String(path)}`);
  });
}
it("does not apply a prior account's metadata receipt to the next account's project cache",async()=>{
 useWorkspace.getState().setUser({id:"first",name:"原管理员",email:"first@example.test",admin:false,disabled:false,is_placeholder:false});
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 const client=setup();
 fireEvent.change(screen.getByRole("textbox",{name:"项目名称"}),{target:{value:"旧账号修改"}});
 fireEvent.click(screen.getByRole("button",{name:"保存信息"}));
 await waitFor(()=>expect(finish).toBeDefined());
 const next={...detail,project:{...detail.project,name:"新账号可见信息",version:9}};
 act(()=>{
  useWorkspace.getState().setUser({id:"second",name:"新管理员",email:"second@example.test",admin:false,disabled:false,is_placeholder:false});
  client.setQueryData(["project","101"],next);
 });
 await act(async()=>finish(new Response(JSON.stringify({...detail.project,name:"旧账号修改",version:8}))));
 expect(client.getQueryData(["project","101"])).toEqual(next);
 expect(screen.queryByText("项目信息已保存。")).toBeNull();
});
const writes = (fetch: ReturnType<typeof mockReads>) =>
  fetch.mock.calls.filter(([, options]) => options?.method === "PATCH" || options?.method === "PUT" || options?.method === "DELETE");

it("adopts new project metadata when the form is clean without requiring a conflict reload", async () => {
  mockReads();
  const client = setup();
  act(() => client.setQueryData(["project", "101"], { ...detail, project: { ...detail.project, name: "最新项目名", version: 8 } }));
  expect(await screen.findByDisplayValue("最新项目名")).toBeTruthy();
  expect(screen.queryByText("项目信息已被其他人修改")).toBeNull();
  expect((screen.getByRole("button", { name: "保存信息" }) as HTMLButtonElement).disabled).toBe(true);
});

it("links directly to the overview for all readers and displays the inherited target language without a selector", () => {
  const fetch = mockReads();
  setup({ ...detail, permissions: ["project.read"] }, "files");
  expect(screen.getByRole("link", { name: "概况" }).getAttribute("href")).toBe("/projects/101/settings");
  expect(screen.getByText("繁体中文")).toBeTruthy();
  expect(screen.queryByRole("combobox", { name: "当前目标语言" })).toBeNull();
  expect(screen.queryByRole("button", { name: "项目设置" })).toBeNull();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it("creates a chapter with fixed disabled language selectors inherited from its work", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (path === "/api/projects" && options?.method === "POST") return new Response(JSON.stringify({ ...detail.project, name: "第 02 话" }));
    if (String(path).startsWith("/api/projects?")) return new Response("[]");
    throw new Error(`Unexpected chapter creation request: ${String(path)}`);
  });
  setup(detail, "chapters");
  expect(screen.getAllByRole("tab").map(tab => tab.textContent)).toEqual(["全部", "进行中", "已完成", "已归档"]);
  fireEvent.click(screen.getByRole("button", { name: "新建项目" }));
  const form = within(screen.getByRole("dialog", { name: "新建项目" }));
  const source = form.getByRole("combobox", { name: "原文语言" }) as HTMLButtonElement;
  const target = form.getByRole("combobox", { name: "译文语言" }) as HTMLButtonElement;
  expect(source.disabled).toBe(true);
  expect(target.disabled).toBe(true);
  expect(source.textContent).toBe("日语");
  expect(target.textContent).toBe("繁体中文");
  await userEvent.click(source);
  await userEvent.click(target);
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(form.queryByRole("textbox", { name: /原文语言|译文语言/ })).toBeNull();
  fireEvent.change(form.getByRole("textbox", { name: "项目名称" }), { target: { value: "第 02 话" } });
  fireEvent.click(form.getByRole("button", { name: "创建项目" }));
  await waitFor(() => expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1));
  const [, options] = fetch.mock.calls.find(([, options]) => options?.method === "POST")!;
  expect(JSON.parse(options!.body as string)).toEqual({
    name: "第 02 话", team_id: "102", project_set_id: "103", source_language: "ja", description: "", tags: [],
  });
});

it("shows metadata read-only without project management permission", async () => {
  const fetch = mockReads();
  setup({ ...detail, permissions: ["project.read"] });
  const name = screen.getByRole("textbox", { name: "项目名称" }) as HTMLInputElement;
  expect(name.value).toBe(detail.project.name);
  expect(name.matches(":disabled")).toBe(true);
  const status = screen.getByRole("combobox", { name: "项目状态" });
  expect(status.matches(":disabled")).toBe(true);
  await userEvent.click(status);
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(screen.queryByRole("button", { name: "保存信息" })).toBeNull();
  fireEvent.submit(name.closest("form")!);
  await act(async () => {});
  expect(writes(fetch)).toHaveLength(0);
  const work = screen.getByRole("complementary");
  expect(within(work).getByText("日语 → 繁体中文")).toBeTruthy();
  expect(within(work).queryByRole("link", { name: "设置" })).toBeNull();
  expect(screen.queryByRole("combobox", { name: /原文语言|目标语言/ })).toBeNull();
  expect(screen.queryByRole("button", { name: /删除项目/ })).toBeNull();
});

it("saves metadata with the draft's original version and uses the receipt as the new baseline", async () => {
  const updated = { ...detail.project, name: "新的话名", description: "新的说明", status: "archived", tags: ["短篇", "已完成"], version: 8 };
  const fetch = mockReads();
  fetch.mockImplementation(async (_path, options) => new Response(JSON.stringify(
    options?.method === "PATCH" ? updated : detail,
  )));
  const client = setup();
  expect((screen.getByRole("button", { name: "保存信息" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.change(screen.getByRole("textbox", { name: "项目名称" }), { target: { value: updated.name } });
  fireEvent.change(screen.getByRole("textbox", { name: "项目说明" }), { target: { value: updated.description } });
  const state = screen.getByRole("combobox", { name: "项目状态" });
  state.focus();
  await userEvent.keyboard("{Enter}");
  const states = await screen.findByRole("listbox");
  expect(within(states).getAllByRole("option").map(option => option.textContent)).toEqual(["进行中", "已完成", "已归档"]);
  await userEvent.keyboard("{End}{Enter}");
  expect(state.textContent).toBe("已归档");
  fireEvent.change(screen.getByRole("textbox", { name: /^标签/ }), { target: { value: " 短篇，已完成 " } });
  expect(screen.queryByRole("checkbox", { name: "在列表中收起" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "保存信息" }));
  await waitFor(() => expect(client.getQueryData<ProjectDetail>(["project", "101"])?.project).toEqual(updated));
  expect(writes(fetch)).toHaveLength(1);
  expect(writes(fetch)[0][0]).toBe("/api/projects/101");
  expect(JSON.parse(writes(fetch)[0][1]!.body as string)).toEqual({
    name: updated.name, description: updated.description, status: "archived", tags: updated.tags, expected_version: 7,
  });
  expect((screen.getByRole("textbox", { name: "项目名称" }) as HTMLInputElement).value).toBe(updated.name);
  expect((screen.getByRole("button", { name: "保存信息" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByRole("dialog")).toBeNull();
});

it("accepts Unicode tags up to 100 characters and preserves an oversized draft", async () => {
  const fetch = mockReads();
  setup();
  const tags = screen.getByRole("textbox", { name: /^标签/ }) as HTMLInputElement;
  fireEvent.change(tags, { target: { value: "🙂".repeat(100) } });
  expect(screen.queryByText("单个标签最多 100 个字符。")).toBeNull();
  expect((screen.getByRole("button", { name: "保存信息" }) as HTMLButtonElement).disabled).toBe(false);
  fireEvent.change(tags, { target: { value: "字".repeat(101) } });
  expect(screen.getByText("单个标签最多 100 个字符。")).toBeTruthy();
  expect((screen.getByRole("button", { name: "保存信息" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(tags.closest("form")!);
  await act(async () => {});
  expect(writes(fetch)).toHaveLength(0);
  expect(tags.value).toBe("字".repeat(101));
});

it("accepts a 200-character emoji name and prevents an oversized metadata submission", async () => {
  const fetch = mockReads();
  setup();
  const name = screen.getByRole("textbox", { name: "项目名称" }) as HTMLInputElement;
  expect(name.maxLength).toBe(-1);
  const accepted = "🙂".repeat(200);
  fireEvent.change(name, { target: { value: accepted } });
  expect(name.value).toBe(accepted);
  expect(name.validity.valid).toBe(true);
  fireEvent.change(name, { target: { value: accepted + "中" } });
  expect(screen.getByText("项目名称最多 200 个字符。")).toBeTruthy();
  fireEvent.submit(name.closest("form")!);
  await act(async () => {});
  expect(writes(fetch)).toHaveLength(0);
  expect(name.value).toBe(accepted + "中");
});

it("preserves the metadata draft during a collaboration refresh until the latest version is explicitly loaded", async () => {
  let server = detail;
  const fetch = mockReads(() => server);
  const client = setup();
  const name = screen.getByRole("textbox", { name: "项目名称" }) as HTMLInputElement;
  fireEvent.change(name, { target: { value: "本地草稿" } });
  server = { ...detail, project: { ...detail.project, name: "远端最新名称", version: 8 } };
  act(() => client.setQueryData(["project", "101"], server));
  expect(await screen.findByText("项目信息已被其他人修改")).toBeTruthy();
  expect(name.value).toBe("本地草稿");
  expect((screen.getByRole("button", { name: "保存信息" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(name.closest("form")!);
  expect(writes(fetch)).toHaveLength(0);
  fireEvent.click(screen.getByRole("button", { name: "载入最新信息" }));
  await waitFor(() => expect(name.value).toBe("远端最新名称"));
  expect(screen.queryByText("项目信息已被其他人修改")).toBeNull();
  fireEvent.change(name, { target: { value: "核对后的名称" } });
  fetch.mockImplementation(async (_path, options) => new Response(JSON.stringify(options?.method === "PATCH"
    ? { ...server.project, name: "核对后的名称", version: 9 }
    : server)));
  fireEvent.click(screen.getByRole("button", { name: "保存信息" }));
  await waitFor(() => expect(writes(fetch)).toHaveLength(1));
  expect(JSON.parse(writes(fetch)[0][1]!.body as string).expected_version).toBe(8);
});

it("keeps the draft after a server version conflict and never retries a write automatically", async () => {
  const latest = { ...detail, project: { ...detail.project, name: "远端最新名称", version: 8 } };
  const fetch = mockReads(() => latest);
  fetch.mockImplementation(async (_path, options) => options?.method === "PATCH"
    ? new Response('{"error":{"code":"conflict","message":"stale"}}', { status: 409 })
    : new Response(JSON.stringify(latest)));
  setup();
  const name = screen.getByRole("textbox", { name: "项目名称" }) as HTMLInputElement;
  fireEvent.change(name, { target: { value: "冲突后的草稿" } });
  fireEvent.click(screen.getByRole("button", { name: "保存信息" }));
  expect(await screen.findByText("项目信息已被其他人修改")).toBeTruthy();
  expect(name.value).toBe("冲突后的草稿");
  expect((screen.getByRole("button", { name: "保存信息" }) as HTMLButtonElement).disabled).toBe(true);
  expect(writes(fetch)).toHaveLength(1);
});

it("retains a draft if reloading the latest metadata fails", async () => {
  const fetch = mockReads();
  const client = setup();
  const name = screen.getByRole("textbox", { name: "项目名称" }) as HTMLInputElement;
  fireEvent.change(name, { target: { value: "等待核对的草稿" } });
  act(() => client.setQueryData(["project", "101"], { ...detail, project: { ...detail.project, version: 8 } }));
  await screen.findByText("项目信息已被其他人修改");
  fetch.mockImplementation(async path => path === "/api/projects/101"
    ? new Response('{"error":{"code":"internal","message":"读取失败"}}', { status: 500 })
    : new Response(JSON.stringify({ policy: "closed", version: 2 })));
  fireEvent.click(screen.getByRole("button", { name: "载入最新信息" }));
  expect(await screen.findByText("无法载入最新信息")).toBeTruthy();
  expect(screen.getByRole("textbox", { name: "项目名称" })).toBe(name);
  expect(name.value).toBe("等待核对的草稿");
  expect((screen.getByRole("button", { name: "保存信息" }) as HTMLButtonElement).disabled).toBe(true);
  expect(writes(fetch)).toHaveLength(0);
});

it("keeps joining and invitation operations out of the project settings", async () => {
  const fetch = mockReads();
  setup();
  expect(screen.queryByRole("radiogroup", { name: "加入方式" })).toBeNull();
  expect(screen.queryByRole("button", { name: /邀请|申请|加入/ })).toBeNull();
  await act(async () => {});
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.getByRole("link", { name: "返回项目" }).getAttribute("href")).toBe("/projects/101");
});

it("loads project statistics independently and displays counts, non-whitespace characters and recorded storage", async () => {
  const fetch = mockReads();
  const client = setup(detail, "info", null);
  expect(screen.getByRole("heading", { name: "概况" })).toBeTruthy();
  const section = within(screen.getByRole("region", { name: "项目统计" }));
  expect(await section.findByText("1,234")).toBeTruthy();
  expect(section.getByText("2,345")).toBeTruthy();
  for (const value of ["18", "146", "140", "136", "3 MiB"]) expect(section.getByText(value)).toBeTruthy();
  expect(section.getByText("字数不含空白；存储按已记录的上传文件大小统计，包含历史版本。")).toBeTruthy();
  expect(client.getQueryData(["project-statistics", "101"])).toEqual(statistics);
  expect(fetch.mock.calls.map(([path]) => path)).toEqual(["/api/projects/101/statistics"]);
  expect(writes(fetch)).toHaveLength(0);
});

it("keeps zero statistics visible and distinguishes unrecorded storage from empty storage", () => {
  const empty: ProjectStatistics = {
    page_count: 0, source_count: 0, translated_count: 0, selected_count: 0,
    source_characters: 0, translation_characters: 0, storage_bytes: 0, unmeasured_assets: 0,
  };
  setup(detail, "info", empty);
  const section = within(screen.getByRole("region", { name: "项目统计" }));
  expect(section.getAllByText("0")).toHaveLength(6);
  expect(section.getByText("0 B")).toBeTruthy();
});

it("shows missing storage sizes without treating them as measured zero", async () => {
  const client = setup(detail, "info", { ...statistics, storage_bytes: 0, unmeasured_assets: 2 });
  const section = within(screen.getByRole("region", { name: "项目统计" }));
  expect(section.getByText("—")).toBeTruthy();
  expect(section.getByText("2 个文件大小未记录")).toBeTruthy();
  expect(section.queryByText("0 B")).toBeNull();
  act(() => client.setQueryData(["project-statistics", "101"], { ...statistics, unmeasured_assets: 2 }));
  expect(await section.findByText("3 MiB")).toBeTruthy();
  expect(section.getByText("2 个文件大小未记录")).toBeTruthy();
});

it("keeps metadata editable while statistics load and retries their failure without replacing the draft", async () => {
  let respond: (response: Response) => void = () => {};
  let attempts = 0;
  const fetch = mockReads();
  fetch.mockImplementation(async (path, options) => {
    if (path === "/api/projects/101/statistics") {
      attempts++;
      if (attempts === 1) return new Promise<Response>(resolve => { respond = resolve; });
      return new Response(JSON.stringify(statistics));
    }
    if (path === "/api/projects/101" && options?.method === "PATCH") {
      return new Response(JSON.stringify({ ...detail.project, name: "统计读取时的草稿", version: 8 }));
    }
    return new Response(JSON.stringify(detail));
  });
  setup(detail, "info", null);
  const name = screen.getByRole("textbox", { name: "项目名称" }) as HTMLInputElement;
  fireEvent.change(name, { target: { value: "统计读取时的草稿" } });
  const save = screen.getByRole("button", { name: "保存信息" }) as HTMLButtonElement;
  expect(save.disabled).toBe(false);
  expect(screen.getByText("正在读取项目统计…")).toBeTruthy();
  await act(async () => respond(new Response('{"error":{"code":"internal","message":"统计读取失败"}}', { status: 500 })));
  const section = within(screen.getByRole("region", { name: "项目统计" }));
  expect(await section.findByText("统计读取失败")).toBeTruthy();
  expect(name.value).toBe("统计读取时的草稿");
  expect(save.disabled).toBe(false);
  fireEvent.click(section.getByRole("button", { name: "重新加载" }));
  expect(await section.findByText("1,234")).toBeTruthy();
  expect(attempts).toBe(2);
  expect(name.value).toBe("统计读取时的草稿");
  fireEvent.click(save);
  await waitFor(() => expect(writes(fetch)).toHaveLength(1));
  expect(JSON.parse(writes(fetch)[0][1]!.body as string).expected_version).toBe(7);
});

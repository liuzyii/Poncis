import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace } from "../lib/store";
import type { ProjectSet } from "../lib/types";
import { ProjectSetInfoPage, ProjectSetSettingsForm } from "./project-sets";

vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectSetId: "work" }),
  useNavigate: () => vi.fn(),
  Link: ({ to, params, children, ...props }: any) => (
    <a href={Object.entries(params || {}).reduce((url, [key, value]) => url.replace(`$${key}`, String(value)), to)} {...props}>{children}</a>
  ),
}));

const work: ProjectSet = {
  id: "work", team_id: "owner-team", name: "东京故事", description: "作品说明",
  source_language: "ja", target_language: "zh-TW", version: 7,
};
const permissions = ["project.read", "project.manage", "members.manage"];
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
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
  useWorkspace.getState().setActiveTeam("another-team");
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (options?.method === "PATCH") {
      const body = JSON.parse(options.body as string);
      return json({ ...work, ...body, version: body.expected_version + 1 });
    }
    if (path === "/api/project-sets/work") return json({ project_set: work, permissions });
    if (path === "/api/project-sets/work/term-base") return json({ id: "bank", project_set_id: "work" });
    if (String(path).startsWith("/api/projects?")) return json([]);
    if (path === "/api/term-bases/bank/terms?limit=1") return json([]);
    throw new Error(`Unexpected test request: ${path}`);
  });
});
afterEach(() => vi.restoreAllMocks());

function mount(content: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const view = render(content, { wrapper: ({ children }) => (
    <QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider>
  ) });
  return { ...view, client };
}
function patches() {
  return vi.mocked(fetch).mock.calls.filter(([, options]) => options?.method === "PATCH");
}
it("does not replace new-account settings with an old account's late save receipt",async()=>{
 useWorkspace.getState().setUser({id:"first",name:"原管理员",email:"first@example.test",admin:false,disabled:false,is_placeholder:false});
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
 const {client}=mount(<ProjectSetSettingsForm projectSet={work} editable languageEditable/>);
 client.setQueryData(["project-set","work"],{project_set:work,permissions});
 fireEvent.change(screen.getByLabelText("项目集名称"),{target:{value:"旧账号修改"}});
 fireEvent.click(screen.getByRole("button",{name:"保存设置"}));
 await waitFor(()=>expect(finish).toBeDefined());
 const next={project_set:{...work,name:"新账号设置",version:9},permissions:["project.read"]};
 act(()=>{
  useWorkspace.getState().setUser({id:"second",name:"新成员",email:"second@example.test",admin:false,disabled:false,is_placeholder:false});
  client.setQueryData(["project-set","work"],next);
 });
 await act(async()=>finish(json({...work,name:"旧账号修改",version:8})));
 expect(client.getQueryData(["project-set","work"])).toEqual(next);
 expect(screen.queryByText("项目集设置已保存。")).toBeNull();
});
function languagesReadOnly() {
  expect(screen.queryAllByRole("combobox")).toHaveLength(0);
  expect(screen.getByRole("group", { name: "翻译语言：日语 → 繁体中文" })).toBeTruthy();
}
async function languagesEditable() {
  await waitFor(() => {
    expect((screen.getByLabelText("原文语言") as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByLabelText("目标语言") as HTMLButtonElement).disabled).toBe(false);
  });
}
async function chooseLanguage(name: string, label: string) {
  const user = userEvent.setup(), trigger = screen.getByRole("combobox", { name });
  trigger.focus();
  await user.keyboard("{Enter}{Home}");
  const options = within(await screen.findByRole("listbox")).getAllByRole("option");
  const index = options.findIndex(option => option.textContent === label);
  expect(index).toBeGreaterThanOrEqual(0);
  await user.keyboard(`${"{ArrowDown}".repeat(index)}{Enter}`);
  expect(trigger.textContent).toBe(label);
}

it("keeps populated work languages read-only while saving metadata with its displayed version", async () => {
  const { client } = mount(<ProjectSetSettingsForm projectSet={work} editable languageEditable={false} />);
  const recentKey = ["recent-projects", "owner-team", "work"];
  client.setQueryData(recentKey, []);
  languagesReadOnly();
  fireEvent.change(screen.getByLabelText("项目集名称"), { target: { value: "东京故事新版" } });
  fireEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByText("项目集设置已保存。");
  expect(client.getQueryState(recentKey)?.isInvalidated).toBe(true);
  expect(patches()).toHaveLength(1);
  const [path, options] = patches()[0];
  expect(path).toBe("/api/project-sets/work");
  expect(JSON.parse(options!.body as string)).toEqual({
    name: "东京故事新版", description: "作品说明", source_language: "ja", target_language: "zh-TW", expected_version: 7,
  });
});

it("lets an empty work change the one source and target pair and preserves cached capabilities", async () => {
  const { client } = mount(<ProjectSetSettingsForm projectSet={work} editable languageEditable />);
  client.setQueryData(["project-set", work.id], { project_set: work, permissions });
  expect(screen.getAllByRole("combobox")).toHaveLength(2);
  await languagesEditable();
  await chooseLanguage("原文语言", "英语");
  await chooseLanguage("目标语言", "简体中文");
  fireEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByText("项目集设置已保存。");
  expect(JSON.parse(patches()[0][1]!.body as string)).toMatchObject({
    source_language: "en", target_language: "zh-CN", expected_version: 7,
  });
  expect(client.getQueryData<{ permissions: string[] }>(["project-set", work.id])?.permissions).toEqual(permissions);
});

it("preserves a versioned draft until explicitly reloaded before saving against the newer version", async () => {
  const view = mount(<ProjectSetSettingsForm projectSet={{ ...work, name: "旧作品名", version: 6 }} editable languageEditable />);
  view.rerender(<ProjectSetSettingsForm projectSet={work} editable languageEditable />);
  expect(screen.getByDisplayValue(work.name)).toBeTruthy();
  expect((screen.getByRole("button", { name: "保存设置" }) as HTMLButtonElement).disabled).toBe(true);
  const recentKey = ["recent-projects", "owner-team", "work-reload"];
  view.client.setQueryData(recentKey, []);
  fireEvent.change(screen.getByLabelText("项目集名称"), { target: { value: "未保存的名称" } });
  await chooseLanguage("原文语言", "英语");
  const latest = { ...work, name: "远端名称", description: "远端说明", source_language: "ko", version: 8 };
  view.rerender(<ProjectSetSettingsForm projectSet={latest} editable languageEditable />);
  expect((screen.getByLabelText("项目集名称") as HTMLInputElement).value).toBe("未保存的名称");
  expect(screen.getByLabelText("原文语言").textContent).toBe("英语");
  expect((screen.getByRole("button", { name: "保存设置" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(screen.getByLabelText("项目集名称").closest("form")!);
  expect(patches()).toHaveLength(0);
  const original = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation((path, options) => path === "/api/project-sets/work" && options?.method !== "PATCH"
    ? Promise.resolve(json({ project_set: latest, permissions }))
    : original(path, options));
  fireEvent.click(screen.getByRole("button", { name: "载入最新设置" }));
  await waitFor(() => expect((screen.getByLabelText("项目集名称") as HTMLInputElement).value).toBe("远端名称"));
  expect((screen.getByLabelText("说明") as HTMLTextAreaElement).value).toBe("远端说明");
  expect(screen.getByLabelText("原文语言").textContent).toBe("韩语");
  expect(view.client.getQueryState(recentKey)?.isInvalidated).toBe(false);
  fireEvent.change(screen.getByLabelText("项目集名称"), { target: { value: "核对后的名称" } });
  fireEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await waitFor(() => expect(patches()).toHaveLength(1));
  expect(JSON.parse(patches()[0][1]!.body as string)).toMatchObject({ expected_version: 8, name: "核对后的名称", source_language: "ko" });
});

it("keeps the draft after a real 409 and blocks resubmission until reload", async () => {
  vi.mocked(fetch).mockResolvedValue(json({ error: { code: "conflict", message: "Version changed" } }, 409));
  mount(<ProjectSetSettingsForm projectSet={work} editable languageEditable />);
  fireEvent.change(screen.getByLabelText("项目集名称"), { target: { value: "冲突时保留的草稿" } });
  fireEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByText("设置已更新，你的修改仍保留。");
  expect((screen.getByLabelText("项目集名称") as HTMLInputElement).value).toBe("冲突时保留的草稿");
  expect((screen.getByRole("button", { name: "保存设置" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(screen.getByLabelText("项目集名称").closest("form")!);
  expect(patches()).toHaveLength(1);
});

it("keeps a conflicted draft when reading the latest server settings fails", async () => {
  vi.mocked(fetch).mockImplementation(async (_path, options) => options?.method === "PATCH"
    ? json({ error: { code: "conflict", message: "Version changed" } }, 409)
    : json({ error: { code: "unavailable", message: "Cannot read latest settings" } }, 500));
  mount(<ProjectSetSettingsForm projectSet={work} editable languageEditable />);
  fireEvent.change(screen.getByLabelText("项目集名称"), { target: { value: "仍待保存的草稿" } });
  await chooseLanguage("原文语言", "英语");
  fireEvent.click(screen.getByRole("button", { name: "保存设置" }));
  await screen.findByText("设置已更新，你的修改仍保留。");
  fireEvent.click(screen.getByRole("button", { name: "载入最新设置" }));
  await screen.findByText("服务出现错误，请稍后重试。");
  expect((screen.getByLabelText("项目集名称") as HTMLInputElement).value).toBe("仍待保存的草稿");
  expect(screen.getByLabelText("原文语言").textContent).toBe("英语");
  expect((screen.getByRole("button", { name: "保存设置" }) as HTMLButtonElement).disabled).toBe(true);
  expect(patches()).toHaveLength(1);
});

it("freezes the draft inputs while deliberately loading fresh settings", async () => {
  let complete!: (response: Response) => void;
  vi.mocked(fetch).mockImplementation(() => new Promise<Response>(resolve => { complete = resolve; }));
  const view = mount(<ProjectSetSettingsForm projectSet={work} editable languageEditable />);
  fireEvent.change(screen.getByLabelText("项目集名称"), { target: { value: "等待载入前的草稿" } });
  const latest = { ...work, name: "最新名称", version: 8 };
  view.rerender(<ProjectSetSettingsForm projectSet={latest} editable languageEditable />);
  fireEvent.click(screen.getByRole("button", { name: "载入最新设置" }));
  await waitFor(() => expect((screen.getByLabelText("项目集名称") as HTMLInputElement).disabled).toBe(true));
  expect((screen.getByLabelText("说明") as HTMLTextAreaElement).disabled).toBe(true);
  expect((screen.getByLabelText("原文语言") as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByLabelText("目标语言") as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(screen.getByLabelText("项目集名称").closest("form")!);
  expect(patches()).toHaveLength(0);
  await act(async () => complete(json({ project_set: latest, permissions })));
  await waitFor(() => expect((screen.getByLabelText("项目集名称") as HTMLInputElement).value).toBe("最新名称"));
});

it("reads the work's own team and one term before enabling empty-work language editing", async () => {
  const original = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation((path, options) => String(path).startsWith("/api/projects?")
    ? Promise.resolve(json([{ id: "other-chapter", project_set_id: "other-work" }]))
    : original(path, options));
  mount(<ProjectSetInfoPage />);
  await languagesEditable();
  expect(screen.getByText("0 话")).toBeTruthy();
  expect(vi.mocked(fetch).mock.calls.some(([path]) => String(path).startsWith("/api/projects?team_id=owner-team"))).toBe(true);
  expect(vi.mocked(fetch).mock.calls.some(([path]) => String(path).includes("team_id=another-team"))).toBe(false);
  expect(vi.mocked(fetch).mock.calls.some(([path]) => path === "/api/term-bases/bank/terms?limit=1")).toBe(true);
  expect(screen.getByRole("link", { name: "返回项目集" }).getAttribute("href")).toBe("/project-sets/work");
  expect(screen.getByRole("link", { name: "共享术语表" }).getAttribute("href")).toBe("/project-sets/work/terms");
});

it("keeps language editing unavailable while the owning team's project read is pending", async () => {
  const original = vi.mocked(fetch).getMockImplementation()!;
  let complete!: (response: Response) => void;
  vi.mocked(fetch).mockImplementation((path, options) => String(path).startsWith("/api/projects?")
    ? new Promise<Response>(resolve => { complete = resolve; })
    : original(path, options));
  mount(<ProjectSetInfoPage />);
  await screen.findByLabelText("项目集名称");
  languagesReadOnly();
  await waitFor(() => expect(complete).toBeTypeOf("function"));
  await act(async () => complete(json([])));
  await languagesEditable();
});

it("keeps languages fixed when a shared term exists even without any chapter", async () => {
  const original = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation((path, options) => path === "/api/term-bases/bank/terms?limit=1"
    ? Promise.resolve(json([{ id: "term", term_base_id: "bank", source: "東京", target: "东京" }]))
    : original(path, options));
  const { client } = mount(<ProjectSetInfoPage />);
  await screen.findByText("0 话");
  await waitFor(() => expect(client.getQueryState(["terms", "bank", "language-check"])?.status).toBe("success"));
  languagesReadOnly();
  expect((screen.getByLabelText("项目集名称") as HTMLInputElement).readOnly).toBe(false);
});

it.each([
  { status: "active" },
  { status: "completed" },
  { status: "archived" },
])("keeps languages fixed for an existing $status chapter, including empty chapters", async state => {
  const original = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation((path, options) => String(path).startsWith("/api/projects?")
    ? Promise.resolve(json([{ id: "chapter", project_set_id: "work", name: "第01话", ...state }]))
    : original(path, options));
  const { client } = mount(<ProjectSetInfoPage />);
  await screen.findByText("1 话");
  await waitFor(() => expect(client.getQueryState(["terms", "bank", "language-check"])?.status).toBe("success"));
  languagesReadOnly();
});

it("keeps languages read-only if the shared-term read fails instead of treating failure as empty", async () => {
  const original = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation((path, options) => path === "/api/term-bases/bank/terms?limit=1"
    ? Promise.resolve(json({ error: { code: "unavailable", message: "Cannot read terms" } }, 500))
    : original(path, options));
  mount(<ProjectSetInfoPage />);
  await screen.findByText("服务出现错误，请稍后重试。");
  languagesReadOnly();
});

it("does not grant a reader metadata or language writes on the standalone settings page", async () => {
  const original = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation((path, options) => path === "/api/project-sets/work"
    ? Promise.resolve(json({ project_set: work, permissions: ["project.read"] }))
    : original(path, options));
  mount(<ProjectSetInfoPage />);
  await screen.findByText("0 话");
  languagesReadOnly();
  expect((screen.getByLabelText("项目集名称") as HTMLInputElement).readOnly).toBe(true);
  expect(screen.queryByRole("button", { name: "保存设置" })).toBeNull();
  expect(patches()).toHaveLength(0);
});

it("shows current metadata and removes write controls if a refreshed capability is revoked", async () => {
  const { client } = mount(<ProjectSetInfoPage />);
  await languagesEditable();
  fireEvent.change(screen.getByLabelText("项目集名称"), { target: { value: "权限变更前的草稿" } });
  await act(async () => client.setQueryData(["project-set", work.id], {
    project_set: { ...work, name: "服务器当前名称", version: 8 }, permissions: ["project.read"],
  }));
  await waitFor(() => expect((screen.getByLabelText("项目集名称") as HTMLInputElement).value).toBe("服务器当前名称"));
  expect((screen.getByLabelText("项目集名称") as HTMLInputElement).readOnly).toBe(true);
  languagesReadOnly();
  expect(screen.queryByRole("button", { name: "保存设置" })).toBeNull();
  fireEvent.submit(screen.getByLabelText("项目集名称").closest("form")!);
  expect(patches()).toHaveLength(0);
});


it("restores project-set text after leaving and discards it independently", () => {
  const first = mount(<ProjectSetSettingsForm projectSet={work} editable languageEditable />);
  fireEvent.change(screen.getByLabelText("说明"), { target: { value: "尚未保存的说明" } });
  first.unmount();
  mount(<ProjectSetSettingsForm projectSet={work} editable languageEditable />);
  expect(screen.getByDisplayValue("尚未保存的说明")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "撤销修改" }));
  expect(screen.getByDisplayValue(work.description)).toBeTruthy();
});

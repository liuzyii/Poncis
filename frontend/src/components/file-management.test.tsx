import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "./ui";
import { FileManagement } from "./file-management";
import { useWorkspace } from "../lib/store";
import type { ProjectFile } from "../lib/types";

const page: ProjectFile = {
  id: "12", project_id: "8", parent_id: null, name: "01.jpg", display_name: "01", kind: "image",
  order_key: 1, active_version_id: "13", archived: false, version: 3,
};
const onClose = vi.fn(), onChanged = vi.fn(), onRefresh = vi.fn();
beforeEach(() => {
  useWorkspace.getState().reset();
  vi.clearAllMocks();
  vi.stubGlobal("URL", class extends URL {
    static createObjectURL = vi.fn(() => "blob:replacement-preview");
    static revokeObjectURL = vi.fn();
  });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) =>
    options?.method === "PATCH"
      ? new Response(JSON.stringify({ ...page, display_name: JSON.parse(options.body as string).display_name, version: 4 }))
      : new Response(null, { status: 204 }));
});
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });
function mount(file = page, options: { editable?: boolean; renamable?: boolean; projectFiles?: ProjectFile[] } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const content = (value: ProjectFile) => <FileManagement file={value} projectFiles={options.projectFiles || [value]} {...options}
    onClose={onClose} onChanged={onChanged} onRefresh={onRefresh} />;
  const view = render(content(file), { wrapper: ({ children }) => (
    <QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider>
  ) });
  return { ...view, client, update: (value: ProjectFile) => view.rerender(content(value)) };
}

it("requires a second confirmation and cancelling preserves the name draft without a request", () => {
  mount();
  expect(screen.queryByText("归档文件")).toBeNull();
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "更名" } });
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  expect(screen.getByText(/共享术语表保留/)).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("更名");
  expect(fetch).not.toHaveBeenCalled();
});

it("deletes the confirmed page with its version and refreshes only on success", async () => {
  mount();
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledTimes(1));
  expect(fetch).toHaveBeenCalledWith("/api/files/12?expected_version=3", expect.objectContaining({ method: "DELETE" }));
  expect(onClose).toHaveBeenCalledTimes(1);
});

it("keeps rename separate from deletion and never submits an archive flag", async () => {
  mount();
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("01");
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "新名" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledTimes(1));
  expect(fetch).toHaveBeenCalledWith("/api/files/12", expect.objectContaining({
    method: "PATCH", body: JSON.stringify({ expected_version: 3, display_name: "新名" }),
  }));
});

it("blocks a stale confirmation and requires confirming the refreshed file again", async () => {
  const view = mount();
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  view.update({ ...page, version: 4 });
  expect((screen.getByRole("button", { name: "确认删除" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledWith("/api/files/12?expected_version=4", expect.anything()));
});

it("leaves the confirmation open on a server conflict and refreshes the file", async () => {
  vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify({ error: { code: "conflict", message: "changed" } }), { status: 409 }));
  mount();
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(onRefresh).toHaveBeenCalledTimes(1));
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(screen.getByRole("button", { name: "取消" })).toBeTruthy();
});

it("explains that a folder must be empty before it can be deleted", () => {
  mount({ ...page, kind: "folder", active_version_id: null });
  fireEvent.click(screen.getByRole("button", { name: "删除文件夹" }));
  expect(screen.getByText(/只能删除空文件夹/)).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
});

it("does not close or refresh a different file when an earlier rename finishes", async () => {
  let finish!: (response: Response) => void;
  vi.mocked(fetch).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const view = mount();
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "更名" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(finish).toBeDefined());
  view.update({ ...page, id: "14", name: "02.jpg", display_name: "02" });
  await act(async () => finish(new Response(null, { status: 204 })));
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("02");
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
});

it("ignores a late delete receipt after changing accounts", async () => {
  let finish!: (response: Response) => void;
  vi.mocked(fetch).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  mount();
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.getState().setUser({ id: "other", name: "另一个成员", email: "other@example.test", admin: false, disabled: false, is_placeholder: false }));
  await act(async () => finish(new Response(null, { status: 204 })));
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(screen.queryByText("页面已删除。")).toBeNull();
});

it.each(["team", "unmount", "account"])("keeps old resource cache refresh separate from current form effects after %s changes", async change => {
  const account = { id: "member", name: "成员", email: "member@example.test", admin: false, disabled: false, is_placeholder: false };
  useWorkspace.getState().setUser(account);
  useWorkspace.getState().setActiveTeam("team");
  let finish!: (response: Response) => void;
  vi.mocked(fetch).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const view = mount();
  const keys = [["files", page.project_id], ["file", page.id], ["progress", page.project_id], ["project-terms", page.project_id]];
  keys.forEach(key => view.client.setQueryData(key, { cached: true }));
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "更名" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(finish).toBeDefined());
  if (change === "unmount") view.unmount();
  else act(() => {
    if (change === "account") useWorkspace.getState().setUser({ ...account, id: "other" });
    else useWorkspace.getState().setActiveTeam("other-team");
  });
  await act(async () => finish(new Response(null, { status: 204 })));
  if (change !== "account") await waitFor(() => expect(view.client.getQueryState(keys[0])?.isInvalidated).toBe(true));
  for (const key of keys) expect(view.client.getQueryState(key)?.isInvalidated).toBe(change !== "account");
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(onRefresh).not.toHaveBeenCalled();
  if (change !== "unmount") expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("01");
});

function selectReplacement() {
  const raw = new File(["replacement-image"], "updated.png", { type: "image/png" });
  fireEvent.change(screen.getByLabelText("更换图片"), { target: { files: [raw] } });
  return raw;
}

it("uploads the selected local image only after saving and refreshes the new current version", async () => {
  const view = mount();
  const raw = selectReplacement();
  expect(screen.getByText("已选择：updated")).toBeTruthy();
  expect(screen.getByRole("img", { name: "更换图片预览" }).getAttribute("src")).toBe("blob:replacement-preview");
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.getByText("更换图片不会影响既有的翻译条目")).toBeTruthy();
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (path === "/api/projects/8/assets") {
      expect((options?.body as FormData).get("file")).toBe(raw);
      expect((options?.body as FormData).get("exclude_file_id")).toBe(page.id);
      return new Response('{"id":"31"}');
    }
    expect(path).toBe("/api/files/12/image");
    expect(options?.method).toBe("PUT");
    expect(JSON.parse(options?.body as string)).toEqual({ asset_id: "31", expected_version: 3 });
    return new Response('{"id":"14"}');
  });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(onClose).toHaveBeenCalledOnce();
  expect(fetch).toHaveBeenCalledTimes(2);
  view.unmount();
  expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:replacement-preview");
});

it.each(["oversized", "duplicate"])("rejects an %s replacement before a rename or upload", reason => {
  mount(page, { projectFiles: [page, { ...page, id: "other", name: "updated.png", parent_id: "folder" }] });
  const raw = new File(["replacement"], reason === "duplicate" ? "updated.png" : "big.jpg", { type: "image/jpeg" });
  if (reason === "oversized") Object.defineProperty(raw, "size", { value: 16 * 1024 * 1024 + 1 });
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "新的显示名" } });
  fireEvent.change(screen.getByLabelText("更换图片"), { target: { files: [raw] } });
  expect(screen.getByRole("alert").textContent).toContain(reason === "duplicate" ? "真实文件名重复" : "16 MB");
  expect(screen.queryByRole("img", { name: "更换图片预览" })).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it("allows a same-name replacement even when the project already has 256 pages", async () => {
  mount(page, { projectFiles: [page, ...Array.from({ length: 255 }, (_, index) => ({ ...page, id: String(100 + index), name: `${index}.png` }))] });
  const raw = new File(["image"], page.name, { type: "image/jpeg" });
  fireEvent.change(screen.getByLabelText("更换图片"), { target: { files: [raw] } });
  expect(screen.queryByRole("alert")).toBeNull();
  vi.mocked(fetch).mockImplementation(async () => new Response('{"id":"31"}'));
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("retains a successful rename receipt when replacement fails and retries only the remaining upload", async () => {
  mount();
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "新的页名" } });
  selectReplacement();
  let uploads = 0;
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (path === "/api/files/12") {
      expect(JSON.parse(options?.body as string)).toEqual({ expected_version: 3, display_name: "新的页名" });
      return new Response(JSON.stringify({ ...page, display_name: "新的页名", version: 4 }));
    }
    if (path === "/api/projects/8/assets") return ++uploads === 1
      ? new Response('{"error":{"message":"上传失败"}}', { status: 500 })
      : new Response('{"id":"31"}');
    expect(path).toBe("/api/files/12/image");
    expect(options?.method).toBe("PUT");
    expect(JSON.parse(options?.body as string)).toEqual({ asset_id: "31", expected_version: 4 });
    return new Response('{"id":"14"}');
  });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await screen.findByText("名称已保存，更换图片未完成。服务出现错误，请稍后重试。");
  expect(screen.getByText("已选择：updated")).toBeTruthy();
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(vi.mocked(fetch).mock.calls.filter(([path]) => path === "/api/files/12")).toHaveLength(1);
  expect(uploads).toBe(2);
});

it.each([{ editable: false }, { renamable: false }])("disables replacing and renaming when page edits are unavailable: %j", options => {
  mount(page, options);
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByLabelText("更换图片") as HTMLInputElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
  expect(fetch).not.toHaveBeenCalled();
});

it("prevents closing or deleting the page while its replacement is uploading", async () => {
  mount();
  selectReplacement();
  let finish!: (response: Response) => void;
  vi.mocked(fetch).mockImplementation(async path => path === "/api/projects/8/assets"
    ? new Promise(resolve => { finish = resolve; })
    : new Response('{"id":"14"}'));
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(finish).toBeDefined());
  expect((screen.getByRole("button", { name: "删除页面" }) as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByLabelText("更换图片") as HTMLInputElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "关闭弹窗" }));
  expect(onClose).not.toHaveBeenCalled();
  await act(async () => finish(new Response('{"id":"31"}')));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(onClose).toHaveBeenCalledOnce();
});

it("cancels an old page upload when the file changes without creating a version or closing the new form", async () => {
  const view = mount();
  selectReplacement();
  let finish!: (response: Response) => void, signal!: AbortSignal;
  vi.mocked(fetch).mockImplementation(async (_path, options) => {
    signal = options?.signal as AbortSignal;
    return new Promise(resolve => { finish = resolve; });
  });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(finish).toBeDefined());
  view.update({ ...page, id: "14", name: "02.jpg", display_name: "02" });
  expect(signal.aborted).toBe(true);
  await act(async () => finish(new Response('{"id":"31"}')));
  expect(fetch).toHaveBeenCalledOnce();
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("02");
  expect(screen.queryByText("已选择：updated")).toBeNull();
});

it("offers replacement only for image pages", () => {
  mount({ ...page, kind: "folder", active_version_id: null });
  expect(screen.queryByLabelText("更换图片")).toBeNull();
});

it("edits the independent display name without changing or deriving the original filename",async()=>{
 mount({...page,display_name:"封面.初稿"});
 expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("封面.初稿");
 expect((screen.getByLabelText("显示名称") as HTMLInputElement).maxLength).toBe(-1);
 fireEvent.change(screen.getByLabelText("显示名称"),{target:{value:"封面.修订"}});
 fireEvent.click(screen.getByRole("button",{name:"保存"}));
 await waitFor(()=>expect(onChanged).toHaveBeenCalledOnce());
 expect(fetch).toHaveBeenCalledWith("/api/files/12",expect.objectContaining({method:"PATCH",body:JSON.stringify({expected_version:3,display_name:"封面.修订"})}));
});

it.each(["封面/修订\\待校对", ".", "..", "🙂".repeat(255)])("saves the display label %s without uploading or renaming the physical file", async displayName => {
  mount();
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: displayName } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(fetch).toHaveBeenCalledExactlyOnceWith("/api/files/12", expect.objectContaining({
    method: "PATCH", body: JSON.stringify({ expected_version: 3, display_name: displayName }),
  }));
});

it("opens the hidden image selector from an accessible keyboard button and can cancel its preview", async () => {
 mount();
 const input=screen.getByLabelText("更换图片") as HTMLInputElement;
 expect(input.hidden).toBe(true);
 const click=vi.spyOn(input,"click");
 const button=screen.getByRole("button",{name:"选择图片"});button.focus();
 await userEvent.setup().keyboard("{Enter}");
 expect(click).toHaveBeenCalledOnce();
 selectReplacement();
 expect(screen.getByRole("button",{name:"重新选择图片"})).toBeTruthy();
 expect(screen.queryByText("updated.png")).toBeNull();
 fireEvent.click(screen.getByRole("button",{name:"取消更换"}));
 expect(screen.queryByRole("img",{name:"更换图片预览"})).toBeNull();
 expect(screen.getByRole("button",{name:"选择图片"})).toBeTruthy();
 expect(fetch).not.toHaveBeenCalled();
});

it("follows a remote rename while clean without turning the old name into a new write", () => {
  const view = mount();
  view.update({ ...page, display_name: "远端新名称", version: 4 });
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("远端新名称");
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
  expect(fetch).not.toHaveBeenCalled();
});

it("keeps a rename draft on its original version until the user discards it", async () => {
  const view = mount();
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "我的草稿" } });
  view.update({ ...page, display_name: "别人的名称", version: 4 });
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("我的草稿");
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(screen.getByLabelText("显示名称").closest("form")!);
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "载入最新信息" }));
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("别人的名称");
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "核对后的名称" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledWith("/api/files/12", expect.objectContaining({
    method: "PATCH", body: JSON.stringify({ expected_version: 4, display_name: "核对后的名称" }),
  })));
});

it("restores a file name after leaving and clears it only when the dialog is explicitly cancelled", () => {
  const first = mount();
  fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "尚未上传的名称" } });
  first.unmount();
  const second = mount();
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe("尚未上传的名称");
  fireEvent.click(screen.getByRole("button", { name: "关闭弹窗" }));
  second.unmount();
  mount();
  expect((screen.getByLabelText("显示名称") as HTMLInputElement).value).toBe(page.display_name);
  expect(fetch).not.toHaveBeenCalled();
});

it("acknowledges a committed rename after changing files without consuming the new file draft",async()=>{
  const account={id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false};
  useWorkspace.getState().setUser(account);useWorkspace.getState().setActiveTeam("team");
  let finish!:(response:Response)=>void;
  vi.mocked(fetch).mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));
  const view=mount(),other={...page,id:"14",name:"02.jpg",display_name:"02"};
  fireEvent.change(screen.getByLabelText("显示名称"),{target:{value:"第一张的新名"}});
  fireEvent.click(screen.getByRole("button",{name:"保存"}));
  await waitFor(()=>expect(finish).toBeDefined());
  view.update(other);
  fireEvent.change(screen.getByLabelText("显示名称"),{target:{value:"第二张的未保存名称"}});
  await act(async()=>finish(new Response(JSON.stringify({...page,display_name:"第一张的新名",version:4}))));
  expect(screen.getByDisplayValue("第二张的未保存名称")).toBeTruthy();
  expect(onChanged).not.toHaveBeenCalled();expect(onClose).not.toHaveBeenCalled();
  view.update({...page,display_name:"第一张的新名",version:4});
  expect(screen.getByDisplayValue("第一张的新名")).toBeTruthy();
  expect(screen.queryByText(/文件已被其他人修改/)).toBeNull();
  expect((screen.getByRole("button",{name:"保存"}) as HTMLButtonElement).disabled).toBe(true);
});

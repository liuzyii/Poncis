import { StrictMode, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { useWorkspace } from "../lib/store";
import type { Task, TrackedTask } from "../lib/types";
import { NoticeProvider } from "./ui";
import { ExportDialog, PrefillButton, TasksPanel } from "./tasks";
import { ActionMenu } from "./action-menu";
vi.mock("@tanstack/react-router",()=>({Link:({children,params,...props}:{children:ReactNode;params:{projectId:string;fileId:string};className:string})=><a {...props} href={`/projects/${params.projectId}/files/${params.fileId}`}>{children}</a>}));

function account(id: string) {
  return { id, name: id, email: `${id}@example.invalid`, admin: false, disabled: false, is_placeholder: false };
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

function exportDialog(projectId: string, onOpenChange = vi.fn()) {
  return <ExportDialog projectId={projectId} open onOpenChange={onOpenChange} />;
}

beforeEach(() => {
  sessionStorage.clear();
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser(account("member"));
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(() => vi.restoreAllMocks());

function show(children: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const view = render(children, {
    wrapper: ({ children }) => <QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider>,
  });
  return { ...view, client };
}

function prefill() {
  return screen.getByRole("button", { name: "预填缺项" }) as HTMLButtonElement;
}

function taskHistory() {
  return screen.getByRole("button", { name: /最近的任务/ });
}

function openTaskHistory() {
  fireEvent.click(taskHistory());
}

it("automatically translates only existing originals with an explicit server flag and no replacement request", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ task_ids: [] })));
  show(<PrefillButton projectId="project" targetId="target" fileId="page" label="自动翻译" existingSourcesOnly />);
  const translate = screen.getByRole("button", { name: "自动翻译" });
  fireEvent.pointerEnter(translate.parentElement!);
  expect(screen.getByRole("tooltip").textContent).toContain("不识别图片、新建原文");
  expect(screen.getByRole("tooltip").textContent).toContain("保留已有译文及未保存草稿");
  expect(screen.getByRole("tooltip").textContent).toContain("项目名称、项目说明和项目集共享术语表");
  fireEvent.click(translate);
  await screen.findByText("当前页没有缺少的译文。");
  expect(fetch).toHaveBeenCalledOnce();
  expect(fetch.mock.calls[0][0]).toBe("/api/files/page/prefill");
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ target_id: "target", existing_sources_only: true });
  expect(new Headers(fetch.mock.calls[0][1]?.headers).get("Idempotency-Key")).toBeTruthy();
});

it("keeps translation-only and discovery requests in separate idempotent scopes", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("响应丢失"));
  const view = show(<PrefillButton projectId="project" targetId="target" fileId="page" label="自动翻译" existingSourcesOnly />);
  fireEvent.click(screen.getByRole("button", { name: "自动翻译" }));
  await screen.findByText("响应丢失");
  const firstKey = new Headers(fetch.mock.calls[0][1]?.headers).get("Idempotency-Key");
  view.rerender(<PrefillButton projectId="project" targetId="target" fileId="page" />);
  await waitFor(() => expect(screen.queryByText("响应丢失")).toBeNull());
  fireEvent.click(prefill());
  await screen.findByText("响应丢失");
  expect(JSON.parse(fetch.mock.calls[1][1]?.body as string)).toEqual({ target_id: "target" });
  expect(new Headers(fetch.mock.calls[1][1]?.headers).get("Idempotency-Key")).not.toBe(firstKey);
});

it("submits a whole-chapter selected-only export with the chosen LabelPlus format", async () => {
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ task_id: "export-task" }))),
    onOpenChange = vi.fn(), user = userEvent.setup();
  show(<StrictMode>{exportDialog("project", onOpenChange)}</StrictMode>);
  for (const name of ["导出格式", "译文"]) {
    screen.getByRole("combobox", { name }).focus();
    await user.keyboard("{Enter}");
    await screen.findByRole("listbox");
    await user.keyboard("{End}{Enter}");
  }
  fireEvent.click(screen.getByRole("button", { name: "创建导出" }));
  await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
  expect(fetch).toHaveBeenCalledOnce();
  expect(fetch.mock.calls[0][0]).toBe("/api/projects/project/exports");
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ format: "labelplus", mode: "selected_only" });
  expect(screen.queryByLabelText("目标语言")).toBeNull();
  expect(screen.queryByText(/范围：/)).toBeNull();
  expect(new Headers(fetch.mock.calls[0][1]?.headers).get("Idempotency-Key")).toBeTruthy();
  expect(useWorkspace.getState().tasks).toEqual([{ id: "export-task", kind: "export", title: "导出文件", projectId: "project" }]);
});

it.each(["queued", "running"])("blocks only the format of a cached %s project export", async status => {
  const fetch = vi.spyOn(globalThis, "fetch"), user = userEvent.setup();
  const { client } = show(exportDialog("project"));
  act(() => client.setQueryData(["exports", "member", "team", "project", null], {
    items: [{ id: "existing-export", project_id: "project", format: "zip", status }],
  }));
  expect(screen.getByText("本项目已有 zip 导出正在排队或生成，请等待完成后再创建同格式导出。")).toBeTruthy();
  expect((screen.getByRole("button", { name: "创建导出" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(screen.getByRole("button", { name: "创建导出" }).closest("form")!);
  expect(fetch).not.toHaveBeenCalled();
  screen.getByRole("combobox", { name: "导出格式" }).focus();
  await user.keyboard("{Enter}");
  await screen.findByRole("listbox");
  await user.keyboard("{End}{Enter}");
  expect((screen.getByRole("button", { name: "创建导出" }) as HTMLButtonElement).disabled).toBe(false);
  expect(screen.queryByText(/本项目已有 zip/)).toBeNull();
});

it("unblocks a completed task despite a stale running list and ignores other projects or teams", () => {
  const { client } = show(exportDialog("project"));
  act(() => {
    client.setQueryData(["exports", "member", "team", "project", null], {
      items: [{ id: "existing-export", project_id: "project", format: "zip", status: "running" }],
    });
    client.setQueryData(["task", "export", "existing-export"], {
      task: { id: "existing-export", project_id: "project", format: "zip", status: "succeeded" },
    });
    client.setQueryData(["task", "export", "another-project"], {
      task: { id: "another-project", project_id: "other-project", format: "zip", status: "running" },
    });
    client.setQueryData(["exports", "member", "other-team", "project", null], {
      items: [{ id: "other-team", project_id: "project", format: "zip", status: "running" }],
    });
  });
  expect((screen.getByRole("button", { name: "创建导出" }) as HTMLButtonElement).disabled).toBe(false);
  expect(screen.queryByText(/本项目已有/)).toBeNull();
});

it.each(["account", "team", "project", "unmount"] as const)("keeps a late export response out of the changed %s interface", async changed => {
  let resolve!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(ok => { resolve = ok; })),
    onOpenChange = vi.fn(), view = show(exportDialog("original-project", onOpenChange));
  const invalidate = vi.spyOn(view.client, "invalidateQueries");
  fireEvent.click(screen.getByRole("button", { name: "创建导出" }));
  await waitFor(() => expect(resolve).toBeDefined());
  expect((screen.getByRole("button", { name: "创建导出" }) as HTMLButtonElement).disabled).toBe(true);
  for (const selector of screen.getAllByRole("combobox")) expect((selector as HTMLButtonElement).disabled).toBe(true);
  if (changed === "account") act(() => useWorkspace.getState().setUser(account("other-member")));
  else if (changed === "team") act(() => useWorkspace.getState().setActiveTeam("other-team"));
  else if (changed === "project") view.rerender(exportDialog("other-project", onOpenChange));
  else view.unmount();
  await act(async () => resolve(new Response(JSON.stringify({ task_id: "original-export" }))));
  expect(onOpenChange).not.toHaveBeenCalled();
  expect(screen.queryByText("已创建导出快照，完成后可以下载。")).toBeNull();
  if (changed === "account") {
    expect(useWorkspace.getState().tasks).toEqual([]);
    expect(invalidate).not.toHaveBeenCalled();
  } else {
    expect(useWorkspace.getState().tasks).toEqual([{ id: "original-export", kind: "export", title: "导出文件", projectId: "original-project" }]);
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["task", "export", "original-export"] });
  }
  expect(fetch).toHaveBeenCalledOnce();
});

it("reuses the admission key for a lost export response and hides an old scope's error", async () => {
  const keys: string[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    keys.push(new Headers(options?.headers).get("Idempotency-Key")!);
    if (keys.length === 1) throw new Error("导出响应丢失");
    return new Response(JSON.stringify({ task_id: "retained-export" }));
  });
  const onOpenChange = vi.fn(), view = show(exportDialog("project", onOpenChange));
  fireEvent.click(screen.getByRole("button", { name: "创建导出" }));
  await screen.findByText("导出响应丢失");
  fireEvent.click(screen.getByRole("button", { name: "创建导出" }));
  await waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false));
  expect(keys).toHaveLength(2);
  expect(keys[1]).toBe(keys[0]);
  view.rerender(exportDialog("other-project", onOpenChange));
  expect(screen.queryByText("导出响应丢失")).toBeNull();
});

it("does not display a late export failure or block the next chapter's export", async () => {
  let reject!: (error: Error) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>((_resolve, fail) => { reject = fail; }));
  const onOpenChange = vi.fn(), view = show(exportDialog("original-project", onOpenChange));
  fireEvent.click(screen.getByRole("button", { name: "创建导出" }));
  await waitFor(() => expect(reject).toBeDefined());
  view.rerender(exportDialog("other-project", onOpenChange));
  await act(async () => reject(new Error("上一话导出响应失败")));
  expect(screen.queryByText("上一话导出响应失败")).toBeNull();
  expect((screen.getByRole("button", { name: "创建导出" }) as HTMLButtonElement).disabled).toBe(false);
  expect(onOpenChange).not.toHaveBeenCalled();
  expect(useWorkspace.getState().tasks).toEqual([]);
});

it("reports missing translations without promising a ZIP-only error report for every format", async () => {
  useWorkspace.getState().addTasks([{ id: "labelplus-task", projectId: "project", kind: "export", title: "导出文件" }]);
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({
    task: { id: "labelplus-task", project_id: "project", format: "labelplus", status: "succeeded", error: null, artifact_asset_id: "export-asset" },
    warnings: [{ source_id: "first", kind: "missing_translation" }, { source_id: "second", kind: "missing_translation" }], file_count: 18,
  })));
  show(<TasksPanel projectId="project" />);
  openTaskHistory();
  await screen.findByText("2 处缺少译文");
  expect(screen.queryByText(/详情随导出文件附上/)).toBeNull();
  expect(screen.getByRole("button", { name: "下载" })).toBeTruthy();
});

it("downloads an export using a connected same-page attachment link and removes it afterwards", async () => {
  useWorkspace.getState().addTasks([{ id: "zip-task", projectId: "project", kind: "export", title: "导出文件" }]);
  let resolveSigning!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    if (path === "/api/assets/zip-asset/access?variant=download") {
      return new Promise<Response>(resolve => { resolveSigning = resolve; });
    }
    expect(path).toBe("/api/exports/zip-task");
    return new Response(JSON.stringify({
      task: { id: "zip-task", project_id: "project", status: "succeeded", error: null, artifact_asset_id: "zip-asset" },
      warnings: [], file_count: 18,
    }));
  });
  const clicked: HTMLAnchorElement[] = [],
    click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function(this: HTMLAnchorElement) {
      clicked.push(this);
      expect(this.isConnected).toBe(true);
      expect(document.body.contains(this)).toBe(true);
      expect(this.getAttribute("target")).toBeNull();
      expect(this.href).toBe("https://storage.example.invalid/complete.zip");
    });
  show(<TasksPanel projectId="project" />);
  openTaskHistory();
  fireEvent.click(await screen.findByRole("button", { name: "下载" }));
  await waitFor(() => expect(resolveSigning).toBeDefined());
  expect(click).not.toHaveBeenCalled();
  await act(async () => resolveSigning(new Response(JSON.stringify({ url: "https://storage.example.invalid/complete.zip", expires_at: "2030-01-01T00:00:00Z" }))));
  await waitFor(() => expect(click).toHaveBeenCalledOnce());
  expect(clicked[0].isConnected).toBe(false);
  expect(document.body.contains(clicked[0])).toBe(false);
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(fetch.mock.calls[1][1]?.method).toBe("GET");
  expect(screen.queryByText(/下载失败/)).toBeNull();
});
it("does not download the previous account's artifact after a late signing response",async()=>{
 useWorkspace.getState().addTasks([{id:"export-task",projectId:"project",kind:"export",title:"导出文件"}]);
 let finish!:(value:Response)=>void;
 vi.spyOn(globalThis,"fetch").mockImplementation(async path=>String(path).includes("/assets/")
  ?new Promise(resolve=>{finish=resolve;}):new Response(JSON.stringify({task:{id:"export-task",project_id:"project",status:"succeeded",artifact_asset_id:"asset"},warnings:[],file_count:1})));
 const click=vi.spyOn(HTMLAnchorElement.prototype,"click").mockImplementation(()=>{});
 show(<TasksPanel projectId="project"/>);openTaskHistory();
 fireEvent.click(await screen.findByRole("button",{name:"下载"}));
 await waitFor(()=>expect(finish).toBeDefined());
 act(()=>useWorkspace.getState().setUser(account("other")));
 await act(async()=>finish(new Response(JSON.stringify({url:"https://example.invalid/old-account-file"}))));
 expect(click).not.toHaveBeenCalled();
});

it.each(["prefill", "analysis", "export"] as const)("opens newly admitted %s tasks and keeps their progress reachable", async kind => {
  let status: Task["status"] = "running";
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => {
    const task: Task = { id: "new-task", project_id: "project", status, error: null,
      ...(kind === "export" && status === "succeeded" ? { artifact_asset_id: "export-asset" } : {}) };
    return new Response(JSON.stringify(kind === "export" ? { task, warnings: [], file_count: 1 } : task));
  });
  const view = show(<TasksPanel projectId="project" />);
  expect(screen.queryByRole("button", { name: /最近的任务/ })).toBeNull();
  act(() => useWorkspace.getState().addTasks([{ id: "new-task", projectId: "project", kind, title: "新受理任务" }]));
  await screen.findByRole("button", { name: "取消任务" });
  expect(taskHistory().getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("新受理任务")).toBeTruthy();
  view.rerender(<TasksPanel projectId="project" />);
  expect(taskHistory().getAttribute("aria-expanded")).toBe("true");
  await act(async () => { status = "succeeded"; await view.client.invalidateQueries({ queryKey: ["task", kind, "new-task"] }); });
  await screen.findByText("已完成");
  if (kind === "export") expect(screen.getByRole("button", { name: "下载" })).toBeTruthy();
});

it("keeps older receipts reachable when more than fifty tasks are admitted", async () => {
  useWorkspace.getState().addTasks(Array.from({ length: 50 }, (_, index) => ({
    id: `old-${index}`, kind: "prefill", title: `旧任务 ${index}`, projectId: "project",
  })));
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => new Response(JSON.stringify({
    id: String(path).split("/")[3], project_id: "project", status: "running", error: null,
  })));
  show(<TasksPanel projectId="project" />);
  expect(taskHistory().getAttribute("aria-expanded")).toBe("false");
  expect(fetch).not.toHaveBeenCalled();
  act(() => useWorkspace.getState().addTasks([{ id: "latest", kind: "prefill", title: "最新任务", projectId: "project" }]));
  await screen.findByText("最新任务");
  expect(useWorkspace.getState().tasks).toHaveLength(51);
  expect(taskHistory().getAttribute("aria-expanded")).toBe("true");
});

it("keeps unrelated admissions collapsed and resets history when the project changes", async () => {
  useWorkspace.getState().addTasks([{ id: "old-task", kind: "prefill", title: "已有任务", projectId: "project" }]);
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => new Response(JSON.stringify({
    id: String(path).split("/")[3], project_id: "project", status: "succeeded", error: null,
  })));
  const view = show(<TasksPanel projectId="project" />);
  act(() => useWorkspace.getState().addTasks([{ id: "other-task", kind: "prefill", title: "另一话任务", projectId: "other-project" }]));
  expect(taskHistory().getAttribute("aria-expanded")).toBe("false");
  expect(fetch).not.toHaveBeenCalled();
  openTaskHistory();
  await screen.findByText("已完成");
  view.rerender(<TasksPanel projectId="project" />);
  expect(taskHistory().getAttribute("aria-expanded")).toBe("true");
  view.rerender(<TasksPanel projectId="other-project" />);
  expect(taskHistory().getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByText("另一话任务")).toBeNull();
  act(() => useWorkspace.getState().addTasks([{ id: "other-new-task", kind: "analysis", title: "另一话新识别", projectId: "other-project" }]));
  await screen.findByText("另一话新识别");
  expect(taskHistory().getAttribute("aria-expanded")).toBe("true");
});

it.each(["success", "failure"] as const)("keeps a late %s in the originating prefill scope after switching pages", async outcome => {
  let resolve!: (value: Response) => void, reject!: (error: Error) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>((ok, fail) => {
    resolve = ok; reject = fail;
  }));
  const { rerender } = show(<PrefillButton projectId="original-project" targetId="original-target" fileId="original-page" />);
  fireEvent.click(prefill());
  await waitFor(() => expect(resolve).toBeDefined());
  expect(prefill().disabled).toBe(true);
  expect(fetch.mock.calls[0][0]).toBe("/api/files/original-page/prefill");
  expect(JSON.parse(fetch.mock.calls[0][1]?.body as string)).toEqual({ target_id: "original-target" });

  rerender(<PrefillButton projectId="new-project" targetId="new-target" fileId="new-page" />);
  await waitFor(() => expect(prefill().disabled).toBe(false));
  await act(async () => {
    if (outcome === "success") resolve(new Response(JSON.stringify({ task_ids: ["original-task"] })));
    else reject(new Error("旧页预填响应失败"));
  });
  if (outcome === "success") {
    await waitFor(() => expect(useWorkspace.getState().tasks).toHaveLength(1));
    expect(useWorkspace.getState().tasks[0]).toMatchObject({ id: "original-task", kind: "prefill", projectId: "original-project" });
  } else {
    expect(useWorkspace.getState().tasks).toEqual([]);
  }
  expect(screen.queryByText("旧页预填响应失败")).toBeNull();
  expect(prefill().disabled).toBe(false);
});

it("does not put an old account's late prefill task or notice into the new account", async () => {
  let resolve!: (value: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>(ok => { resolve = ok; }));
  show(<PrefillButton projectId="project" targetId="target" fileId="page" />);
  fireEvent.click(prefill());
  await waitFor(() => expect(resolve).toBeDefined());
  act(() => { useWorkspace.getState().setUser(account("other-member")); });
  await waitFor(() => expect(prefill().disabled).toBe(false));
  await act(async () => { resolve(new Response(JSON.stringify({ task_ids: ["old-account-task"] }))); });
  expect(useWorkspace.getState().user?.id).toBe("other-member");
  expect(useWorkspace.getState().tasks).toEqual([]);
  expect(screen.queryByText(/已安排/)).toBeNull();
  expect(prefill().disabled).toBe(false);
});

it("reuses the same admission key when retrying a lost prefill response in the same scope", async () => {
  const keys: string[] = [];
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (options?.method === "GET") {
      expect(path).toBe("/api/prefill-tasks/retained-task");
      return new Response(JSON.stringify({ id: "retained-task", project_id: "project", file_id: "page", target_id: "target", status: "running", error: null }));
    }
    expect(path).toBe("/api/files/page/prefill");
    expect(options?.method).toBe("POST");
    expect(JSON.parse(options?.body as string)).toEqual({ target_id: "target" });
    keys.push(new Headers(options?.headers).get("Idempotency-Key")!);
    if (keys.length === 1) throw new Error("响应丢失");
    return new Response(JSON.stringify({ task_ids: ["retained-task"] }));
  });
  show(<PrefillButton projectId="project" targetId="target" fileId="page" />);
  fireEvent.click(prefill());
  await screen.findByText("响应丢失");
  fireEvent.click(prefill());
  await waitFor(() => expect(useWorkspace.getState().tasks).toHaveLength(1));
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(2);
  expect(keys[0]).toBeTruthy();
  expect(keys[1]).toBe(keys[0]);
  expect(useWorkspace.getState().tasks[0]).toMatchObject({ id: "retained-task", projectId: "project" });
});

it("paginates nineteen tasks in groups of eight and keeps the final task cancellable", async () => {
  const tasks: TrackedTask[] = Array.from({ length: 19 }, (_, index) => ({
    id: `task-${index + 1}`, kind: "prefill", title: `本话任务 ${index + 1}`, projectId: "project",
  }));
  useWorkspace.getState().addTasks([...tasks, { id: "foreign-task", kind: "prefill", title: "其他话任务", projectId: "other-project" }]);
  const cancelled = new Set<string>();
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    const parts = String(path).split("/"), id = parts[3];
    if (options?.method === "POST") {
      expect(parts[4]).toBe("cancel");
      cancelled.add(id);
    }
    return new Response(JSON.stringify({ id, project_id: "project", status: cancelled.has(id) ? "cancelled" : "running", error: null }));
  });
  show(<TasksPanel projectId="project" />);
  expect(taskHistory().getAttribute("aria-expanded")).toBe("false");
  expect(fetch).not.toHaveBeenCalled();
  openTaskHistory();
  await waitFor(() => expect(screen.getAllByRole("button", { name: "取消任务" })).toHaveLength(8));
  expect(screen.queryByText("本话任务 19")).toBeNull();
  expect(screen.queryByText("其他话任务")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "下一页" }));
  await waitFor(() => expect(screen.getAllByRole("button", { name: "取消任务" })).toHaveLength(8));
  expect(screen.queryByText("本话任务 1")).toBeNull();
  expect(screen.getByText("本话任务 16")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "下一页" }));
  await waitFor(() => expect(screen.getAllByRole("button", { name: "取消任务" })).toHaveLength(3));
  expect(screen.queryByText("本话任务 9")).toBeNull();
  for (const task of tasks.slice(16)) {
    const row = screen.getByText(task.title).closest(".task-row")!;
    expect((within(row as HTMLElement).getByRole("button", { name: "取消任务" }) as HTMLButtonElement).disabled).toBe(false);
  }
  const last = screen.getByText("本话任务 19").closest(".task-row") as HTMLElement;
  fireEvent.click(within(last).getByRole("button", { name: "取消任务" }));
  await waitFor(() => expect(within(last).getByText("已取消")).toBeTruthy());
  const request = fetch.mock.calls.find(([path, options]) => path === "/api/prefill-tasks/task-19/cancel" && options?.method === "POST");
  expect(request).toBeDefined();
  expect(JSON.parse(request![1]?.body as string)).toEqual({});
});

it("shows an expanded task as loading until its actual completed status arrives", async () => {
  const tasks: TrackedTask[] = Array.from({ length: 9 }, (_, index) => ({
    id: `task-${index + 1}`, kind: "prefill", title: `本话任务 ${index + 1}`, projectId: "project",
  }));
  useWorkspace.getState().addTasks(tasks);
  let finishRead!: (response: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    const id = String(path).split("/")[3];
    if (id === "task-9") return new Promise<Response>(resolve => { finishRead = resolve; });
    return new Response(JSON.stringify({ id, project_id: "project", status: "succeeded", error: null }));
  });
  show(<TasksPanel projectId="project" />);
  openTaskHistory();
  await waitFor(() => expect(screen.getAllByText("已完成")).toHaveLength(8));
  fireEvent.click(screen.getByRole("button", { name: "下一页" }));
  const row = screen.getByText("本话任务 9").closest(".task-row") as HTMLElement;
  await waitFor(() => expect(finishRead).toBeDefined());
  expect(within(row).getByText("读取任务…")).toBeTruthy();
  expect(row.getAttribute("aria-busy")).toBe("true");
  expect(row.querySelector(".spin")).toBeTruthy();
  expect(within(row).queryByText("排队中")).toBeNull();
  expect(within(row).queryByRole("button", { name: "取消任务" })).toBeNull();
  await act(async () => finishRead(new Response(JSON.stringify({ id: "task-9", project_id: "project", status: "succeeded", error: null }))));
  await waitFor(() => expect(within(row).getByText("已完成")).toBeTruthy());
  expect(within(row).queryByText("读取任务…")).toBeNull();
  expect(row.getAttribute("aria-busy")).toBe("false");
  expect(within(row).queryByRole("button", { name: "取消任务" })).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(9);
});

it("jumps directly to the last of five thousand tasks without mounting or reading the intermediate pages", async () => {
  // Freeze only long polling timers; menu and query notification timers stay real.
  // This assertion concerns initial page reads, regardless of machine load during keyboard navigation.
  const schedule = globalThis.setInterval;
  vi.spyOn(globalThis, "setInterval").mockImplementation(((callback: TimerHandler, delay?: number, ...args: unknown[]) =>
    schedule(callback, delay !== undefined && delay >= 1000 ? 60_000 : delay, ...args)) as typeof setInterval);
  useWorkspace.getState().addTasks(Array.from({ length: 5000 }, (_, index) => ({
    id: String(index + 1), kind: "analysis", title: `本话任务 ${index + 1}`, projectId: "project",
  })));
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
    const id = String(path).split("/").at(-1)!;
    return new Response(JSON.stringify({ id, project_id: "project", status: "running", error: null }));
  });
  const user = userEvent.setup();
  show(<TasksPanel projectId="project" />);
  openTaskHistory();
  await waitFor(() => expect(screen.getAllByRole("button", { name: "取消任务" })).toHaveLength(8));
  screen.getByRole("combobox", { name: "任务页码" }).focus();
  await user.keyboard("{Enter}");
  await screen.findByRole("listbox");
  await user.keyboard("{End}{Enter}");
  await screen.findByText("本话任务 5000");
  await waitFor(() => expect(screen.getAllByRole("button", { name: "取消任务" })).toHaveLength(8));
  expect(screen.queryByText("本话任务 1")).toBeNull();
  expect(screen.queryByText("本话任务 4992")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(16);
  expect((screen.getByRole("button", { name: "下一页" }) as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "上一页" }) as HTMLButtonElement).disabled).toBe(false);
});

it("opens a recognition task's actual page from its returned file context",async()=>{
 useWorkspace.getState().addTasks([{id:"recognition",projectId:"project",kind:"analysis",title:"识别并打标"}]);
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({id:"recognition",project_id:"project",file_id:"actual-page",status:"succeeded",error:null})));
 show(<TasksPanel projectId="project"/>);
 openTaskHistory();
 const link=await screen.findByRole("link",{name:"打开页面"});
 expect(link.getAttribute("href")).toBe("/projects/project/files/actual-page");
});

it("shows the returned page name for a batch prefill task and opens that specific page without another read",async()=>{
 useWorkspace.getState().addTasks([{id:"prefill-page",projectId:"project",kind:"prefill",title:"预填项目"}]);
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({id:"prefill-page",project_id:"project",file_id:"specific-page",page_name:"第 19 页.jpg",status:"succeeded",filled_count:3,skipped_count:0,error:null})));
 show(<TasksPanel projectId="project"/>);
 openTaskHistory();
 const link=await screen.findByRole("link",{name:"第 19 页.jpg"});
 expect(link.getAttribute("href")).toBe("/projects/project/files/specific-page");
 expect(screen.getByText("预填项目")).toBeTruthy();
 expect(fetch).toHaveBeenCalledOnce();
 expect(fetch.mock.calls[0][0]).toBe("/api/prefill-tasks/prefill-page");
});

it.each([
 { kind: "prefill" as const, code: "model_failed", message: "翻译请求失败，可以重试" },
 { kind: "analysis" as const, code: "model_failed", message: "图像识别请求失败，可以重试" },
 { kind: "prefill" as const, code: "preflight_failed", message: "页面已变更或暂时不可读，请回到该页重新预填" },
 { kind: "analysis" as const, code: "page_changed", message: "原稿或条目已变更，请回到该页重新识别" },
 { kind: "analysis" as const, code: "commit_failed", message: "结果未写入，可重试；页面已变更时请重新发起" },
 { kind: "analysis" as const, code: "response_save_failed", message: "结果未能保存，重试可能重新生成。" },
])("explains $kind $code and keeps its specific page reachable", async ({ kind, code, message }) => {
 useWorkspace.getState().addTasks([{ id: "failed-task", projectId: "project", kind, title: "自动化任务" }]);
 vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({
  id: "failed-task", project_id: "project", file_id: "actual-page", page_name: "第 3 页.jpg", status: "failed", error: code,
 })));
 show(<TasksPanel projectId="project" />);
 openTaskHistory();
 await screen.findByText(new RegExp(message));
 expect(screen.getByRole("link", { name: "第 3 页.jpg" }).getAttribute("href")).toBe("/projects/project/files/actual-page");
 expect(screen.getByRole("button", { name: "重试任务" })).toBeTruthy();
 expect(screen.queryByRole("button", { name: "取消任务" })).toBeNull();
});

it("reloads an unread task status instead of submitting a task retry", async () => {
 useWorkspace.getState().addTasks([{ id: "unread-task", projectId: "project", kind: "prefill", title: "预填当前页" }]);
 let reads = 0;
 const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async () => {
  if (++reads === 1) throw new Error("任务状态暂不可读");
  return new Response(JSON.stringify({ id: "unread-task", project_id: "project", status: "succeeded", filled_count: 4, error: null }));
 });
 show(<TasksPanel projectId="project" />);
 openTaskHistory();
 await screen.findByText("任务状态暂不可读");
 expect(screen.queryByRole("button", { name: "重试任务" })).toBeNull();
 fireEvent.click(screen.getByRole("button", { name: "重新加载" }));
 await screen.findByText("已完成");
 expect(fetch).toHaveBeenCalledTimes(2);
 for (const [path, options] of fetch.mock.calls) {
  expect(path).toBe("/api/prefill-tasks/unread-task");
  expect(options?.method).toBe("GET");
 }
 expect(screen.queryByText("任务状态暂不可读")).toBeNull();
});

it("explains a prefill admission conflict as a page reload instead of a translation save", async () => {
 vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ error: { code: "conflict", message: "Original file version is no longer active" } }), { status: 409 }));
 show(<PrefillButton projectId="project" targetId="target" fileId="page" />);
 fireEvent.click(prefill());
 await screen.findByText("页面状态已变更，请重新载入后再试。");
 expect(screen.queryByText(/草稿仍保留|再保存/)).toBeNull();
 expect(useWorkspace.getState().tasks).toEqual([]);
 expect(prefill().disabled).toBe(false);
});

it("keeps an admitted page busy across page switches and remounts until its task finishes", async () => {
 let status = "running";
 const keys: string[] = [];
 const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
  if (options?.method === "POST") {
   keys.push(new Headers(options.headers).get("Idempotency-Key")!);
   return new Response(JSON.stringify({ task_ids: ["page-task"] }));
  }
  expect(path).toBe("/api/prefill-tasks/page-task");
  return new Response(JSON.stringify({ id: "page-task", project_id: "project", file_id: "page", target_id: "target", status, error: null }));
 });
 const view = show(<PrefillButton projectId="project" targetId="target" fileId="page" />);
 fireEvent.click(prefill());
 await waitFor(() => expect(fetch.mock.calls.some(([path]) => path === "/api/prefill-tasks/page-task")).toBe(true));
 expect(prefill().disabled).toBe(true);
 expect(prefill().getAttribute("aria-busy")).toBe("true");
 fireEvent.click(prefill());
 expect(keys).toHaveLength(1);
 view.rerender(<PrefillButton projectId="project" targetId="target" fileId="other-page" />);
 expect(prefill().disabled).toBe(false);
 view.rerender(<PrefillButton projectId="project" targetId="target" fileId="page" />);
 expect(prefill().disabled).toBe(true);
 view.unmount();
 const returned = show(<PrefillButton projectId="project" targetId="target" fileId="page" />);
 expect(prefill().disabled).toBe(true);
 await waitFor(() => expect(returned.client.getQueryData<Task>(["task", "prefill", "page-task"])?.status).toBe("running"));
 await act(async () => { status = "succeeded"; await returned.client.invalidateQueries({ queryKey: ["task", "prefill", "page-task"] }); });
 await waitFor(() => expect(prefill().disabled).toBe(false));
 expect(prefill().getAttribute("aria-busy")).toBe("false");
 fireEvent.click(prefill());
 await waitFor(() => expect(keys).toHaveLength(2));
 expect(keys[1]).not.toBe(keys[0]);
});

it("keeps a project prefill busy until every admitted page settles and shares the task list reads", async () => {
 const statuses: Record<string, string> = { "one-task": "running", "two-task": "queued" };
 const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
  if (options?.method === "POST") return new Response(JSON.stringify({ task_ids: ["one-task", "two-task"] }));
  const id = String(path).split("/")[3];
  return new Response(JSON.stringify({ id, project_id: "project", file_id: id === "one-task" ? "one-page" : "two-page", target_id: "target", status: statuses[id], error: null }));
 });
 const view = show(<><PrefillButton projectId="project" targetId="target" /><TasksPanel projectId="project" /></>);
 fireEvent.click(prefill());
 await waitFor(() => expect(screen.getAllByRole("button", { name: "取消任务" })).toHaveLength(2));
 expect(prefill().disabled).toBe(true);
 expect(fetch.mock.calls.filter(([, options]) => options?.method === "GET")).toHaveLength(2);
 fireEvent.click(prefill());
 expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
 fireEvent.click(taskHistory());
 expect(taskHistory().getAttribute("aria-expanded")).toBe("false");
 expect(screen.queryByRole("button", { name: "取消任务" })).toBeNull();
 expect(prefill().disabled).toBe(true);
 await act(async () => { statuses["one-task"] = "succeeded"; await view.client.invalidateQueries({ queryKey: ["task", "prefill", "one-task"] }); });
 expect(prefill().disabled).toBe(true);
 await act(async () => { statuses["two-task"] = "cancelled"; await view.client.invalidateQueries({ queryKey: ["task", "prefill", "two-task"] }); });
 await waitFor(() => expect(prefill().disabled).toBe(false));
 expect(taskHistory().getAttribute("aria-expanded")).toBe("false");
});

it("keeps every page busy conservatively until the same chapter's sequential batch finishes", async () => {
 useWorkspace.getState().addTasks([
  { id: "one-task", projectId: "project", kind: "prefill", title: "预填项目", targetId: "target" },
  { id: "two-task", projectId: "project", kind: "prefill", title: "预填项目", targetId: "target" },
 ]);
 const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async path => {
  const id = String(path).split("/")[3];
  return new Response(JSON.stringify({ id, project_id: "project", file_id: id === "one-task" ? "one-page" : "two-page", target_id: "target", status: "running", error: null }));
 });
 const view = show(<PrefillButton projectId="project" targetId="target" fileId="one-page" />);
 await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
 expect(prefill().disabled).toBe(true);
 view.rerender(<PrefillButton projectId="project" targetId="target" fileId="third-page" />);
 expect(prefill().disabled).toBe(true);
 expect(fetch).toHaveBeenCalledOnce();
 view.rerender(<PrefillButton projectId="project" targetId="other-target" fileId="third-page" />);
 expect(prefill().disabled).toBe(false);
 view.rerender(<PrefillButton projectId="other-project" targetId="target" fileId="third-page" />);
 expect(prefill().disabled).toBe(false);
});

it("keeps a prefill disabled when its task status is unread and recovers with a status reload", async () => {
 let reads = 0;
 const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
  if (options?.method === "POST") return new Response(JSON.stringify({ task_ids: ["unread-task"] }));
  if (++reads === 1) throw new Error("预填状态读取中断");
  return new Response(JSON.stringify({ id: "unread-task", project_id: "project", file_id: "page", target_id: "target", status: "succeeded", error: null }));
 });
 show(<PrefillButton projectId="project" targetId="target" fileId="page" />);
 fireEvent.click(prefill());
 await screen.findByText("预填状态读取中断");
 expect(prefill().disabled).toBe(true);
 fireEvent.click(prefill());
 fireEvent.click(screen.getByRole("button", { name: "重新加载" }));
 await waitFor(() => expect(prefill().disabled).toBe(false));
 expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
 expect(reads).toBe(2);
});

it("keeps completed task receipts cached through broad refreshes and remounts", async () => {
 useWorkspace.getState().addTasks([{ id: "completed-task", projectId: "project", kind: "prefill", title: "预填当前页", fileId: "page", targetId: "target" }]);
 const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({
  id: "completed-task", project_id: "project", file_id: "page", target_id: "target", status: "succeeded", filled_count: 4, error: null,
 })));
 const content = <><PrefillButton projectId="project" targetId="target" fileId="page" /><TasksPanel projectId="project" /></>;
 const view = show(content);
 openTaskHistory();
 await screen.findByText("已完成");
 expect(prefill().disabled).toBe(false);
 expect(fetch).toHaveBeenCalledOnce();
 await act(async () => { await view.client.invalidateQueries(); });
 expect(fetch).toHaveBeenCalledOnce();
 view.rerender(null);
 view.rerender(content);
 expect(taskHistory().getAttribute("aria-expanded")).toBe("false");
 expect(screen.queryByText("已完成")).toBeNull();
 openTaskHistory();
 expect(screen.getByText("已完成")).toBeTruthy();
 expect(prefill().disabled).toBe(false);
 expect(fetch).toHaveBeenCalledOnce();
});

it("resumes task monitoring after an explicit retry of a cached failed receipt", async () => {
 useWorkspace.getState().addTasks([{ id: "failed-task", projectId: "project", kind: "prefill", title: "预填当前页", fileId: "page", targetId: "target" }]);
 let status = "failed";
 const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
  if (options?.method === "POST") {
   expect(path).toBe("/api/prefill-tasks/failed-task/retry");
   status = "running";
  }
  return new Response(JSON.stringify({ id: "failed-task", project_id: "project", file_id: "page", target_id: "target", status, error: status === "failed" ? "model_failed" : null }));
 });
 show(<><PrefillButton projectId="project" targetId="target" fileId="page" /><TasksPanel projectId="project" /></>);
 openTaskHistory();
 const retry = await screen.findByRole("button", { name: "重试任务" });
 expect(prefill().disabled).toBe(false);
 fireEvent.click(retry);
 await screen.findByRole("button", { name: "取消任务" });
 expect(prefill().disabled).toBe(true);
 expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
});

function prefillMenu(projectId = "project", targetId = "target", fileId = "page", onExecute = vi.fn()) {
  return <ActionMenu>{close => <PrefillButton projectId={projectId} targetId={targetId} fileId={fileId}
    variant="ghost" size="md" role="menuitem" onExecute={() => { close(); onExecute(); }} />}</ActionMenu>;
}

function openPrefillMenu() {
  fireEvent.click(screen.getByRole("button", { name: "更多操作" }));
  return screen.getByRole("menuitem", { name: "预填缺项" }) as HTMLButtonElement;
}

it("prefill menu closes before sending the command and retains pending work and its task receipt", async () => {
  let resolve!: (response: Response) => void;
  const onExecute = vi.fn(), fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (options?.method === "POST") {
      expect(screen.queryByRole("menu")).toBeNull();
      expect(onExecute).toHaveBeenCalledOnce();
      expect(path).toBe("/api/files/page/prefill");
      expect(JSON.parse(options.body as string)).toEqual({ target_id: "target" });
      expect(new Headers(options.headers).get("Idempotency-Key")).toBeTruthy();
      return new Promise<Response>(ok => { resolve = ok; });
    }
    expect(path).toBe("/api/prefill-tasks/menu-task");
    return new Response(JSON.stringify({ id: "menu-task", project_id: "project", file_id: "page", target_id: "target", status: "succeeded", error: null }));
  });
  show(prefillMenu("project", "target", "page", onExecute));
  const action = openPrefillMenu();
  fireEvent.click(action);
  await waitFor(() => expect(resolve).toBeDefined());
  expect(action.isConnected).toBe(true);
  expect(screen.queryByRole("menuitem")).toBeNull();
  expect(openPrefillMenu()).toBe(action);
  expect(action.disabled).toBe(true);
  fireEvent.click(action);
  expect(onExecute).toHaveBeenCalledOnce();
  fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });
  await act(async () => resolve(new Response(JSON.stringify({ task_ids: ["menu-task"] }))));
  await waitFor(() => expect(useWorkspace.getState().tasks).toEqual([
    { id: "menu-task", kind: "prefill", title: "预填当前页", projectId: "project", fileId: "page", targetId: "target" },
  ]));
  await waitFor(() => expect(action.disabled).toBe(false));
  expect(screen.queryByRole("menu")).toBeNull();
  expect(screen.getByText("已安排 1 个页面预填，已有内容会保留。")).toBeTruthy();
  expect(onExecute).toHaveBeenCalledOnce();
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
});

it("prefill menu preserves the admission key after a hidden failure and allows a retry", async () => {
  const keys: string[] = [], onExecute = vi.fn();
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    expect(screen.queryByRole("menu")).toBeNull();
    keys.push(new Headers(options?.headers).get("Idempotency-Key")!);
    if (keys.length === 1) throw new Error("预填响应丢失");
    return new Response(JSON.stringify({ task_ids: [] }));
  });
  const view = show(prefillMenu("project", "target", "page", onExecute));
  fireEvent.click(openPrefillMenu());
  const notices = within(view.container.querySelector(".notices")! as HTMLElement);
  await notices.findByText("预填响应丢失");
  expect(screen.queryByRole("menu")).toBeNull();
  const action = openPrefillMenu();
  expect(within(screen.getByRole("menu")).getByText("预填响应丢失")).toBeTruthy();
  expect(action.disabled).toBe(false);
  fireEvent.click(action);
  await notices.findByText("没有需要预填的缺项。");
  expect(keys).toHaveLength(2);
  expect(keys[1]).toBe(keys[0]);
  expect(onExecute).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole("menu")).toBeNull();
});

it("prefill menu reports a hidden conflict as a page reload", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ error: { code: "conflict", message: "changed" } }), { status: 409 }));
  const view = show(prefillMenu());
  fireEvent.click(openPrefillMenu());
  await within(view.container.querySelector(".notices")! as HTMLElement).findByText("页面状态已变更，请重新载入后再试。");
  expect(screen.queryByRole("menu")).toBeNull();
  expect(screen.queryByText(/你的草稿仍保留/)).toBeNull();
});

it("prefill menu callback remains optional and an inline failure does not emit an extra notice", async () => {
  vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("预填失败"));
  const view = show(<PrefillButton projectId="project" targetId="target" fileId="page" />);
  fireEvent.click(prefill());
  await screen.findByRole("alert");
  expect(within(view.container.querySelector(".notices")! as HTMLElement).queryByText("预填失败")).toBeNull();
});

it.each(["account", "team", "project", "target", "page", "unmount"] as const)("prefill menu ignores a late hidden failure after changing %s", async changed => {
  let reject!: (error: Error) => void;
  const onExecute = vi.fn(), fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise<Response>((_ok, fail) => { reject = fail; }));
  const view = show(prefillMenu("project", "target", "page", onExecute));
  fireEvent.click(openPrefillMenu());
  await waitFor(() => expect(reject).toBeDefined());
  if (changed === "account") act(() => useWorkspace.getState().setUser(account("other-member")));
  else if (changed === "team") act(() => useWorkspace.getState().setActiveTeam("other-team"));
  else if (changed === "project") view.rerender(prefillMenu("other-project", "target", "page", onExecute));
  else if (changed === "target") view.rerender(prefillMenu("project", "other-target", "page", onExecute));
  else if (changed === "page") view.rerender(prefillMenu("project", "target", "other-page", onExecute));
  else view.unmount();
  await act(async () => reject(new Error("上一作用域的预填失败")));
  expect(screen.queryByText("上一作用域的预填失败")).toBeNull();
  expect(onExecute).toHaveBeenCalledOnce();
  expect(fetch).toHaveBeenCalledOnce();
  expect(useWorkspace.getState().tasks).toEqual([]);
});

it.each([
 ["export_marker_required", "Missing export input", "部分已保存的图片条目缺少标记位置或框内/框外类型，无法导出。请回到工作台补齐并点击“保存修改”后重试；未保存修改不会进入导出。"],
 ["export_original_unavailable", "Missing export input", "部分项目文件不可用，无法生成 ZIP。请检查原稿图片、原始文本和参考附件，重新上传或更换不可用的文件后重试。"],
 ["export_marker_required", "第 2 页的第 3 条原文缺少标记。请保存修改后重试。", "第 2 页的第 3 条原文缺少标记。请保存修改后重试。"],
])("explains the export validation reason %s without changing dialog fields", async (code, message, expected) => {
 vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({error:{code,message}}),{status:409}));
 show(exportDialog("project"));
 fireEvent.click(screen.getByRole("button",{name:"创建导出"}));
 await screen.findByText(expected);
 expect(screen.getByText("导出使用服务器上已保存的内容，之后的编辑不会改变本次文件。")).toBeTruthy();
 expect(screen.getByText("导出格式")).toBeTruthy(); expect(screen.getByText("译文")).toBeTruthy();
 expect(screen.queryByText("操作与当前状态冲突，请刷新后重新确认。")).toBeNull();
});

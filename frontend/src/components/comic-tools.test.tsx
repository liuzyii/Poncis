import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ComicTools } from "./comic-tools";
import { NoticeProvider } from "./ui";
import { useWorkspace } from "../lib/store";
import type { FileVersion } from "../lib/types";

const version: FileVersion = { id: "version", file_id:"file", asset_id:"asset", version_no:1, previous_version_id:null, source_set_version:17, no_text:false, created_at:"" };
beforeEach(() => useWorkspace.getState().reset());
afterEach(() => vi.restoreAllMocks());
function show(page=version) {
 const client=new QueryClient({defaultOptions:{queries:{retry:false},mutations:{retry:false}}});
 const content=(projectId:string,fileId:string,current:FileVersion)=><QueryClientProvider client={client}><NoticeProvider><ComicTools projectId={projectId} fileId={fileId} version={current}/></NoticeProvider></QueryClientProvider>;
 const result=render(content("project","file",page));
 return {...result,changePage:(projectId:string,fileId:string,current:FileVersion)=>result.rerender(content(projectId,fileId,current))};
}
it("preserves the request key after a lost response and tracks analysis without allowing duplicate clicks",async()=>{
 const keys:string[]=[];
 let count=0;
 vi.spyOn(globalThis,"fetch").mockImplementation(async(path,options)=>{
  if(options?.method==="POST"){
   count++;
   keys.push(new Headers(options.headers).get("Idempotency-Key")!);
   expect(path).toBe("/api/files/file/analysis");
   expect(JSON.parse(options.body as string)).toEqual({file_version_id:"version",source_set_version:17,mode:"both",overwrite:false});
   if(count===1) throw new Error("响应丢失");
   return new Response(JSON.stringify({id:"call",project_id:"project",file_id:"file",status:"queued",error:null}));
  }
  return new Response(JSON.stringify({id:"call",project_id:"project",status:"running",error:null}));
 });
 show();
 fireEvent.click(screen.getByRole("button",{name:"标记并提取原文"}));
 await screen.findByText("响应丢失");
 fireEvent.click(screen.getByRole("button",{name:"标记并提取原文"}));
 await screen.findByText("正在识别，可在任务列表取消");
 expect(keys).toHaveLength(2);
 expect(keys[0]).toBe(keys[1]);
 expect((screen.getByRole("button",{name:"原文提取"}) as HTMLButtonElement).disabled).toBe(true);
 const overwrite = screen.getByRole("checkbox", { name: "覆盖已有原文和标记" }) as HTMLInputElement;
 expect(overwrite.disabled).toBe(true);
 fireEvent.click(screen.getByText("任务开始后的人工修改仍保留。"));
 expect(overwrite.checked).toBe(false);
 expect(useWorkspace.getState().tasks[0]).toMatchObject({id:"call",kind:"analysis",projectId:"project"});
});
it("only requests replacement when explicitly selected",async()=>{
 const requests:unknown[]=[];
 vi.spyOn(globalThis,"fetch").mockImplementation(async(_path,options)=>{
  if(options?.method==="POST") requests.push(JSON.parse(options.body as string));
  return new Response(JSON.stringify({id:"call",project_id:"project",status:"succeeded",error:null}));
 });
 show();
 fireEvent.click(screen.getByText("任务开始后的人工修改仍保留。"));
 expect((screen.getByRole("checkbox", { name: "覆盖已有原文和标记" }) as HTMLInputElement).checked).toBe(true);
 fireEvent.click(screen.getByRole("button",{name:"原文提取"}));
 await waitFor(()=>expect(requests).toHaveLength(1));
 expect(requests[0]).toMatchObject({mode:"text",overwrite:true});
});
it("does not offer analysis on a page marked as no text",()=>{
 const fetch=vi.spyOn(globalThis,"fetch");
 show({...version,no_text:true});
 for(const name of ["标记并提取原文","原文提取","自动标记"]){
  const button=screen.getByRole("button",{name}) as HTMLButtonElement;
  expect(button.disabled).toBe(true);
  fireEvent.click(button);
 }
 expect(fetch).not.toHaveBeenCalled();
});

it("orders the image actions and exposes their distinct scope without starting recognition", () => {
 const fetch = vi.spyOn(globalThis, "fetch");
 show();
 const buttons = screen.getAllByRole("button");
 expect(buttons.map(button => button.textContent)).toEqual(["自动标记", "原文提取", "标记并提取原文"]);
 for (const [index, scope] of ["不改原文或译文", "不调整已有标记或生成译文", "默认补充缺少的原文或标记"].entries()) {
  fireEvent.pointerEnter(buttons[index].parentElement!);
  expect(screen.getByRole("tooltip").textContent).toContain(scope);
  fireEvent.keyDown(document, { key: "Escape" });
 }
 expect(screen.queryByRole("tooltip")).toBeNull();
 expect(fetch).not.toHaveBeenCalled();
});

it("explains why automatic marking needs original entries without enabling the disabled action", () => {
 const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
 const fetch = vi.spyOn(globalThis, "fetch");
 render(<QueryClientProvider client={client}><NoticeProvider><ComicTools projectId="project" fileId="file" version={version} hasSources={false}/></NoticeProvider></QueryClientProvider>);
 const help = screen.getByRole("group", { name: "自动标记说明" });
 fireEvent.focus(help);
 expect(screen.getByRole("tooltip").textContent).toContain("没有原文条目时，请先提取原文。");
 const markers = screen.getByRole("button", { name: "自动标记" }) as HTMLButtonElement;
 expect(markers.disabled).toBe(true);
 fireEvent.click(markers);
 expect(fetch).not.toHaveBeenCalled();
 expect((screen.getByRole("button", { name: "原文提取" }) as HTMLButtonElement).disabled).toBe(false);
});

it.each(["success","failure"] as const)("keeps a late recognition %s out of the new page's controls while retaining created tasks",async outcome=>{
 let finish!: (value:Response)=>void,fail!: (error:Error)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise<Response>((resolve,reject)=>{finish=resolve;fail=reject;}));
 const view=show();
 fireEvent.click(screen.getByRole("button",{name:"标记并提取原文"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 view.changePage("new-project","new-file",{...version,id:"new-version",file_id:"new-file"});
 expect((screen.getByRole("button",{name:"标记并提取原文"}) as HTMLButtonElement).disabled).toBe(false);
 await act(async()=>{
  if(outcome==="success")finish(new Response(JSON.stringify({id:"old-call",project_id:"project",file_id:"file",status:"queued",error:null})));
  else fail(new Error("旧页识别失败"));
 });
 if(outcome==="success")expect(useWorkspace.getState().tasks).toEqual([{id:"old-call",kind:"analysis",title:"标记并提取原文",projectId:"project",fileId:"file"}]);
 else expect(useWorkspace.getState().tasks).toEqual([]);
 expect(screen.queryByText("旧页识别失败")).toBeNull();
 expect(screen.queryByText("正在识别，可在任务列表取消")).toBeNull();
 expect(screen.queryByText(/已开始识别当前页/)).toBeNull();
 expect((screen.getByRole("button",{name:"原文提取"}) as HTMLButtonElement).disabled).toBe(false);
 expect(fetch).toHaveBeenCalledOnce();
});

it("does not track a late recognition response in a different account",async()=>{
 let finish!: (value:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise<Response>(resolve=>{finish=resolve;}));
 show();fireEvent.click(screen.getByRole("button",{name:"标记并提取原文"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 act(()=>useWorkspace.getState().setUser({id:"next-member",name:"新成员",email:"next@example.test",admin:false,disabled:false,is_placeholder:false}));
 await act(async()=>finish(new Response(JSON.stringify({id:"old-call",project_id:"project",file_id:"file",status:"queued",error:null}))));
 expect(useWorkspace.getState().tasks).toEqual([]);
 expect(screen.queryByText(/已开始识别当前页/)).toBeNull();
 expect(screen.queryByText("正在识别，可在任务列表取消")).toBeNull();
 expect((screen.getByRole("button",{name:"标记并提取原文"}) as HTMLButtonElement).disabled).toBe(false);
});

it("retains a genuinely created recognition task after leaving the page without posting a stale notice",async()=>{
 let finish!: (value:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise<Response>(resolve=>{finish=resolve;}));
 const view=show();fireEvent.click(screen.getByRole("button",{name:"标记并提取原文"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 view.changePage("new-project","new-file",{...version,id:"new-version",file_id:"new-file"});
 view.unmount();
 await act(async()=>finish(new Response(JSON.stringify({id:"old-call",project_id:"project",file_id:"file",status:"queued",error:null}))));
 expect(useWorkspace.getState().tasks[0]).toMatchObject({id:"old-call",projectId:"project"});
 expect(fetch).toHaveBeenCalledOnce();
});

it("reloads an admitted task after a status read fails without admitting a duplicate", async () => {
 let reads = 0;
 const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
  if (options?.method === "POST") return new Response(JSON.stringify({ id: "call", project_id: "project", file_id: "file", status: "queued", error: null }));
  if (++reads === 1) throw new Error("任务状态读取中断");
  return new Response(JSON.stringify({ id: "call", project_id: "project", file_id: "file", status: "succeeded", filled_count: 3, skipped_count: 0, error: null }));
 });
 show();
 fireEvent.click(screen.getByRole("button", { name: "标记并提取原文" }));
 await screen.findByText("任务状态读取中断");
 const start = screen.getByRole("button", { name: "标记并提取原文" }) as HTMLButtonElement;
 expect(start.disabled).toBe(true);
 fireEvent.click(start);
 expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
 fireEvent.click(screen.getByRole("button", { name: "重新加载" }));
 await waitFor(() => expect(start.disabled).toBe(false));
 expect(reads).toBe(2);
 expect(fetch.mock.calls.filter(([, options]) => options?.method === "POST")).toHaveLength(1);
 expect(screen.queryByText("任务状态读取中断")).toBeNull();
 expect(useWorkspace.getState().tasks[0]).toMatchObject({ id: "call", kind: "analysis" });
});

it("reports an already completed recognition receipt as filled instead of claiming no work", async () => {
 vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({
  id: "finished-call", project_id: "project", file_id: "file", status: "succeeded", filled_count: 5, skipped_count: 1, error: null,
 })));
 show();
 fireEvent.click(screen.getByRole("button", { name: "标记并提取原文" }));
 await screen.findByText("已识别 5 个条目。");
 expect(screen.queryByText("没有需要补充的原文或标记。")).toBeNull();
 expect(screen.queryByText(/已开始识别当前页/)).toBeNull();
 expect(useWorkspace.getState().tasks[0]).toMatchObject({ id: "finished-call", kind: "analysis" });
});

it("explains a recognition admission conflict as a page reload instead of a translation save", async () => {
 vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ error: { code: "conflict", message: "Source set changed" } }), { status: 409 }));
 show();
 fireEvent.click(screen.getByRole("button", { name: "标记并提取原文" }));
 await screen.findByText("原稿或条目已变更，请重新载入当前页后再识别。");
 expect(screen.queryByText(/草稿仍保留|再保存/)).toBeNull();
 expect(useWorkspace.getState().tasks).toEqual([]);
 expect((screen.getByRole("button", { name: "标记并提取原文" }) as HTMLButtonElement).disabled).toBe(false);
});

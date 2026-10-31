import { useEffect, useState, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { sourceDraftKey, useWorkspace, type Draft } from "../lib/store";
import type { TaskItem, TaskRun, TaskSearch } from "../lib/task-types";
import { TasksPage } from "./tasks";
import type { Source } from "../lib/types";

const route=vi.hoisted(()=>({search:{} as TaskSearch,update:null as null|((search:TaskSearch)=>void),navigate:vi.fn()}));
vi.mock("@tanstack/react-router",()=>({
 useSearch:()=>{const [search,setSearch]=useState(route.search);useEffect(()=>{route.update=setSearch;return()=>{route.update=null;};},[]);return search;},
 useNavigate:()=>((options:{search:TaskSearch})=>{route.search=options.search;route.navigate(options);route.update?.(options.search);}),
 Link:({to,params,search,children,...props}:{to:string;params?:Record<string,string>;search?:Record<string,string>;children:ReactNode})=><a {...props} href={Object.entries(params||{}).reduce((url,[key,value])=>url.replace(`$${key}`,value),to)+(search?`?${new URLSearchParams(search)}`:"")}>{children}</a>,
}));
vi.mock("../components/select",()=>({Select:({options,onValueChange,value,...props}:any)=><select {...props} value={value} onChange={event=>onValueChange(event.target.value)}>{options.map((option:any)=><option key={option.value} value={option.value}>{option.label}</option>)}</select>}));
const run:TaskRun={id:"run",retry_count:0,kind:"analysis",scope:"project",mode:"both",team_id:"team",project_set_id:"work",project_set_name:"作品",project_id:"chapter",project_name:"第40话",initiated_by:"member",initiator_name:"成员甲",status:"failed",queued_at:"2026-10-18T08:00:00Z",counts:{total:196,queued:0,running:0,succeeded:192,failed:4,cancelled:0},can_retry:true,can_cancel:false,can_delete:false};
const failed:TaskItem={task_id:"failed-page",queued_at:"2026-10-19T00:00:00Z",project_id:"chapter",page_id:"page",retry_count:0,name:"第05页",kind:"analysis",status:"failed",can_cancel:false,can_retry:true,can_delete:false,available:false};
const json=(value:unknown,status=200)=>new Response(JSON.stringify(value),{status});
beforeEach(()=>{useWorkspace.getState().reset();useWorkspace.getState().setUser({id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false});useWorkspace.getState().setActiveTeam("team");route.search={projectSetId:"work",projectId:"chapter"};route.navigate.mockReset();});
afterEach(()=>vi.restoreAllMocks());
function mount(handler?:(url:URL,options?:RequestInit)=>Response|Promise<Response>|undefined){
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(async(input,options)=>{const url=new URL(String(input),location.origin),response=handler?.(url,options);if(response!==undefined)return response;
  if(url.pathname==="/api/project-sets")return json([{id:"work",name:"作品"}]);
  if(url.pathname==="/api/projects")return json([{id:"chapter",project_set_id:"work",name:"第40话",created_at:"2026-01-01"}]);
  if(url.pathname==="/api/tasks")return json({items:[run],total:1,active_count:0});
  if(url.pathname==="/api/tasks/run")return json({group:run,items:[failed]});
  throw new Error(`Unexpected ${options?.method||"GET"} ${url}`);
 });
 const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity},mutations:{retry:false}}});
 const view=render(<QueryClientProvider client={client}><NoticeProvider><TasksPage/></NoticeProvider></QueryClientProvider>);return {...view,client,fetch};
}
it("shows one server batch with genuine totals and reads failed pages only when expanded",async()=>{
 const {fetch}=mount();await screen.findByText("原文提取", { selector: ".task-run-name" });expect(screen.getByText("整批 196 页")).toBeTruthy();expect(screen.getByText("已完成 192")).toBeTruthy();
 expect(fetch.mock.calls.some(([path])=>String(path).includes("/tasks/run?"))).toBe(false);
 fireEvent.click(screen.getByRole("button",{name:"查看失败 4"}));await screen.findByText("第05页");
 expect(route.search).toMatchObject({run:"run",detailStatus:"failed",projectId:"chapter"});
 expect(fetch.mock.calls.some(([path])=>{const url=new URL(String(path),location.origin);return url.pathname==="/api/tasks/run"&&url.searchParams.get("status")==="failed"&&!url.searchParams.has("project_id");})).toBe(true);
 expect(screen.getByRole("link",{name:"打开页面"}).getAttribute("href")).toBe("/projects/chapter/pages/page");expect(screen.getByText("整批明细")).toBeTruthy();
});
it.each(["page", "project"])("shows an unapplied recognition receipt in %s task details without claiming receipt success", async scope => {
 route.search={run:"run"};
 useWorkspace.setState({receivedResults:{"member:team:analysis:failed-page:2026-10-19T00:00:00Z":{received:false,reason:"stale_input"}}});
 const completed={...failed,status:"succeeded" as const,available:true,can_retry:false};
 const group={...run,scope,status:"succeeded" as const,counts:{...run.counts,total:1,succeeded:1,failed:0},can_retry:false};
 const {fetch}=mount(url=>url.pathname==="/api/tasks/run"?json({group,items:[completed]}):
  url.pathname==="/api/tasks"?json({items:[group],total:1,active_count:0}):undefined);
 await screen.findByText("页面已有条目或原稿已变化，本次初始化结果未应用。");
 expect(screen.getByText("未应用")).toBeTruthy();
 expect(fetch.mock.calls.some(([path])=>String(path).includes("/analysis-tasks/"))).toBe(false);
 expect(screen.getByRole("link",{name:"打开页面"})).toBeTruthy();
});
it("retries failed pages without an idempotency header after a lost response",async()=>{
 let attempts=0;
 const {fetch}=mount((_url,options)=>options?.method==="POST"?(++attempts===1?Promise.reject(new Error("连接中断。")):json({group:{...run,status:"queued"},changed:4,skipped:0})):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"重试失败项"}));await screen.findByText("连接中断。");
 fireEvent.click(screen.getByRole("button",{name:"重试失败项"}));await screen.findByText("已创建 4 项重试任务。");
 const writes=fetch.mock.calls.filter(([,options])=>options?.method==="POST"),key=(request:typeof writes[number])=>new Headers(request[1]?.headers).get("Idempotency-Key");
 expect(writes.map(([path])=>path)).toEqual(["/api/tasks/run/retry-failed","/api/tasks/run/retry-failed"]);expect(writes.map(key)).toEqual([null,null]);
 fireEvent.click(screen.getByRole("button",{name:"重试失败项"}));await waitFor(()=>expect(attempts).toBe(3));
 expect(key(fetch.mock.calls.filter(([,options])=>options?.method==="POST")[2])).toBeNull();
});
it.each([
 {content:"原文",sourceChanges:{x:0.8}},
 {content:"原文",sourceChanges:{order:2}},
 {content:"原文",sourceOrderInput:"2"},
 {content:"新增",newSource:{id:"source",page_id:"page",raw:"",order:2,x:0.2,y:0.3,position_type:"inside"}},
] as Draft[])("does not submit an analysis retry over unsaved structure without a cached page: %j", async draft => {
 route.search={run:"run"};
 useWorkspace.getState().registerPage({userId:"member",teamId:"team",projectId:"chapter",pageId:"page",sourceIds:["source"]});
 useWorkspace.getState().setDraft(sourceDraftKey("source","member"),draft);
 const {fetch}=mount();
 fireEvent.click(await screen.findByRole("button",{name:"重试"}));
 await screen.findByRole("dialog",{name:"存在未保存的页面"});
 expect(fetch.mock.calls.some(([,options])=>options?.method==="POST")).toBe(false);
});
it("does not submit a failed analysis batch while this project's originals have unsaved changes", async () => {
 useWorkspace.getState().registerPage({userId:"member",teamId:"team",projectId:"chapter",pageId:"page",sourceIds:["source"]});
 useWorkspace.getState().setDraft(sourceDraftKey("source","member"),{content:"未保存原文"});
 const {fetch}=mount();
 fireEvent.click(await screen.findByRole("button",{name:"重试失败项"}));
 await screen.findByRole("dialog",{name:"存在未保存的页面"});
 expect(fetch.mock.calls.some(([,options])=>options?.method==="POST")).toBe(false);
});
it("waits for the existing project list before checking drafts for a project-set retry", async () => {
 let release!:(response:Response)=>void;
 const projects=new Promise<Response>(resolve=>{release=resolve;});
 const group={...run,kind:"terms" as const,scope:"project_set",project_id:undefined,project_name:""};
 useWorkspace.getState().registerPage({userId:"member",teamId:"team",projectId:"chapter",pageId:"page",sourceIds:["source"]});
 useWorkspace.getState().setDraft(sourceDraftKey("source","member"),{content:"未保存原文"});
 const {fetch}=mount(url=>url.pathname==="/api/projects"?projects:
  url.pathname==="/api/tasks"?json({items:[group],total:1,active_count:0}):undefined);
 const retry=await screen.findByRole("button",{name:"重试失败项"});
 expect((retry as HTMLButtonElement).disabled).toBe(true);
 fireEvent.click(retry);
 expect(fetch.mock.calls.some(([,options])=>options?.method==="POST")).toBe(false);
 await act(async()=>{release(json([{id:"chapter",project_set_id:"work",name:"第40话",created_at:"2026-01-01"}]));});
 await waitFor(()=>expect((retry as HTMLButtonElement).disabled).toBe(false));
 fireEvent.click(retry);
 const dialog=await screen.findByRole("dialog",{name:"存在未保存的页面"});
 expect(within(dialog).getByText("第40话")).toBeTruthy();
 expect(within(dialog).getByText("页面 page")).toBeTruthy();
 expect(fetch.mock.calls.some(([,options])=>options?.method==="POST")).toBe(false);
 expect(fetch.mock.calls.filter(([path])=>new URL(String(path),location.origin).pathname==="/api/projects")).toHaveLength(1);
});
it("permits a failed analysis batch when the unsaved originals belong to another project", async () => {
 useWorkspace.getState().registerPage({userId:"member",teamId:"team",projectId:"other",pageId:"other-page",sourceIds:["source"]});
 useWorkspace.getState().setDraft(sourceDraftKey("source","member"),{content:"其他项目"});
 const {fetch}=mount((_url,options)=>options?.method==="POST"?json({group:run,changed:4,skipped:0}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"重试失败项"}));
 await screen.findByText("已创建 4 项重试任务。");
 expect(fetch.mock.calls.filter(([,options])=>options?.method==="POST")).toHaveLength(1);
});
it.each(["prefill","terms","export"] as const)("uses the shared draft gate for %s retries except exports", async kind => {
 route.search={run:"run"};
 useWorkspace.getState().registerPage({userId:"member",teamId:"team",projectId:"chapter",pageId:"page",sourceIds:["source"]});
 useWorkspace.getState().setDraft(sourceDraftKey("source","member"),{content:"原文",sourceChanges:{x:0.8}});
 const group={...run,kind},item={...failed,kind};
 const {fetch}=mount((url,options)=>options?.method==="POST"?json({id:"next-task",status:"queued"}):
  url.pathname==="/api/tasks"?json({items:[group],total:1,active_count:0}):
  url.pathname==="/api/tasks/run"?json({group,items:[item]}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"重试"}));
 if(kind==="export") {
  await screen.findByText("已安排重试。");
  expect(fetch.mock.calls.filter(([,options])=>options?.method==="POST")).toHaveLength(1);
 } else {
  await screen.findByRole("dialog",{name:"存在未保存的页面"});
  expect(fetch.mock.calls.some(([,options])=>options?.method==="POST")).toBe(false);
 }
});
it.each(["prefill","terms"] as const)("uses the shared draft gate for a %s batch retry", async kind => {
 useWorkspace.getState().registerPage({userId:"member",teamId:"team",projectId:"chapter",pageId:"page",sourceIds:["source"]});
 useWorkspace.getState().setDraft(sourceDraftKey("source","member"),{content:"原文",sourceChanges:{x:0.8}});
 const group={...run,kind,scope:kind==="terms"?"project_set":"project"};
 const {fetch}=mount((url,options)=>options?.method==="POST"?json({group,changed:4,skipped:0}):
  url.pathname==="/api/tasks"?json({items:[group],total:1,active_count:0}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"重试失败项"}));
 await screen.findByRole("dialog",{name:"存在未保存的页面"});
 expect(fetch.mock.calls.some(([,options])=>options?.method==="POST")).toBe(false);
});
it("retries an individual prefill without an idempotency header",async()=>{
 route.search={run:"run"};
 const prefillRun={...run,kind:"prefill",counts:{...run.counts,total:1,succeeded:0,failed:1}} as TaskRun;
 const {fetch}=mount((url,options)=>{
  if(options?.method==="POST")return json({id:"next-prefill",status:"queued"});
  if(url.pathname==="/api/tasks")return json({items:[prefillRun],total:1,active_count:0});
  if(url.pathname==="/api/tasks/run")return json({group:prefillRun,items:[{...failed,kind:"prefill"}]});
 });
 fireEvent.click(await screen.findByRole("button",{name:"重试"}));await screen.findByText("已安排重试。");
 const writes=fetch.mock.calls.filter(([,options])=>options?.method==="POST");
 expect(writes).toHaveLength(1);
 expect(String(writes[0][0])).toBe("/api/prefill-tasks/failed-page/retry");
 expect(new Headers(writes[0][1]?.headers).has("Idempotency-Key")).toBe(false);
});
it("keeps server cursor pagination and scope filters in the address without reading intermediate task pages",async()=>{
 const {fetch}=mount((url)=>url.pathname==="/api/tasks"?json({items:[run],total:45,active_count:0,next_cursor:url.searchParams.get("after")?undefined:"opaque-next"}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"下一页"}));await waitFor(()=>expect(route.search.after).toBe("opaque-next"));
 expect(route.search).toMatchObject({projectSetId:"work",projectId:"chapter",page:1});expect(fetch.mock.calls.some(([path])=>String(path).includes("after=opaque-next"))).toBe(true);
 fireEvent.change(screen.getByRole("combobox",{name:"任务状态"}),{target:{value:"failed"}});await waitFor(()=>expect(route.search.status).toBe("failed"));expect(route.search.after).toBeUndefined();
});
it("keeps a denied explicit scope denied instead of replacing it with a team-wide history",async()=>{
 route.search={projectId:"outside"};const {fetch}=mount(url=>url.pathname==="/api/tasks"?json({error:{code:"forbidden",message:"Forbidden"}},403):undefined);
 await screen.findByText("当前账号没有这项操作的权限。");expect(screen.queryByText("原文提取", { selector: ".task-run-name" })).toBeNull();
 const calls=fetch.mock.calls.filter(([path])=>new URL(String(path),location.origin).pathname==="/api/tasks");expect(calls.length).toBeGreaterThan(0);expect(calls.every(([path])=>new URL(String(path),location.origin).searchParams.get("project_id")==="outside")).toBe(true);
});
it("does not open the old account's export after a late signed-download response",async()=>{
 let finish!:(response:Response)=>void;const exportRun={...run,kind:"export",mode:"zip",status:"succeeded",counts:{...run.counts,total:1,failed:0,succeeded:1},can_retry:false} as TaskRun;
 mount(url=>url.pathname==="/api/tasks"?json({items:[exportRun],total:1,active_count:0}):url.pathname==="/api/tasks/run"?json({group:exportRun,items:[{...failed,task_id:"artifact-task",kind:"export",page_id:undefined,status:"succeeded",can_retry:false,available:true,artifact_asset_id:"asset"}]}):url.pathname==="/api/assets/asset/access"?new Promise(resolve=>{finish=resolve;}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"下载"}));await waitFor(()=>expect(finish).toBeDefined());
 const click=vi.spyOn(HTMLAnchorElement.prototype,"click").mockImplementation(()=>{});
 act(()=>useWorkspace.getState().setUser({id:"new-member",name:"新成员",email:"new@example.test",admin:false,disabled:false,is_placeholder:false}));
 await act(async()=>finish(json({url:"https://example.invalid/old-export"})));expect(click).not.toHaveBeenCalled();
});

it("shows the selected project's parent work and keeps that scope when broadening to all chapters",async()=>{
 route.search={projectId:"chapter"};mount();
 await screen.findByRole("heading",{name:"项目任务"});
 await waitFor(()=>expect((screen.getByRole("combobox",{name:"任务项目集"}) as HTMLSelectElement).value).toBe("work"));
 expect(screen.getByRole("link",{name:"返回项目"}).getAttribute("href")).toBe("/projects/chapter");
 expect(route.navigate).not.toHaveBeenCalled();
 fireEvent.change(screen.getByRole("combobox",{name:"任务项目"}),{target:{value:"all"}});
 await screen.findByRole("heading",{name:"项目集任务"});
 expect(route.search.projectSetId).toBe("work");expect(route.search.projectId).toBeUndefined();
 expect(screen.getByRole("link",{name:"返回项目集"}).getAttribute("href")).toBe("/project-sets/work");
});

it("shows queued timestamps to the second beside the initiator and execution duration without queue time",async()=>{
 route.search={run:"run"};
 const timedRun={...run,queued_at:"2026-10-18T08:00:01Z",started_at:"2026-10-18T08:00:02Z",finished_at:"2026-10-18T08:01:07Z"},
   timedItem={...failed,queued_at:"2026-10-18T08:00:03Z",started_at:"2026-10-18T08:00:08Z",finished_at:"2026-10-18T08:00:11Z"};
 mount(url=>url.pathname==="/api/tasks"?json({items:[timedRun],total:1,active_count:0}):url.pathname==="/api/tasks/run"?json({group:timedRun,items:[timedItem]}):undefined);
 const timing=await screen.findByLabelText("任务时间"),origin=timing.parentElement!;
 expect(origin.firstElementChild?.textContent).toBe("成员甲");
 expect(timing.querySelector("time")?.getAttribute("datetime")).toBe(timedRun.queued_at);
 expect(timing.querySelector("time")?.textContent).toMatch(/\d+:\d{2}:\d{2}/);
 expect(within(timing).getByText("耗时 1 分 5 秒")).toBeTruthy();
 const itemTiming=await screen.findByLabelText("第05页的任务时间");
 expect(itemTiming.querySelector("time")?.getAttribute("datetime")).toBe(timedItem.queued_at);
 expect(within(itemTiming).getByText("耗时 3 秒")).toBeTruthy();
 expect(document.querySelector("details.task-timing")).toBeNull();
 expect(screen.queryByText("入队")).toBeNull();expect(screen.queryByText("开始")).toBeNull();expect(screen.queryByText("结束")).toBeNull();
});

it("labels expanded page-scope results as a whole batch and filters its running items without hiding the scope",async()=>{
 route.search={projectId:"chapter",pageId:"page",run:"run"};const {fetch}=mount();
 await screen.findByRole("heading",{name:"本页任务"});
 expect(await screen.findByText("整批明细")).toBeTruthy();expect(screen.getByText("196 页")).toBeTruthy();
 fireEvent.change(screen.getByRole("combobox",{name:"明细状态"}),{target:{value:"running"}});
 await waitFor(()=>expect(route.search.detailStatus).toBe("running"));
 expect(route.search.pageId).toBe("page");
 await waitFor(()=>expect(fetch.mock.calls.some(([path])=>{const url=new URL(String(path),location.origin);return url.pathname==="/api/tasks/run"&&url.searchParams.get("status")==="running"&&!url.searchParams.has("page_id");})).toBe(true));
});

it("links a page export to its downloadable result and retries through the export task endpoint",async()=>{
 route.search={projectId:"chapter",pageId:"page",run:"run"};
 const exportRun={...run,kind:"export",scope:"page",mode:"zip",counts:{...run.counts,total:1,succeeded:0,failed:1}} as TaskRun;
 const item={...failed,kind:"export",task_id:"export-failed"} as TaskItem;
 const {fetch}=mount((url,options)=>url.pathname==="/api/tasks"?json({items:[exportRun],total:1,active_count:0}):url.pathname==="/api/tasks/run"?json({group:exportRun,items:[item]}):
  options?.method==="POST"&&url.pathname==="/api/exports/export-failed/retry"?json({id:"new-export",project_id:"chapter",status:"queued",retry_count:1}):undefined);
 expect((await screen.findByRole("link",{name:"查看导出"})).getAttribute("href")).toBe("/projects/chapter/exports");
 expect(screen.queryByRole("link",{name:"打开页面"})).toBeNull();
 fireEvent.click(screen.getByRole("button",{name:"重试"}));await screen.findByText("已安排重试。");
 expect(fetch.mock.calls.filter(([,options])=>options?.method==="POST").map(([path])=>String(path))).toEqual(["/api/exports/export-failed/retry"]);
});

it("receives a fresh empty-page retry while preserving unrelated human input without request keys",async()=>{
 route.search={projectId:"chapter",pageId:"page",run:"run"};
 const pageRun={...run,scope:"page",counts:{...run.counts,total:1,succeeded:0,failed:1}};
 const sources:Source[]=[];
 let finish!:(value:Response)=>void,attempts=0;
 const {fetch}=mount((url,options)=>url.pathname==="/api/tasks"?json({items:[pageRun],total:1,active_count:0}):url.pathname==="/api/tasks/run"?json({group:pageRun,items:[failed]}):
  options?.method==="POST"&&url.pathname==="/api/analysis-tasks/failed-page/retry"?(++attempts===1?Promise.reject(new Error("连接中断。")):new Promise(resolve=>{finish=resolve;})):
  url.pathname==="/api/pages/page"?json({page:{id:"page",project_id:"chapter",name:"page.jpg",display_name:"page",kind:"image",order_key:1,asset_id:"asset"},sources}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"重试"}));await screen.findByText("连接中断。");
 act(()=>useWorkspace.getState().setDraft(sourceDraftKey("1","member"),{content:"刚输入的人工原文"}));
 fireEvent.click(screen.getByRole("button",{name:"重试"}));await waitFor(()=>expect(finish).toBeDefined());
 await act(async()=>finish(json({id:"new-page-task",status:"succeeded",queued_at:"2026-10-20T00:00:00Z",project_id:"chapter",page_id:"page",target_id:"target",
  captured_asset_id:"asset",captured_sources:sources,result:{items:[1,2].map(order=>({item_key:`new-${order}`,order,content:`提取${order}`,x:.2,y:.3,position_type:"inside",translation:""}))}})));
 await screen.findByText("已初始化 2 个条目。");
 expect(useWorkspace.getState().drafts[sourceDraftKey("1","member")].content).toBe("刚输入的人工原文");
 expect(useWorkspace.getState().drafts[sourceDraftKey("new:new-page-task:2026-10-20T00:00:00Z:new-2","member")].content).toBe("提取2");
 expect(screen.queryByText("已安排重试。")).toBeNull();
 const writes=fetch.mock.calls.filter(([,options])=>options?.method==="POST");expect(writes).toHaveLength(2);
 expect(writes.every(([,options])=>!new Headers(options?.headers).has("Idempotency-Key"))).toBe(true);
});

it.each(["saved", "draft"])("blocks an initialization retry when a %s entry exists", async kind => {
 route.search={run:"run"};
 const {client,fetch}=mount();
 const entry:Source={id:"new:manual",page_id:"page",raw:"",order:1,x:null,y:null,position_type:null};
 if(kind==="saved") client.setQueryData(["page","page"],{page:{id:"page",project_id:"chapter"},sources:[entry]});
 else useWorkspace.getState().setDraft(sourceDraftKey(entry.id,"member"),{content:"",newSource:entry});
 fireEvent.click(await screen.findByRole("button",{name:"重试"}));
 await screen.findByText("仅支持无条目的原稿页面，用于快速初始化。");
 expect(fetch.mock.calls.some(([,options])=>options?.method==="POST")).toBe(false);
});

it("reports a completed page receipt whose direct output is no longer retained",async()=>{
 route.search={projectId:"chapter",pageId:"page",run:"run"};
 const {fetch}=mount((url,options)=>options?.method==="POST"&&url.pathname==="/api/analysis-tasks/failed-page/retry"?json({id:"confirmed-task",status:"succeeded",project_id:"chapter",result:null}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"重试"}));await screen.findByText("任务已完成，结果未保留，请重新执行。");
 expect(screen.queryByText("处理完成。")).toBeNull();expect(useWorkspace.getState().drafts).toEqual({});
 fireEvent.click(screen.getByRole("button",{name:"重试"}));await waitFor(()=>expect(fetch.mock.calls.filter(([,options])=>options?.method==="POST")).toHaveLength(2));
 const writes=fetch.mock.calls.filter(([,options])=>options?.method==="POST");expect(writes.every(([,options])=>!new Headers(options?.headers).has("Idempotency-Key"))).toBe(true);
});

it("reports a failed direct retry as failed rather than merely scheduled",async()=>{
 route.search={projectId:"chapter",pageId:"page",run:"run"};
 const {fetch}=mount((url,options)=>options?.method==="POST"&&url.pathname==="/api/analysis-tasks/failed-page/retry"?json({id:"new-failed",status:"failed",project_id:"chapter",result:null}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"重试"}));await screen.findByText("重试失败，请查看原因。");
 expect(screen.queryByText("已安排重试。")).toBeNull();expect(useWorkspace.getState().drafts).toEqual({});
 expect(fetch.mock.calls.some(([path])=>String(path).includes("/api/pages/"))).toBe(false);
});

it("opens the independent retry batch instead of rewriting or filtering out the failed original",async()=>{
 route.search={projectSetId:"work",projectId:"chapter",pageId:"page",status:"failed",run:"run"};
 mount((url,options)=>options?.method==="POST"&&url.pathname==="/api/tasks/run/retry-failed"?json({group:run,group_id:"retry-run",changed:4,skipped:0}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"重试失败项"}));await screen.findByText("已创建 4 项重试任务。");
 expect(route.search).toMatchObject({run:"retry-run",projectSetId:"work",projectId:"chapter"});
 expect(route.search.pageId).toBeUndefined();expect(route.search.status).toBeUndefined();
});

it("shows the retry count once for a uniform batch and separately for a mixed item",async()=>{
 route.search={run:"run"};const retried={...run,retry_count:2};
 mount(url=>url.pathname==="/api/tasks"?json({items:[retried],total:1,active_count:0}):url.pathname==="/api/tasks/run"?json({group:retried,items:[{...failed,retry_count:2},{...failed,task_id:"other",page_id:"other",name:"另一页",retry_count:3}]}):undefined);
 expect(await screen.findByText("第 2 次重试")).toBeTruthy();expect(await screen.findByText("第 3 次重试")).toBeTruthy();
 expect(screen.getAllByText("第 2 次重试")).toHaveLength(1);
});

it("allows queued deletion only after confirmation while offering no queued cancellation",async()=>{
 route.search={run:"run"};
 const queued={...run,scope:"page",status:"queued",can_cancel:true,can_retry:false,can_delete:true,counts:{total:1,queued:1,running:0,succeeded:0,failed:0,cancelled:0}} as TaskRun;
 const queuedItem={...failed,status:"queued",can_cancel:true,can_retry:false,can_delete:true} as TaskItem;
 const {fetch}=mount((url,options)=>options?.method==="DELETE"&&url.pathname==="/api/tasks/run"?new Response(null,{status:204}):url.pathname==="/api/tasks"?json({items:[queued],total:1,active_count:1}):url.pathname==="/api/tasks/run"?json({group:queued,items:[queuedItem]}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"删除任务"}));
 expect(screen.queryByRole("button",{name:/取消/})).toBeNull();
 const dialog=screen.getByRole("dialog",{name:"删除这项任务？"});
 expect(within(dialog).getByText(/原稿与已保存内容保留/)).toBeTruthy();
 expect(fetch.mock.calls.filter(([,options])=>options?.method==="DELETE")).toHaveLength(0);
 fireEvent.click(within(dialog).getByRole("button",{name:"保留"}));
 expect(screen.queryByRole("dialog")).toBeNull();
 fireEvent.click(screen.getByRole("button",{name:"删除任务"}));
 fireEvent.click(within(screen.getByRole("dialog")).getByRole("button",{name:"删除"}));await screen.findByText("任务已删除。");
 expect(fetch.mock.calls.filter(([,options])=>options?.method==="DELETE").map(([path])=>String(path))).toEqual(["/api/tasks/run"]);
});

it("keeps running tasks out of deletion and cancels a running batch with its queued remainder",async()=>{
 const running={...run,status:"running",can_cancel:true,can_delete:true,can_retry:false,counts:{total:5,queued:4,running:1,succeeded:0,failed:0,cancelled:0}} as TaskRun;
 const {fetch}=mount((url,options)=>url.pathname==="/api/tasks"?json({items:[running],total:1,active_count:1}):
  options?.method==="POST"?json({group:{...running,status:"cancelled"},changed:5,skipped:0}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"取消整批"}));await screen.findByText("已取消 5 项未完成任务。");
 expect(screen.queryByRole("button",{name:"删除整批任务"})).toBeNull();
 expect(fetch.mock.calls.filter(([,options])=>options?.method==="POST").map(([path])=>String(path))).toEqual(["/api/tasks/run/cancel"]);
});

it("confirms the full batch count before deleting the batch and its generated files",async()=>{
 route.search={run:"run"};
 const removable={...run,can_delete:true};
 const {fetch}=mount((url,options)=>options?.method==="DELETE"&&url.pathname==="/api/tasks/run"?new Response(null,{status:204}):url.pathname==="/api/tasks"?json({items:[removable],total:1,active_count:0}):url.pathname==="/api/tasks/run"?json({group:removable,items:[failed]}):undefined);
 fireEvent.click(await screen.findByRole("button",{name:"删除整批任务"}));
 const dialog=screen.getByRole("dialog",{name:"删除这批 196 项任务？"});
 expect(within(dialog).getByText(/生成文件将一并清理/)).toBeTruthy();
 expect(fetch.mock.calls.filter(([,options])=>options?.method==="DELETE")).toHaveLength(0);
 fireEvent.click(within(dialog).getByRole("button",{name:"删除"}));await screen.findByText("任务已删除。");
 expect(fetch.mock.calls.filter(([,options])=>options?.method==="DELETE").map(([path])=>String(path))).toEqual(["/api/tasks/run"]);
});

it("shows current generated file storage and removes it when the artifact is retired",async()=>{
 route.search={run:"run"};let available=true;
 const exportRun={...run,kind:"export",mode:"zip",status:"succeeded",can_retry:false,counts:{...run.counts,total:1,succeeded:1,failed:0}} as TaskRun;
 const currentRun=()=>({...exportRun,storage_bytes:available?2516582:0});
 const item={...failed,kind:"export",name:"artifact.zip",page_id:undefined,status:"succeeded",can_retry:false,artifact_asset_id:"asset",storage_bytes:2516582} as TaskItem;
 const {client}=mount(url=>url.pathname==="/api/tasks"?json({items:[currentRun()],total:1,active_count:0}):url.pathname==="/api/tasks/run"?json({group:currentRun(),items:[{...item,available}]}):undefined);
 await screen.findByText(/artifact\.zip/);
 expect(screen.getAllByText("\u6587\u4ef6 2.4 MiB")).toHaveLength(1);
 await act(async()=>{available=false;await Promise.all([client.refetchQueries({queryKey:["task-runs"]}),client.refetchQueries({queryKey:["task-run-detail"]})]);});
 await screen.findByText("\u6587\u4ef6\u5df2\u79fb\u9664\u3002");
 expect(screen.queryAllByText("\u6587\u4ef6 2.4 MiB")).toHaveLength(0);expect(screen.queryByText("\u6587\u4ef6 0 B")).toBeNull();
});


it.each([
 {kind:"analysis",scope:"page",result:"打开页面"},
 {kind:"terms",scope:"project",result:"查看术语"},
 {kind:"export",scope:"project",result:"查看导出"},
] as const)("renders $scope $kind as one compact task without a detail disclosure or duplicate counts",async row=>{
 const single:TaskRun={...run,...row,can_retry:false,queued_at:"2026-10-18T08:00:01Z",counts:{total:1,queued:1,running:0,succeeded:0,failed:0,cancelled:0},status:"queued"},
  item:TaskItem={...failed,kind:row.kind,status:"queued",can_retry:false};
 const {fetch}=mount(url=>url.pathname==="/api/tasks"?json({items:[single],total:1,active_count:1}):url.pathname==="/api/tasks/run"?json({group:single,items:[item]}):undefined);
 expect(await screen.findByRole("link",{name:row.result})).toBeTruthy();
 expect(document.querySelector(".task-run-toggle")).toBeNull();
 expect(screen.queryByRole("combobox",{name:"明细状态"})).toBeNull();
 expect(screen.queryByText("任务明细")).toBeNull();expect(screen.queryByText("整批明细")).toBeNull();
 expect(document.querySelector(".task-run-progress")).toBeNull();
 expect(document.querySelectorAll(".task-center-state")).toHaveLength(1);
 expect(screen.queryByText(/耗时/)).toBeNull();
 expect(fetch.mock.calls.some(([path])=>{const url=new URL(String(path),location.origin);return url.pathname==="/api/tasks/run"&&url.searchParams.get("limit")==="1"&&!url.searchParams.has("status");})).toBe(true);
});

it("keeps a chapter-wide one-page batch expandable and retains its detail status filter",async()=>{
 const batch:TaskRun={...run,counts:{...run.counts,total:1,succeeded:0,failed:1}};
 const {fetch}=mount(url=>url.pathname==="/api/tasks"?json({items:[batch],total:1,active_count:0}):url.pathname==="/api/tasks/run"?json({group:batch,items:[failed]}):undefined);
 const toggle=await screen.findByRole("button",{name:/原文提取.*失败/});
 expect(screen.getByText("整批 1 页")).toBeTruthy();
 expect(fetch.mock.calls.some(([path])=>new URL(String(path),location.origin).pathname==="/api/tasks/run")).toBe(false);
 fireEvent.click(toggle);
 expect(await screen.findByRole("combobox",{name:"明细状态"})).toBeTruthy();
 expect(await screen.findByText("第05页")).toBeTruthy();
});

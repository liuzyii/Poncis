import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "../components/ui";
import { useWorkspace, type TermDraft } from "../lib/store";
import { TermTablesPage } from "./term-tables";

const route=vi.hoisted(()=>({projectId:"second",tab:undefined as "pending"|undefined}));
const batchExtraction=vi.hoisted(()=>vi.fn());
vi.mock("../lib/term-task-results",async original=>({...await original<typeof import("../lib/term-task-results")>(),useTermTaskResults:()=>({error:null})}));
vi.mock("../lib/task-queries",()=>({taskQueryPrefix:"task-runs",useTaskRuns:()=>({data:{items:[],total:0,active_count:0}}),invalidateTaskQueries:()=>Promise.resolve()}));
vi.mock("@tanstack/react-router",()=>({
 useParams:()=>({projectSetId:"work"}),useSearch:()=>route,
 Link:({to,params,search,children,...props}:any)=>{
  const path=Object.entries(params||{}).reduce((url,[key,value])=>url.replace(`$${key}`,String(value)),to),query=new URLSearchParams(Object.entries(search||{}).filter(([,value])=>value!==undefined).map(([key,value])=>[key,String(value)])).toString();
  return <a href={`${path}${query?`?${query}`:""}`} {...props}>{children}</a>;
 },
}));
vi.mock("../components/select",()=>({Select:({value,onValueChange,options,...props}:any)=><select {...props} value={value} onChange={event=>onValueChange(event.target.value)}>{options.map((option:any)=><option key={option.value} value={option.value}>{option.label}</option>)}</select>}));
vi.mock("../components/term-tables",async(importOriginal)=>({
 ...await importOriginal<typeof import("../components/term-tables")>(),
 BatchExtractTermsButton:(props:any)=>{
  batchExtraction(props);
  return <button disabled={!props.enabled} onClick={props.onExtracted}>批量提取术语</button>;
 },
}));

const bank={id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",version:1};
const first={id:"first",team_id:"team",project_set_id:"work",name:"第01话",status:"active",created_at:"2025-01-01T00:00:00Z"};
const second={...first,id:"second",name:"第02话",created_at:"2026-01-01T00:00:00Z"};
const official={id:"term",term_base_id:"bank",source:"東京",target:"东京",tip:"地名",type:2,source_project_name:"第01话",created_by:"member",creator_name:"成员",created_at:"2026-10-08"};
function proposal(key:string,projectId:string,extra:Partial<TermDraft>={}):TermDraft{
 return {key,projectId,userId:"member",teamId:"team",baseId:"bank",proposals:[{candidateId:key,source:key,target:"待核对",tip:"保留说明",type:999}],
  ...extra};
}
beforeEach(()=>{
 useWorkspace.getState().reset();
 useWorkspace.setState({user:{id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false},activeTeamId:"team"});
 route.projectId="second";
 route.tab=undefined;
 batchExtraction.mockClear();
});
afterEach(()=>vi.restoreAllMocks());
function serve(manage=true,listed=[first,second,{...first,id:"elsewhere",project_set_id:"elsewhere"}],saved=[official]){
 const writes:{path:string;body:any}[]=[];
 vi.spyOn(globalThis,"fetch").mockImplementation(async(input,options)=>{
  const path=String(input),method=options?.method||"GET";
  if(method!=="GET"){
   const body=JSON.parse(options!.body as string);writes.push({path,body});
   if(path.endsWith("/extract-terms"))return new Response(JSON.stringify({group_id:"run"}));
   if(path.endsWith("/extracted-terms/apply"))return new Response(JSON.stringify({base_id:"bank",proposals:[],added:{count:body.terms.length,terms:body.terms.map((term:any)=>({...official,...term}))},existed:0,filtered:0,conflicts:[]}));
   if(path==="/api/term-bases/bank/terms"||path==="/api/terms/term"){
    if(path==="/api/terms/term")saved=saved.map(term=>term.id==="term"?{...term,...body}:term);
    return new Response(JSON.stringify({...official,...body}));
   }
   throw new Error(`Unexpected write ${path}`);
  }
  if(path==="/api/project-sets/work")return new Response(JSON.stringify({project_set:{id:"work",team_id:"team",name:"东京故事"},permissions:manage?["project.read","project.manage"]:["project.read"]}));
  if(path==="/api/project-sets/work/term-base")return new Response(JSON.stringify(bank));
  if(path.startsWith("/api/projects?"))return new Response(JSON.stringify(listed));
  if(path.startsWith("/api/term-bases/bank/terms"))return new Response(JSON.stringify(saved));
  if(path==="/api/projects/first"||path==="/api/projects/second")return new Response(JSON.stringify({project:path.endsWith("first")?first:second,targets:[{id:"target",project_id:path.endsWith("first")?"first":"second",language_code:"zh-CN"}],permissions:manage?["project.manage"]:["project.read"]}));
  throw new Error(`Unexpected read ${path}`);
 });
 const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity},mutations:{retry:false}}});
 render(<QueryClientProvider client={client}><NoticeProvider><TermTablesPage/></NoticeProvider></QueryClientProvider>);
 return writes;
}

it("manages pending candidates in their shared table and saves only their source project",async()=>{
 const legacy=proposal("旧页候选","first"),other=proposal("另一话候选","second"),
  foreign=proposal("别的团队","first",{teamId:"other-team"}),unrelated=proposal("别的术语表","first",{baseId:"other-bank"});
 useWorkspace.setState({termDrafts:Object.fromEntries([legacy,other,foreign,unrelated].map(draft=>[draft.key,draft]))});
 const writes=serve();
 await screen.findByRole("heading",{name:"术语表"});
 expect((await screen.findByRole("tab",{name:"已保存 1"})).getAttribute("aria-selected")).toBe("true");
 expect(screen.queryByLabelText("候选 1 原文")).toBeNull();
 fireEvent.click(screen.getByRole("tab",{name:"待处理 2"}));
 const originalGroup=await screen.findByRole("region",{name:"第01话的待处理术语"});
 expect((screen.getByRole("combobox",{name:"提取来源项目"}) as HTMLSelectElement).value).toBe("second");
 expect(screen.queryByDisplayValue("别的团队")).toBeNull();expect(screen.queryByDisplayValue("别的术语表")).toBeNull();
 fireEvent.change(within(originalGroup).getByLabelText("候选 1 译文"),{target:{value:"已核对"}});
 fireEvent.change(within(originalGroup).getByLabelText("候选 1 说明"),{target:{value:"用户整理的说明"}});
 fireEvent.change(within(originalGroup).getByRole("combobox",{name:"候选 1 类型"}),{target:{value:"5"}});
 fireEvent.click(within(originalGroup).getByRole("button",{name:"保存新术语"}));
 await waitFor(()=>expect(useWorkspace.getState().termDrafts[legacy.key]).toBeUndefined());
 expect(writes).toEqual([{path:"/api/projects/first/extracted-terms/apply",body:{base_id:"bank",terms:[{source:"旧页候选",target:"已核对",tip:"用户整理的说明",type:5}]}}]);
 expect(useWorkspace.getState().termDrafts[other.key]).toEqual(other);
 expect(useWorkspace.getState().termDrafts[foreign.key]).toEqual(foreign);
 fireEvent.click(screen.getByRole("tab",{name:"已保存 1"}));
 fireEvent.click(screen.getByRole("button",{name:"提取术语"}));
 await waitFor(()=>expect(screen.getByRole("tab",{name:"待处理 1"}).getAttribute("aria-selected")).toBe("true"));
 expect(Object.values(useWorkspace.getState().termDrafts).some(draft=>draft.proposals.some(term=>term.source==="新词"))).toBe(false);
 expect(writes[1]).toEqual({path:"/api/projects/second/extract-terms",body:{}});
});

it("opens extracted results on the pending tab without running extraction again",async()=>{
 const draft=proposal("已提取的新词","second");useWorkspace.getState().setTermDraft(draft.key,draft);
 route.tab="pending";
 const writes=serve();
 await screen.findByRole("region",{name:"第02话的待处理术语"});
 expect(screen.getByRole("tab",{name:"待处理 1"}).getAttribute("aria-selected")).toBe("true");
 expect((screen.getByRole("combobox",{name:"提取来源项目"}) as HTMLSelectElement).value).toBe("second");
 expect(writes).toEqual([]);
});

it("offers only configured term types and submits a chosen classification from the manual editor",async()=>{
 const writes=serve();
 await screen.findByText("東京");
 expect(screen.getByText("地点")).toBeTruthy();
 fireEvent.click(screen.getByRole("button",{name:"添加术语"}));
 const type=screen.getByRole("combobox",{name:"术语类型"}) as HTMLSelectElement;
 expect(type.value).toBe("999");
 expect(within(type).getAllByRole("option").map(option=>[option.getAttribute("value"),option.textContent])).toEqual([
  ["1","人物"],["2","地点"],["3","时间"],["4","物品"],["5","技能"],["6","事件"],["999","其他"],
 ]);
 fireEvent.change(screen.getByLabelText("术语原文"),{target:{value:"葦人"}});
 fireEvent.change(type,{target:{value:"1"}});
 fireEvent.click(screen.getByRole("button",{name:"保存术语"}));
 await waitFor(()=>expect(writes).toHaveLength(1));
 expect(writes[0]).toEqual({path:"/api/term-bases/bank/terms",body:{source:"葦人",target:"",tip:"",type:1,source_project_id:"second"}});
});

it("extracts all chapters through the batch workflow in creation order and keeps its scope to this work and team",async()=>{
 const archived={...first,id:"archived",name:"归档话",status:"archived",created_at:"2024-01-01T00:00:00Z"},
  paused={...first,id:"paused",name:"术语关闭话"},
  foreign={...first,id:"foreign",team_id:"other-team"},
  unrelated={...first,id:"unrelated",project_set_id:"other-work"};
 const writes=serve(true,[second,paused,foreign,unrelated,first,archived]);
 await screen.findByText("東京");
 const selector=screen.getByRole("combobox",{name:"提取来源项目"});
 expect(within(selector).getAllByRole("option").map(option=>option.textContent)).toEqual(["全部","归档话","第01话","术语关闭话","第02话"]);
 fireEvent.change(selector,{target:{value:"all"}});
 const button=screen.getByRole("button",{name:"批量提取术语"});
 expect((button as HTMLButtonElement).disabled).toBe(false);
 expect(batchExtraction.mock.lastCall?.[0]).toEqual(expect.objectContaining({
  projectSetId:"work",enabled:true,
 }));
 fireEvent.click(button);
 expect(screen.getByRole("tab",{name:"待处理 0"}).getAttribute("aria-selected")).toBe("true");
 expect(vi.mocked(globalThis.fetch).mock.calls.some(([path])=>String(path)==="/api/projects/all")).toBe(false);
 expect(writes).toEqual([]);
});

it("defaults a table without a chapter route to all and leaves extraction disabled for readers",async()=>{
 route.projectId="";
 serve(false);
 await screen.findByText("東京");
 expect((screen.getByRole("combobox",{name:"提取来源项目"}) as HTMLSelectElement).value).toBe("all");
 expect((screen.getByRole("button",{name:"批量提取术语"}) as HTMLButtonElement).disabled).toBe(true);
 expect(vi.mocked(globalThis.fetch).mock.calls.some(([path])=>/^\/api\/projects\/(first|second|all)$/.test(String(path)))).toBe(false);
});

it("keeps the shared table and pending candidates read only without management permission",async()=>{
 const draft=proposal("只读候选","first");useWorkspace.getState().setTermDraft(draft.key,draft);
 const writes=serve(false);
 await screen.findByRole("heading",{name:"术语表"});
 expect(screen.queryByRole("button",{name:"添加术语"})).toBeNull();
 expect(screen.queryByRole("button",{name:"编辑术语 東京"})).toBeNull();
 expect(screen.queryByRole("button",{name:"删除术语 東京"})).toBeNull();
 fireEvent.click(screen.getByRole("tab",{name:"待处理 1"}));
 const group=await screen.findByRole("region",{name:"第01话的待处理术语"});
 expect((within(group).getByRole("button",{name:"保存新术语"}) as HTMLButtonElement).disabled).toBe(true);
 expect((within(group).getByLabelText("候选 1 原文") as HTMLInputElement).disabled).toBe(true);
 expect((screen.getByRole("button",{name:"提取术语"}) as HTMLButtonElement).disabled).toBe(true);
 expect(writes).toEqual([]);
});

it("finds saved terminology by its source chapter without hiding pending drafts",async()=>{
 const draft=proposal("未保存的新词","first");useWorkspace.getState().setTermDraft(draft.key,draft);
 const writes=serve();
 await screen.findByText("東京");
 fireEvent.change(screen.getByRole("searchbox",{name:"搜索术语"}),{target:{value:"第01话"}});
 expect(screen.getByText("東京")).toBeTruthy();
 fireEvent.change(screen.getByRole("searchbox",{name:"搜索术语"}),{target:{value:"第02话"}});
 expect(screen.queryByText("東京")).toBeNull();
 fireEvent.click(screen.getByRole("tab",{name:"待处理 1"}));
 const group=await screen.findByRole("region",{name:"第01话的待处理术语"});
 expect((within(group).getByLabelText("候选 1 原文") as HTMLInputElement).value).toBe("未保存的新词");
 expect(writes).toEqual([]);
});

it("opens the existing shared standard from a conflicting candidate and clears a filter that would hide it",async()=>{
 const draft=proposal("冲突候选","first",{proposals:[
  {candidateId:"known",source:"東京",target:"东京都",tip:"地名",type:999,conflict:{source:"東京",existing:"东京",proposed:"东京都"}},
  {candidateId:"missing",source:"大阪",target:"大阪市",tip:"地名",type:999,conflict:{source:"大阪",existing:"大阪",proposed:"大阪市"}},
 ]});
 useWorkspace.getState().setTermDraft(draft.key,draft);
 const writes=serve();
 await screen.findByText("東京");
 fireEvent.change(screen.getByRole("searchbox",{name:"搜索术语"}),{target:{value:"不存在的术语"}});
 fireEvent.click(screen.getByRole("tab",{name:"待处理 2"}));
 await screen.findByRole("region",{name:"第01话的待处理术语"});
 fireEvent.click(screen.getAllByText("译法不同")[0]);
 const edit=screen.getAllByRole("button",{name:/编辑已保存/});
 expect(edit).toHaveLength(1);
 fireEvent.click(edit[0]);
 expect(screen.getByRole("tab",{name:"已保存 1"}).getAttribute("aria-selected")).toBe("true");
 expect((screen.getByRole("searchbox",{name:"搜索术语"}) as HTMLInputElement).value).toBe("");
 expect((await screen.findByLabelText("术语原文") as HTMLInputElement).value).toBe("東京");
 expect((screen.getByLabelText("术语译文") as HTMLInputElement).value).toBe("东京");
 expect(useWorkspace.getState().termDrafts[draft.key].proposals).toHaveLength(2);
 expect(useWorkspace.getState().termDrafts[draft.key].proposals[0]).toMatchObject({source:"東京",target:"东京",conflict:{proposed:"东京都"}});
 expect(writes).toEqual([]);
});
it("removes ordinary exact duplicates from pending drafts while keeping a different original",async()=>{
 const draft=proposal("过时候选","first",{proposals:[
  {candidateId:"same",source:"東京",target:"东京",tip:"自动说明",type:999},
  {candidateId:"empty",source:"東京",target:"",tip:"",type:2},
  {candidateId:"new",source:"東京駅",target:"东京站",tip:"车站",type:2},
 ]});
 useWorkspace.getState().setTermDraft(draft.key,draft);
 route.tab="pending";
 serve();
 await screen.findByRole("region",{name:"第01话的待处理术语"});
 await waitFor(()=>expect(screen.getByRole("tab",{name:"待处理 1"})).toBeTruthy());
 expect((screen.getByLabelText("候选 1 原文") as HTMLInputElement).value).toBe("東京駅");
 expect(screen.queryByText("译法不同")).toBeNull();
});
it("compares a real disagreement with the current saved translation and keeps using it without saving a duplicate",async()=>{
 const draft=proposal("旧结果","first",{proposals:[{candidateId:"known",source:"東京",target:"旧译法",tip:"",type:999,conflict:{source:"東京",existing:"旧译法",proposed:"东经"}}]});
 useWorkspace.getState().setTermDraft(draft.key,draft);
 route.tab="pending";
 const writes=serve();
 await screen.findByRole("region",{name:"第01话的待处理术语"});
 expect((screen.getByLabelText("候选 1 译文") as HTMLInputElement).value).toBe("东京");
 expect(screen.queryByRole("alert")).toBeNull();
 expect(screen.queryByRole("button",{name:/^保存/})).toBeNull();
 const review=screen.getByText("译法不同").closest("details")!;
 expect(review.open).toBe(false);
 fireEvent.click(within(review).getByText("译法不同"));
 expect(within(review).getByText("已保存译法")).toBeTruthy();
 expect(within(review).getByText("东京")).toBeTruthy();
 expect(within(review).getByText("东经")).toBeTruthy();
 expect(within(review).queryByText("旧译法")).toBeNull();
 fireEvent.click(within(review).getByRole("button",{name:"沿用已保存译法"}));
 await screen.findByText("暂无待处理术语");
 expect(useWorkspace.getState().termDrafts[draft.key]).toBeUndefined();
 expect(writes).toEqual([]);
});
it("does not create a supplement candidate for an untranslated saved standard and leaves its ordinary editor available",async()=>{
 const draft=proposal("补充","first",{proposals:[{candidateId:"known",source:"東京",target:"",tip:"",type:2,conflict:{source:"東京",existing:"",proposed:"东京"}}]});
 useWorkspace.getState().setTermDraft(draft.key,draft);
 route.tab="pending";
 const writes=serve(true,[first,second],[{...official,target:""}]);
 await screen.findByText("暂无待处理术语");
 expect(screen.queryByLabelText("候选 1 译文")).toBeNull();
 expect(screen.queryByText("译法不同")).toBeNull();
 expect(screen.queryByText("补充译文",{selector:"summary"})).toBeNull();
 expect(screen.queryByRole("button",{name:/^保存/})).toBeNull();
 fireEvent.click(screen.getByRole("tab",{name:"已保存 1"}));
 fireEvent.click(screen.getByRole("button",{name:"编辑术语 東京"}));
 const target=await screen.findByLabelText("术语译文") as HTMLInputElement;
 expect(target.value).toBe("");
 fireEvent.change(target,{target:{value:"用户译文"}});
 const save=screen.getByRole("button",{name:"保存术语"}) as HTMLButtonElement;
 expect(save.disabled).toBe(false);
 fireEvent.click(save);
 await waitFor(()=>expect(writes).toHaveLength(1));
 expect(writes[0]).toEqual({path:"/api/terms/term",body:{source:"東京",target:"用户译文",tip:"地名",type:2}});
 await waitFor(()=>expect(useWorkspace.getState().termDrafts[draft.key]).toBeUndefined());
});

it("keeps an edited conflict explanation through confirmation and saves it as an ordinary edit to the standard",async()=>{
 const draft=proposal("人工核对","first",{proposals:[{candidateId:"known",source:"東京",target:"东京",tip:"自动说明",type:999,conflict:{source:"東京",existing:"东京",proposed:"东经"}}]});
 useWorkspace.getState().setTermDraft(draft.key,draft);
 route.tab="pending";
 const writes=serve();
 const group=await screen.findByRole("region",{name:"第01话的待处理术语"});
 const explanation=within(group).getByLabelText("候选 1 说明") as HTMLTextAreaElement;
 expect(explanation.tagName).toBe("TEXTAREA");
 fireEvent.change(explanation,{target:{value:"用户核对后的地名说明"}});
 expect(useWorkspace.getState().termDrafts[draft.key].proposals[0]).toMatchObject({source:"東京",target:"东京",tip:"用户核对后的地名说明",type:2,savedTerm:official,conflict:{proposed:"东经"}});
 expect(within(group).queryByRole("button",{name:/^保存/})).toBeNull();
 fireEvent.click(within(group).getByText("译法不同"));
 fireEvent.click(within(group).getByRole("button",{name:"确认此译法"}));
 fireEvent.click(await within(group).findByRole("button",{name:"保存术语"}));
 await waitFor(()=>expect(writes).toHaveLength(1));
 expect(writes[0]).toEqual({path:"/api/terms/term",body:{source:"東京",target:"东京",tip:"用户核对后的地名说明",type:2}});
 await waitFor(()=>expect(useWorkspace.getState().termDrafts[draft.key]).toBeUndefined());
});


it("keeps one work-scoped task entry outside the extraction control before, during and after admission",async()=>{
 serve();
 const extraction=await screen.findByRole("button",{name:"提取术语"});
 await waitFor(()=>expect((extraction as HTMLButtonElement).disabled).toBe(false));
 const task=screen.getByRole("link",{name:"任务"}),group=screen.getByRole("group",{name:"提取术语"});
 expect(task.getAttribute("href")).toBe("/tasks?projectSetId=work&kind=terms");
 expect(task.closest(".term-toolbar-actions")).toBeTruthy();
 expect(group.contains(task)).toBe(false);
 expect(group.children).toHaveLength(3);
 let finish!:(response:Response)=>void;
 const fetch=vi.mocked(globalThis.fetch),original=fetch.getMockImplementation()!;
 fetch.mockImplementation((input,options)=>String(input).endsWith("/extract-terms")?new Promise<Response>(resolve=>{finish=resolve;}):original(input,options));
 fireEvent.click(extraction);
 await waitFor(()=>expect((extraction as HTMLButtonElement).disabled).toBe(true));
 expect(extraction.querySelector(".spin")).toBeTruthy();
 expect(extraction.querySelectorAll("svg")).toHaveLength(1);
 expect(screen.getAllByRole("link",{name:"任务"})).toEqual([task]);
 expect(group.children).toHaveLength(3);
 expect(screen.queryByRole("link",{name:"查看任务"})).toBeNull();
 await act(async()=>finish(new Response(JSON.stringify({group_id:"run"}))));
 await waitFor(()=>expect(extraction.querySelector(".spin")).toBeNull());
 fireEvent.change(screen.getByRole("combobox",{name:"提取来源项目"}),{target:{value:"all"}});
 expect(screen.getByRole("link",{name:"任务"})).toBe(task);
 expect(task.getAttribute("href")).toBe("/tasks?projectSetId=work&kind=terms");
});

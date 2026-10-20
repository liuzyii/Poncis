import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ExtractTermsButton, TermForm, TermProposals, TermRows, TermsPanel } from "./term-tables";
import { NoticeProvider } from "./ui";
import { draftKey, useWorkspace, type TermDraft } from "../lib/store";
import type { Source, Term, TermContext } from "../lib/types";
vi.mock("@tanstack/react-router",()=>({Link:({children}:any)=><a>{children}</a>,useNavigate:()=>vi.fn(),useParams:()=>({})}));
beforeEach(()=>{
 useWorkspace.getState().reset();
 useWorkspace.getState().setUser({id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false});
 useWorkspace.getState().setActiveTeam("team");
});
afterEach(()=>{vi.restoreAllMocks();useWorkspace.getState().reset();});
function mount(content:React.ReactNode){const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity},mutations:{retry:false}}});render(<QueryClientProvider client={client}><NoticeProvider>{content}</NoticeProvider></QueryClientProvider>);return client;}

it("restores a hand-entered term after leaving and clears only its own draft on cancellation",()=>{
 const bank={id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",version:1};
 const client=new QueryClient(),close=vi.fn(),wrapper=({children}:{children:React.ReactNode})=><QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider>;
 const content=<TermForm bank={bank} projectSetId="work" targetLanguage="zh-CN" onClose={close}/>;
 const first=render(content,{wrapper});
 fireEvent.change(screen.getByLabelText("术语原文"),{target:{value:"東京"}});
 fireEvent.change(screen.getByLabelText("术语译文"),{target:{value:"东京"}});
 first.unmount();
 render(content,{wrapper});
 expect(screen.getByDisplayValue("東京")).toBeTruthy();expect(screen.getByDisplayValue("东京")).toBeTruthy();
 fireEvent.click(screen.getByRole("button",{name:"取消"}));
 expect(close).toHaveBeenCalledOnce();
 expect((screen.getByLabelText("术语原文") as HTMLInputElement).value).toBe("");
});

it("saves an edited term with its type and without a version",async()=>{
 const initial=term("term","原文","原译文"),bank={id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",version:1};
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({...initial,target:"核对后的译文",type:999})));
 mount(<TermForm bank={bank} projectSetId="work" targetLanguage="zh-CN" initial={initial} onClose={vi.fn()}/>);
 fireEvent.change(screen.getByLabelText("术语译文"),{target:{value:"核对后的译文"}});
 fireEvent.click(screen.getByRole("button",{name:"保存术语"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({source:"原文",target:"核对后的译文",tip:"",type:999});
});
it("preserves an existing manual form draft when reopening an untranslated saved term",()=>{
 const bank={id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",version:1},initial=term("term","東京","");
 const client=new QueryClient(),wrapper=({children}:{children:React.ReactNode})=><QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider>;
 const view=render(<TermForm bank={bank} projectSetId="work" targetLanguage="zh-CN" initial={initial} onClose={vi.fn()}/>,{wrapper});
 fireEvent.change(screen.getByLabelText("术语译文"),{target:{value:"人工草稿"}});
 view.unmount();
 render(<TermForm bank={bank} projectSetId="work" targetLanguage="zh-CN" initial={initial} onClose={vi.fn()}/>,{wrapper});
 expect((screen.getByLabelText("术语译文") as HTMLInputElement).value).toBe("人工草稿");
 expect((screen.getByRole("button",{name:"保存术语"}) as HTMLButtonElement).disabled).toBe(false);
});
it("keeps independent saved-term edits while resolving another draft and confirms their own manual wording without deleting them",()=>{
 const standard=term("saved","東京","东京"),shared={projectId:"chapter",userId:"member",teamId:"team",baseId:"bank"},
  automatic:TermDraft={...shared,key:"automatic",proposals:[{candidateId:"automatic",source:"東京",target:"东京",tip:"",type:999,conflict:{source:"東京",existing:"东京",proposed:"东经"}}]},
  manual:TermDraft={...shared,key:"manual",proposals:[{candidateId:"manual",source:"東京",target:"人工续译",tip:"人工说明",type:2,savedTerm:standard,conflict:{source:"東京",existing:"东京",proposed:"另一个建议"}}]};
 useWorkspace.getState().setTermDraft(automatic.key,automatic);
 useWorkspace.getState().setTermDraft(manual.key,manual);
 const view=render(<TermProposals draft={automatic} editable standardTerms={{東京:standard}}/>);
 fireEvent.click(screen.getByText("译法不同"));
 fireEvent.click(screen.getByRole("button",{name:"沿用已保存译法"}));
 expect(useWorkspace.getState().termDrafts.automatic).toBeUndefined();
 expect(useWorkspace.getState().termDrafts.manual).toEqual(manual);
 view.rerender(<TermProposals draft={manual} editable standardTerms={{東京:standard}}/>);
 fireEvent.click(screen.getByText("译法不同"));
 fireEvent.click(screen.getByRole("button",{name:"确认此译法"}));
 expect(useWorkspace.getState().termDrafts.manual.proposals).toEqual([expect.objectContaining({target:"人工续译",tip:"人工说明",savedTerm:standard,conflict:undefined})]);
});

it("saves Unicode terminology at its character limits without native truncation", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("{}"));
  const bank = { id: "bank", project_set_id: "work", source_language: "ja", target_language: "zh-CN", version: 1 };
  mount(<TermForm bank={bank} projectSetId="work" targetLanguage="zh-CN" onClose={vi.fn()}/>);
  const source = "🙂".repeat(40), target = "中".repeat(40), tip = "🙂".repeat(140);
  for (const [label, value] of [["术语原文", source], ["术语译文", target], ["术语说明", tip]]) {
    const input = screen.getByLabelText(label) as HTMLInputElement;
    expect(input.maxLength).toBe(-1);
    fireEvent.change(input, { target: { value } });
    expect(input.value).toBe(value);
    expect(input.validity.valid).toBe(true);
  }
  fireEvent.click(screen.getByRole("button", { name: "保存术语" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  expect(fetch).toHaveBeenCalledWith("/api/term-bases/bank/terms", expect.objectContaining({
    method: "POST", body: JSON.stringify({ source, target, tip, type: 999 }),
  }));
});

it.each([["术语原文", 40], ["术语译文", 40], ["术语说明", 140]] as const)("explains an oversized %s and preserves the complete draft", (label, limit) => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const bank = { id: "bank", project_set_id: "work", source_language: "ja", target_language: "zh-CN", version: 1 };
  mount(<TermForm bank={bank} projectSetId="work" targetLanguage="zh-CN" initial={{ source: "原文" }} onClose={vi.fn()}/>);
  const input = screen.getByLabelText(label) as HTMLInputElement, value = "🙂".repeat(limit + 1);
  fireEvent.change(input, { target: { value } });
  expect(input.value).toBe(value);
  expect(screen.getByRole("alert").textContent).toBe(`${label}最多 ${limit} 个字符。`);
  fireEvent.click(screen.getByRole("button", { name: "保存术语" }));
  fireEvent.submit(input.closest("form")!);
  expect(fetch).not.toHaveBeenCalled();
});
it("shows only the work's shared terminology",async()=>{
 const data:TermContext={base:{id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",version:1},terms:[{id:"term",term_base_id:"bank",source:"東京",target:"东京",tip:"地名",type:0,source_project_name:"作品",created_by:"member",creator_name:"成员",created_at:"2026-10-08"}]};
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(data)));
 mount(<TermsPanel projectId="project" projectSetId="work" sources={[original("source","東京へようこそ")]}/>);
 const list=await screen.findByRole("list",{name:"本页匹配术语"});
 expect(within(list).getByText("東京")).toBeTruthy();
 expect(within(list).getByText("东京")).toBeTruthy();
 expect(screen.queryByRole("button",{name:/東京.*东京/})).toBeNull();
 expect(screen.queryByText("本话")).toBeNull();expect(screen.queryByText("系列")).toBeNull();expect(screen.queryByText(/查看被覆盖的/)).toBeNull();
});
it("does not open a term form without a term-base editor",async()=>{
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({base:{id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",version:1},terms:[]})));
 mount(<TermsPanel projectId="project" projectSetId="work" sources={[]}/>);
 await screen.findByText("本页暂无匹配术语。");
 expect(screen.queryByLabelText("术语原文")).toBeNull();
 expect(screen.queryByRole("dialog")).toBeNull();
});
it("admits the chapter extraction task without a target or idempotency key",async()=>{
 const requests:{url:string;body:unknown}[]=[];
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(async(url,options)=>{
  const path=String(url);
  if(path.startsWith("/api/tasks"))return new Response(JSON.stringify({items:[],total:0,active_count:0}));
  if(path==="/api/projects/101/extract-terms"&&options?.method==="POST"){
   requests.push({url:path,body:JSON.parse(options.body as string)});
   return new Response(JSON.stringify({group_id:"run"}));
  }
  throw new Error(`Unexpected request: ${path}`);
 });
 mount(<ExtractTermsButton projectId="101" enabled/>);
 const button=screen.getByRole("button",{name:"提取术语"}) as HTMLButtonElement;
 await waitFor(()=>expect(button.disabled).toBe(false));
 fireEvent.click(button);
 expect(await screen.findByText("已安排本话术语提取。")).toBeTruthy();
 expect(requests).toEqual([{url:"/api/projects/101/extract-terms",body:{}}]);
 expect((fetch.mock.calls.find(([,options])=>options?.method==="POST")?.[1]?.headers as Headers).has("Idempotency-Key")).toBe(false);
});
it("keeps the inline edit after a server conflict without changing the submitted fields",async()=>{
 let body:any;vi.spyOn(globalThis,"fetch").mockImplementation(async(_url,options)=>{body=JSON.parse(options!.body as string);return new Response('{"error":{"message":"版本冲突"}}',{status:409});});
 const close=vi.fn();mount(<TermForm bank={{id:"bank"} as any} projectSetId="work" targetLanguage="zh-CN" initial={{id:"term",source:"東京",target:"东京",created_by:"member",creator_name:"成员",created_at:"2026-10-08"}} onClose={close}/>);
 fireEvent.change(screen.getByLabelText("术语译文"),{target:{value:"东京城"}});fireEvent.click(screen.getByRole("button",{name:"保存术语"}));
 expect(await screen.findByRole("alert")).toBeTruthy();expect(close).not.toHaveBeenCalled();expect((screen.getByLabelText("术语译文") as HTMLInputElement).value).toBe("东京城");expect(body).toEqual({source:"東京",target:"东京城",tip:"",type:999});
});
it("does not submit empty or whitespace-only terminology through a programmatic submit",()=>{
 const fetch=vi.spyOn(globalThis,"fetch");
 mount(<TermForm bank={{id:"bank"} as any} projectSetId="work" targetLanguage="zh-CN" onClose={()=>{}}/>);
 const source=screen.getByLabelText("术语原文"),target=screen.getByLabelText("术语译文"),form=source.closest("form")!;
 fireEvent.submit(form);
 fireEvent.change(source,{target:{value:"   "}});fireEvent.change(target,{target:{value:"译文"}});fireEvent.submit(form);
 expect(fetch).not.toHaveBeenCalled();
});
it("freezes the submitted terminology fields and ignores a receipt after switching accounts",async()=>{
 let finish!:(response:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise<Response>(resolve=>{finish=resolve;})),close=vi.fn();
 mount(<TermForm bank={{id:"bank"} as any} projectSetId="work" targetLanguage="zh-CN" initial={{source:"東京",target:"东京"}} onClose={close}/>);
 fireEvent.click(screen.getByRole("button",{name:"保存术语"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect((screen.getByLabelText("术语译文") as HTMLInputElement).disabled).toBe(true);
 act(()=>{useWorkspace.getState().setUser({id:"other",name:"其他人",email:"other@example.test",admin:false,disabled:false,is_placeholder:false});useWorkspace.getState().setActiveTeam("team");});
 fireEvent.change(screen.getByLabelText("术语译文"),{target:{value:"新账号草稿"}});
 await act(async()=>finish(new Response(JSON.stringify(term("term","東京","东京")))));
 expect(close).not.toHaveBeenCalled();
 expect((screen.getByLabelText("术语译文") as HTMLInputElement).value).toBe("新账号草稿");
});
it("hides cached terminology and its write controls after access is revoked",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(context([term("tokyo","東京","东京")]))));
 const {client}=mountPanel();
 await screen.findByText("东京");
 fetch.mockImplementation(async()=>new Response(JSON.stringify({error:{code:"forbidden",message:"权限不足"}}),{status:403}));
 await act(async()=>{await client.refetchQueries({queryKey:["project-terms","project","shared","member","team"],exact:true});});
 await screen.findByText("当前账号没有这项操作的权限。");
 expect(screen.queryByText("东京")).toBeNull();
 expect(screen.queryByText("本页暂无匹配术语。")).toBeNull();
});
function original(id:string,content:string,changes:Partial<Source>={}):Source {
 return {id,page_id:"file",order:1,raw:content,x:null,y:null,position_type:null,...changes};
}
function term(id:string,source:string,target=`译文-${source}`):Term {
 return {id,term_base_id:"bank",source,target,tip:"",type:0,source_project_name:"作品",created_by:"member",creator_name:"成员",created_at:"2026-10-08"};
}
function context(terms:Term[]):TermContext {
 return {base:{id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",version:1},terms};
}
function mountPanel(initial:Partial<Parameters<typeof TermsPanel>[0]>={}) {
 const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity},mutations:{retry:false}}});
 const props={projectId:"project",projectSetId:"work",sources:[original("source","東京")],...initial};
 const content=(next:Partial<typeof props>)=><QueryClientProvider client={client}><NoticeProvider><TermsPanel {...props} {...next}/></NoticeProvider></QueryClientProvider>;
 const result=render(content({}));
 return {client,props,rerender:(next:Partial<typeof props>)=>result.rerender(content(next))};
}

it("matches each current original literally, excludes inactive lines and empty terms, and deduplicates repeated words",async()=>{
 const data=context([
  term("tokyo","東京"),term("duplicate","東京","重复词不应显示"),term("other-page","大阪"),
  term("separator","京都"),term("archived","横浜"),term("translation-only","译文独有"),
  term("cross-line","東京都"),term("case","TOKYO"),term("width","Ｔｏｋｙｏ"),
  term("empty",""),term("blank","  "),term("literal","江 戸"),
 ]);
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(data)));
 useWorkspace.getState().setDraft(draftKey("source", "member"),{content:"译文独有"});
 mountPanel({sources:[
  original("source","東京と東京 / tokyo / 江 戸"),original("split-1","東京"),original("split-2","都"),
  original("separator",""),
 ]});
 const list=await screen.findByRole("list",{name:"本页匹配术语"});
 expect(within(list).getAllByRole("listitem")).toHaveLength(2);
 expect(within(list).getByText("東京")).toBeTruthy();
 expect(within(list).getByText("江 戸")).toBeTruthy();
 expect(screen.getByText("2 条匹配")).toBeTruthy();
 expect(fetch).toHaveBeenCalledOnce();
 expect(fetch.mock.calls[0][0]).toBe("/api/projects/project/terms");
 expect(fetch.mock.calls[0][1]?.method).toBe("GET");
 expect(fetch.mock.calls[0][1]?.signal).toBeTruthy();
});

it("derives a new page's matches immediately from the shared bank without reading a neighboring page",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(context([term("tokyo","東京"),term("osaka","大阪")]))));
 const view=mountPanel();
 await screen.findByRole("list",{name:"本页匹配术语"});
 view.rerender({sources:[original("next-source","大阪")]});
 expect(screen.queryByText("東京")).toBeNull();
 expect(screen.getByText("大阪")).toBeTruthy();
 expect(fetch).toHaveBeenCalledOnce();
 view.rerender({sources:[]});
 expect(screen.getByText("本页暂无匹配术语。")).toBeTruthy();
 expect(screen.getByText("0 条匹配")).toBeTruthy();
 expect(screen.queryByRole("list",{name:"本页匹配术语"})).toBeNull();
});

it("derives matches from the sources it is given, including an empty page",async()=>{
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(context([term("tokyo","東京"),term("osaka","大阪")]))));
 const {rerender}=mountPanel({sources:[original("source","東京")]});
 await screen.findByText("東京");
 expect(screen.queryByText("大阪")).toBeNull();
 rerender({sources:[original("source","大阪")]});
 expect(screen.queryByText("東京")).toBeNull();
 expect(screen.getByText("大阪")).toBeTruthy();
 rerender({sources:[]});
 expect(screen.getByText("本页暂无匹配术语。")).toBeTruthy();
});

it("hides the previous team's cached bank while the new authorized read is pending",async()=>{
 let finish!: (value:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch")
  .mockResolvedValueOnce(new Response(JSON.stringify(context([term("tokyo","東京","旧团队译文")]))))
  .mockImplementationOnce(()=>new Promise<Response>(resolve=>{finish=resolve;}));
 mountPanel();
 await screen.findByText("旧团队译文");
 act(()=>useWorkspace.getState().setActiveTeam("other-team"));
 expect(screen.queryByText("旧团队译文")).toBeNull();
 await waitFor(()=>expect(fetch).toHaveBeenCalledTimes(2));
 await act(async()=>finish(new Response(JSON.stringify(context([term("tokyo","東京","新团队译文")])))));
 expect(await screen.findByText("新团队译文")).toBeTruthy();
});

it("cancels the old account's read and ignores its late bank after a new account signs in",async()=>{
 let finish!: (value:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch")
  .mockImplementationOnce(()=>new Promise<Response>(resolve=>{finish=resolve;}))
  .mockResolvedValueOnce(new Response(JSON.stringify(context([term("tokyo","東京","当前账号译文")]))));
 mountPanel();await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 const previousSignal=fetch.mock.calls[0][1]?.signal;
 act(()=>{
  useWorkspace.getState().setUser({id:"next-member",name:"新成员",email:"new@example.test",admin:false,disabled:false,is_placeholder:false});
  useWorkspace.getState().setActiveTeam("team");
 });
 expect(previousSignal?.aborted).toBe(true);
 await screen.findByText("当前账号译文");
 await act(async()=>finish(new Response(JSON.stringify(context([term("old","東京","旧账号译文")])))));
 expect(screen.queryByText("旧账号译文")).toBeNull();
 expect(screen.getByText("当前账号译文")).toBeTruthy();
});

it("does not read a bank before the account and team scope are ready",async()=>{
 useWorkspace.getState().reset();
 const fetch=vi.spyOn(globalThis,"fetch").mockRejectedValue(new Error("unexpected read"));
 mountPanel();
 await act(async()=>{});
 expect(fetch).not.toHaveBeenCalled();
 expect(screen.queryByRole("list",{name:"本页匹配术语"})).toBeNull();
});

const historyTerm: Term = {
 id:"5",term_base_id:"bank",source:"東京",target:"东京",tip:"地名",type:0,source_project_name:"作品",
 created_by:"member",creator_name:"成员",created_at:"2026-10-10T12:04:00Z",
};
const termHistory: Term[] = Array.from({length:5},(_,index)=>({
 id:`${index+1}`,term_base_id:"bank",source:historyTerm.source,source_project_name:"作品",
 target:index===4?historyTerm.target:`旧译法 ${index+1}`,tip:index===4?historyTerm.tip:`旧说明 ${index+1}`,type:0,
 created_by:"member",creator_name:`第${index+1}次编辑署名`,created_at:`2026-10-10T12:0${index}:00Z`,
}));

it("loads term history on expansion in backend order with creator names and a current marker",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(termHistory)));
 const edit=vi.fn();mount(<TermRows termBaseId="bank" entries={[historyTerm]} onEdit={edit}/>);
 expect(fetch).not.toHaveBeenCalled();
 expect(screen.queryByRole("list",{name:"术语 東京 的修改记录"})).toBeNull();
 fireEvent.click(screen.getByRole("button",{name:"术语 東京 的修改记录"}));
 const history=await screen.findByRole("list",{name:"术语 東京 的修改记录"});
 await waitFor(()=>expect(within(history).getAllByRole("listitem")).toHaveLength(5));
 const rows=within(history).getAllByRole("listitem");
 expect(rows.map(row=>within(row).getByText(/第\d次编辑署名/).textContent)).toEqual([
  "第1次编辑署名","第2次编辑署名","第3次编辑署名","第4次编辑署名","第5次编辑署名",
 ]);
 expect(within(rows[4]).getByText("当前")).toBeTruthy();
 expect(within(history).getAllByText("当前")).toHaveLength(1);
 expect(within(rows[0]).getByText("旧说明 1")).toBeTruthy();
 expect(rows[0].querySelector("time")?.dateTime).toBe(termHistory[0].created_at);
 expect(fetch).toHaveBeenCalledOnce();
 expect(fetch.mock.calls[0][0]).toBe("/api/terms/5/history");
 expect(fetch.mock.calls[0][1]?.method).toBe("GET");
 expect(edit).not.toHaveBeenCalled();
});

it("keeps the term history open after a read failure and retries only when requested",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch")
  .mockResolvedValueOnce(new Response('{"error":{"code":"internal","message":"历史读取失败"}}',{status:500}))
  .mockResolvedValueOnce(new Response(JSON.stringify(termHistory)));
 mount(<TermRows termBaseId="bank" entries={[historyTerm]} onEdit={()=>{}}/>);
 fireEvent.click(screen.getByRole("button",{name:"术语 東京 的修改记录"}));
 expect(await screen.findByText("历史读取失败")).toBeTruthy();
 expect(fetch).toHaveBeenCalledOnce();
 fireEvent.click(screen.getByRole("button",{name:"重新加载"}));
 await waitFor(()=>expect(screen.getAllByRole("listitem")).toHaveLength(5));
 expect(screen.queryByText("历史读取失败")).toBeNull();
 expect(fetch).toHaveBeenCalledTimes(2);
});

it("deletes the confirmed term without a version body",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(null,{status:204}));
 const client=new QueryClient({defaultOptions:{mutations:{retry:false}}});
 const content=(entry:Term)=><QueryClientProvider client={client}><NoticeProvider><TermRows termBaseId="bank" entries={[entry]} onEdit={()=>{}}/></NoticeProvider></QueryClientProvider>;
 const view=render(content(historyTerm));
 fireEvent.click(screen.getByRole("button",{name:"删除术语 東京"}));
 view.rerender(content({...historyTerm,target:"新的译法"}));
 expect((screen.getByRole("button",{name:"确认删除"}) as HTMLButtonElement).disabled).toBe(false);
 fireEvent.click(screen.getByRole("button",{name:"确认删除"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect(fetch.mock.calls[0][0]).toBe("/api/terms/5");
 expect(fetch.mock.calls[0][1]?.body).toBeUndefined();
});

it.each(["bank","account"] as const)("does not clear a new term confirmation or invalidate another account after changing %s",async changed=>{
 let finish!:(response:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(()=>new Promise<Response>(resolve=>{finish=resolve;}));
 const client=new QueryClient({defaultOptions:{mutations:{retry:false}}}),oldKey=["terms","bank"];
 client.setQueryData(oldKey,[historyTerm]);
 const content=(bankId:string,entry:Term)=><QueryClientProvider client={client}><NoticeProvider><TermRows termBaseId={bankId} entries={[entry]} onEdit={()=>{}}/></NoticeProvider></QueryClientProvider>;
 const view=render(content("bank",historyTerm));
 fireEvent.click(screen.getByRole("button",{name:"删除术语 東京"}));
 fireEvent.click(screen.getByRole("button",{name:"确认删除"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 if(changed==="account")act(()=>useWorkspace.getState().setUser({...useWorkspace.getState().user!,id:"next-member"}));
 view.rerender(content("next-bank",{...historyTerm,id:"next-term",term_base_id:"next-bank",source:"大阪"}));
 fireEvent.click(screen.getByRole("button",{name:"删除术语 大阪"}));
 await act(async()=>finish(new Response(null,{status:204})));
 expect(screen.getByRole("button",{name:"确认删除"})).toBeTruthy();
 expect(client.getQueryState(oldKey)?.isInvalidated).toBe(changed!=="account");
});

it("saves an original terminology entry before its translation is available",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(term("term","東京",""))));
 const close=vi.fn();mount(<TermForm bank={{id:"bank"} as any} projectSetId="work" targetLanguage="zh-CN" onClose={close}/>);
 expect((screen.getByLabelText("术语译文") as HTMLInputElement).required).toBe(false);
 fireEvent.change(screen.getByLabelText("术语原文"),{target:{value:"東京"}});
 fireEvent.click(screen.getByRole("button",{name:"保存术语"}));
 await waitFor(()=>expect(close).toHaveBeenCalledOnce());
 expect(fetch).toHaveBeenCalledWith("/api/term-bases/bank/terms",expect.objectContaining({method:"POST",body:JSON.stringify({source:"東京",target:"",tip:"",type:999})}));
});

it("matches saved originals without a translation",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(context([term("term","東京","")]))));
 mountPanel({sources:[original("source","東京へようこそ")]});
 const list=await screen.findByRole("list",{name:"本页匹配术语"});
 expect(within(list).getByText("東京")).toBeTruthy();
 expect(within(list).getByText("待补充译文")).toBeTruthy();
 expect(screen.getByText("1 条匹配")).toBeTruthy();
 expect(fetch.mock.calls.map(([path])=>path)).toEqual(["/api/projects/project/terms"]);
});

it("disables extraction when the action is unavailable", () => {
 const fetch = vi.spyOn(globalThis,"fetch");
 mount(<ExtractTermsButton projectId="101" enabled={false}/>);
 expect((screen.getByRole("button",{name:"提取术语"}) as HTMLButtonElement).disabled).toBe(true);
 expect(fetch).not.toHaveBeenCalled();
});

it("keeps a dirty term draft when the same natural group refreshes to a new record id",async()=>{
 const first={id:"1",source:"東京",target:"东京",tip:"",type:1,created_by:"member",creator_name:"成员",created_at:"2026-10-08"};
 const refreshed={...first,id:"2"};
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(refreshed)));
 const client=new QueryClient({defaultOptions:{queries:{retry:false},mutations:{retry:false}}});
 const wrapper=({children}:{children:React.ReactNode})=><QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider>;
 const bank={id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",version:1};
 const view=render(<TermForm bank={bank} projectSetId="work" targetLanguage="zh-CN" initial={first} onClose={vi.fn()}/>,{wrapper});
 fireEvent.change(screen.getByLabelText("术语译文"),{target:{value:"东京都"}});
 view.rerender(<TermForm bank={bank} projectSetId="work" targetLanguage="zh-CN" initial={refreshed} onClose={vi.fn()}/>);
 expect((screen.getByLabelText("术语译文") as HTMLInputElement).value).toBe("东京都");
 fireEvent.click(screen.getByRole("button",{name:"保存术语"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect(fetch.mock.calls[0][0]).toBe("/api/terms/2");
 expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({source:"東京",target:"东京都",tip:"",type:1});
});

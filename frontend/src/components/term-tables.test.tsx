import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ExtractTermsButton, TermForm, TermRows, TermsPanel } from "./term-tables";
import { TranslationInput } from "./translation-editor";
import { NoticeProvider } from "./ui";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { Source, Term, TermContext, TermHistory, Translation } from "../lib/types";
vi.mock("@tanstack/react-router",()=>({Link:({children}:any)=><a>{children}</a>,useNavigate:()=>vi.fn(),useParams:()=>({})}));
beforeEach(()=>{
 useWorkspace.getState().reset();
 useWorkspace.getState().setUser({id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false});
 useWorkspace.getState().setActiveTeam("team");
});
afterEach(()=>{vi.restoreAllMocks();useWorkspace.getState().reset();});
function mount(content:React.ReactNode){const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity},mutations:{retry:false}}});render(<QueryClientProvider client={client}><NoticeProvider>{content}</NoticeProvider></QueryClientProvider>);return client;}

it("restores a hand-entered term after leaving and clears only its own draft on cancellation",()=>{
 const bank={id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",edit_time:"2026-10-08",version:1};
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

it("requires explicit reload before submitting a hand-entered term over a newer server version",async()=>{
 const initial=term("term","原文","原译文"),bank={id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",edit_time:"2026-10-08",version:1};
 const client=new QueryClient(),wrapper=({children}:{children:React.ReactNode})=><QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider>;
 const content=(value:Term)=><TermForm bank={bank} projectSetId="work" targetLanguage="zh-CN" initial={value} onClose={vi.fn()}/>;
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({...initial,target:"核对后的译文",version:3})));
 const view=render(content(initial),{wrapper});
 fireEvent.change(screen.getByLabelText("术语译文"),{target:{value:"我的术语草稿"}});
 view.rerender(content({...initial,target:"他人的译文",version:2}));
 expect(screen.getByDisplayValue("我的术语草稿")).toBeTruthy();
 fireEvent.submit(screen.getByLabelText("术语原文").closest("form")!);
 expect(fetch).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole("button",{name:"载入最新内容"}));
 expect(screen.getByDisplayValue("他人的译文")).toBeTruthy();
 fireEvent.change(screen.getByLabelText("术语译文"),{target:{value:"核对后的译文"}});
 fireEvent.click(screen.getByRole("button",{name:"保存术语"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect(JSON.parse(vi.mocked(fetch).mock.calls[0][1]!.body as string)).toMatchObject({target:"核对后的译文",expected_version:2});
});

it("saves Unicode terminology at its character limits without native truncation", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("{}"));
  const bank = { id: "bank", project_set_id: "work", source_language: "ja", target_language: "zh-CN", edit_time: "2026-10-08", version: 1 };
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
    method: "POST", body: JSON.stringify({ source, target, tip }),
  }));
});

it.each([["术语原文", 40], ["术语译文", 40], ["术语说明", 140]] as const)("explains an oversized %s and preserves the complete draft", (label, limit) => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const bank = { id: "bank", project_set_id: "work", source_language: "ja", target_language: "zh-CN", edit_time: "2026-10-08", version: 1 };
  mount(<TermForm bank={bank} projectSetId="work" targetLanguage="zh-CN" initial={{ source: "原文" }} onClose={vi.fn()}/>);
  const input = screen.getByLabelText(label) as HTMLInputElement, value = "🙂".repeat(limit + 1);
  fireEvent.change(input, { target: { value } });
  expect(input.value).toBe(value);
  expect(screen.getByRole("alert").textContent).toBe(`${label}最多 ${limit} 个字符。`);
  fireEvent.click(screen.getByRole("button", { name: "保存术语" }));
  fireEvent.submit(input.closest("form")!);
  expect(fetch).not.toHaveBeenCalled();
});
it("shows only the work's shared terminology and inserts it only on click",async()=>{
 const data:TermContext={enabled:true,bases:[{id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",edit_time:"2026-10-08",version:1}],terms:[{id:"term",term_base_id:"bank",source:"東京",target:"东京",tip:"地名",origin:0,last_editor_name:"成员",created_at:"2026-10-08",edit_time:"2026-10-08",version:1}]};
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(data)));
 const insert=vi.fn();mount(<TermsPanel projectId="project" projectSetId="work" fileId="file" targetId="target" targetLanguage="zh-CN" sources={[original("source","東京へようこそ")]} editable word="" onWordClear={()=>{}} onInsert={insert}/>);
 const button=await screen.findByRole("button",{name:/東京.*东京/});expect(insert).not.toHaveBeenCalled();fireEvent.click(button);expect(insert).toHaveBeenCalledWith("东京");
 expect(screen.queryByText("本话")).toBeNull();expect(screen.queryByText("系列")).toBeNull();expect(screen.queryByText(/查看被覆盖的/)).toBeNull();
});
it("opens a prefilled inline term form from selected original text",async()=>{
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({enabled:true,bases:[],terms:[]})));
 mount(<TermsPanel projectId="project" projectSetId="work" fileId="file" targetId="target" targetLanguage="zh-CN" sources={[]} editable word="東京" onWordClear={()=>{}} onInsert={()=>{}}/>);
 expect((await screen.findByLabelText("术语原文") as HTMLInputElement).value).toBe("東京");expect(screen.queryByRole("dialog")).toBeNull();
});
it("posts the chapter extraction command with explicit force and shows only a concise cached receipt",async()=>{
 const requests:{url:string;body:unknown}[]=[];vi.spyOn(globalThis,"fetch").mockImplementation(async(url,options)=>{requests.push({url:String(url),body:JSON.parse(options!.body as string)});return new Response(JSON.stringify({base_id:"bank",proposals:[term("old-term","旧术语")],existed:1,conflicts:[{source:"旧冲突",existing:"旧译法",proposed:"缓存提议"}],filtered:2,cached:true}));});
 mount(<ExtractTermsButton projectId="101" targetId="102" enabled/>);
 const checkbox = screen.getByRole("checkbox", { name: "忽略缓存重新提取" }) as HTMLInputElement, user = userEvent.setup();
 checkbox.focus();await user.keyboard(" ");
 expect(checkbox.checked).toBe(true);
 expect(document.getElementById(checkbox.getAttribute("aria-describedby")!)?.textContent).toBe("重新调用模型提取本话术语，保留既有术语。");
 fireEvent.click(screen.getByRole("button",{name:"从本话提取术语"}));
 expect(await screen.findByText("内容无变化。提取的术语仍需点击保存修改后生效。")).toBeTruthy();expect(requests).toEqual([{url:"/api/projects/101/extract-terms",body:{target_id:"102",force:true}}]);
 expect(screen.getByRole("status").textContent).toBe("内容无变化。提取的术语仍需点击保存修改后生效。");
 expect(screen.queryByText(/新增|已有|过滤|旧术语|旧冲突/)).toBeNull();
});
it("shows a concise extraction receipt and conflicts without repeating the term list",async()=>{
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({base_id:"bank",proposals:[term("new-term","東京","东京")],existed:2,conflicts:[{source:"大阪",existing:"大阪",proposed:"大坂"}],filtered:5,cached:false})));
 mount(<ExtractTermsButton projectId="101" targetId="102" enabled/>);
 fireEvent.click(screen.getByRole("button",{name:"从本话提取术语"}));
 expect(await screen.findByText("提取完成。 待保存 1 · 已有 2")).toBeTruthy();
 expect(screen.queryByText("東京 → 东京")).toBeNull();
 expect(screen.getByText("保留既有术语")).toBeTruthy();
 expect(screen.getByText("既有：大阪")).toBeTruthy();expect(screen.getByText("本次：大坂")).toBeTruthy();
 expect(screen.queryByText(/过滤/)).toBeNull();
});

function mountExtraction(){
 const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity},mutations:{retry:false}}});
 const content=(projectId="101",targetId="102")=><QueryClientProvider client={client}><ExtractTermsButton projectId={projectId} targetId={targetId} enabled/></QueryClientProvider>;
 const view=render(content());return {rerender:(projectId:string,targetId:string)=>view.rerender(content(projectId,targetId))};
}
it.each(["account","team","project","target"])("aborts a pending extraction after changing %s and does not publish its late result",async kind=>{
 let finish!:(value:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementationOnce(()=>new Promise<Response>(resolve=>{finish=resolve;}));
 const view=mountExtraction();fireEvent.click(screen.getByLabelText("忽略缓存重新提取"));fireEvent.click(screen.getByRole("button",{name:"从本话提取术语"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 const checkbox = screen.getByRole("checkbox", { name: "忽略缓存重新提取" }) as HTMLInputElement;
 expect(checkbox.disabled).toBe(true);
 fireEvent.click(screen.getByText("重新调用模型提取本话术语，保留既有术语。"));
 expect(checkbox.checked).toBe(true);
 const signal=fetch.mock.calls[0][1]?.signal;
 if(kind==="account")act(()=>{useWorkspace.getState().setUser({id:"next-member",name:"新成员",email:"new@example.test",admin:false,disabled:false,is_placeholder:false});useWorkspace.getState().setActiveTeam("team");});
 if(kind==="team")act(()=>useWorkspace.getState().setActiveTeam("next-team"));
 if(kind==="project")view.rerender("103","102");
 if(kind==="target")view.rerender("101","104");
 expect(signal?.aborted).toBe(true);
 expect((screen.getByRole("button",{name:"从本话提取术语"}) as HTMLButtonElement).disabled).toBe(false);
 expect((screen.getByLabelText("忽略缓存重新提取") as HTMLInputElement).checked).toBe(false);
 await act(async()=>finish(new Response(JSON.stringify({base_id:"bank",proposals:[term("late","迟到术语")],existed:0,conflicts:[],filtered:0,cached:false}))));
 expect(screen.queryByText(/迟到术语|提取完成/)).toBeNull();
 expect(fetch).toHaveBeenCalledOnce();
});
it.each(["account","team"])("hides a late extraction failure after changing %s",async kind=>{
 let finish!:(value:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementationOnce(()=>new Promise<Response>(resolve=>{finish=resolve;}));
 mountExtraction();fireEvent.click(screen.getByRole("button",{name:"从本话提取术语"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 if(kind==="account")act(()=>{useWorkspace.getState().setUser({id:"next-member",name:"新成员",email:"new@example.test",admin:false,disabled:false,is_placeholder:false});useWorkspace.getState().setActiveTeam("team");});
 else act(()=>useWorkspace.getState().setActiveTeam("next-team"));
 await act(async()=>finish(new Response(JSON.stringify({error:{code:"internal",message:"旧身份提取失败"}}),{status:500})));
 expect(screen.queryByText("旧身份提取失败")).toBeNull();
 expect((screen.getByRole("button",{name:"从本话提取术语"}) as HTMLButtonElement).disabled).toBe(false);
});
it("explains how to recover missing originals before extracting terminology",async()=>{
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({error:{code:"no_saved_original_text",message:"Original input is empty"}}),{status:400}));
 mount(<ExtractTermsButton projectId="101" targetId="102" enabled/>);
 fireEvent.click(screen.getByRole("button",{name:"从本话提取术语"}));
 expect(await screen.findByText("本话没有可提取的已保存原文，请先提取或填写原文并保存。")).toBeTruthy();
 expect(screen.queryByText(/提取完成/)).toBeNull();
});
it("keeps the inline edit after a CAS conflict and never changes origin",async()=>{
 let body:any;vi.spyOn(globalThis,"fetch").mockImplementation(async(_url,options)=>{body=JSON.parse(options!.body as string);return new Response('{"error":{"message":"版本冲突"}}',{status:409});});
 const close=vi.fn();mount(<TermForm bank={{id:"bank"} as any} projectSetId="work" targetLanguage="zh-CN" initial={{id:"term",source:"東京",target:"东京",origin:1,version:3}} onClose={close}/>);
 fireEvent.change(screen.getByLabelText("术语译文"),{target:{value:"东京城"}});fireEvent.click(screen.getByRole("button",{name:"保存术语"}));
 expect(await screen.findByText(/内容已被修改/)).toBeTruthy();expect(close).not.toHaveBeenCalled();expect((screen.getByLabelText("术语译文") as HTMLInputElement).value).toBe("东京城");expect(body).toEqual({source:"東京",target:"东京城",tip:"",expected_version:3});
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
 await screen.findByRole("button",{name:/東京.*东京/});
 fetch.mockImplementation(async()=>new Response(JSON.stringify({error:{code:"forbidden",message:"权限不足"}}),{status:403}));
 await act(async()=>{await client.refetchQueries({queryKey:["project-terms","project","target","shared","member","team"],exact:true});});
 await screen.findByText("当前账号没有这项操作的权限。");
 expect(screen.queryByRole("button",{name:/東京.*东京/})).toBeNull();
 expect(screen.queryByRole("button",{name:"添加术语"})).toBeNull();
 expect(screen.queryByRole("button",{name:"从本话提取术语"})).toBeNull();
});
it("inserts a term at the cursor into an existing draft without saving or losing its base version",async()=>{
 useWorkspace.getState().setUser({id:"member",name:"成员",email:"a@example.test",admin:false,disabled:false,is_placeholder:false});
 const source={id:"source",text_version:1} as Source,record={id:"translation",content:"旧译文",version:9,source_text_version:1} as Translation;
 useWorkspace.getState().setDraft(draftKey("source","target","member"),{content:"欢迎来到这里",baseVersion:3});
 let insert:((text:string)=>boolean)|undefined;
 mount(<TranslationInput source={source} targetId="target" record={record} editable canSelect={false} number={1} onEditorFocus={fn=>{insert=fn;}}/>);
 const input=screen.getByRole("textbox") as HTMLTextAreaElement;fireEvent.focus(input);input.setSelectionRange(4,4);
 act(()=>{expect(insert?.("东京")).toBe(true);});
 expect(input.value).toBe("欢迎来到东京这里");expect(useWorkspace.getState().drafts[draftKey("source","target","member")]).toEqual({content:"欢迎来到东京这里",baseVersion:3});
 await waitFor(()=>expect(input.selectionStart).toBe(6));
});

function original(id:string,content:string,changes:Partial<Source>={}):Source {
 return {id,file_version_id:"version",order_key:1,content,x:null,y:null,position_type:null,requirement:"required",archived:false,text_version:1,version:1,...changes};
}
function term(id:string,source:string,target=`译文-${source}`):Term {
 return {id,term_base_id:"bank",source,target,tip:"",origin:0,last_editor_name:"成员",created_at:"2026-10-08",edit_time:"2026-10-08",version:1};
}
function context(terms:Term[]):TermContext {
 return {enabled:true,bases:[{id:"bank",project_set_id:"work",source_language:"ja",target_language:"zh-CN",edit_time:"2026-10-08",version:1}],terms};
}
function mountPanel(initial:Partial<Parameters<typeof TermsPanel>[0]>={}) {
 const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity},mutations:{retry:false}}});
 const props={projectId:"project",projectSetId:"work",fileId:"file",targetId:"target",targetLanguage:"zh-CN",sources:[original("source","東京")],editable:true,word:"",onWordClear:vi.fn(),onInsert:vi.fn(),...initial};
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
 useWorkspace.getState().setDraft(draftKey("source","target","member"),{content:"译文独有",baseVersion:1});
 mountPanel({sources:[
  original("source","東京と東京 / tokyo / 江 戸"),original("split-1","東京"),original("split-2","都"),
  original("ignored","大阪",{requirement:"ignored"}),original("separator","京都",{requirement:"separator"}),original("archived","横浜",{archived:true}),
 ]});
 const list=await screen.findByRole("list",{name:"本页匹配术语"});
 expect(within(list).getAllByRole("listitem")).toHaveLength(2);
 expect(within(list).getByRole("button",{name:/東京.*译文-東京/})).toBeTruthy();
 expect(within(list).getByRole("button",{name:/江 戸.*译文-江 戸/})).toBeTruthy();
 expect(screen.getByText("2 条匹配")).toBeTruthy();
 expect(fetch).toHaveBeenCalledOnce();
 expect(fetch.mock.calls[0][0]).toBe("/api/projects/project/terms?target_id=target");
 expect(fetch.mock.calls[0][1]?.method).toBe("GET");
 expect(fetch.mock.calls[0][1]?.signal).toBeTruthy();
});

it("derives a new page's matches immediately from the shared bank without reading a neighboring page",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(context([term("tokyo","東京"),term("osaka","大阪")]))));
 const view=mountPanel();
 await screen.findByRole("button",{name:/東京.*译文-東京/});
 view.rerender({fileId:"next-file",sources:[original("next-source","大阪")]});
 expect(screen.queryByRole("button",{name:/東京.*译文-東京/})).toBeNull();
 expect(screen.getByRole("button",{name:/大阪.*译文-大阪/})).toBeTruthy();
 expect(fetch).toHaveBeenCalledOnce();
 view.rerender({fileId:"empty-file",sources:[]});
 expect(screen.getByText("本页暂无匹配术语。")).toBeTruthy();
 expect(screen.getByText("0 条匹配")).toBeTruthy();
 expect(screen.queryByRole("list",{name:"本页匹配术语"})).toBeNull();
});

it("updates matches from the current account's source draft, including an empty draft that clears the saved match",async()=>{
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(context([term("tokyo","東京"),term("osaka","大阪")]))));
 useWorkspace.getState().setDraft(sourceDraftKey("source","another-member"),{content:"大阪",baseVersion:1});
 mountPanel();
 await screen.findByRole("button",{name:/東京.*译文-東京/});
 expect(screen.queryByRole("button",{name:/大阪.*译文-大阪/})).toBeNull();
 act(()=>useWorkspace.getState().setDraft(sourceDraftKey("source","member"),{content:"大阪",baseVersion:1}));
 expect(screen.queryByRole("button",{name:/東京.*译文-東京/})).toBeNull();
 expect(screen.getByRole("button",{name:/大阪.*译文-大阪/})).toBeTruthy();
 act(()=>useWorkspace.getState().setDraft(sourceDraftKey("source","member"),{content:"",baseVersion:1}));
 expect(screen.getByText("本页暂无匹配术语。")).toBeTruthy();
 act(()=>useWorkspace.getState().clearDraft(sourceDraftKey("source","member")));
 expect(screen.getByRole("button",{name:/東京.*译文-東京/})).toBeTruthy();
});

it("uses the displayed historical original instead of an unsaved current source draft",async()=>{
 vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(context([term("tokyo","東京"),term("osaka","大阪")]))));
 useWorkspace.getState().setDraft(sourceDraftKey("source","member"),{content:"大阪",baseVersion:1});
 const insert=vi.fn();mountPanel({editable:false,onInsert:insert});
 const match=await screen.findByRole("button",{name:/東京.*译文-東京/});
 expect((match as HTMLButtonElement).disabled).toBe(true);
 fireEvent.click(match);expect(insert).not.toHaveBeenCalled();
 expect(screen.queryByRole("button",{name:/大阪.*译文-大阪/})).toBeNull();
 expect(screen.queryByRole("button",{name:"添加术语"})).toBeNull();
});

it("hides the previous team's cached bank while the new authorized read is pending",async()=>{
 let finish!: (value:Response)=>void;
 const fetch=vi.spyOn(globalThis,"fetch")
  .mockResolvedValueOnce(new Response(JSON.stringify(context([term("tokyo","東京","旧团队译文")]))))
  .mockImplementationOnce(()=>new Promise<Response>(resolve=>{finish=resolve;}));
 mountPanel();
 await screen.findByRole("button",{name:/東京.*旧团队译文/});
 act(()=>useWorkspace.getState().setActiveTeam("other-team"));
 expect(screen.queryByRole("button",{name:/旧团队译文/})).toBeNull();
 await waitFor(()=>expect(fetch).toHaveBeenCalledTimes(2));
 await act(async()=>finish(new Response(JSON.stringify(context([term("tokyo","東京","新团队译文")])))));
 expect(await screen.findByRole("button",{name:/東京.*新团队译文/})).toBeTruthy();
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
 await screen.findByRole("button",{name:/東京.*当前账号译文/});
 await act(async()=>finish(new Response(JSON.stringify(context([term("old","東京","旧账号译文")])))));
 expect(screen.queryByRole("button",{name:/旧账号译文/})).toBeNull();
 expect(screen.getByRole("button",{name:/当前账号译文/})).toBeTruthy();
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
 id:"term",term_base_id:"bank",source:"東京",target:"东京",tip:"地名",origin:0,
 last_editor_name:"后来改名",created_at:"2026-10-08",edit_time:"2026-10-10",version:5,
};
const termHistory: TermHistory[] = Array.from({length:5},(_,index)=>({
 id:`revision-${index+1}`,term_id:historyTerm.id,source:historyTerm.source,
 target:index===4?historyTerm.target:`旧译法 ${index+1}`,tip:index===4?historyTerm.tip:`旧说明 ${index+1}`,
 editor_name:`第${index+1}次编辑署名`,term_version:index+1,recorded_at:`2026-10-10T12:0${index}:00Z`,
}));

it("loads term history on expansion and shows every snapshot newest first with its original editor name and current marker",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(termHistory)));
 const edit=vi.fn();mount(<TermRows termBaseId="bank" entries={[historyTerm]} onEdit={edit}/>);
 expect(fetch).not.toHaveBeenCalled();
 expect(screen.queryByRole("list",{name:"术语 東京 的修改记录"})).toBeNull();
 fireEvent.click(screen.getByText("修改记录"));
 const history=await screen.findByRole("list",{name:"术语 東京 的修改记录"});
 await waitFor(()=>expect(within(history).getAllByRole("listitem")).toHaveLength(5));
 const rows=within(history).getAllByRole("listitem");
 expect(rows.map(row=>within(row).getByText(/第\d次编辑署名/).textContent)).toEqual([
  "第5次编辑署名","第4次编辑署名","第3次编辑署名","第2次编辑署名","第1次编辑署名",
 ]);
 expect(within(rows[0]).getByText("当前")).toBeTruthy();
 expect(within(history).getAllByText("当前")).toHaveLength(1);
 expect(within(history).queryByText(historyTerm.last_editor_name)).toBeNull();
 expect(within(rows[4]).getByText("旧说明 1")).toBeTruthy();
 expect(rows[4].querySelector("time")?.dateTime).toBe(termHistory[0].recorded_at);
 expect(within(history).queryByText(/· v\d/)).toBeNull();
 expect(fetch).toHaveBeenCalledOnce();
 expect(fetch.mock.calls[0][0]).toBe("/api/terms/term/history");
 expect(fetch.mock.calls[0][1]?.method).toBe("GET");
 expect(edit).not.toHaveBeenCalled();
});

it("keeps the term history open after a read failure and retries only when requested",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch")
  .mockResolvedValueOnce(new Response('{"error":{"code":"internal","message":"历史读取失败"}}',{status:500}))
  .mockResolvedValueOnce(new Response(JSON.stringify(termHistory)));
 mount(<TermRows termBaseId="bank" entries={[historyTerm]} onEdit={()=>{}}/>);
 fireEvent.click(screen.getByText("修改记录"));
 expect(await screen.findByText("历史读取失败")).toBeTruthy();
 expect(fetch).toHaveBeenCalledOnce();
 fireEvent.click(screen.getByRole("button",{name:"重新加载"}));
 await waitFor(()=>expect(screen.getAllByRole("listitem")).toHaveLength(5));
 expect(screen.queryByText("历史读取失败")).toBeNull();
 expect(fetch).toHaveBeenCalledTimes(2);
});

it("keeps a term changed after deletion confirmation and requires confirming its new version",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(null,{status:204}));
 const client=new QueryClient({defaultOptions:{mutations:{retry:false}}});
 const content=(entry:Term)=><QueryClientProvider client={client}><NoticeProvider><TermRows termBaseId="bank" entries={[entry]} onEdit={()=>{}}/></NoticeProvider></QueryClientProvider>;
 const view=render(content(historyTerm));
 fireEvent.click(screen.getByRole("button",{name:"删除术语 東京"}));
 view.rerender(content({...historyTerm,target:"新的译法",version:6}));
 expect((screen.getByRole("button",{name:"确认删除"}) as HTMLButtonElement).disabled).toBe(true);
 fireEvent.click(screen.getByRole("button",{name:"确认删除"}));expect(fetch).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole("button",{name:"取消删除术语"}));
 fireEvent.click(screen.getByRole("button",{name:"删除术语 東京"}));
 fireEvent.click(screen.getByRole("button",{name:"确认删除"}));
 await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
 expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({expected_version:6});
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
 expect(screen.getByText("译文可稍后补充。")).toBeTruthy();
 fireEvent.change(screen.getByLabelText("术语原文"),{target:{value:"東京"}});
 fireEvent.click(screen.getByRole("button",{name:"保存术语"}));
 await waitFor(()=>expect(close).toHaveBeenCalledOnce());
 expect(fetch).toHaveBeenCalledWith("/api/term-bases/bank/terms",expect.objectContaining({method:"POST",body:JSON.stringify({source:"東京",target:"",tip:""})}));
});

it("matches saved originals without a translation and does not insert an empty terminology translation",async()=>{
 const fetch=vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify(context([term("term","東京","")]))));
 const insert=vi.fn();mountPanel({sources:[original("source","東京へようこそ")],onInsert:insert});
 const match=await screen.findByRole("button",{name:/東京.*待补充译文/});
 expect((match as HTMLButtonElement).disabled).toBe(true);
 expect(screen.getByText("1 条匹配")).toBeTruthy();
 fireEvent.click(match);expect(insert).not.toHaveBeenCalled();
 expect(fetch.mock.calls.map(([path])=>path)).toEqual(["/api/projects/project/terms?target_id=target"]);
});

it("starts the first extraction into an empty shared term base using saved originals alone",async()=>{
 let extracted=false;
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(async(path,options)=>{
  if(path==="/api/projects/project/extract-terms"){
   expect(JSON.parse(options!.body as string)).toEqual({target_id:"target",force:false});
   extracted=true;return new Response(JSON.stringify({base_id:"bank",proposals:[term("term","東京","")],existed:0,conflicts:[],filtered:0,cached:false}));
  }
  expect(path).toBe("/api/projects/project/terms?target_id=target");
  return new Response(JSON.stringify(context(extracted?[term("term","東京","")]:[])));
 });
 mountPanel({sources:[original("source","東京へようこそ")]});
 await screen.findByText("本页暂无匹配术语。");
 const button=screen.getByRole("button",{name:"从本话提取术语"});
 expect((button as HTMLButtonElement).disabled).toBe(false);
 fireEvent.click(button);
 expect(await screen.findByText("提取完成。 待保存 1 · 已有 0")).toBeTruthy();
 expect((await screen.findByLabelText("候选 1 原文") as HTMLInputElement).value).toBe("東京");
 expect(screen.getByText("本页暂无匹配术语。")).toBeTruthy();
 expect(fetch.mock.calls.some(([path])=>String(path).includes("/translations"))).toBe(false);
});

it("keeps an empty extraction result out of pending drafts and sends no term apply", async () => {
 const fetch = vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({base_id:"bank",proposals:[],existed:0,conflicts:[],filtered:0,cached:false})));
 mount(<ExtractTermsButton projectId="101" targetId="102" enabled/>);
 fireEvent.click(screen.getByRole("button",{name:"从本话提取术语"}));
 await screen.findByText("提取完成。 待保存 0 · 已有 0");
 expect(useWorkspace.getState().termDrafts).toEqual({});
 expect(fetch).toHaveBeenCalledOnce();
});

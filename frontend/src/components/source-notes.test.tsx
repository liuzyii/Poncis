import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { SourceNotes } from "./source-notes";
import { useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";

const source: Source = { id:"source",page_id:"file",raw:"原文",order:1,x:0.4,y:0.5,position_type:"inside" };
beforeEach(()=>{
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false});
  useWorkspace.getState().setActiveTeam("team");
  vi.spyOn(globalThis,"fetch").mockImplementation(async()=>new Response("[]"));
});
afterEach(()=>vi.restoreAllMocks());
function mount(initial: Source = source){
  const client=new QueryClient({defaultOptions:{queries:{retry:false},mutations:{retry:false}}});
  const content=(current:Source)=><QueryClientProvider client={client}><SourceNotes source={current} editable translationEditable proofEditable/></QueryClientProvider>;
  const view=render(content(initial));
  return {...view,client,update:(current:Source)=>view.rerender(content(current))};
}

it("restores an unsent note after leaving and removes it only on explicit cancellation",()=>{
  const first=mount();
  fireEvent.change(screen.getByLabelText("添加条目备注"),{target:{value:"待上传的备注"}});
  first.unmount();
  mount();
  expect((screen.getByLabelText("添加条目备注") as HTMLInputElement).value).toBe("待上传的备注");
  fireEvent.click(screen.getByRole("button",{name:"取消"}));
  expect((screen.getByLabelText("添加条目备注") as HTMLInputElement).value).toBe("");
  expect(vi.mocked(fetch).mock.calls.some(([,options])=>options?.method==="POST")).toBe(false);
});

it("acknowledges the submitted source after switching sources without consuming the new note",async()=>{
  let finish!:(response:Response)=>void;
  vi.mocked(fetch).mockImplementation(async(_path,options)=>options?.method==="POST"?new Promise(resolve=>{finish=resolve;}):new Response("[]"));
  const view=mount(),invalidate=vi.spyOn(view.client,"invalidateQueries");
  fireEvent.change(screen.getByLabelText("添加条目备注"),{target:{value:"上一条原文的备注"}});
  fireEvent.click(screen.getByRole("button",{name:"添加"}));
  await waitFor(()=>expect(finish).toBeDefined());
  view.update({...source,id:"other-source"});
  fireEvent.change(screen.getByLabelText("添加条目备注"),{target:{value:"另一条原文的新备注"}});
  await act(async()=>finish(new Response(null,{status:204})));
  await waitFor(()=>expect(invalidate).toHaveBeenCalledWith({queryKey:["comments",source.id]}));
  expect(invalidate).toHaveBeenCalledWith({queryKey:["recent-projects"]});
  expect((screen.getByLabelText("添加条目备注") as HTMLInputElement).value).toBe("另一条原文的新备注");
  view.update(source);
  expect((screen.getByLabelText("添加条目备注") as HTMLInputElement).value).toBe("");
  expect(vi.mocked(fetch).mock.calls.filter(([,options])=>options?.method==="POST")).toHaveLength(1);
});

it("acknowledges only the submitted note and retains input typed during the request",async()=>{
  let finish!:(response:Response)=>void;
  vi.mocked(fetch).mockImplementation(async(_path,options)=>options?.method==="POST"?new Promise(resolve=>{finish=resolve;}):new Response("[]"));
  mount();
  fireEvent.change(screen.getByLabelText("添加条目备注"),{target:{value:"第一次备注"}});
  fireEvent.click(screen.getByRole("button",{name:"添加"}));
  await waitFor(()=>expect(finish).toBeDefined());
  fireEvent.change(screen.getByLabelText("添加条目备注"),{target:{value:"请求期间的新备注"}});
  await act(async()=>finish(new Response(null,{status:204})));
  expect((screen.getByLabelText("添加条目备注") as HTMLInputElement).value).toBe("请求期间的新备注");
  const [,options]=vi.mocked(fetch).mock.calls.find(([,options])=>options?.method==="POST")!;
  expect(JSON.parse(options!.body as string)).toEqual({content:"第一次备注"});
});

it("ignores a late comment deletion after the login identity changes",async()=>{
  const comment={id:"comment",source_id:"source",user_id:"member",content:"旧备注",version:1,created_at:"2026-01-01T00:00:00Z"};
  let finish!:(response:Response)=>void;
  const fetch=vi.mocked(globalThis.fetch);
  fetch.mockImplementation(async(_path,options)=>options?.method==="DELETE"
    ?new Promise<Response>(resolve=>{finish=resolve;})
    :new Response(JSON.stringify([comment])));
  mount();
  await screen.findByText("旧备注");
  fireEvent.click(screen.getByRole("button",{name:"删除这条备注"}));
  await waitFor(()=>expect(finish).toBeDefined());
  act(()=>useWorkspace.setState(state=>({identityVersion:state.identityVersion+1})));
  await act(async()=>finish(new Response(null,{status:204})));
  expect(fetch.mock.calls.filter(([,options])=>!options?.method||options.method==="GET")).toHaveLength(1);
});

it("keeps a late proof restore in its original source cache after switching sources",async()=>{
  let finish!:(response:Response)=>void;
  const currentProof={id:"current-proof",source_id:"source",content:"旧校对",creator_name:"成员",created_by:null,created_at:null};
  const restoredProof={id:"restored-proof",source_id:"source",content:"恢复的校对",creator_name:"成员",created_by:null,created_at:null};
  vi.mocked(fetch).mockImplementation(async(path,options)=>{
    if(options?.method==="POST") return new Promise(resolve=>{finish=resolve;});
    if(String(path).includes("/sources/source/proofs")) return new Response(JSON.stringify([currentProof,{...restoredProof,id:"older-proof"}]),{status:200,headers:{"Content-Type":"application/json"}});
    return new Response("[]");
  });
  const first={...source,proof:currentProof};
  const other={...source,id:"other-source",page_id:"other-page",proof:{...currentProof,id:"other-current",source_id:"other-source"}};
  const view=mount(first),client=view.client,invalidate=vi.spyOn(client,"invalidateQueries");
  client.setQueryData(["page","file"],{sources:[first]});
  client.setQueryData(["page","other-page"],{sources:[other]});
  fireEvent.click(screen.getByText("校对正文修改记录"));
  const history=await screen.findByRole("list",{name:"校对正文修改记录"});
  const rows=await within(history).findAllByRole("listitem");
  expect(within(rows[0]).queryByRole("button",{name:"恢复"})).toBeNull();
  fireEvent.click(within(rows[1]).getByRole("button",{name:"恢复"}));
  await waitFor(()=>expect(finish).toBeDefined());
  view.update(other);
  await act(async()=>finish(new Response(JSON.stringify(restoredProof),{status:200,headers:{"Content-Type":"application/json"}})));
  await waitFor(()=>expect(invalidate).toHaveBeenCalledWith({queryKey:["source-proofs","source"]}));
  expect(client.getQueryData<{sources:Source[]}>(["page","file"])?.sources[0].proof?.id).toBe("current-proof");
  expect(client.getQueryData<{sources:Source[]}>(["page","other-page"])?.sources[0].proof?.id).toBe("other-current");
  expect(screen.queryByText(/校对正文已恢复/)).toBeNull();
});

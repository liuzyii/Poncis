import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { SourceNotes } from "./source-notes";
import { useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";

const source: Source = { id:"source",file_version_id:"version",content:"原文",order_key:1,x:0.4,y:0.5,position_type:"inside",requirement:"required",archived:false,text_version:1,version:1 };
beforeEach(()=>{
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false});
  useWorkspace.getState().setActiveTeam("team");
  vi.spyOn(globalThis,"fetch").mockImplementation(async()=>new Response("[]"));
});
afterEach(()=>vi.restoreAllMocks());
function mount(){
  const client=new QueryClient({defaultOptions:{queries:{retry:false},mutations:{retry:false}}});
  const content=(current:Source)=><QueryClientProvider client={client}><SourceNotes source={current} targetId="target" editable translationEditable/></QueryClientProvider>;
  const view=render(content(source));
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
  expect(JSON.parse(options!.body as string)).toEqual({content:"第一次备注",target_id:"target"});
});

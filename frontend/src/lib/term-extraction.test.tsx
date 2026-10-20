import { createElement, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { acceptTermExtraction, reconcileTermDrafts, useTermBatchExtraction, useTermExtraction } from "./term-extraction";
import { useWorkspace } from "./store";
import type { Term, TermExtractionResult } from "./types";

const result:TermExtractionResult={base_id:"bank",proposals:[{source:"東京",target:"东京",tip:"地名",type:2}],existed:0,filtered:0,conflicts:[]};
const actor={userId:"member",teamId:"team"};
const json=(value:unknown,status=200)=>new Response(JSON.stringify(value),{status});
function deferred<T>(){let resolve!:(value:T)=>void;const promise=new Promise<T>(done=>{resolve=done;});return {promise,resolve};}
const client=new QueryClient({defaultOptions:{queries:{retry:false},mutations:{retry:false}}});
const wrapper=({children}:{children:ReactNode})=>createElement(QueryClientProvider,{client,children});
function serve(handler:(path:string,options?:RequestInit)=>Response|Promise<Response>){return vi.spyOn(globalThis,"fetch").mockImplementation((path,options)=>String(path).startsWith("/api/tasks?")?Promise.resolve(json({items:[],total:0,active_count:0})):Promise.resolve(handler(String(path),options)));}
beforeEach(()=>{client.clear();useWorkspace.getState().reset();useWorkspace.getState().setUser({id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false});useWorkspace.getState().setActiveTeam("team");});
afterEach(()=>vi.restoreAllMocks());

it("admits one background run per in-flight command without pretending its candidates already exist",async()=>{
 const response=deferred<Response>(),fetch=serve(()=>response.promise),hook=renderHook(()=>useTermExtraction({projectId:"chapter",enabled:true}),{wrapper});
 let first!:ReturnType<typeof hook.result.current.extract>,second!:ReturnType<typeof hook.result.current.extract>;
 act(()=>{first=hook.result.current.extract();second=hook.result.current.extract();});expect(await second).toBeUndefined();expect(hook.result.current.pending).toBe(true);
 await act(async()=>{response.resolve(json({group_id:"run"}));expect(await first).toEqual({group_id:"run"});});
 expect(fetch.mock.calls.filter(([,options])=>options?.method==="POST")).toHaveLength(1);expect(useWorkspace.getState().termDrafts).toEqual({});
});
it("aborts admission waiting and ignores a late receipt after the identity lifetime changes",async()=>{
 const response=deferred<Response>(),fetch=serve(()=>response.promise),onError=vi.fn(),hook=renderHook(()=>useTermExtraction({projectId:"chapter",enabled:true,onError}),{wrapper});
 let pending!:ReturnType<typeof hook.result.current.extract>;act(()=>{pending=hook.result.current.extract();});
 act(()=>useWorkspace.setState(state=>({identityVersion:state.identityVersion+1})));
 await waitFor(()=>expect(fetch.mock.calls.find(([,options])=>options?.method==="POST")![1]?.signal?.aborted).toBe(true));
 await act(async()=>{response.resolve(json({group_id:"old-run"}));expect(await pending).toBeUndefined();});expect(onError).not.toHaveBeenCalled();
});
it("reports admission errors once per request and omits idempotency keys",async()=>{
 const fetch=serve(()=>json({error:{code:"request_failed",message:"lost"}},503)),onError=vi.fn(),hook=renderHook(()=>useTermExtraction({projectId:"chapter",enabled:true,onError}),{wrapper});
 await act(async()=>{expect(await hook.result.current.extract()).toBeUndefined();});await act(async()=>{expect(await hook.result.current.extract()).toBeUndefined();});
 const writes=fetch.mock.calls.filter(([,options])=>options?.method==="POST");expect(onError).toHaveBeenCalledTimes(2);
 expect(writes.every(([,options])=>!new Headers(options?.headers).has("Idempotency-Key"))).toBe(true);expect(useWorkspace.getState().termDrafts).toEqual({});
});
it("admits the whole work once without treating unconfirmed local candidates as saved glossary context",async()=>{
 const first={key:"first",projectId:"first",...actor,baseId:"bank",proposals:[{...result.proposals[0],type:2}]},second={...first,key:"second",projectId:"second",proposals:[{...result.proposals[0],type:6}]};
 useWorkspace.setState({termDrafts:{first,second,foreign:{...first,key:"foreign",teamId:"elsewhere"}}});
 const fetch=serve(()=>json({group_id:"whole-work"})),hook=renderHook(()=>useTermBatchExtraction({projectSetId:"work",enabled:true}),{wrapper});
 await act(async()=>{expect(await hook.result.current.extract()).toEqual({group_id:"whole-work"});});
 const writes=fetch.mock.calls.filter(([,options])=>options?.method==="POST");expect(writes).toHaveLength(1);expect(writes[0][0]).toBe("/api/project-sets/work/extract-terms");expect(JSON.parse(writes[0][1]?.body as string)).toEqual({});
});
it("keeps manual values and types while attaching all disagreement evidence and stable server origins",()=>{
 const draft={key:"first",projectId:"first",...actor,baseId:"bank",proposals:[{candidateId:"kept",source:"東京",target:"东京",tip:"人工说明",type:6}]};useWorkspace.setState({termDrafts:{first:draft}});
 const conflicts=[{source:"東京",existing:"东京",proposed:"东京都"},{source:"東京",existing:"东京",proposed:"东经"}];acceptTermExtraction(actor,"later",{...result,proposals:[],conflicts});
 const candidate=useWorkspace.getState().termDrafts.first.proposals[0];expect(candidate).toMatchObject({...draft.proposals[0],conflict:{occurrences:[{projectId:"later",proposed:"东京都"},{projectId:"later",proposed:"东经"}]}});
});
it("preserves the manually chosen translation and adds new disagreement evidence",()=>{
 const response={...result,proposals:[],conflicts:[{source:"東京",existing:"东京",proposed:"东京都"}]};acceptTermExtraction(actor,"chapter",response);const key="member:team:chapter:terms",draft=useWorkspace.getState().termDrafts[key];
 useWorkspace.getState().setTermDraft(key,{...draft,proposals:draft.proposals.map(term=>({...term,target:"人工校订",tip:"保留",type:4,conflict:undefined}))});
 acceptTermExtraction(actor,"later",{...result,proposals:[{source:"東京",target:"不同译法",tip:"",type:2}]});
 expect(useWorkspace.getState().termDrafts[key].proposals).toEqual([expect.objectContaining({target:"人工校订",tip:"保留",type:4,conflict:expect.objectContaining({existing:"人工校订",proposed:"不同译法"})})]);
});
it("reconciles exact saved originals without treating matching or empty translations as new terms",()=>{
 const standard:Term={id:"saved",term_base_id:"bank",source:"東京",target:"东京",tip:"正式说明",type:2,source_project_name:"第一话",created_by:"member",creator_name:"成员",created_at:"2026-01-01"};
 const draft={key:"first",projectId:"first",...actor,baseId:"bank",proposals:[
  {candidateId:"same",source:"東京",target:"东京",tip:"不同自动说明",type:999},
  {candidateId:"empty",source:"東京",target:"",tip:"",type:999},
  {candidateId:"already-resolved",source:"東京",target:"旧译",tip:"",conflict:{source:"東京",existing:"旧译",proposed:"东京"}},
  {candidateId:"different",source:"東京",target:"旧译",tip:"",conflict:{source:"東京",existing:"旧译",proposed:"东经"}},
  {candidateId:"similar-source",source:"東京駅",target:"东京站",tip:"",type:2},
  {candidateId:"manual-continuation",source:"東京",target:"东京",tip:"人工新说明",type:2,savedTerm:standard},
 ]};
 useWorkspace.getState().setTermDraft(draft.key,draft);
 reconcileTermDrafts(actor,"bank",[standard]);
 const remaining=useWorkspace.getState().termDrafts.first.proposals;
 expect(remaining.map(term=>term.candidateId)).toEqual(["different","similar-source","manual-continuation"]);
 expect(remaining[0]).toMatchObject({target:"东京",type:2,conflict:{existing:"东京",proposed:"东经"}});
 expect(remaining[2].tip).toBe("人工新说明");
 const reconciled=useWorkspace.getState().termDrafts.first;
 reconcileTermDrafts(actor,"bank",[standard]);
 expect(useWorkspace.getState().termDrafts.first).toBe(reconciled);
});
it("omits saved untranslated terms, including old supplement results, while keeping new terms and manual continuations",()=>{
 const standard={id:"saved",term_base_id:"bank",source:"東京",target:"",type:2} as Term;
 useWorkspace.getState().setTermDraft("first",{key:"first",projectId:"first",...actor,baseId:"bank",proposals:[
  {candidateId:"supplement",source:"東京",target:"东京",tip:"地名",type:2},
  {candidateId:"old-result",source:"東京",target:"",tip:"",conflict:{source:"東京",existing:"",proposed:"东京"}},
  {candidateId:"new",source:"大阪",target:"",tip:"",conflict:{source:"大阪",existing:"",proposed:"大阪市"}},
  {candidateId:"manual",source:"東京",target:"东京",tip:"人工说明",type:2,savedTerm:standard},
 ]});
 reconcileTermDrafts(actor,"bank",[standard]);
 expect(useWorkspace.getState().termDrafts.first.proposals).toEqual([
  expect.objectContaining({source:"大阪",target:"大阪市",conflict:undefined}),
  expect.objectContaining({source:"東京",target:"东京",tip:"人工说明",savedTerm:standard}),
 ]);
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ClearPageSources } from "./clear-page-sources";
import { NoticeProvider } from "./ui";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { FileDetail, FileVersion, Source, Task } from "../lib/types";

const version: FileVersion = { id:"version",file_id:"file",asset_id:"asset",version_no:1,previous_version_id:null,source_set_version:4,no_text:false,created_at:"now" };
const source: Source = {id:"source",file_version_id:"version",order_key:1,content:"原文",x:0.2,y:0.3,position_type:"inside",line_break_after:null,requirement:"required",archived:false,text_version:1,version:2};
const onRefresh=vi.fn(),onCleared=vi.fn();
beforeEach(()=>{
 useWorkspace.getState().reset();useWorkspace.getState().setUser({id:"actor",name:"成员",email:"actor@example.test",admin:false,disabled:false,is_placeholder:false});useWorkspace.getState().setActiveTeam("team");
 onRefresh.mockReset().mockResolvedValue(undefined);onCleared.mockReset();
 vi.spyOn(globalThis,"fetch").mockRejectedValue(new Error("Unexpected request"));
});
afterEach(()=>vi.restoreAllMocks());
function mount(changes:Partial<{sources:Source[];version:FileVersion;fileId:string;editable:boolean;disabled:boolean;hasEntries:boolean}>={}){
 const props={projectId:"project",fileId:"file",version,sources:[source],editable:true,disabled:false,hasEntries:true,onRefresh,onCleared,...changes};
 const client=new QueryClient({defaultOptions:{queries:{retry:false,staleTime:Infinity},mutations:{retry:false}}});
 client.setQueryData<FileDetail>(["file","file"],{file:{id:"file",project_id:"project",parent_id:null,name:"image.jpg",display_name:"image",kind:"image",order_key:1,active_version_id:"version",archived:false,version:1},versions:[version],sources:[source]});
 const content=(values:typeof props)=><QueryClientProvider client={client}><NoticeProvider><ClearPageSources {...values}/></NoticeProvider></QueryClientProvider>;
 const view=render(content(props));return {...view,client,update:(updates:Partial<typeof props>)=>view.rerender(content({...props,...updates}))};
}
function confirm(){fireEvent.click(screen.getByRole("button",{name:"清空本页条目"}));fireEvent.click(screen.getByRole("button",{name:"确认清空"}));}
function drafts(){
 const state=useWorkspace.getState(),key="actor:team:project:file:version:analysis:task",temp="automation:task:new";
 const task:Task={id:"task",project_id:"project",file_id:"file",file_version_id:"version",source_set_version:4,status:"awaiting_save",error:null};
 state.setAutomationDraft(key,{kind:"analysis",task,result:{items:[{item_key:"new",content:"候选原文",translation:""}]}});
 for(const id of [source.id,temp,"other-page"]){state.setDraft(sourceDraftKey(id,"actor"),{content:"人工原文",baseVersion:2});state.setDraft(draftKey(id,"target","actor"),{content:"人工译文",baseVersion:1});}
 state.setAutomationDraft("actor:team:project:other:other-version:analysis:other-task",{kind:"analysis",task:{...task,id:"other-task",file_id:"other"},result:{items:[]}});
 state.setTermDraft("terms",{key:"terms",projectId:"project",fileId:"file",versionId:"version",userId:"actor",teamId:"team",baseId:"bank",proposals:[{source:"東京",target:"",tip:""}],receipt:{base_id:"bank",proposals:[],existed:0,conflicts:[],filtered:0,cached:false}});
 state.selectSource(temp);
 return {key,temp};
}

it("requires a second confirmation and cancelling preserves all page drafts",()=>{
 const pending=drafts();mount();fireEvent.click(screen.getByRole("button",{name:"清空本页条目"}));
 expect(screen.getByText(/本页全部原文、标记及对应译文将从工作台移除/)).toBeTruthy();
 fireEvent.click(screen.getByRole("button",{name:"取消"}));
 expect(fetch).not.toHaveBeenCalled();expect(useWorkspace.getState().automationDrafts[pending.key]).toBeTruthy();expect(onCleared).not.toHaveBeenCalled();
});
it("atomically clears exactly the confirmed page and its temporary drafts while preserving other pages and terminology",async()=>{
 const pending=drafts(),view=mount();vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify({removed_ids:[source.id],source_set_version:5})));
 confirm();await waitFor(()=>expect(onCleared).toHaveBeenCalledOnce());
 expect(fetch).toHaveBeenCalledOnce();expect(fetch).toHaveBeenCalledWith("/api/file-versions/version/clear-sources",expect.objectContaining({method:"POST",body:JSON.stringify({expected_version:4,sources:[{id:source.id,expected_version:2}]})}));
 const state=useWorkspace.getState();for(const id of [source.id,pending.temp]){expect(state.drafts[sourceDraftKey(id,"actor")]).toBeUndefined();expect(state.drafts[draftKey(id,"target","actor")]).toBeUndefined();}
 expect(state.drafts[sourceDraftKey("other-page","actor")]).toBeTruthy();expect(state.automationDrafts[pending.key]).toBeUndefined();expect(Object.keys(state.automationDrafts)).toHaveLength(1);expect(state.termDrafts.terms).toBeTruthy();expect(state.selectedSource).toBeNull();
 expect(view.client.getQueryData<FileDetail>(["file","file"])).toMatchObject({sources:[],versions:[{source_set_version:5,asset_id:"asset"}]});
});
it.each(["page-revision","source-revision","source-set"])("requires a new confirmation after changing the %s",async kind=>{
 const view=mount();fireEvent.click(screen.getByRole("button",{name:"清空本页条目"}));
 const updates=kind==="page-revision"?{version:{...version,source_set_version:5}}:kind==="source-revision"?{sources:[{...source,version:3}]}:{sources:[source,{...source,id:"second"}]};
 view.update(updates);expect((screen.getByRole("button",{name:"确认清空"}) as HTMLButtonElement).disabled).toBe(true);expect(fetch).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole("button",{name:"取消"}));fireEvent.click(screen.getByRole("button",{name:"清空本页条目"}));
 expect((screen.getByRole("button",{name:"确认清空"}) as HTMLButtonElement).disabled).toBe(false);
});
it("keeps all drafts on a failed clear and refreshes a server conflict",async()=>{
 const pending=drafts();mount();vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify({error:{code:"conflict",message:"条目已修改"}}),{status:409}));
 confirm();await waitFor(()=>expect(onRefresh).toHaveBeenCalledOnce());
 expect(useWorkspace.getState().automationDrafts[pending.key]).toBeTruthy();expect(useWorkspace.getState().drafts[sourceDraftKey(source.id,"actor")]).toBeTruthy();expect(onCleared).not.toHaveBeenCalled();expect(screen.getByRole("dialog")).toBeTruthy();
});
it.each([{editable:false},{disabled:true},{hasEntries:false}])("disables clear when unavailable: %j",changes=>{
 mount(changes);const button=screen.getByRole("button",{name:"清空本页条目"}) as HTMLButtonElement;expect(button.disabled).toBe(true);fireEvent.click(button);expect(screen.queryByRole("dialog")).toBeNull();expect(fetch).not.toHaveBeenCalled();
});
it("clears an empty server page with local automation candidates using an explicit empty list",async()=>{
 drafts();mount({sources:[]});vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify({removed_ids:[],source_set_version:5})));confirm();await waitFor(()=>expect(onCleared).toHaveBeenCalledOnce());
 expect(JSON.parse(vi.mocked(fetch).mock.calls[0][1]!.body as string)).toEqual({expected_version:4,sources:[]});
});
it("keeps an old page receipt out of a newly selected page's confirmation and selection",async()=>{
 drafts();const view=mount();let finish!:(response:Response)=>void;vi.mocked(fetch).mockImplementation(()=>new Promise(resolve=>{finish=resolve;}));confirm();await waitFor(()=>expect(finish).toBeDefined());
 view.update({fileId:"other",version:{...version,id:"other-version",file_id:"other"},sources:[{...source,id:"other-source"}]});act(()=>useWorkspace.getState().selectSource("other-source"));
 await act(async()=>finish(new Response(JSON.stringify({removed_ids:[source.id],source_set_version:5}))));
 expect(onCleared).not.toHaveBeenCalled();expect(useWorkspace.getState().selectedSource).toBe("other-source");expect(useWorkspace.getState().drafts[sourceDraftKey("other-page","actor")]).toBeTruthy();
});

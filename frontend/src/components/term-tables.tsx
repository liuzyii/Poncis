import { useEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BookOpen, Pencil, Plus, Sparkles, Trash2, X } from "lucide-react";
import { api, ApiError } from "../lib/api";
import type { Source, TermBase, TermConflict, TermContext, Term, TermExtractionResult, TermHistory } from "../lib/types";
import { sourceDraftKey, useWorkspace, type TermDraft, type TermProposal } from "../lib/store";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { Button, ErrorNotice, Field } from "./ui";
import { EditHistoryMeta } from "./edit-history-meta";
import { AutomationOption } from "./automation-option";
import { CharacterInput } from "./character-input";
import { useFormDraft } from "../lib/form-drafts";

const termMetadata = (term?: Partial<Term>) => ({ source: term?.source || "", target: term?.target || "", tip: term?.tip || "", version: term?.version || 0, id:term?.id || "" });
let candidateSequence = 0;
const candidateId = () => globalThis.crypto?.randomUUID?.() || `term-candidate-${Date.now()}-${++candidateSequence}`;
const identifyProposal = (term: TermProposal): TermProposal => term.candidateId ? term : { ...term, candidateId: candidateId() };

/** One project set owns exactly one term base, so this reads that single work table. */
export const useTermBases=(projectSetId:string)=>useQuery({queryKey:["term-base",projectSetId],queryFn:({signal})=>api<TermBase>(`/project-sets/${projectSetId}/term-base`,{signal}),enabled:!!projectSetId});
export async function ensureTermBase(projectSetId:string,targetLanguage:string){
 const bank=await api<TermBase>(`/project-sets/${projectSetId}/term-base`);
 if(bank.target_language.toLowerCase()!==targetLanguage.toLowerCase())throw new Error("术语表语言与作品不一致，请刷新页面。");
 return bank;
}
export function useRefreshTerms(){
 const client=useQueryClient();
 return ()=>Promise.all(["term-base","term-bases","terms","project-terms","project","projects","project-set","project-sets"].map(key=>client.invalidateQueries({queryKey:[key]})));
}
export function TermForm({bank,projectSetId,targetLanguage,initial,onClose}:{bank?:TermBase;projectSetId:string;targetLanguage:string;initial?:Partial<Term>;onClose:()=>void}){
 const refresh=useRefreshTerms();
 const {context,isCurrent,isSameActor}=useCommandContext([projectSetId,targetLanguage,bank?.id,initial?.id]),{scope}=context;
 const {value:form,setValue:setForm,accept,reset,dirty,beginSave}=useFormDraft(`manual-term:${scope}`,termMetadata(initial));
 const {source,target,tip}=form,stale=!!initial?.id&&form.version!==initial.version;
 const close=()=>{reset();onClose();};
 const save=useMutation({mutationFn:async(sent:CommandContext&{form:typeof form;id?:string;identity:number;acceptReceipt:typeof accept;endSave:()=>void})=>{
  const activeBank=bank||await ensureTermBase(projectSetId,targetLanguage);
  if(!isCurrent(sent))throw new Error("术语编辑对象已改变，请重新确认。");
  return api<Term>(sent.id?`/terms/${sent.id}`:`/term-bases/${activeBank.id}/terms`,{method:sent.id?"PATCH":"POST",body:{source:sent.form.source,target:sent.form.target,tip:sent.form.tip,...(sent.id?{expected_version:sent.form.version}:{})}});
 },onSuccess:async(out,sent)=>{
  if(!isSameActor(sent)||useWorkspace.getState().identityVersion!==sent.identity)return;
  sent.acceptReceipt(termMetadata(out),sent.form);
  await refresh();if(isCurrent(sent))onClose();
 },onError:async(error,sent)=>{if(isSameActor(sent)&&error instanceof ApiError&&error.status===409)await refresh();},onSettled:(_out,_error,sent)=>sent.endSave()});
 useEffect(()=>{
  save.reset();
 },[scope,save.reset]);
 return <form className="term-inline-form" onSubmit={e=>{e.preventDefault();if(!save.isPending&&!stale&&source.trim()&&e.currentTarget.reportValidity())save.mutate({...context,form:{...form},id:form.id||initial?.id,identity:useWorkspace.getState().identityVersion,acceptReceipt:accept,endSave:beginSave()});}}>
  <div className="form-row"><Field label="术语原文"><CharacterInput required autoFocus maxCharacters={40} characterLabel="术语原文" disabled={save.isPending} value={source} onChange={e=>setForm({...form,source:e.target.value})}/></Field><Field label="术语译文"><CharacterInput maxCharacters={40} characterLabel="术语译文" disabled={save.isPending} value={target} onChange={e=>setForm({...form,target:e.target.value})}/></Field></div>
  <p className="muted small">译文可稍后补充。</p>
  <Field label="术语说明"><CharacterInput maxCharacters={140} characterLabel="术语说明" disabled={save.isPending} value={tip} onChange={e=>setForm({...form,tip:e.target.value})}/></Field>
  {stale&&<div className="conflict-notice" role="alert"><p>术语已被其他人修改。你的草稿仍保留；载入最新内容会放弃当前修改。</p><Button type="button" variant="outline" size="sm" disabled={save.isPending} onClick={()=>{reset();save.reset();}}>载入最新内容</Button></div>}
  <ErrorNotice error={save.variables?.scope===scope?(initial?.id&&save.error instanceof ApiError&&save.error.status===409?new Error("内容已被修改。你的草稿仍保留，请对照最新内容后再保存。"):save.error):null}/>
  <div className="inline-form"><Button type="submit" size="sm" busy={save.isPending} disabled={stale|| (!!initial?.id&&!dirty)}>保存术语</Button><Button type="button" variant="ghost" size="sm" disabled={save.isPending} onClick={close}>取消</Button></div>
 </form>;
}
export function ConflictList({conflicts}:{conflicts:TermConflict[]}){
 return conflicts.length>0&&<div className="term-conflicts" role="status"><strong>保留既有术语</strong>{conflicts.map(c=><div key={c.source}><span>{c.source}</span><span>既有：{c.existing}</span><span>本次：{c.proposed}</span></div>)}</div>;
}
export function ExtractTermsButton({projectId,targetId,enabled,fileId="",versionId=""}:{projectId:string;targetId:string;enabled:boolean;fileId?:string;versionId?:string}){
 const userId=useWorkspace(state=>state.user?.id||""),teamId=useWorkspace(state=>state.activeTeamId);
 const scope=[userId,teamId,projectId,targetId,fileId,versionId].join(":"),available=enabled&&!!userId&&!!teamId&&!!projectId&&!!targetId;
 const current=useRef({scope,available});current.current={scope,available};
 const request=useRef<AbortController|null>(null),sequence=useRef(0);
 const [force,setForce]=useState(false),[state,setState]=useState<{scope:string;pending:boolean;result?:TermExtractionResult;error?:unknown}|null>(null);
 const scoped=state?.scope===scope&&available?state:null;
 useEffect(()=>{
  sequence.current++;request.current?.abort();setState(null);setForce(false);
  return()=>{sequence.current++;request.current?.abort();};
 },[scope,available]);
 const isCurrent=(requestScope:string)=>{
  const workspace=useWorkspace.getState();
  return current.current.scope===requestScope&&current.current.available&&workspace.user?.id===userId&&workspace.activeTeamId===teamId;
 };
 const extract=async()=>{
  if(!available||!isCurrent(scope))return;
  request.current?.abort();const controller=new AbortController(),ticket=++sequence.current,requestScope=scope;
  request.current=controller;setState({scope:requestScope,pending:true});
  try{
   const result=await api<TermExtractionResult>(`/projects/${projectId}/extract-terms`,{method:"POST",body:{target_id:targetId,force},signal:controller.signal});
   if(controller.signal.aborted||ticket!==sequence.current||!isCurrent(requestScope))return;
   const key=[userId,teamId,projectId,fileId,versionId,"terms"].join(":");
   if(result.proposals.length){
    const workspace=useWorkspace.getState(),previous=workspace.termDrafts[key];
    const proposals=(previous ? [...previous.proposals,...result.proposals.filter(item=>!previous.proposals.some(term=>term.source===item.source))] : structuredClone(result.proposals)).map(identifyProposal);
    workspace.setTermDraft(key,{key,projectId,fileId,versionId,userId,teamId,baseId:result.base_id,proposals,savedTerms:previous?.savedTerms,receipt:result});
   }
   if(!controller.signal.aborted&&ticket===sequence.current&&isCurrent(requestScope))setState({scope:requestScope,pending:false,result});
  }catch(error){
   if(!controller.signal.aborted&&ticket===sequence.current&&isCurrent(requestScope))setState({scope:requestScope,pending:false,error});
  }
 };
 const result=scoped?.result,error=scoped?.error;
 return <div className="term-extraction"><div className="inline-form"><Button variant="outline" size="md" busy={!!scoped?.pending} disabled={!available} onClick={()=>void extract()}><Sparkles size={16}/>从本话提取术语</Button>
  <AutomationOption label="忽略缓存重新提取" description="重新调用模型提取本话术语，保留既有术语。"
   checked={force} disabled={!!scoped?.pending||!available} onCheckedChange={setForce}/></div>
  <ErrorNotice error={error}/>{result&&<div className="term-extraction-result" role="status">
   {result.cached?<span>内容无变化。提取的术语仍需点击保存修改后生效。</span>:<>
    <span>提取完成。 待保存 {result.proposals.length} · 已有 {result.existed}</span>
    <ConflictList conflicts={result.conflicts}/>
   </>}
  </div>}
 </div>;
}
export function TermsPanel({projectId,projectSetId,fileId,versionId="",targetId,targetLanguage,sources,editable,word,onWordClear,onInsert}:{projectId:string;projectSetId?:string;fileId:string;versionId?:string;targetId:string;targetLanguage:string;sources:readonly Source[];editable:boolean;word:string;onWordClear:()=>void;onInsert:(text:string)=>void}){
 const userId=useWorkspace(state=>state.user?.id||""),teamId=useWorkspace(state=>state.activeTeamId),drafts=useWorkspace(state=>state.drafts),termDrafts=useWorkspace(state=>state.termDrafts);
 const query=useQuery({queryKey:["project-terms",projectId,targetId,"shared",userId,teamId],queryFn:({signal})=>api<TermContext>(`/projects/${projectId}/terms?target_id=${encodeURIComponent(targetId)}`,{signal}),enabled:!!projectId&&!!targetId&&!!userId&&!!teamId}),[adding,setAdding]=useState(false);
 useEffect(()=>{setAdding(false);},[projectId,fileId,targetId,userId,teamId]);
 // A work has one shared table, so every chapter reads and writes the same base.
 const context=query.isSuccess?query.data:undefined,bank=context?.bases[0],workId=projectSetId||bank?.project_set_id;
 const proposals=Object.values(termDrafts).filter(draft=>draft.userId===userId&&draft.teamId===teamId&&draft.projectId===projectId&&
  (!draft.fileId||(draft.fileId===fileId&&draft.versionId===versionId)));
 const originals=sources.filter(source=>!source.archived&&source.requirement==="required").map(source=>{
  const draft=editable?drafts[sourceDraftKey(source.id,userId)]:undefined;
  return draft?draft.content:source.content;
 });
 const seen=new Set<string>(),matches=(context?.terms||[]).filter(term=>{
  if(!term.source.trim()||seen.has(term.source)||!originals.some(text=>text.includes(term.source)))return false;
  seen.add(term.source);return true;
 });
 return <section className="agent-section term-panel" aria-label="术语提示">
  <div className="term-panel-heading"><h3><BookOpen size={14}/>术语{context&&<span className="muted small">{matches.length} 条匹配</span>}</h3><div className="term-panel-actions">
   {context&&editable&&<Button size="sm" variant="ghost" aria-label="添加术语" aria-expanded={adding||!!word} onClick={()=>setAdding(!adding)}><Plus size={13}/>添加</Button>}
   {workId&&<Link to="/project-sets/$projectSetId/terms" params={{projectSetId:workId}}>管理</Link>}
  </div></div>
  <ErrorNotice error={query.error}/>
  {context&&<>
   {!matches.length&&<p className="muted small">本页暂无匹配术语。</p>}
   {!!matches.length&&<div className="term-match-list" role="list" aria-label="本页匹配术语">{matches.map(t=><div className="term-match" role="listitem" key={t.id}>
    <button type="button" onMouseDown={e=>e.preventDefault()} onClick={()=>onInsert(t.target)} disabled={!editable||!t.target.trim()} title={t.target.trim()?undefined:"尚未填写术语译文"}><span>{t.source}</span><span>→ {t.target||"待补充译文"}</span></button>
    {t.tip&&<p>{t.tip}</p>}
   </div>)}</div>}
   {proposals.map(draft=><TermProposals key={draft.key} draft={draft} editable={editable}/>)}
   {editable&&(adding||word)&&<TermForm key={`${targetId}:${word}`} bank={bank} projectSetId={workId||""} targetLanguage={targetLanguage} initial={{source:word}} onClose={()=>{setAdding(false);onWordClear();}}/>}
   {editable&&<ExtractTermsButton projectId={projectId} targetId={targetId} enabled={!!context.enabled} fileId={fileId} versionId={versionId}/>}
  </>}
 </section>;
}
export function TermProposals({ draft, editable }: { draft: TermDraft; editable: boolean }) {
 useEffect(()=>{
  const state=useWorkspace.getState(),current=state.termDrafts[draft.key];
  if(current?.proposals.some(term=>!term.candidateId))state.setTermDraft(draft.key,{...current,proposals:current.proposals.map(identifyProposal)});
 },[draft.key,draft.proposals]);
 const update = (index: number, field: "source" | "target" | "tip", value: string) => {
  const state = useWorkspace.getState(), current = state.termDrafts[draft.key];
  if (current) state.setTermDraft(draft.key, { ...current,
   proposals: current.proposals.map((term, i) => i === index ? { ...term, [field]: value } : term),
  });
 };
 const discard = (index: number) => {
  const state = useWorkspace.getState(), current = state.termDrafts[draft.key];
  if (!current) return;
  const proposals = current.proposals.filter((_, i) => i !== index);
  state.setTermDraft(draft.key, proposals.length ? { ...current, proposals } : null);
 };
 return <section className="term-proposals" aria-label="待保存术语">
  <p className="stale-note">术语草稿 · 点击保存修改后生效</p>
  <Button variant="ghost" size="sm" disabled={!editable} onClick={() => useWorkspace.getState().setTermDraft(draft.key, null)}>丢弃术语草稿</Button>
  {draft.proposals.map((term, index) => <div key={term.candidateId || index} className="term-proposal">
   <Field label={`候选 ${index + 1} 原文`}>
    <CharacterInput maxCharacters={40} characterLabel="术语原文" value={term.source} disabled={!editable} onChange={event => update(index, "source", event.target.value)}/>
   </Field>
   {term.conflict&&<p className="conflict-notice" role="alert">既有：{term.conflict.existing} / 本次：{term.conflict.proposed}</p>}
   <Field label={`候选 ${index + 1} 译文`}>
    <CharacterInput maxCharacters={40} characterLabel="术语译文" value={term.target} disabled={!editable} onChange={event => update(index, "target", event.target.value)}/>
   </Field>
   <Field label={`候选 ${index + 1} 说明`}>
    <CharacterInput maxCharacters={140} characterLabel="术语说明" value={term.tip} disabled={!editable} onChange={event => update(index, "tip", event.target.value)}/>
   </Field>
   <Button variant="ghost" size="sm" disabled={!editable} onClick={() => discard(index)}>
    <Trash2 size={13}/>丢弃候选 {index + 1}
   </Button>
  </div>)}
 </section>;
}
export function TermRows({termBaseId,entries,onEdit}:{termBaseId:string;entries:Term[];onEdit:(entry:Term)=>void}){
 const [removing,setRemoving]=useState<Term|null>(null),refresh=useRefreshTerms();
 const {context,isCurrent,isSameActor}=useCommandContext([termBaseId]);
 const remove=useMutation({mutationFn:(sent:CommandContext&{entry:Term})=>api(`/terms/${sent.entry.id}`,{method:"DELETE",body:{expected_version:sent.entry.version}}),onSuccess:async(_out,sent)=>{if(!isSameActor(sent))return;if(isCurrent(sent))setRemoving(current=>current?.id===sent.entry.id&&current.version===sent.entry.version?null:current);await refresh();},onError:async(error,sent)=>{if(isSameActor(sent)&&error instanceof ApiError&&error.status===409)await refresh();}});
 useEffect(()=>{setRemoving(null);remove.reset();},[context.scope,entries.length,remove.reset]);
 return <>
  <ErrorNotice error={remove.variables?.scope===context.scope?remove.error:null}/>
  <div className="scoped-terms-list">{entries.map(entry=><div key={entry.id} className="scoped-term-entry"><div className="scoped-term-row">
   <div><strong>{entry.source}</strong><span>→ {entry.target||"待补充译文"}</span>{entry.tip&&<p>{entry.tip}</p>}</div>
   <Button size="icon" variant="ghost" aria-label={`编辑术语 ${entry.source}`} onClick={()=>onEdit(entry)}><Pencil size={14}/></Button>
   {removing?.id===entry.id?<><Button size="sm" variant="danger" busy={remove.isPending} disabled={removing.version!==entry.version} onClick={()=>{if(!remove.isPending&&removing.version===entry.version&&isCurrent(context))remove.mutate({...context,entry:removing});}}>确认删除</Button><Button size="icon" variant="ghost" aria-label="取消删除术语" disabled={remove.isPending} onClick={()=>setRemoving(null)}><X size={14}/></Button></>:<Button size="icon" variant="ghost" aria-label={`删除术语 ${entry.source}`} onClick={()=>setRemoving(entry)}><Trash2 size={14}/></Button>}
  </div><TermHistoryDisclosure term={entry}/></div>)}</div>
 </>;
}

function TermHistoryDisclosure({term}:{term:Term}) {
 const [open,setOpen]=useState(false);
 return <details className="term-history source-history" onToggle={e=>setOpen(e.currentTarget.open)}>
  <summary aria-label={`术语 ${term.source} 的修改记录`}>修改记录</summary>
  {open&&<TermHistoryPanel term={term}/>}
 </details>;
}
function TermHistoryPanel({term}:{term:Term}) {
 const query=useQuery({queryKey:["term-history",term.id,term.version],queryFn:({signal})=>api<TermHistory[]>(`/terms/${term.id}/history`,{signal})});
 return <div className="history-panel" role="list" aria-label={`术语 ${term.source} 的修改记录`}>
  {query.isPending&&<span className="muted small" role="status">载入中…</span>}
  <ErrorNotice error={query.error} retry={()=>void query.refetch()}/>
  {query.data?.slice().reverse().map(h=><div className="history-row" role="listitem" key={h.id}><div>
   <EditHistoryMeta editorName={h.editor_name} recordedAt={h.recorded_at} current={h.term_version===term.version}/>
   <p><strong>{h.source}</strong><span>→ {h.target||"待补充译文"}</span></p>{h.tip&&<p>{h.tip}</p>}
  </div></div>)}
 </div>;
}

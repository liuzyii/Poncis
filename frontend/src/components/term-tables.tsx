import { useEffect, useState, type ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, BookOpen, History, Pencil, Sparkles, Trash2, X } from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import type { Project, Source, TermBase, Term } from "../lib/types";
import { useWorkspace, type TermDraft } from "../lib/store";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { Button, Dialog, ErrorNotice, Field, IconButton, useNotice } from "./ui";
import { EditHistoryMeta } from "./edit-history-meta";
import { CharacterInput, CharacterTextarea } from "./character-input";
import { Select } from "./select";
import { useFormDraft } from "../lib/form-drafts";
import { refreshTermQueries } from "../lib/term-queries";
import { identifyTermProposal, termProposalEvidence, useTermBatchExtraction, useTermExtraction } from "../lib/term-extraction";
import { normalizeTermType, TERM_TYPE_OPTIONS, termTypeLabel } from "../lib/term-types";
import { discardTermProposals } from "../lib/term-drafts";
import { usePageTerms } from "../lib/term-matches";
import { useSaveBeforeAutomation } from "./save-before-automation";
import "./terms-panel.css";

export const termGroupKey = (baseId: string, source: string) => JSON.stringify([baseId, source]);

const termMetadata = (term?: Partial<Term>, sourceProjectId="") => ({ source: term?.source || "", target: term?.target || "", tip: term?.tip || "", type:normalizeTermType(term?.type), sourceProjectId });
function TermTypeTag({type}:{type?:number}) { return <span className="term-type-tag">{termTypeLabel(type)}</span>; }

export function TermForm({bank,projectSetId,targetLanguage,initial,onClose,sourceProjects=[],sourceProjectId=""}:{bank:TermBase;projectSetId:string;targetLanguage:string;initial?:Partial<Term>;onClose:()=>void;sourceProjects?:{id:string;name:string}[];sourceProjectId?:string}){
 const client=useQueryClient();
 const {context,isCurrent,isSameActor}=useCommandContext([projectSetId,targetLanguage,bank.id,initial?.source]),{scope}=context;
 const {value:form,setValue:setForm,accept,reset,dirty,beginSave}=useFormDraft(`manual-term:${scope}`,termMetadata(initial,initial?.id?"":sourceProjectId));
 const {source,target,tip}=form;
 const close=()=>{reset();onClose();};
 const save=useMutation({mutationFn:async(sent:CommandContext&{baseId:string;form:typeof form;id?:string;identity:number;acceptReceipt:typeof accept;endSave:()=>void})=>{
  if(!isCurrent(sent))throw new Error("术语编辑对象已改变，请重新确认。");
  return api<Term>(sent.id?`/terms/${sent.id}`:`/term-bases/${sent.baseId}/terms`,{method:sent.id?"PATCH":"POST",body:{source:sent.form.source,target:sent.form.target,tip:sent.form.tip,type:normalizeTermType(sent.form.type),...(!sent.id&&sent.form.sourceProjectId?{source_project_id:sent.form.sourceProjectId}:{})}});
 },onSuccess:async(out,sent)=>{
  if(!isSameActor(sent)||useWorkspace.getState().identityVersion!==sent.identity)return;
  sent.acceptReceipt(termMetadata(out),sent.form);
  await refreshTermQueries(client,sent.baseId);if(isCurrent(sent))onClose();
 },onError:async(error,sent)=>{if(isSameActor(sent)&&error instanceof ApiError&&error.status===409)await refreshTermQueries(client,sent.baseId);},onSettled:(_out,_error,sent)=>sent.endSave()});
 useEffect(()=>{
  save.reset();
 },[scope,save.reset]);
 return <form className="term-inline-form" onSubmit={e=>{e.preventDefault();if(!save.isPending&&source.trim()&&e.currentTarget.reportValidity())save.mutate({...context,baseId:bank.id,form:{...form},id:initial?.id,identity:useWorkspace.getState().identityVersion,acceptReceipt:accept,endSave:beginSave()});}}>
  <div className="form-row"><Field label="术语原文"><CharacterInput lang={bank.source_language} required autoFocus maxCharacters={40} characterLabel="术语原文" disabled={save.isPending} value={source} onChange={e=>setForm({...form,source:e.target.value})}/></Field><Field label="术语译文"><CharacterInput lang={targetLanguage} maxCharacters={40} characterLabel="术语译文" disabled={save.isPending} value={target} onChange={e=>setForm({...form,target:e.target.value})}/></Field></div>
  <div className="form-row"><Field label="术语类型"><Select aria-label="术语类型" value={String(normalizeTermType(form.type))} onValueChange={value=>setForm({...form,type:normalizeTermType(Number(value))})} options={TERM_TYPE_OPTIONS} disabled={save.isPending}/></Field>
  {initial?.id?<div className="term-form-origin"><span>来源</span><span>{initial.source_project_name||"未记录"}</span></div>:<Field label="来源话"><Select aria-label="来源话" value={form.sourceProjectId} disabled={save.isPending} onValueChange={id=>setForm({...form,sourceProjectId:id})} options={[{value:"",label:"未指定"},...sourceProjects.map(project=>({value:project.id,label:project.name}))]}/></Field>}</div>
  <Field label="术语说明"><CharacterInput lang={targetLanguage} maxCharacters={140} characterLabel="术语说明" disabled={save.isPending} value={tip} onChange={e=>setForm({...form,tip:e.target.value})}/></Field>
  <ErrorNotice error={save.variables?.scope===scope?save.error:null}/>
  <div className="term-form-actions"><Button variant="primary" type="submit" size="md" busy={save.isPending} disabled={!source.trim() || !!initial?.id&&!dirty}>保存术语</Button><Button type="button" variant="ghost" size="md" disabled={save.isPending} onClick={close}>取消</Button></div>
 </form>;
}
export function ExtractTermsButton({projectId,enabled,onExtracted}:{projectId:string;enabled:boolean;onExtracted?:()=>void}){
 const notice=useNotice(),extraction=useTermExtraction({projectId,enabled,onError:error=>notice(errorMessage(error))});
 const before=useSaveBeforeAutomation([projectId]);
 const extract=async()=>{
  const result=await extraction.extract();
  if(!result)return;
  notice("已安排本话术语提取。");onExtracted?.();
 };
 return <><Button variant="outline" size="md" busy={extraction.pending||before.saving} disabled={!extraction.available} onClick={()=>void before.run([projectId],extract)}>{!extraction.pending&&<Sparkles size={16}/>}提取术语</Button>{before.dialog}</>;
}
export function BatchExtractTermsButton({projectSetId,enabled,onExtracted}:{projectSetId:string;enabled:boolean;onExtracted?:()=>void}){
 const notice=useNotice(),extraction=useTermBatchExtraction({projectSetId,enabled,onError:error=>notice(errorMessage(error))});
 const before=useSaveBeforeAutomation([projectSetId]),client=useQueryClient();
 const extract=async()=>{
  const result=await extraction.extract();if(!result)return;
  notice("已安排全部话的术语提取。");onExtracted?.();
 };
 return <><Button variant="outline" size="md" busy={extraction.pending||before.saving} disabled={!extraction.available} onClick={()=>{
  const projects=client.getQueryData<Project[]>(["projects",useWorkspace.getState().activeTeamId])||[];
  void before.run(projects.filter(project=>project.project_set_id===projectSetId).map(project=>project.id),extract);
 }}>{!extraction.pending&&<Sparkles size={16}/>}提取术语</Button>{before.dialog}</>;
}
export function TermsPanel({projectId,projectSetId,sources,pageTerms}:{projectId:string;projectSetId?:string;sources:readonly Source[];pageTerms?:ReturnType<typeof usePageTerms>}){
 const ownTerms=usePageTerms(projectId,sources,!pageTerms),{query,context,matches}=pageTerms??ownTerms,
  workId=projectSetId||context?.base.project_set_id;
 return <section className="agent-section term-panel" aria-label="术语提示">
  <div className="term-panel-heading"><h3><BookOpen size={16}/>术语{context&&<span className="term-panel-count">{matches.length} 条匹配</span>}</h3>
   {context&&workId&&<Link to="/project-sets/$projectSetId/terms" params={{projectSetId:workId}} search={{projectId}} className="button button-ghost button-sm"><BookOpen size={16} aria-hidden="true"/>术语表</Link>}
  </div>
  <ErrorNotice error={query.error}/>
  {context&&<>
   {!matches.length&&<p className="muted small">本页暂无匹配术语。</p>}
   {!!matches.length&&<div className="term-match-list" role="list" aria-label="本页匹配术语">{matches.map(t=><div className="term-match" role="listitem" key={t.id}>
    <div className="term-match-row">
     <span className="reading-content" lang={context.base.source_language}>{t.source}</span>
     <ArrowRight className="term-match-direction" size={14} aria-hidden="true"/>
     <span className={t.target?"reading-content":"term-match-empty"} lang={context.base.target_language}>{t.target||"待补充译文"}</span>
    </div>
    <div className="term-match-meta"><span className="term-match-type">{termTypeLabel(t.type)}</span><span className="term-match-origin">来源：{t.source_project_name||"未记录"}</span></div>
   </div>)}</div>}
  </>}
 </section>;
}
export function TermProposals({ draft, editable, standardTerms={}, onEditStandard,sourceLanguage,targetLanguage }: { draft: TermDraft; editable: boolean; standardTerms?:Readonly<Record<string,Term>>;onEditStandard?:(source:string)=>void;sourceLanguage?:string;targetLanguage?:string }) {
 const [confirmDiscard,getConfirmDiscard]=useState(false);
 useEffect(()=>{
  const state=useWorkspace.getState(),current=state.termDrafts[draft.key];
  if(current?.proposals.some(term=>!term.candidateId||term.type!==normalizeTermType(term.type)))state.setTermDraft(draft.key,{...current,proposals:current.proposals.map(identifyTermProposal)});
 },[draft.key,draft.proposals]);
 const update = (index: number, field: "source" | "target" | "tip", value: string) => {
  const state = useWorkspace.getState(), current = state.termDrafts[draft.key];
  if (current) state.setTermDraft(draft.key, { ...current,
   proposals: current.proposals.map((term, i) => {
    if(i!==index)return term;
    const standard=field==="tip"&&term.tip!==value&&!term.savedTerm?standardTerms[term.source]:undefined;
    return {...term,...(standard?{source:standard.source,target:standard.target,type:normalizeTermType(standard.type),savedTerm:standard}:{}),[field]:value,...(field==="source"?{conflict:undefined,conflictProjectId:undefined}:{})};
   }),
  });
 };
 const updateType=(index:number,value:string)=>{
  const state=useWorkspace.getState(),current=state.termDrafts[draft.key];
  if(current)state.setTermDraft(draft.key,{...current,proposals:current.proposals.map((term,i)=>i===index?{...term,type:normalizeTermType(Number(value))}:term)});
 };
 const discard = (index: number) => discardTermProposals(draft, [index]);
 const confirm = (index:number) => {
  const state=useWorkspace.getState(),selected=state.termDrafts[draft.key]?.proposals[index];if(!selected)return;
  const standard=selected.savedTerm?undefined:standardTerms[selected.source],target=standard?.target??selected.target,type=normalizeTermType(standard?.type??selected.type);
  for(const current of Object.values(state.termDrafts))if(current.userId===draft.userId&&current.teamId===draft.teamId&&current.baseId===draft.baseId&&current.proposals.some(term=>term.source===selected.source)){
   const proposals=standard?current.proposals.filter(term=>term.source!==selected.source||!!term.savedTerm):current.proposals.map(term=>term.source===selected.source&&(!term.savedTerm||term===selected)?
    {...term,target,type,conflict:undefined,conflictProjectId:undefined}:term);
   state.setTermDraft(current.key,proposals.length?{...current,proposals}:null);
  }
 };
 return <section className="term-proposals" aria-label="待处理术语">
  <div className="term-proposals-heading">
   <h4>术语候选 <span>{draft.proposals.length}</span></h4>
   <Button variant="ghost" size="dense" aria-label="丢弃术语草稿" disabled={!editable}
    onClick={() => getConfirmDiscard(true)}>全部丢弃</Button>
  </div>
  <div className="term-proposals-columns" aria-hidden="true"><span/><span>原文</span><span>译文</span><span>类型</span><span/></div>
  <div className="term-proposals-list" role="list" aria-label="待处理术语列表">
   {draft.proposals.map((term, index) => {
    const standard=term.savedTerm?undefined:standardTerms[term.source],
     target=standard?.target??term.target,
     evidence=termProposalEvidence(term,draft.projectId).filter(item=>item.proposed!==target),
     different=!!target.trim()&&!!evidence.length;
    return <div key={term.candidateId || index} className={`term-proposal${standard?" term-proposal-existing":""}`} role="listitem">
    <span className="term-proposal-number" aria-hidden="true">{String(index + 1).padStart(2, "0")}</span>
    <label className="term-proposal-input term-proposal-source">
     <CharacterInput lang={sourceLanguage} aria-label={`候选 ${index + 1} 原文`} maxCharacters={40} characterLabel="术语原文" value={term.source}
      disabled={!editable} readOnly={!!standard} onChange={event => update(index, "source", event.target.value)}/>
    </label>
    <label className="term-proposal-input term-proposal-target">
     <CharacterInput lang={targetLanguage} aria-label={`候选 ${index + 1} 译文`} maxCharacters={40} characterLabel="术语译文" value={target}
      disabled={!editable} readOnly={!!standard} onChange={event => update(index, "target", event.target.value)}/>
    </label>
    <div className="term-proposal-type">{standard?<TermTypeTag type={standard.type}/>:<Select aria-label={`候选 ${index+1} 类型`} value={String(normalizeTermType(term.type))} onValueChange={value=>updateType(index,value)} options={TERM_TYPE_OPTIONS} disabled={!editable}/>}</div>
    <div className="term-proposal-remove"><IconButton size="icon-sm" tooltip="丢弃此术语" aria-label={`丢弃候选 ${index + 1}`}
     disabled={!editable} onClick={() => discard(index)}><Trash2 size={14}/></IconButton></div>
    <div className="term-proposal-tip"><CharacterTextarea className="reading-content" lang={targetLanguage} aria-label={`候选 ${index + 1} 说明`} rows={1} maxCharacters={140} characterLabel="术语说明" value={term.tip}
     placeholder="说明" disabled={!editable} onChange={event=>update(index,"tip",event.target.value)}/></div>
    {different&&<details className="term-proposal-review">
     <summary>译法不同</summary>
     <div className="term-review-content">
      <dl className="term-review-comparison">
       <div><dt>{standard?"已保存译法":"当前候选"}</dt><dd className="reading-content" lang={targetLanguage}>{target||"未填写"}</dd></div>
       {evidence.map((occurrence,i)=><div key={`${occurrence.projectId}:${occurrence.proposed}:${i}`}><dt>本话用词</dt><dd className="reading-content" lang={targetLanguage}>{occurrence.proposed}<Link to="/projects/$projectId" params={{projectId:occurrence.projectId}} className="button button-ghost button-sm"><BookOpen size={16} aria-hidden="true"/>查看原话</Link></dd></div>)}
      </dl>
      <div className="term-review-actions">
       <Button variant="outline" size="sm" disabled={!editable||!target.trim()} onClick={()=>confirm(index)}>{standard?"沿用已保存译法":"确认此译法"}</Button>
       {editable&&standard&&onEditStandard&&<Button variant="ghost" size="sm" onClick={()=>onEditStandard(term.source)}>编辑已保存术语</Button>}
      </div>
     </div>
    </details>}
   </div>;})}
  </div>
  <Dialog open={confirmDiscard} onOpenChange={getConfirmDiscard} title={`丢弃 ${draft.proposals.length} 条未保存术语？`}>
   <div className="dialog-footer"><Button variant="ghost" onClick={()=>getConfirmDiscard(false)}>取消</Button>
    <Button variant="danger" disabled={!editable} onClick={()=>{discardTermProposals(draft);getConfirmDiscard(false);}}>确认丢弃</Button></div>
  </Dialog>
 </section>;
}
export function TermRows({termBaseId,entries,onEdit,editable=true,renderEditor,sourceLanguage,targetLanguage}:{termBaseId:string;entries:Term[];onEdit:(entry:Term)=>void;editable?:boolean;renderEditor?:(entry:Term)=>ReactNode;sourceLanguage?:string;targetLanguage?:string}){
 const [removing,setRemoving]=useState<Term|null>(null),[history,setHistory]=useState(""),client=useQueryClient();
 const {context,isCurrent,isSameActor}=useCommandContext([termBaseId]);
 const remove=useMutation({mutationFn:(sent:CommandContext&{entry:Term})=>api(`/terms/${sent.entry.id}`,{method:"DELETE"}),onSuccess:async(_out,sent)=>{if(!isSameActor(sent))return;if(isCurrent(sent))setRemoving(null);await refreshTermQueries(client,sent.entry.term_base_id);},onError:async(error,sent)=>{if(isSameActor(sent)&&error instanceof ApiError&&error.status===409)await refreshTermQueries(client,sent.entry.term_base_id);}});
 useEffect(()=>{setRemoving(null);setHistory("");remove.reset();},[context.scope,entries.length,remove.reset]);
 return <>
  <ErrorNotice error={remove.variables?.scope===context.scope?remove.error:null}/>
  <div className="scoped-terms-list">
   <div className="scoped-term-columns" aria-hidden="true"><span>原文</span><span>译文</span><span>说明</span><span>来源</span><span/></div>
   {entries.map(entry=><div key={entry.id} className="scoped-term-entry"><div className="scoped-term-row">
    <span className="term-cell-source term-with-type"><span className="reading-content" lang={sourceLanguage}>{entry.source}</span><TermTypeTag type={entry.type}/></span>
    <span lang={targetLanguage} className="term-cell-target reading-content">{entry.target||"待补充"}</span>
    <span lang={targetLanguage} className={`term-cell-tip reading-content${entry.tip?"":" term-cell-tip-empty"}`}>{entry.tip||"—"}</span>
    <span className="term-cell-origin">{entry.source_project_name||"未记录"}</span>
    <div className="term-row-actions">{editable&&<>
     <IconButton size="icon-sm" tooltip="编辑术语" aria-label={`编辑术语 ${entry.source}`} onClick={()=>onEdit(entry)}><Pencil size={14}/></IconButton>
     <IconButton size="icon-sm" tooltip="删除术语" aria-label={`删除术语 ${entry.source}`} onClick={()=>setRemoving(entry)}><Trash2 size={14}/></IconButton>
    </>}<IconButton size="icon-sm" tooltip="修改记录" aria-label={`术语 ${entry.source} 的修改记录`} aria-expanded={history===entry.id} active={history===entry.id}
     onClick={()=>setHistory(history===entry.id?"":entry.id)}><History size={14}/></IconButton></div>
   </div>
   {editable&&removing?.id===entry.id&&<div className="term-delete-confirm"><span>删除“{entry.source}”？</span><Button size="sm" variant="danger" busy={remove.isPending} disabled={remove.isPending} onClick={()=>{if(!remove.isPending&&isCurrent(context))remove.mutate({...context,entry:removing});}}>确认删除</Button><IconButton size="icon-sm" tooltip="取消删除" aria-label="取消删除术语" disabled={remove.isPending} onClick={()=>setRemoving(null)}><X size={14}/></IconButton></div>}
   {renderEditor?.(entry)}{history===entry.id&&<TermHistoryPanel term={entry} sourceLanguage={sourceLanguage} targetLanguage={targetLanguage}/>}</div>)}
  </div>
 </>;
}

function TermHistoryPanel({term,sourceLanguage,targetLanguage}:{term:Term;sourceLanguage?:string;targetLanguage?:string}) {
 const query=useQuery({queryKey:["term-history",term.id],queryFn:({signal})=>api<Term[]>(`/terms/${term.id}/history`,{signal})});
 return <div className="history-panel" role="list" aria-label={`术语 ${term.source} 的修改记录`}>
  {query.isPending&&<span className="muted small" role="status">载入中…</span>}
  <ErrorNotice error={query.error} retry={()=>void query.refetch()}/>
  {query.data?.map(h=><div className="history-row" role="listitem" key={h.id}><div>
   <EditHistoryMeta editorName={h.creator_name} recordedAt={h.created_at} current={h.id===term.id}/>
   <p className="term-history-content"><strong className="reading-content" lang={sourceLanguage}>{h.source}</strong><TermTypeTag type={h.type}/><span className="reading-content" lang={targetLanguage}>→ {h.target||"待补充译文"}</span></p>{h.tip&&<p lang={targetLanguage}>{h.tip}</p>}
  </div></div>)}
 </div>;
}

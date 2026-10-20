import { useEffect, useState } from "react";
import { useParams, useSearch } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Save } from "lucide-react";
import { BackLink } from "../components/back";
import { SearchField } from "../components/search-field";
import { listAll } from "../lib/api";
import { useProject, useProjects, useProjectSet } from "../lib/queries";
import type { Term } from "../lib/types";
import { Button, Empty, ErrorNotice, Loading, SectionTitle, useNotice } from "../components/ui";
import { Select } from "../components/select";
import { TaskScopeLink } from "../components/task-navigation";
import { language } from "../lib/language";
import { useWorkspace, type TermDraft } from "../lib/store";
import { captureProjectTermSave, saveTermSnapshot, type TermSaveSnapshot } from "../lib/term-drafts";
import { BatchExtractTermsButton, ExtractTermsButton, TermForm, TermProposals, TermRows, termGroupKey } from "../components/term-tables";
import { useTermBase } from "../lib/term-queries";
import { termTypeLabel } from "../lib/term-types";
import { useTermTaskResults } from "../lib/term-task-results";
import { reconcileTermDrafts } from "../lib/term-extraction";
import "./term-tables.css";

export function TermTablesPage(){
 // The work id comes from the route, so this page only ever shows one work's table.
 const {projectSetId}=useParams({strict:false}) as {projectSetId?:string},
  search=useSearch({strict:false}) as {projectId?:string;tab?:"pending"},
  set=useProjectSet(projectSetId||""),
  base=useTermBase(projectSetId||""),
  projects=useProjects(),
  userId=useWorkspace(state=>state.user?.id||""),teamId=useWorkspace(state=>state.activeTeamId),
  termDrafts=useWorkspace(state=>state.termDrafts),
  [selection,setSelection]=useState<{scope:string;id:string}|null>(null),
  [view,setView]=useState<{scope:string;tab:"saved"|"pending"}|null>(null),
  [word,setWord]=useState(""),
  [editing,setEditing]=useState<Partial<Term>|null>(null);
 const scope=[projectSetId,userId,teamId].join(":"),activeTab=view?.scope===scope?view.tab:search.tab==="pending"?"pending":"saved",
  choices=(projects.data?.filter(project=>project.project_set_id===projectSetId&&project.team_id===teamId)||[]).sort((a,b)=>
   (Date.parse(a.created_at)||0)-(Date.parse(b.created_at)||0)||a.id.localeCompare(b.id,"en",{numeric:true})),
  selectedId=selection?.scope===scope?selection.id:choices.some(project=>project.id===search.projectId)?search.projectId!:"all",
  selected=useProject(selectedId==="all"?"":selectedId);
 const bank=set.isSuccess&&base.isSuccess?base.data:undefined,
  canManage=!!set.data?.permissions.includes("project.manage"),
  // Terms may only load once the work and its table both resolved without error.
  entries=useQuery({queryKey:["terms",bank?.id],queryFn:({signal})=>listAll<Term>(`/term-bases/${bank!.id}/terms`,signal),enabled:!!bank});
 const taskResults=useTermTaskResults(projectSetId||"",bank?.id||"",!!bank&&canManage);
 const visible=entries.data?.filter(t=>`${t.source} ${t.target} ${t.tip} ${termTypeLabel(t.type)} ${t.source_project_name||""}`.toLowerCase().includes(word.toLowerCase()))||[],
  standardTerms=Object.fromEntries((entries.data||[]).map(term=>[term.source,term]));
 const proposals=Object.values(termDrafts).filter(draft=>draft.userId===userId&&draft.teamId===teamId&&draft.baseId===bank?.id&&draft.proposals.length),
  proposalCount=proposals.reduce((count,draft)=>count+draft.proposals.length,0),
  draftProjects=[...new Set(proposals.map(draft=>draft.projectId))],
  selectedProject=selected.isSuccess&&selected.data.project.project_set_id===projectSetId&&selected.data.project.team_id===teamId?selected.data:undefined,
  canExtract=!!selectedProject&&selectedProject.permissions.includes("project.manage")&&selectedProject.project.status!=="archived";
 const editStandard=(source:string)=>{
  const standard=entries.data?.find(term=>term.source===source);
  if(!canManage||!standard)return;
  setWord("");setView({scope,tab:"saved"});setEditing(standard);
 };
 useEffect(()=>{setEditing(null);setWord("");},[bank?.id]);
 useEffect(()=>{
  if(bank&&entries.isSuccess&&!entries.error)reconcileTermDrafts({userId,teamId},bank.id,entries.data);
 },[bank?.id,entries.data,entries.isSuccess,entries.error,termDrafts,userId,teamId]);
 // A failed work or table read must not keep rendering a stale cached table or its terms.
 if(set.error||base.error)return <div className="page glossary-page"><ErrorNotice error={set.error||base.error}/></div>;
 if(set.isPending||base.isPending)return <div className="page glossary-page"><Loading/></div>;
 return <div className="page glossary-page">
  <BackLink to="/project-sets/$projectSetId" params={{projectSetId:projectSetId||""}}>返回项目集</BackLink>
  <SectionTitle title="术语表" description={bank?`${set.data?.project_set.name} · 共享术语 · ${language(bank.source_language)} → ${language(bank.target_language)}`:undefined}/>
  {!bank?<Empty title="暂无术语表" description="作品创建时会自动建立术语表。"/>:<section className="term-library-content">
   <div className="list-toolbar term-toolbar">
    <div className="term-toolbar-actions">
     {!!choices.length&&<div className="term-toolbar-extraction" role="group" aria-label="提取术语">
      <span className="term-extraction-from">从</span>
      <Select aria-label="提取来源项目" value={selectedId} onValueChange={id=>setSelection({scope,id})} options={[{value:"all",label:"全部"},...choices.map(project=>({value:project.id,label:project.name}))]}/>
      {selectedId==="all"?<BatchExtractTermsButton projectSetId={projectSetId||""} enabled={canManage&&projects.isSuccess} onExtracted={()=>setView({scope,tab:"pending"})}/>:selectedProject&&<ExtractTermsButton key={selectedId} projectId={selectedId} enabled={canExtract} onExtracted={()=>setView({scope,tab:"pending"})}/>}
     </div>}
     {canManage&&<Button variant="outline" size="md" onClick={()=>{setView({scope,tab:"saved"});setEditing({});}}><Plus size={16}/>添加术语</Button>}
     <TaskScopeLink projectSetId={projectSetId} kind="terms" compact/>
    </div>
    {activeTab==="saved"&&<SearchField label="搜索术语" value={word} onValueChange={setWord}/>}
   </div>
   <ErrorNotice error={entries.error}/>
   <ErrorNotice error={projects.error}/>
   <ErrorNotice error={selectedId==="all"?null:selected.error}/>
   <ErrorNotice error={taskResults.error} retry={()=>void taskResults.refetch()}/>
   <div className="tabs term-library-tabs" role="tablist" aria-label="术语状态" onKeyDown={event=>{
    if(!["ArrowLeft","ArrowRight","Home","End"].includes(event.key))return;
    event.preventDefault();const tab=event.key==="Home"?"saved":event.key==="End"?"pending":activeTab==="saved"?"pending":"saved";
    setView({scope,tab});event.currentTarget.querySelector<HTMLButtonElement>(`#term-tab-${tab}`)?.focus();
   }}>
    <button role="tab" id="term-tab-saved" aria-controls="term-panel-saved" aria-selected={activeTab==="saved"} tabIndex={activeTab==="saved"?0:-1} className={activeTab==="saved"?"active":""} onClick={()=>setView({scope,tab:"saved"})}>已保存 <span>{entries.data?.length||0}</span></button>
    <button role="tab" id="term-tab-pending" aria-controls="term-panel-pending" aria-selected={activeTab==="pending"} tabIndex={activeTab==="pending"?0:-1} className={activeTab==="pending"?"active":""} onClick={()=>setView({scope,tab:"pending"})}>待处理 <span className={proposalCount?"term-pending-count":undefined}>{proposalCount}</span></button>
   </div>
   {activeTab==="saved"?<section role="tabpanel" id="term-panel-saved" aria-labelledby="term-tab-saved" className="term-library-results">
    {canManage&&editing&&!editing.id&&<TermForm key="new" bank={bank} projectSetId={bank.project_set_id} targetLanguage={bank.target_language} sourceProjects={choices} sourceProjectId={choices.some(project=>project.id===search.projectId)?search.projectId:""} initial={editing} onClose={()=>setEditing(null)}/>}
    {entries.isPending?<Loading/>:entries.error?null:visible.length?<TermRows termBaseId={bank.id} sourceLanguage={bank.source_language} targetLanguage={bank.target_language} entries={visible} onEdit={setEditing} editable={canManage}
     renderEditor={entry=>canManage&&editing?.id&&termGroupKey(bank.id,editing.source || "")===termGroupKey(bank.id,entry.source)?<TermForm key={termGroupKey(bank.id,entry.source)} bank={bank} projectSetId={bank.project_set_id} targetLanguage={bank.target_language} initial={entry} onClose={()=>setEditing(null)}/>:null}/>:canManage&&editing&&!editing.id?null:<Empty title={word?"没有找到术语":"暂无术语"}/>}
   </section>:<section role="tabpanel" id="term-panel-pending" aria-labelledby="term-tab-pending" className="term-library-results">
    {entries.isPending?<Loading/>:entries.error?null:draftProjects.length?draftProjects.map(projectId=><ProjectTermDrafts key={`${scope}:${projectId}`} projectId={projectId} projectSetId={projectSetId||""} drafts={proposals.filter(draft=>draft.projectId===projectId)} standardTerms={standardTerms} sourceLanguage={bank.source_language} targetLanguage={bank.target_language} onEditStandard={canManage?editStandard:undefined}/>):<Empty title="暂无待处理术语"/>}
   </section>}
  </section>}
 </div>;
}

function ProjectTermDrafts({projectId,projectSetId,drafts,standardTerms,sourceLanguage,targetLanguage,onEditStandard}:{projectId:string;projectSetId:string;drafts:TermDraft[];standardTerms:Readonly<Record<string,Term>>;sourceLanguage:string;targetLanguage:string;onEditStandard?:(source:string)=>void}){
 const client=useQueryClient(),notice=useNotice(),project=useProject(projectId),
  userId=useWorkspace(state=>state.user?.id||""),teamId=useWorkspace(state=>state.activeTeamId);
 const detail=project.isSuccess&&project.data.project.project_set_id===projectSetId&&project.data.project.team_id===teamId?project.data:undefined,
  editable=!!detail&&detail.permissions.includes("project.manage")&&detail.project.status!=="archived",
  saveable=(term:TermDraft["proposals"][number])=>!term.conflict&&(!standardTerms[term.source]||!!term.savedTerm),
  saveCount=drafts.reduce((count,draft)=>count+draft.proposals.filter(saveable).length,0),
  saveLabel=drafts.some(draft=>draft.proposals.some(term=>saveable(term)&&term.savedTerm))?"保存术语":"保存新术语";
 const save=useMutation({mutationKey:["save-project-terms",projectId],mutationFn:(snapshot:TermSaveSnapshot)=>saveTermSnapshot(client,snapshot),
  onSuccess:(result,snapshot)=>{const state=useWorkspace.getState();if(state.user?.id!==snapshot.scope.userId||state.activeTeamId!==snapshot.scope.teamId||state.identityVersion!==snapshot.identityVersion)return;
   notice(result.conflicts.length?`已保存 ${result.saved} 条，${result.conflicts.length} 条存在冲突。`:`已保存 ${result.saved} 条术语。`);
  }});
 return <section className="term-library-drafts" aria-label={`${detail?.project.name||"项目"}的待处理术语`}>
  <div className="term-library-identity"><h2>{detail?.project.name||"项目术语候选"}</h2>{!!saveCount&&<Button variant="outline" size="sm" busy={save.isPending} disabled={!editable} onClick={()=>{
   if(!editable||save.isPending)return;
   const snapshot=captureProjectTermSave({userId,teamId,projectId});
   snapshot.terms=snapshot.terms.filter(draft=>drafts.some(visible=>visible.key===draft.key&&visible.baseId===draft.baseId)).map(draft=>({...draft,proposals:draft.proposals.filter(saveable)})).filter(draft=>draft.proposals.length);
   save.mutate(snapshot);
  }}><Save size={14}/>{saveLabel}</Button>}</div>
  <ErrorNotice error={project.error||save.error}/>
  {drafts.map(draft=><TermProposals key={draft.key} draft={draft} sourceLanguage={sourceLanguage} targetLanguage={targetLanguage} editable={editable&&!save.isPending} standardTerms={standardTerms} onEditStandard={onEditStandard}/>)}
 </section>;
}

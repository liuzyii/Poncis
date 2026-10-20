import { useState } from "react";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BookOpen, ChevronRight, FolderOpen, Plus } from "lucide-react";
import { BackLink } from "../components/back";
import { SearchField } from "../components/search-field";
import { api, ApiError, listAll } from "../lib/api";
import { useMyTeam, useProjectSet, useProjectSets, useProjects } from "../lib/queries";
import type { Project, ProjectSet, Term } from "../lib/types";
import { Button, Dialog, Empty, ErrorNotice, Field, Loading, SectionTitle, useNotice } from "../components/ui";
import { CreateTeamDialog } from "../components/create-team";
import { CharacterInput, CharacterTextarea } from "../components/character-input";
import { language, languageOptions } from "../lib/language";
import { Select } from "../components/select";
import { ProjectsPage } from "./projects";
import { useDirectoryView } from "../lib/directory-view";
import { useTermBase } from "../lib/term-queries";
import { useWorkspace } from "../lib/store";
import { useFormDraft } from "../lib/form-drafts";
import { useCommandContext, type CommandContext } from "../lib/command-context";

export function ProjectSetsPage(){
 const sets=useProjectSets(),projects=useProjects(),team=useMyTeam(),[create,setCreate]=useState(false),[teamOpen,setTeamOpen]=useState(false);
 const [directory,setDirectory]=useDirectoryView("works",sets.isSuccess&&projects.isSuccess);
 const {search,expanded}=directory,setSearch=(search:string)=>setDirectory({search,scrollY:0});
 const needle=search.trim().toLowerCase();
 const visible=sets.data?.filter(s=>s.name.toLowerCase().includes(needle)||projects.data?.some(p=>p.project_set_id===s.id&&p.name.toLowerCase().includes(needle)))||[];
 return <div className="page projects-page">
  <SectionTitle title="项目集" description={sets.data ? `${sets.data.length} 个项目集` : undefined}/>
  <div className="list-toolbar project-list-toolbar">
   <div className="project-actions" role="group" aria-label="创建作品">{!team.data&&<Button variant="outline" size="md" onClick={()=>setTeamOpen(true)}>建立团队</Button>}<Button size="md" disabled={!team.data} onClick={()=>setCreate(true)}><Plus size={16}/>新建项目集</Button></div>
   <SearchField label="搜索项目集" placeholder="搜索作品…" value={search} onValueChange={setSearch}/>
  </div>
  <ErrorNotice error={sets.error||projects.error||team.error}/>
  {sets.isPending||projects.isPending?<Loading/>:!visible.length?<Empty title={search?"没有找到项目集":"暂无项目集"}/>:<div className="project-tree" aria-label="项目集与各话">
   {visible.map(s=>{
    const all=projects.data?.filter(p=>p.project_set_id===s.id)||[];
    // Archived chapters remain available in the work's project filters.
    const chapters=all.filter(p=>p.status!=="archived");
    const putAside=all.length-chapters.length;
    const open=!!needle||expanded===s.id;
    const matches=(needle?all:chapters).filter(p=>s.name.toLowerCase().includes(needle)||p.name.toLowerCase().includes(needle));
    const shown=needle?matches:matches.slice(0,6);
    return <section key={s.id} className="project-tree-group">
     <div className="project-tree-heading">
      <button className="tree-toggle" aria-label={`${open?"收起":"展开"}${s.name}`} aria-expanded={open} aria-controls={`chapters-${s.id}`} onClick={()=>setDirectory({expanded:open?null:s.id})}><ChevronRight size={15} className={open?"expanded":""}/></button>
      <FolderOpen size={19} className="tree-folder"/>
      <Link to="/project-sets/$projectSetId" params={{projectSetId:s.id}} className="tree-name">{s.name}</Link>
      <span className="tree-languages">{language(s.source_language)} → {language(s.target_language)}</span>
      <span className="tree-count">{chapters.length} 话</span>
      {putAside>0&&<span className="tree-count">另有 {putAside} 话已归档</span>}
     </div>
     {open&&<div id={`chapters-${s.id}`} className="project-tree-chapters">
      {shown.length?shown.map(p=><Link key={p.id} to="/projects/$projectId" params={{projectId:p.id}} className="project-tree-chapter"><BookOpen size={15}/><span>{p.name}</span>{p.status!=="active"&&<small>{p.status==="archived"?"已归档":"已完成"}</small>}<ChevronRight size={14}/></Link>):<p className="tree-empty">{needle?"没有匹配的项目":putAside?"项目均已归档":"暂无项目"}</p>}
      {!needle&&(matches.length>shown.length||putAside>0)&&<Link to="/project-sets/$projectSetId" params={{projectSetId:s.id}} className="tree-view-all">查看全部 {all.length} 话<ChevronRight size={14}/></Link>}
     </div>}
    </section>;
   })}
  </div>}
  {team.data&&<SetForm key={team.data.id} open={create} onClose={()=>setCreate(false)} teamId={team.data.id}/>}
  <CreateTeamDialog open={teamOpen} onOpenChange={setTeamOpen}/>
 </div>;
}

export function ProjectSetPage(){
 const {projectSetId}=useParams({strict:false}) as {projectSetId:string};
 const query=useProjectSet(projectSetId);
 if(query.isPending)return <Loading/>;if(!query.data||query.isError)return <ErrorNotice error={query.error}/>;
 return <div className="page project-set-page">
  <div className="page-context"><BackLink to="/projects">返回项目集</BackLink></div>
  <ProjectsPage projectSetId={projectSetId} embedded/>
 </div>;
}
function SetForm({open,onClose,teamId}:{open:boolean;onClose:()=>void;teamId:string}){
 const client=useQueryClient(),navigate=useNavigate(),{context,isCurrent}=useCommandContext(["new-project-set",teamId]);
 const {value:form,setValue:setForm,accept,reset,beginSave}=useFormDraft(context.scope,{name:"",source:"ja",target:"zh-CN",description:""});
 const {name,source,target,description}=form;
 const close=()=>{reset();onClose();};
 const save=useMutation({mutationFn:(sent:CommandContext&{resourceTeamId:string;form:typeof form;identity:number;acceptReceipt:typeof accept;endSave:()=>void})=>api<ProjectSet>("/project-sets",{method:"POST",body:{name:sent.form.name.trim(),description:sent.form.description,source_language:sent.form.source,target_language:sent.form.target,team_id:sent.resourceTeamId}}),onSuccess:(set,sent)=>{
  const workspace=useWorkspace.getState();if(workspace.user?.id!==sent.actorId||workspace.identityVersion!==sent.identity)return;
  sent.acceptReceipt({...sent.form,name:"",description:""},sent.form);
  void client.invalidateQueries({queryKey:["project-sets"]});
  if(isCurrent(sent)){onClose();void navigate({to:"/project-sets/$projectSetId",params:{projectSetId:set.id}});}
 },onSettled:(_out,_error,sent)=>sent.endSave()});
 return <Dialog open={open} onOpenChange={o=>{if(!o&&!save.isPending)close();}} title="新建项目集">
  <form onSubmit={e=>{e.preventDefault();if(name.trim()&&!save.isPending&&e.currentTarget.reportValidity()){
   save.mutate({...context,resourceTeamId:teamId,form:{...form},identity:useWorkspace.getState().identityVersion,acceptReceipt:accept,endSave:beginSave()});
  }}}><Field label="项目集名称"><CharacterInput required autoFocus maxCharacters={200} characterLabel="项目集名称" placeholder="作品名称" value={name} disabled={save.isPending} onChange={e=>setForm({...form,name:e.target.value})}/></Field>
  <div className="form-row"><Field label="原文语言"><Select value={source} disabled={save.isPending} onValueChange={value=>setForm({...form,source:value})} options={languageOptions}/></Field>
  <Field label="目标语言"><Select value={target} disabled={save.isPending} onValueChange={value=>setForm({...form,target:value})} options={languageOptions}/></Field></div>
  <Field label="说明"><CharacterTextarea rows={3} placeholder="选填" value={description} disabled={save.isPending} maxCharacters={10000} characterLabel="说明" onChange={e=>setForm({...form,description:e.target.value})}/></Field><ErrorNotice error={save.error}/><div className="dialog-footer"><Button variant="primary" type="submit" size="md" busy={save.isPending} disabled={!name.trim()}>创建项目集</Button></div></form>
 </Dialog>;
}

export function ProjectSetInfoPage() {
  const { projectSetId } = useParams({ strict: false }) as { projectSetId: string };
  const query = useProjectSet(projectSetId);
  const base = useTermBase(query.isSuccess ? projectSetId : "");
  const chapters = useQuery({
    queryKey: ["projects", "project-set-settings", projectSetId, query.data?.project_set.team_id],
    queryFn: ({ signal }) => listAll<Project>(`/projects?team_id=${query.data!.project_set.team_id}`, signal),
    enabled: query.isSuccess,
  });
  const terms = useQuery({
    queryKey: ["terms", base.data?.id, "language-check"],
    queryFn: ({ signal }) => api<Term[]>(`/term-bases/${base.data!.id}/terms?limit=1`, { signal }),
    enabled: base.isSuccess && !!base.data,
  });
  if (query.isPending) return <Loading />;
  if (!query.data || query.isError) return <div className="page"><ErrorNotice error={query.error} retry={() => void query.refetch()} /></div>;
  const { project_set: set, permissions } = query.data;
  const count = chapters.data?.filter(p => p.project_set_id === set.id).length;
  const languageEditable = chapters.isSuccess && terms.isSuccess && count === 0 && terms.data.length === 0;
  return <div className="page project-info-page">
    <BackLink to="/project-sets/$projectSetId" params={{ projectSetId }}>返回项目集</BackLink>
    <SectionTitle title="项目集设置" description={set.name} />
    <div className="project-info-layout">
      <div className="project-info-main">
        <ProjectSetSettingsForm key={set.id} projectSet={set} editable={permissions.includes("project.manage")} languageEditable={languageEditable} />
        <ErrorNotice error={chapters.error || base.error || terms.error} />
      </div>
      <aside className="project-info-aside" aria-label="作品内容">
        <h2 className="project-info-heading">作品内容</h2>
        <dl className="project-info-facts"><div><dt>项目</dt><dd>{count ?? "—"} 话</dd></div></dl>
        <Link to="/project-sets/$projectSetId/terms" params={{ projectSetId }} className="button button-outline"><BookOpen size={15} />共享术语表</Link>
      </aside>
    </div>
  </div>;
}

function setMetadata(set: ProjectSet) {
  return { name: set.name, description: set.description, source_language: set.source_language, target_language: set.target_language, version: set.version };
}
export function ProjectSetSettingsForm({ projectSet, editable, languageEditable }: { projectSet: ProjectSet; editable: boolean; languageEditable: boolean }) {
  const { context, isCurrent } = useCommandContext(["project-set-metadata",projectSet.id]);
  const { value: draft, setValue: setDraft, dirty, accept, reset, beginSave } = useFormDraft(context.scope,setMetadata(projectSet));
  const [conflict, setConflict] = useState(false);
  const client = useQueryClient(), notice = useNotice();
  const stale = conflict || draft.version !== projectSet.version;
  const save = useMutation({
    mutationFn: (sent: CommandContext & { projectSetId:string; form: typeof draft; identity:number;acceptReceipt:typeof accept;endSave:()=>void }) => api<ProjectSet>(`/project-sets/${sent.projectSetId}`, {
      method: "PATCH",
      body: { name: sent.form.name.trim(), description: sent.form.description, source_language: languageEditable ? sent.form.source_language : projectSet.source_language,
        target_language: languageEditable ? sent.form.target_language : projectSet.target_language, expected_version: sent.form.version },
    }),
    onSuccess: async (updated, sent) => {
      const workspace=useWorkspace.getState();
      if(workspace.user?.id!==sent.actorId||workspace.identityVersion!==sent.identity)return;
      sent.acceptReceipt(setMetadata(updated),sent.form);
      client.setQueryData<{ project_set: ProjectSet; permissions: string[] }>(["project-set", updated.id], detail => detail && ({ ...detail, project_set: updated }));
      await Promise.all(["project-sets", "project-set", "project", "projects", "term-base", "terms", "recent-projects"].map(key => client.invalidateQueries({ queryKey: [key] })));
      if(isCurrent(sent)){setConflict(false);notice("项目集设置已保存。");}
    },
    onError: (error, sent) => { if (isCurrent(sent) && error instanceof ApiError && error.status === 409) { setConflict(true); void client.invalidateQueries({ queryKey: ["project-set", sent.projectSetId] }); } },
    onSettled: (_out,_error,sent)=>sent.endSave(),
  });
  const reload = useMutation({
    mutationFn: (_sent: CommandContext) => api<{ project_set: ProjectSet; permissions: string[] }>(`/project-sets/${projectSet.id}`),
    onSuccess: (detail, sent) => {
      if (!isCurrent(sent)) return;
      client.setQueryData(["project-set", projectSet.id], detail);
      reset(setMetadata(detail.project_set));
      setConflict(false);
      save.reset();
    },
  });
  const pending = save.isPending || reload.isPending;
  return <form onSubmit={e => { e.preventDefault(); if (editable && dirty && !stale && !pending && e.currentTarget.reportValidity()) save.mutate({...context,projectSetId:projectSet.id,form:{...draft},identity:useWorkspace.getState().identityVersion,acceptReceipt:accept,endSave:beginSave()}); }}>
    <section className="project-info-section" aria-labelledby="work-basic-heading">
      <h2 id="work-basic-heading" className="project-info-heading">基本信息</h2>
      <Field label="项目集名称"><CharacterInput required maxCharacters={200} characterLabel="项目集名称" value={editable ? draft.name : projectSet.name} readOnly={!editable} disabled={pending} onChange={e => setDraft({ ...draft, name: e.target.value })} /></Field>
      <Field label="说明"><CharacterTextarea rows={4} maxCharacters={10000} characterLabel="说明" value={editable ? draft.description : projectSet.description} readOnly={!editable} disabled={pending} onChange={e => setDraft({ ...draft, description: e.target.value })} /></Field>
    </section>
    <section className="project-info-section" aria-labelledby="work-language-heading">
      <h2 id="work-language-heading" className="project-info-heading">翻译语言</h2>
      {editable&&languageEditable?<div className="form-row">
        <Field label="原文语言"><Select value={draft.source_language} disabled={pending} onValueChange={value => setDraft({ ...draft, source_language: value })} options={languageOptions}/></Field>
        <Field label="目标语言"><Select value={draft.target_language} disabled={pending} onValueChange={value => setDraft({ ...draft, target_language: value })} options={languageOptions}/></Field>
      </div>:<p className="project-language-fact">{language(projectSet.source_language)} → {language(projectSet.target_language)}</p>}
    </section>
    {stale && editable && <div className="conflict-notice" role="alert"><span>设置已更新，你的修改仍保留。</span><Button type="button" size="sm" variant="outline" disabled={save.isPending} busy={reload.isPending} onClick={() => reload.mutate(context)}>载入最新设置</Button></div>}
    <ErrorNotice error={reload.error || save.error} />
    {editable && <div className="project-info-footer">{dirty&&<Button type="button" variant="ghost" disabled={pending} onClick={()=>{reset();setConflict(false);save.reset();}}>撤销修改</Button>}<Button variant="primary" type="submit" busy={save.isPending} disabled={!draft.name.trim() || !dirty || stale || reload.isPending}>保存设置</Button></div>}
  </form>;
}

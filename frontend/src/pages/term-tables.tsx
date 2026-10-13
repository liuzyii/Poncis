import { useEffect, useState } from "react";
import { Navigate, useParams, useSearch } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { BackLink } from "../components/back";
import { SearchField } from "../components/search-field";
import { listAll } from "../lib/api";
import { useProject, useProjectSet } from "../lib/queries";
import type { Term } from "../lib/types";
import { Button, Empty, ErrorNotice, Loading, SectionTitle } from "../components/ui";
import { language } from "../lib/language";
import { TermForm, TermRows, useTermBases } from "../components/term-tables";

/** The old global glossary URL only redirects; it never reads a stale cross-team cache. */
export function LegacyGlossariesPage(){
 const search=useSearch({strict:false}) as {projectSetId?:string;projectId?:string};
 const detail=useProject(search.projectId||"");
 if(search.projectSetId)return <Navigate to="/project-sets/$projectSetId/terms" params={{projectSetId:search.projectSetId}} replace/>;
 if(!search.projectId)return <Navigate to="/projects" replace/>;
 if(detail.isPending)return <Loading/>;
 if(detail.error)return <div className="page"><ErrorNotice error={detail.error}/></div>;
 const workId=detail.data?.project.project_set_id;
 return workId?<Navigate to="/project-sets/$projectSetId/terms" params={{projectSetId:workId}} replace/>:<Navigate to="/projects" replace/>;
}

export function TermTablesPage(){
 // The work id comes from the route, so this page only ever shows one work's table.
 const {projectSetId}=useParams({strict:false}) as {projectSetId?:string},
  set=useProjectSet(projectSetId||""),
  base=useTermBases(projectSetId||""),
  [word,setWord]=useState(""),
  [editing,setEditing]=useState<Partial<Term>|null>(null);
 const bank=set.isSuccess&&base.isSuccess?base.data:undefined,
  // Terms may only load once the work and its table both resolved without error.
  entries=useQuery({queryKey:["terms",bank?.id],queryFn:({signal})=>listAll<Term>(`/term-bases/${bank!.id}/terms`,signal),enabled:!!bank});
 const visible=entries.data?.filter(t=>`${t.source} ${t.target} ${t.tip}`.toLowerCase().includes(word.toLowerCase()))||[];
 useEffect(()=>{setEditing(null);setWord("");},[bank?.id]);
 // A failed work or table read must not keep rendering a stale cached table or its terms.
 if(set.error||base.error)return <div className="page glossary-page"><ErrorNotice error={set.error||base.error}/></div>;
 if(set.isPending||base.isPending)return <div className="page glossary-page"><Loading/></div>;
 return <div className="page glossary-page">
  <BackLink to="/project-sets/$projectSetId" params={{projectSetId:projectSetId||""}}>返回项目集</BackLink>
  <SectionTitle title={set.data?.project_set.name||"术语表"} description={bank?`${language(bank.source_language)} → ${language(bank.target_language)}`:undefined}/>
  {!bank?<Empty title="暂无术语表" description="作品创建时会自动建立术语表。"/>:<section className="term-library-content">
   <div className="list-toolbar term-search-toolbar"><div className="project-actions"><span className="muted small">{entries.data?.length||0} 条</span><Button variant="outline" size="md" onClick={()=>setEditing({})}><Plus size={16}/>添加术语</Button></div><SearchField label="搜索术语" value={word} onValueChange={setWord}/></div>
   <ErrorNotice error={entries.error}/>
   {editing&&<TermForm key={editing.id||"new"} bank={bank} projectSetId={bank.project_set_id} targetLanguage={bank.target_language} initial={editing.id ? entries.data?.find(term=>term.id===editing.id)||editing : editing} onClose={()=>setEditing(null)}/>}
   {entries.isPending?<Loading/>:entries.error?null:visible.length?<TermRows termBaseId={bank.id} entries={visible} onEdit={setEditing}/>:<Empty title={word?"没有找到术语":"暂无术语"}/>}
  </section>}
 </div>;
}

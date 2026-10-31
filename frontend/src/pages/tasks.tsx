import { useState } from "react";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { BookOpen, ChevronDown, ChevronLeft, ChevronRight, Download, FileText, LoaderCircle, RotateCcw, Trash2, X } from "lucide-react";
import { api, errorMessage } from "../lib/api";
import { useWorkspace, type Draft } from "../lib/store";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { useProjects, useProjectSets } from "../lib/queries";
import { invalidateTaskQueries, useTaskDetail, useTaskRuns } from "../lib/task-queries";
import { taskActive, taskKindNames, taskReceiptKey, taskRunName, taskStateNames, type TaskActionResult, type TaskItem, type TaskRun, type TaskSearch, type TaskTimestamps } from "../lib/task-types";
import { formatBytes } from "../lib/file-size";
import { deliveryNotice, receiveAutomationResult } from "../lib/automation-drafts";
import { projectPageSources } from "../lib/page-drafts";
import type { PageDetail, Project, SignedURL, Task } from "../lib/types";
import { BackLink } from "../components/back";
import { Button, Dialog, Empty, ErrorNotice, Loading, SectionTitle, useNotice } from "../components/ui";
import { Select } from "../components/select";
import { useSaveBeforeAutomation } from "../components/save-before-automation";
import "./tasks.css";

const date=(value:string)=>new Date(value).toLocaleString("zh-CN",{month:"numeric",day:"numeric",hour:"2-digit",minute:"2-digit",second:"2-digit",hour12:false});
const modes = [
  { value: "all", label: "全部任务" },
  ...(["analysis", "prefill", "terms", "export"] as const).map(value => ({ value, label: taskKindNames[value] })),
];
const states=[{value:"all",label:"全部状态"},{value:"queued",label:"排队中"},{value:"running",label:"进行中"},{value:"succeeded",label:"已完成"},{value:"failed",label:"失败"},{value:"cancelled",label:"已取消"}];

export function TasksPage(){
  const team=useWorkspace(state=>state.activeTeamId),actor=useWorkspace(state=>state.user?.id||"");
  return <TaskCenter key={`${actor}:${team}`}/>;
}
function TaskCenter(){
  const search=useSearch({from:"/authenticated/tasks"}) as TaskSearch,navigate=useNavigate(),sets=useProjectSets(),projects=useProjects();
  const team=useWorkspace(state=>state.activeTeamId);
  const query=useTaskRuns(search),[history,setHistory]=useState<Record<string,string|undefined>>({});
  const change=(patch:Partial<TaskSearch>,reset=true)=>void navigate({to:"/tasks",search:{...search,...(reset?{after:undefined,page:undefined,run:undefined,detailStatus:undefined,detailAfter:undefined,detailPage:undefined}:{}),...patch},replace:true});
  const scopeSets=sets.data||[],currentProject=projects.data?.find(project=>project.id===search.projectId),
    parentSetId=search.projectSetId||currentProject?.project_set_id,
    currentSet=scopeSets.find(set=>set.id===parentSetId),
    scopeProjects=(projects.data||[]).filter(project=>!parentSetId||project.project_set_id===parentSetId);
  const setOptions=[{value:"all",label:"全部项目集"},...scopeSets.map(set=>({value:set.id,label:set.name}))];
  if(parentSetId&&!scopeSets.some(set=>set.id===parentSetId))setOptions.push({value:parentSetId,label:"当前项目集"});
  const projectOptions=[{value:"all",label:"全部项目"},...scopeProjects.map(project=>({value:project.id,label:project.name}))];
  if(search.projectId&&!scopeProjects.some(project=>project.id===search.projectId))projectOptions.push({value:search.projectId,label:"当前项目"});
  const page=query.error?undefined:query.data;
  return <div className="page task-center">
    {search.pageId&&search.projectId?<BackLink to="/projects/$projectId/pages/$pageId" params={{projectId:search.projectId,pageId:search.pageId}}>返回本页</BackLink>:
      search.projectId?<BackLink to="/projects/$projectId" params={{projectId:search.projectId}}>返回项目</BackLink>:
      search.projectSetId?<BackLink to="/project-sets/$projectSetId" params={{projectSetId:search.projectSetId}}>返回项目集</BackLink>:null}
    <SectionTitle title={search.pageId?"本页任务":search.projectId?"项目任务":search.projectSetId?"项目集任务":"团队任务"}
      description={[currentSet?.name,currentProject?.name].filter(Boolean).join(" · ")||undefined}/>
    <div className="task-center-toolbar">
      <div className="task-center-filter-group">
        <span className="task-center-filter-label">范围</span>
        <div className="task-center-scope" role="group" aria-label="任务范围">
          <Select aria-label="任务项目集" value={parentSetId||"all"} onValueChange={value=>{setHistory({});change({projectSetId:value==="all"?undefined:value,projectId:undefined,pageId:undefined});}} options={setOptions}/>
          <Select aria-label="任务项目" value={search.projectId||"all"} onValueChange={value=>{setHistory({});change({projectSetId:parentSetId,projectId:value==="all"?undefined:value,pageId:undefined});}} options={projectOptions}/>
        </div>
      </div>
      <div className="task-center-filter-group">
        <span className="task-center-filter-label">筛选</span>
        <div className="task-center-filters" role="group" aria-label="任务筛选">
          <Select aria-label="任务类型" value={search.kind||"all"} onValueChange={value=>{setHistory({});change({kind:value==="all"?undefined:value as TaskSearch["kind"]});}} options={modes}/>
          <Select aria-label="任务状态" value={search.status||"all"} onValueChange={value=>{setHistory({});change({status:value==="all"?undefined:value as TaskSearch["status"]});}} options={states}/>
        </div>
      </div>
    </div>
    <ErrorNotice error={query.error} retry={()=>void query.refetch()}/>
    {!team?<Empty title="请先选择团队"/>:query.isPending?<Loading label="正在读取任务…"/>:page&&<>
      <div className="task-center-count"><span>{page.total} 次任务</span>{page.active_count>0&&<span className="task-center-active"><LoaderCircle size={14} className="spin"/>{page.active_count} 次未完成</span>}
      </div>
      {page.items.length?<div className="task-run-list">{page.items.map(run=><TaskRunRow key={run.id} run={run} search={search} projectsReady={projects.isSuccess}
        onChange={patch=>change(patch,false)}/>)}</div>:<Empty title={search.status||search.kind?"暂无此类任务":"暂无任务"}/>}
      {(search.after||page.next_cursor)&&<nav className="task-center-pagination" aria-label="任务分页">
        {search.after&&<Button variant="ghost" disabled={query.isFetching} onClick={()=>change({after:history[search.after!],page:Math.max(0,(search.page||1)-1)||undefined},false)}>
          <ChevronLeft size={16}/>{history[search.after]===undefined?"最新任务":"上一页"}</Button>}
        <span>第 {(search.page||0)+1} 页</span>
        <Button variant="ghost" disabled={!page.next_cursor||query.isFetching} onClick={()=>{
          if(!page.next_cursor)return;setHistory(value=>({...value,[page.next_cursor!]:search.after}));
          change({after:page.next_cursor,page:(search.page||0)+1,run:undefined,detailAfter:undefined,detailPage:undefined},false);
        }}>下一页<ChevronRight size={16}/></Button>
      </nav>}
    </>}
    <ErrorNotice error={sets.error||projects.error}/>
  </div>;
}

// A chapter-wide page operation remains a batch even when only one page is eligible.
// A single-chapter terminology call and one export artifact are individual operations.
const isBatchTask=(run:TaskRun)=>run.kind==="export"?false:run.kind==="terms"?run.scope==="project_set":run.scope!=="page";
function TaskRunRow(props:{run:TaskRun;search:TaskSearch;projectsReady:boolean;onChange:(patch:Partial<TaskSearch>)=>void}){
  return isBatchTask(props.run)?<BatchTaskRunRow {...props}/>:<SingleTaskRunRow run={props.run}/>;
}
function SingleTaskRunRow({run}:{run:TaskRun}){
  // Group summaries do not contain the concrete task ID or artifact binding.
  const detail=useTaskDetail(run.id,{limit:1}),current=detail.error?run:detail.data?.group||run,
    item=detail.error?undefined:detail.data?.items[0],retry=current.retry_count??item?.retry_count??0,
    location=[current.project_set_name,current.project_name,item?.name].filter((name,index,all)=>!!name&&all.indexOf(name)===index).join(" · ");
  return <section className="task-run task-run-single" data-status={current.status}>
    <div className="task-run-heading">
      <div className="task-run-copy">
        <div className="task-run-title"><span className="task-run-name">{taskRunName(current)}{retry>0&&<small className="task-retry-count">第 {retry} 次重试</small>}</span><TaskDeliveryState status={current.status} item={item}/></div>
        <div className="task-run-summary">
          {location&&<span className="task-run-location">{location}</span>}
          {(current.storage_bytes||0)>0&&<span>文件 {formatBytes(current.storage_bytes||0)}</span>}
          <div className="task-run-origin"><span>{current.initiator_name}</span><TaskTiming task={current} label="任务时间"/></div>
        </div>
      </div>
      <div className="task-run-actions">
        {detail.isPending?<span className="task-result-loading" role="status">读取结果…</span>:item&&<TaskResultActions item={item} run={current}/>}
        {current.can_delete&&current.status!=="running"&&current.counts.running===0&&<TaskDeleteControl run={current}/>}
      </div>
    </div>
    <ErrorNotice error={detail.error} retry={()=>void detail.refetch()}/>
    {item&&<TaskResultNote item={item}/>}
  </section>;
}
function BatchTaskRunRow({run,search,projectsReady,onChange}:{run:TaskRun;search:TaskSearch;projectsReady:boolean;onChange:(patch:Partial<TaskSearch>)=>void}){
  const expanded=search.run===run.id,counts=run.counts,notice=useNotice(),client=useQueryClient(),{context,isCurrent,isSameActor}=useCommandContext(["task-run",run.id]);
  const before=useSaveBeforeAutomation(["task-run",run.id]);
  const needsProjectList=run.scope==="project_set"||!run.project_id;
  const action=useMutation({mutationFn:({command}:{sent:CommandContext;command:"cancel"|"retry-failed"})=>api<TaskActionResult>(`/tasks/${run.id}/${command}`,{method:"POST",body:{}}),
    onSuccess:(result,{sent,command})=>{
      if(isSameActor(sent))invalidateTaskQueries(client,sent);
      if(!isCurrent(sent))return;
      notice(command==="cancel"?`已取消 ${result.changed} 项未完成任务。`:`已创建 ${result.changed} 项重试任务。`);
      const nextRun=result.group_id||result.group.id;
      if(command==="retry-failed"&&result.changed>0&&nextRun!==run.id)onChange({run:nextRun,projectSetId:result.group.project_set_id,
        projectId:result.group.scope==="project_set"?undefined:result.group.project_id,pageId:result.group.scope==="page"?result.group.page_id:undefined,
        status:undefined,after:undefined,page:undefined,detailStatus:undefined,detailAfter:undefined,detailPage:undefined});
    },onError:(error,{sent})=>{if(isCurrent(sent))notice(errorMessage(error));}});
  const send=(command:"cancel"|"retry-failed")=>{
    const execute=()=>action.mutate({sent:context,command});
    if(command==="retry-failed"&&run.kind!=="export"){
      const projects=client.getQueryData<Project[]>(["projects",context.teamId])||[];
      const ids=needsProjectList?projects.filter(project=>project.project_set_id===run.project_set_id).map(project=>project.id):[run.project_id!];
      void before.run(ids,execute);
    }else execute();
  };
  const unit=run.kind==="terms"?"话":run.kind==="export"?"份":"页",settled=counts.total-counts.queued-counts.running;
  return <section className="task-run" data-status={run.status}>
    <div className="task-run-heading">
      <div className="task-run-copy">
      <button className="task-run-toggle" aria-expanded={expanded} aria-controls={`task-details-${run.id}`} onClick={()=>onChange({run:expanded?undefined:run.id,detailStatus:undefined,detailAfter:undefined,detailPage:undefined})}>
        <ChevronDown size={17} style={{transform:expanded?undefined:"rotate(-90deg)"}}/>
        <span className="task-run-name">{taskRunName(run)}{(run.retry_count||0)>0&&<small className="task-retry-count">第 {run.retry_count} 次重试</small>}</span><span className={`task-center-state task-center-state-${run.status}`}>{taskStateNames[run.status]}</span>
      </button>
      <div className="task-run-summary">
        <span className="task-run-location">{[run.project_set_name,run.project_name].filter(Boolean).join(" · ")}</span>
        <span>整批 {counts.total} {unit}</span>
        {counts.succeeded>0&&<span>已完成 {counts.succeeded}</span>}
        {counts.queued>0&&<span>排队 {counts.queued}</span>}
        {counts.running>0&&<span>执行 {counts.running}</span>}
        {counts.cancelled>0&&<span>已取消 {counts.cancelled}</span>}
        {(run.storage_bytes||0)>0&&<span>文件 {formatBytes(run.storage_bytes||0)}</span>}
        <div className="task-run-origin"><span>{run.initiator_name}</span><TaskTiming task={run} label="任务时间"/></div>
      </div>
      </div>
      <div className="task-run-actions">
        {counts.failed>0&&<Button variant="ghost" size="sm" onClick={()=>onChange({run:run.id,detailStatus:"failed",detailAfter:undefined,detailPage:undefined})}>查看失败 {counts.failed}</Button>}
        {run.can_retry&&<Button variant="outline" size="sm" busy={action.isPending&&action.variables?.command==="retry-failed"} disabled={action.isPending||(needsProjectList&&!projectsReady)}
          onClick={()=>send("retry-failed")}><RotateCcw size={14}/>重试失败项</Button>}
        {run.can_cancel&&counts.running>0&&<Button variant="ghost" size="sm" busy={action.isPending&&action.variables?.command==="cancel"} disabled={action.isPending}
          onClick={()=>send("cancel")}><X size={15}/>取消整批</Button>}
        {run.can_delete&&run.status!=="running"&&counts.running===0&&<TaskDeleteControl run={run}/>}
      </div>
    </div>
    {taskActive(run.status)&&counts.total>0&&<progress className="task-run-progress" value={settled} max={counts.total} aria-label={`已处理 ${settled} / ${counts.total}`}/>}
    {expanded&&<TaskRunItems run={run} search={search} onChange={onChange}/>}
    {before.dialog}
  </section>;
}

function TaskRunItems({run,search,onChange}:{run:TaskRun;search:TaskSearch;onChange:(patch:Partial<TaskSearch>)=>void}){
  const detail=useTaskDetail(run.id,{status:search.detailStatus,after:search.detailAfter}),[history,setHistory]=useState<Record<string,string|undefined>>({});
  const unit=run.kind==="terms"?"话":run.kind==="export"?"份":"页";
  return <div className="task-run-details" id={`task-details-${run.id}`}>
    <div className="task-run-detail-tools"><span className="task-run-detail-label">整批明细<span>{run.counts.total} {unit}</span></span>
      <Select aria-label="明细状态" size="sm" value={search.detailStatus||"all"} onValueChange={value=>{setHistory({});onChange({detailStatus:value==="all"?undefined:value as TaskSearch["detailStatus"],detailAfter:undefined,detailPage:undefined});}}
      options={states}/></div>
    <ErrorNotice error={detail.error} retry={()=>void detail.refetch()}/>
    {detail.isPending?<Loading label="正在读取结果…"/>:!detail.error&&detail.data&&<>
      {detail.data.items.length?<div className="task-item-list">{detail.data.items.map(item=><TaskResultRow key={item.task_id} item={item} run={run}/>)}</div>:<p className="task-results-empty">暂无此类结果</p>}
      {(search.detailAfter||detail.data.next_cursor)&&<nav className="task-center-pagination" aria-label="结果分页">
        {search.detailAfter&&<Button variant="ghost" size="sm" disabled={detail.isFetching} onClick={()=>onChange({detailAfter:history[search.detailAfter!],detailPage:Math.max(0,(search.detailPage||1)-1)||undefined})}><ChevronLeft size={15}/>{history[search.detailAfter]===undefined?"第一页":"上一页"}</Button>}
        <span>第 {(search.detailPage||0)+1} 页</span>
        <Button variant="ghost" size="sm" disabled={!detail.data.next_cursor||detail.isFetching} onClick={()=>{
          const next=detail.data?.next_cursor;if(!next)return;setHistory(value=>({...value,[next]:search.detailAfter}));onChange({detailAfter:next,detailPage:(search.detailPage||0)+1});
        }}>下一页<ChevronRight size={15}/></Button>
      </nav>}
    </>}
  </div>;
}
function TaskResultRow({item,run}:{item:TaskItem;run:TaskRun}){
  return <div className="task-result-row" data-status={item.status}>
    <div className="task-result-name">{item.name||taskKindNames[item.kind]}{item.retry_count>0&&item.retry_count!==run.retry_count&&<small className="task-retry-count">第 {item.retry_count} 次重试</small>}
      {item.available&&(item.storage_bytes||0)>0&&<small className="task-storage-size">文件 {formatBytes(item.storage_bytes||0)}</small>}
    </div>
    <TaskDeliveryState status={item.status} item={item}/>
    <div className="task-result-actions"><TaskResultActions item={item} run={run}/></div>
    <TaskResultNote item={item}/>
    <TaskTiming task={item} label={`${item.name||taskKindNames[item.kind]}的任务时间`}/>
  </div>;
}
function TaskDeliveryState({status,item}:{status:TaskItem["status"];item?:TaskItem}){
  const delivery=useWorkspace(state=>item?.kind==="analysis"&&item.queued_at?state.receivedResults[
    taskReceiptKey(state.user?.id||"",state.activeTeamId,item.kind,item.task_id,item.queued_at)
  ]:undefined);
  const unapplied=status==="succeeded"&&delivery?.received===false;
  return <span className={`task-center-state task-center-state-${unapplied?"unapplied":status}`}>{unapplied?"未应用":taskStateNames[status]}</span>;
}
interface TaskItemCommand extends CommandContext {
  command: "cancel" | "retry";
  kind: TaskItem["kind"];
  taskId: string;
  drafts: Record<string, Draft>;
  projectId: string;
  pageId?: string;
  deferRecovery: boolean;
}
function TaskResultActions({item,run}:{item:TaskItem;run:TaskRun}){
  const client=useQueryClient(),notice=useNotice(),{context,isCurrent,isSameActor}=useCommandContext(["task-item",run.id,item.kind,item.task_id]);
  const before=useSaveBeforeAutomation(["task-item",run.id,item.kind,item.task_id]);
  const action=useMutation({
    mutationKey: ["page-automation", item.kind],
    mutationFn: ({command,kind,taskId,pageId,actorId}: TaskItemCommand) => {
      if (command === "retry" && kind === "analysis" && pageId) {
        const detail = client.getQueryData<PageDetail>(["page", pageId]), state = useWorkspace.getState();
        if (detail?.sources.length || projectPageSources(detail?.sources || [], state.drafts, actorId || "", pageId).length)
          throw new Error("仅支持无条目的原稿页面，用于快速初始化。");
      }
      return api<Task>(`/${kind==="analysis"?"analysis-tasks":kind==="prefill"?"prefill-tasks":kind==="terms"?"term-tasks":"exports"}/${taskId}/${command}`,{method:"POST",body:{}});
    },
    onSuccess: async (result, sent) => {
      if (!isSameActor(sent)) return;
      let changed = 0;
      if (sent.kind === "analysis" || sent.kind === "prefill") {
        if (result.result) changed = await receiveAutomationResult(client, sent.kind, result, {
          userId: sent.actorId || "",
          teamId: sent.teamId,
          projectId: sent.projectId,
          identityVersion: sent.identity,
        }, {drafts: sent.drafts});
      }
      if (!isCurrent(sent)) return;
      const unapplied = sent.kind === "analysis" && result.status === "succeeded" && result.queued_at ? deliveryNotice(useWorkspace.getState().receivedResults[
        taskReceiptKey(sent.actorId || "", sent.teamId, sent.kind, result.id, result.queued_at)
      ]) : undefined;
      notice(sent.command==="cancel"||result.status==="cancelled"?"任务已取消。":result.status==="failed"?"重试失败，请查看原因。":result.status==="succeeded"?
        (unapplied || ((sent.kind==="analysis"||sent.kind==="prefill")&&!result.result?"任务已完成，结果未保留，请重新执行。":changed?`已${sent.kind === "analysis" ? "初始化" : "补充"} ${changed} 个条目。`:"处理完成。")):
        "已安排重试。");
    },
    onSettled: (_data, _error, sent) => {
      if (isSameActor(sent)) void invalidateTaskQueries(client, sent);
    },
    onError: (error, sent) => {
      if (isCurrent(sent)) notice(errorMessage(error));
    },
  });
  const send = (command: "cancel" | "retry") => {
    const execute = () => action.mutate({
      ...context,
      command,
      kind: item.kind,
      taskId: item.task_id,
      drafts: structuredClone(useWorkspace.getState().drafts),
      projectId: item.project_id,
      pageId: item.page_id,
      deferRecovery: command === "retry" && run.scope === "page" && (item.kind === "analysis" || item.kind === "prefill"),
    });
    if(command==="retry"&&item.kind!=="export") void before.run([item.project_id],execute);
    else execute();
  };
  const download=useMutation({mutationFn:async(sent:CommandContext)=>{
    const signed=await api<SignedURL>(`/assets/${item.artifact_asset_id}/access?variant=download`);if(!isCurrent(sent))return;
    const link=document.createElement("a");link.href=signed.url;link.rel="noopener noreferrer";document.body.appendChild(link);try{link.click();}finally{link.remove();}
  },onError:(error,sent)=>{if(isCurrent(sent))notice(errorMessage(error));}});
  const pageLink=item.kind==="export"?<Link to="/projects/$projectId/exports" params={{projectId:item.project_id}} className="button button-ghost button-sm"><Download size={16} aria-hidden="true"/>查看导出</Link>:
    item.kind==="terms"?<Link to="/project-sets/$projectSetId/terms" params={{projectSetId:run.project_set_id}} search={{projectId:item.project_id,tab:"pending"}} className="button button-ghost button-sm"><BookOpen size={16} aria-hidden="true"/>查看术语</Link>:
    item.page_id?<Link to="/projects/$projectId/pages/$pageId" params={{projectId:item.project_id,pageId:item.page_id}} className="button button-ghost button-sm"><FileText size={16} aria-hidden="true"/>打开页面</Link>:null;
  return <>{pageLink}
    {item.kind==="export"&&item.status==="succeeded"&&<Button variant="outline" size="sm" busy={download.isPending} disabled={!item.available||!item.artifact_asset_id} onClick={()=>download.mutate(context)}><Download size={14}/>下载</Button>}
    {item.can_retry&&<Button variant="ghost" size="sm" busy={action.isPending} onClick={()=>send("retry")}><RotateCcw size={14}/>重试</Button>}
    {item.can_cancel&&item.status==="running"&&<Button variant="ghost" size="sm" busy={action.isPending} onClick={()=>send("cancel")}><X size={14}/>取消</Button>}
    {before.dialog}
  </>;
}
function TaskResultNote({item}:{item:TaskItem}){
  const delivery = useWorkspace(state => state.receivedResults[
    taskReceiptKey(state.user?.id || "", state.activeTeamId, item.kind, item.task_id, item.queued_at)
  ]);
  const unapplied = deliveryNotice(delivery);
  return <>{item.skipped_reason&&<p className="task-result-note">{taskSkipped(item.skipped_reason)}</p>}
    {unapplied&&<p className="task-result-note" role="status">{unapplied}</p>}
    {item.kind==="export"&&item.status==="succeeded"&&!item.available&&<p className="task-result-note">文件已移除。</p>}
  </>;
}

function TaskTiming({task,label}:{task:TaskTimestamps;label:string}){
  const queued=task.queued_at&&Number.isFinite(Date.parse(task.queued_at))?task.queued_at:undefined,
    started=task.started_at?Date.parse(task.started_at):NaN,finished=task.finished_at?Date.parse(task.finished_at):NaN,
    seconds=Number.isFinite(started)&&Number.isFinite(finished)&&finished>=started?Math.floor((finished-started)/1000):undefined,
    duration=seconds===undefined?undefined:seconds===0?"不足 1 秒":seconds<60?`${seconds} 秒`:seconds<3600?`${Math.floor(seconds/60)} 分 ${seconds%60} 秒`:`${Math.floor(seconds/3600)} 小时 ${Math.floor(seconds%3600/60)} 分`;
  if(!queued&&!duration)return null;
  return <span className="task-timing" aria-label={label}>
    {queued&&<time dateTime={queued}>{date(queued)}</time>}
    {duration&&<span>耗时 {duration}</span>}
  </span>;
}

function TaskDeleteControl({run}:{run:TaskRun}){
  const [confirming,setConfirming]=useState(false),client=useQueryClient(),notice=useNotice(),
    {context,isCurrent,isSameActor}=useCommandContext(["task-delete",run.id]);
  const remove=useMutation({mutationFn:(_sent:CommandContext)=>api<void>(`/tasks/${run.id}`,{method:"DELETE"}),
    onSuccess:(_,sent)=>{if(isSameActor(sent))void invalidateTaskQueries(client,sent);if(isCurrent(sent)){setConfirming(false);notice("任务已删除。");}},
    onError:(error,sent)=>{if(isCurrent(sent))notice(errorMessage(error));}});
  return <>
    <Button variant="ghost" size="sm" onClick={()=>setConfirming(true)}><Trash2 size={14}/>{isBatchTask(run)?"删除整批任务":"删除任务"}</Button>
    <Dialog open={confirming} onOpenChange={open=>{if(!remove.isPending)setConfirming(open);}} title={isBatchTask(run)?`删除这批 ${run.counts.total} 项任务？`:"删除这项任务？"}
      description="任务结果和生成文件将一并清理，原稿与已保存内容保留。此操作无法撤销。">
      <p className="task-delete-name">{[run.project_set_name,run.project_name,taskRunName(run)].filter(Boolean).join(" · ")}</p>
      <div className="dialog-footer"><Button variant="ghost" disabled={remove.isPending} onClick={()=>setConfirming(false)}>保留</Button>
        <Button variant="danger" busy={remove.isPending} onClick={()=>remove.mutate(context)}>删除</Button></div>
    </Dialog>
  </>;
}
function taskSkipped(code:string){return ({no_saved_original_text:"本话暂无已保存原文。",page_deleted:"页面已删除。",project_deleted:"项目已删除。",project_archived:"项目已归档。",terms_disabled:"本话未启用术语。"} as Record<string,string>)[code]||"本项已跳过。";}

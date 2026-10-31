import { useEffect, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Plus,
  Grid2X2,
  List,
  Upload,
  Download,
  FileText,
  Settings2,
  ChartNoAxesCombined,
  MoreHorizontal,
  Check,
  Save,
  BookOpen,
} from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";

import { sortUploadFiles, uploadDisplayName, uploadPage, uploadKind, validateUploadBatch } from "../lib/upload";
import { readTextLines } from "../lib/text";
import { FilePreview } from "../components/file-preview";
import { FileManagement } from "../components/file-management";
import { CountPair } from "../components/count-pair";
import { CharacterInput, CharacterTextarea } from "../components/character-input";
import { SearchField } from "../components/search-field";
import { BackLink } from "../components/back";
import { LanguagePair } from "../components/language-pair";
import { ProjectAutomation } from "../components/project-automation";
import { TaskScopeLink } from "../components/task-navigation";
import { visiblePages } from "../lib/page-order";
import { pendingPages, useWorkspace } from "../lib/store";
import { capturePageSave, saveProjectSnapshots, type PageSaveSnapshot } from "../lib/page-drafts";
import { useProjectAutomationDrafts } from "../lib/automation-drafts";
import { DraftIndicator } from "../components/draft-indicator";
import {
  useFiles,
  useProject,
  useProjects,


  useCollaboration,
  useProjectSet,
} from "../lib/queries";
import type {
  Progress,
  Project,
  Page,
  ProjectSet,
} from "../lib/types";
import {
  Button,
  Dialog,
  Empty,
  ErrorNotice,
  Field,
  Loading,
  ProgressBar,
  SectionTitle,
  Tooltip,
  useNotice,
} from "../components/ui";
import { useDirectoryView } from "../lib/directory-view";
import { useNearViewport } from "../lib/near-viewport";
import "./projects.css";

type UploadIssue = { file: File; message: string; pageId?: string; retryable: boolean; orderKey: number };
type UploadReport = { scope: string; completed: number; total: number; issues: UploadIssue[]; cancelled: boolean };

export function ProjectsPage({projectSetId,embedded=false}:{projectSetId:string;embedded?:boolean}) {
  const query=useProjects(),projectSet=useProjectSet(projectSetId);
  const [directory,setDirectory]=useDirectoryView(`work:${projectSetId}`,query.isSuccess&&projectSet.isSuccess);
  const {search,filter}=directory, setSearch=(search:string)=>setDirectory({search,scrollY:0}),setFilter=(filter:string)=>setDirectory({filter,scrollY:0});
  const [create,setCreate]=useState(false);
  const projects=query.data?.filter(p=>{
    if(p.project_set_id!==projectSetId||!p.name.toLowerCase().includes(search.toLowerCase()))return false;
    if(filter==="archived")return p.status==="archived";
    if(filter==="active")return p.status==="active";
    if(filter==="completed")return p.status==="completed";
    return true;
  })||[];
  const canCreate=projectSet.data?.permissions.includes("project.create");
  return <div className={embedded?"projects-page":"page projects-page"}>
    <SectionTitle title={projectSet.data?.project_set.name||"项目集"}
      description={projectSet.data && <LanguagePair source={projectSet.data.project_set.source_language} target={projectSet.data.project_set.target_language}/>}/>
    <div className="list-toolbar project-list-toolbar">
      <div className="project-actions" role="group" aria-label="项目集操作">
        <Button variant="outline" size="md" disabled={!canCreate} onClick={()=>setCreate(true)}><Plus size={16}/>新建</Button>
        {projectSet.data&&<div className="toolbar-group" role="group" aria-label="项目集导航">
          <Link to="/project-sets/$projectSetId/settings" params={{projectSetId}} className="button button-outline button-md"><Settings2 size={16} aria-hidden="true"/>设置</Link>
          <Link to="/project-sets/$projectSetId/terms" params={{projectSetId}} className="button button-outline button-md"><BookOpen size={16} aria-hidden="true"/>术语表</Link>
          <TaskScopeLink projectSetId={projectSetId} variant="outline"/>
        </div>}
      </div>
      <SearchField label="搜索项目" value={search} onValueChange={setSearch}/>
    </div>
    <div className="tabs project-list-tabs" role="tablist" aria-label="项目筛选" onKeyDown={event=>{
      const tabs=Array.from(event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="tab"]'));
      const current=tabs.indexOf(document.activeElement as HTMLButtonElement);
      const next=event.key==="ArrowRight"?(current+1)%tabs.length:event.key==="ArrowLeft"?(current+tabs.length-1)%tabs.length:event.key==="Home"?0:event.key==="End"?tabs.length-1:-1;
      if(next>=0){event.preventDefault();tabs[next].focus();tabs[next].click();}
    }}>{[["all","全部"],["active","进行中"],["completed","已完成"],["archived","已归档"]].map(([id,label])=><button key={id} role="tab" tabIndex={filter===id?0:-1} aria-selected={filter===id} className={filter===id?"active":""} onClick={()=>setFilter(id)}>{label}</button>)}</div>
    <ErrorNotice error={query.error||projectSet.error}/>
    {query.isPending?<Loading/>:!projects.length?<Empty title={search?"没有找到项目":filter==="all"?"暂无项目":`暂无${filter==="active"?"进行中":filter==="completed"?"已完成":"已归档"}项目`}/>:<div className="chapter-list" aria-label="各话项目">{projects.map(p=><ProjectRow key={p.id} project={p}/>)}</div>}
    {projectSet.data&&<CreateProject key={projectSetId} open={create} onOpenChange={setCreate} projectSet={projectSet.data.project_set}/>}
  </div>;
}
function ProjectRow({project}:{project:Project}) {
  const [ref, visible] = useNearViewport<HTMLAnchorElement>();
  const progress=useQuery({queryKey:["progress",project.id],queryFn:({signal})=>api<Progress>(`/projects/${project.id}/progress`,{signal}),enabled:visible&&!!project.id});
  const p=progress.data;
  return <Link ref={ref} to="/projects/$projectId" params={{projectId:project.id}} className="chapter-row">
    <BookOpen size={18}/>
    <span className="chapter-row-name">{project.name}</span>
    {p&&<span className="chapter-row-progress"><span>译文 <CountPair label="译文条目数" value={p.translated_count} total={p.required_count}/></span><span>校对 <CountPair label="校对条目数" value={p.proofread_count} total={p.required_count}/></span></span>}
    <span className={`chapter-row-status ${project.status==="completed"?"complete":""}`}>{project.status==="archived"?"已归档":project.status==="completed"?"已完成":"进行中"}</span>
  </Link>;
}

function CreateProject({
  open,
  onOpenChange,
  projectSet,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  projectSet: ProjectSet;
}) {
  const client = useQueryClient(),
    navigate = useNavigate(),
    [name, setName] = useState(""),
    [description, setDescription] = useState("");
  const create = useMutation({
    mutationFn: () => api<Project>("/projects", {
          method: "POST",
          body: {
            name: name.trim(),
            project_set_id: projectSet.id,
            description,
          },
        }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ["projects"] });
    },
  });
  return (
    <Dialog open={open} onOpenChange={value => { if (!create.isPending) onOpenChange(value); }} title="新建项目">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (name.trim() && !create.isPending && e.currentTarget.reportValidity()) {
            const userId = useWorkspace.getState().user?.id,
              teamId = useWorkspace.getState().activeTeamId,
              identityVersion = useWorkspace.getState().identityVersion;
            create.mutate(undefined, { onSuccess: project => {
              const workspace = useWorkspace.getState();
              if (workspace.user?.id !== userId || workspace.activeTeamId !== teamId || workspace.identityVersion !== identityVersion) return;
              void client.invalidateQueries({ queryKey: ["recent-projects"] });
              setName("");setDescription("");onOpenChange(false);
              void navigate({ to: "/projects/$projectId", params: { projectId: project.id } });
            } });
          }
        }}
      >
        <Field label="项目名称">
          <CharacterInput
            autoFocus
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
            maxCharacters={200}
            characterLabel="项目名称"
            disabled={create.isPending}
          />
        </Field>
        <div className="project-inherited-context"><span>{projectSet.name}</span><LanguagePair source={projectSet.source_language} target={projectSet.target_language}/></div>
        <Field label="项目说明（选填）">
          <CharacterTextarea
            rows={3}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            maxCharacters={10000}
            characterLabel="项目说明"
            disabled={create.isPending}
          />
        </Field>
        <ErrorNotice error={create.error} />
        <div className="dialog-footer">
          <Button
            type="button"
            variant="ghost"
            size="md"
            disabled={create.isPending}
            onClick={() => onOpenChange(false)}
          >
            取消
          </Button>
          <Button
            variant="primary"
            type="submit"
            size="md"
            busy={create.isPending}
            disabled={!projectSet.id || !name.trim()}
          >
            创建项目
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

export function ProjectPage() {
  const { projectId } = useParams({ strict: false }) as { projectId: string },
    query = useProject(projectId),
    files = useFiles(projectId),
    navigate = useNavigate(),
    notice = useNotice();
  useCollaboration(projectId);
  const [directory,setDirectory] = useDirectoryView(`project:${projectId}`,query.isSuccess&&files.isSuccess);
  const search=directory.search, setSearch=(search:string)=>setDirectory({search,scrollY:0});
  const [fileSelection, setFileSelection] = useState<{ file: Page; scope: string } | null>(null);
  const client = useQueryClient();
  const view=directory.view,setView=(view:"grid"|"list")=>setDirectory({view}),
    userId = useWorkspace((s) => s.user?.id || ""),
    teamId = useWorkspace((s) => s.activeTeamId),
    identityVersion = useWorkspace((s) => s.identityVersion);
  const uploadScope = [projectId, userId, teamId, identityVersion].join(":"),
    selectedFile = fileSelection?.scope === uploadScope ? fileSelection.file : null,
    [uploadProgress, setUploadProgress] = useState<{ scope: string; completed: number; total: number; name: string } | null>(null);
  const [uploadReport,setUploadReport]=useState<UploadReport|null>(null);
  const currentUploadScope = useRef(uploadScope);currentUploadScope.current = uploadScope;
  const uploadController = useRef<AbortController | null>(null);
  useEffect(() => () => { uploadController.current?.abort(); }, [uploadScope]);
  useEffect(() => { setFileSelection(null); }, [uploadScope]);
  const input = useRef<HTMLInputElement>(null),
    detail = query.data,
    permissions = detail?.permissions || [],
    archived = detail?.project.status === "archived",
    can = (p: string) => permissions.includes(p);
  const workspace = useWorkspace();
  const dirtyPages = pendingPages(workspace, userId, teamId, projectId);
  const dirtyPageIds = new Set(dirtyPages.map(page => page.pageId));
  const hasUnsaved = dirtyPages.length > 0;
  useProjectAutomationDrafts(projectId);
  const saveAll = useMutation({
    mutationKey: ["save-project-pages", projectId, userId],
    mutationFn: async (sent: { scope: string; identityVersion: number; pages: PageSaveSnapshot[] }) => {
      const result=await saveProjectSnapshots(client, sent.pages);
      return { completed: result.savedPages ?? sent.pages.length };
    },
    onSuccess: (result, sent) => {
      if (sent.scope !== currentUploadScope.current || useWorkspace.getState().user?.id !== userId ||
        useWorkspace.getState().identityVersion !== sent.identityVersion) return;
      const remaining = pendingPages(useWorkspace.getState(), userId, teamId, projectId).length;
      notice(`已保存 ${result.completed} 页。${remaining ? `仍有 ${remaining} 页包含待保存修改。` : ""}`);
    },
    onError: (error, sent) => {
      if (sent.scope === currentUploadScope.current && useWorkspace.getState().identityVersion === sent.identityVersion) notice(errorMessage(error));
    },

  });
  const progress = useQuery({
    queryKey: ["progress", projectId],
    queryFn: ({ signal }) =>
      api<Progress>(
        `/projects/${projectId}/progress`,
        { signal },
      ),
    enabled: !!detail,
  });
  const orderedFiles = visiblePages(files.data || []);
  const pageNumbers = new Map(orderedFiles.map((file, index) => [file.id, index + 1])),
    visible = orderedFiles.filter((file) => file.display_name.toLowerCase().includes(search.toLowerCase()));
  const upload = useMutation({
    mutationFn: async (batch: { files: File[]; scope: string; projectId: string; userId: string; teamId: string; identityVersion: number; preservedIssues?: UploadIssue[]; orderKeys?: Record<string,number> }) => {
      const controller = new AbortController();
      uploadController.current = controller;
      const assertScope = () => {
        const workspace = useWorkspace.getState();
        if (batch.scope !== currentUploadScope.current || workspace.user?.id !== batch.userId || workspace.activeTeamId !== batch.teamId || workspace.identityVersion !== batch.identityVersion) controller.abort();
        controller.signal.throwIfAborted();
      };
      let completed = 0;
      setUploadReport(null);
      try {
        validateUploadBatch(batch.files, files.data || []);
        for (const file of batch.files) {
          assertScope();
          if (uploadKind(file) === "text" && can("source.edit")) await readTextLines(file);
        }
      } catch (error) {
        controller.signal.throwIfAborted();
        throw new Error(`本次上传未开始。${errorMessage(error)}`, { cause: error });
      }
      const firstOrder = (files.data || []).reduce((max, file) => Math.max(max, file.order_key), -1) + 1;
      const orderKeys=batch.files.map((file,index)=>batch.orderKeys?.[file.name]??firstOrder+index);
      const issues: UploadIssue[] = [...(batch.preservedIssues||[])];
      setUploadProgress({ scope: batch.scope, completed, total: batch.files.length, name: batch.files[0]?.name || "" });
      for (const [index,file] of batch.files.entries()) {
        if(controller.signal.aborted){
          issues.push(...batch.files.slice(index).map((file,offset)=>({file,message:"尚未上传",retryable:true,orderKey:orderKeys[index+offset]})));
          break;
        }
        setUploadProgress({ scope: batch.scope, completed, total: batch.files.length, name: file.name });
        let record: Page | undefined, contentSaved = false;
        try {
          const kind = uploadKind(file);
          assertScope();
          record = await api<Page>(`/projects/${batch.projectId}/pages`, {
            method: "POST", body: { name: file.name, kind, order_key: orderKeys[index] }, signal: controller.signal,
          });
          assertScope();
          await uploadPage(batch.projectId, record, file, can("source.edit"), controller.signal);
          contentSaved = true;
          assertScope();
          completed++;
          setUploadProgress({ scope: batch.scope, completed, total: batch.files.length, name: file.name });
        } catch (error) {
          let message = controller.signal.aborted ? "已取消上传" : errorMessage(error), retryable=true;
          if (record && !contentSaved) {
            // The page may already hold imported lines; never remove it blindly.
            retryable=false;
            message += ` 页面已创建，请打开页面核对已导入内容。`;
          }
          if(contentSaved) retryable=false;
          issues.push({file,message,retryable,orderKey:orderKeys[index],...(!retryable&&record?{pageId:record.id}:{})});
        }
      }
      return {scope:batch.scope,completed,total:batch.files.length,issues,cancelled:controller.signal.aborted};
    },
    onSettled: async (_out, _error, batch) => {
      if (batch.scope === currentUploadScope.current) uploadController.current = null;
      if (useWorkspace.getState().user?.id !== batch.userId || useWorkspace.getState().identityVersion !== batch.identityVersion) return;
      await Promise.all([["pages",batch.projectId],["progress",batch.projectId],["project-statistics",batch.projectId],["recent-projects"]]
        .map(queryKey=>client.invalidateQueries({queryKey})));
      if (batch.scope === currentUploadScope.current && input.current) input.current.value = "";
    },
    onSuccess: (result, batch) => {
      if (batch.scope !== currentUploadScope.current || useWorkspace.getState().user?.id !== batch.userId || useWorkspace.getState().activeTeamId !== batch.teamId) return;
      if(result.issues.length) setUploadReport(result);
      else notice(`${result.completed} 个文件已放进项目。`);
    },
  });
  const uploading = upload.isPending && upload.variables?.scope === uploadScope;
  const currentUploadReport=uploadReport?.scope===uploadScope?uploadReport:null;
  const retryFiles=currentUploadReport?.issues.filter(issue=>issue.retryable).map(issue=>issue.file)||[];
  if (query.isPending) return <Loading />;
  if (!detail || (query.error instanceof ApiError && [401, 403, 404].includes(query.error.status)))
    return (
      <div className="page">
        <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      </div>
    );
  const p = progress.data;
  return (
    <div className="page project-page">
      <div className="topline">
        {detail.project_set ? <BackLink to="/project-sets/$projectSetId" params={{projectSetId:detail.project_set.id}}>{detail.project_set.name}</BackLink> : <BackLink to="/projects">项目集</BackLink>}
      </div>
      <SectionTitle
        title={detail.project.name}
        description={<>
        <LanguagePair source={detail.project_set?.source_language || detail.project.source_language} target={detail.project_set?.target_language || ""}/>
        <div className="project-header-progress">
          <span>
            已翻译{" "}
            <CountPair label="译文条目数" value={p?.translated_count} total={p?.required_count}/>
          </span>
          <ProgressBar
            value={p?.translated_count || 0}
            total={p?.required_count || 0}
          />
          <span>
            <Check size={13} />
            已校对 <CountPair label="校对条目数" value={p?.proofread_count} total={p?.required_count}/>
          </span>
        </div>
        {detail.project.description && <p className="project-description">{detail.project.description}</p>}
        </>}
      />

      <div className="list-toolbar file-toolbar">
        <div className="project-actions" role="group" aria-label="页面操作">
          <div className="view-switch">
            <Button
              variant="ghost"
              size="icon-lg"
              className={view === "grid" ? "active" : ""}
              onClick={() => setView("grid")}
              aria-label="图片网格"
              aria-pressed={view === "grid"}
            >
              <Grid2X2 size={16} />
            </Button>
            <Button
              variant="ghost"
              size="icon-lg"
              className={view === "list" ? "active" : ""}
              onClick={() => setView("list")}
              aria-label="文件列表"
              aria-pressed={view === "list"}
            >
              <List size={16} />
            </Button>
          </div>
          <Link to="/projects/$projectId/settings" params={{projectId}} className="button button-outline button-md"><ChartNoAxesCombined size={16} aria-hidden="true"/>概览</Link>
          <TaskScopeLink projectSetId={detail.project.project_set_id||undefined} projectId={projectId} variant="outline"/>
          {can("file.edit") && (
            <>
              <Tooltip text="支持批量选择；图片 JPG/PNG/GIF/WebP/BMP，单张 ≤16 MB；TXT 文本；项目最多 256 页。"><Button
                variant="outline"
                size="md"
                busy={uploading}
                disabled={archived || files.isPending || files.isError}
                onClick={() => input.current?.click()}
              >
                <Upload size={16} />
                上传
              </Button></Tooltip>
              <input
                type="file"
                multiple
                ref={input}
                className="sr-only"
                onChange={(e) => {
                  if (!archived && !uploading && can("file.edit") && !files.isPending && !files.isError && e.target.files?.length) upload.mutate({ files: sortUploadFiles(e.target.files), scope: uploadScope, projectId, userId, teamId, identityVersion: useWorkspace.getState().identityVersion });
                }}
                aria-label="选择上传文件"
              />
            </>
          )}
          {can("file.read") || can("file.export") ? <Link to="/projects/$projectId/exports" params={{projectId}} className="button button-outline button-md"><Download size={16} aria-hidden="true"/>导出</Link>
            : <Button type="button" variant="outline" size="md" disabled><Download size={16} aria-hidden="true"/>导出</Button>}
          {!archived && <ProjectAutomation key={uploadScope} projectId={projectId} projectSetId={detail.project.project_set_id || ""} permissions={permissions}
            hasImages={orderedFiles.some(file => file.kind === "image" && !!file.asset_id)} ready={!files.isPending && !files.isError}/>}
        </div>
        <div className="project-toolbar-end">
          {hasUnsaved && (can("source.edit") || can("translation.edit") || can("project.manage")) && <Button
            variant="primary" size="md" busy={saveAll.isPending}
            disabled={archived || !workspace.draftHydrationReady}
            onClick={() => {
              if (saveAll.isPending) return;
              // Capture every page before starting the first request; later typing is for the next save.
              const pages = pendingPages(useWorkspace.getState(), userId, teamId, projectId)
                .map(page => capturePageSave(page));
              if (pages.length) saveAll.mutate({ scope: uploadScope, identityVersion: useWorkspace.getState().identityVersion, pages });
            }}><Save size={16} />保存全部<span className="save-all-count">
              {dirtyPages.length} 页
            </span></Button>}
          <SearchField label="搜索页面" value={search} onValueChange={setSearch}/>
        </div>
      </div>
      {uploading && uploadProgress?.scope === uploadScope && <div className="upload-report-heading">
        <p className="muted small" role="status">正在上传 {uploadProgress.completed} / {uploadProgress.total} · {uploadDisplayName(uploadProgress.name)}</p>
        <Button variant="ghost" size="sm" onClick={()=>uploadController.current?.abort()}>取消上传</Button>
      </div>}
      {currentUploadReport&&!uploading&&<section className="upload-report" aria-label="上传结果">
        <div className="upload-report-heading"><p role="status">{currentUploadReport.cancelled?"上传已停止。":""}已上传 {currentUploadReport.completed} / {currentUploadReport.total} 个文件。</p>
          <div className="upload-report-actions">{!!retryFiles.length&&<Button variant="outline" size="sm" disabled={archived||!can("file.edit")||files.isError||files.isPending}
            onClick={()=>upload.mutate({files:retryFiles,scope:uploadScope,projectId,userId,teamId,identityVersion:useWorkspace.getState().identityVersion,preservedIssues:currentUploadReport.issues.filter(issue=>!issue.retryable),
              orderKeys:Object.fromEntries(currentUploadReport.issues.filter(issue=>issue.retryable).map(issue=>[issue.file.name,issue.orderKey]))})}>重试未完成文件 ({retryFiles.length})</Button>}
            <Button variant="ghost" size="sm" onClick={()=>setUploadReport(null)}>关闭</Button></div>
        </div>
        <details open={currentUploadReport.issues.length<=3}><summary>查看 {currentUploadReport.issues.length} 个未完成文件</summary><ul>{currentUploadReport.issues.map(issue=><li key={issue.file.name}>
          <strong>{issue.file.name}</strong>：{issue.message}{issue.pageId&&<Link to="/projects/$projectId/pages/$pageId" params={{projectId,pageId:issue.pageId}} className="button button-ghost button-md"><FileText size={16} aria-hidden="true"/>打开页面</Link>}
        </li>)}</ul></details>
      </section>}
      <ErrorNotice error={files.error || (upload.variables?.scope === uploadScope ? upload.error : null)} />
      {files.isPending ? (
        <Loading />
      ) : !visible.length ? (
        <div className="project-empty-state"><Empty title={search ? "没有找到页面" : "暂无文件"} description={search ? undefined : !archived && can("file.edit") ? "上传原稿开始翻译。" : "项目尚未上传原稿。"}/></div>
      ) : view === "grid" ? (
        <div className="file-preview-grid">
          {visible.map((f) => (
            <FilePreview
              key={f.id}
              file={f}
              index={pageNumbers.get(f.id)! - 1}
              unsaved={dirtyPageIds.has(f.id)}
              onOpen={() => {
                void navigate({
                  to: "/projects/$projectId/pages/$pageId",
                  params: { projectId, pageId: f.id },
                });
              }}
              onManage={
                can("file.edit")
                  ? () => {
                      setFileSelection({ file: f, scope: uploadScope });
                    }
                  : undefined
              }
            />
          ))}
        </div>
      ) : (
        <div className="file-table" role="table" aria-label="项目页面">
          <div className="file-table-head" role="row">
            <span role="columnheader">页序</span>
            <span role="columnheader">文件名</span>
            <span role="columnheader">翻译</span>
            <span role="columnheader">校对</span>
            <span role="columnheader" className="sr-only">操作</span>
          </div>
          {visible.map((f) => (
            <FileListRow key={f.id} file={f} number={pageNumbers.get(f.id)!}
              unsaved={dirtyPageIds.has(f.id)}
              onOpen={() => void navigate({ to: "/projects/$projectId/pages/$pageId", params: { projectId, pageId: f.id } })}
              onManage={can("file.edit") ? () => setFileSelection({ file: f, scope: uploadScope }) : undefined} />
          ))}
        </div>
      )}
      {selectedFile && <FileManagement key={`${uploadScope}:${selectedFile.id}`}
        file={files.data?.find(file => file.id === selectedFile.id) || selectedFile}
        projectFiles={files.data || []}
        editable={can("file.edit")}
        renamable={!archived}
        onClose={() => setFileSelection(null)} onRefresh={() => files.refetch()}
        onChanged={() => Promise.all([
          client.invalidateQueries({ queryKey: ["pages", projectId] }),
          client.invalidateQueries({ queryKey: ["page", selectedFile.id] }),
          client.invalidateQueries({ queryKey: ["progress", projectId] }),
          client.invalidateQueries({ queryKey: ["project-terms", projectId] }),
        ])} />}
    </div>
  );
}

function FileListRow({ file, number, onOpen, onManage, unsaved }: {
  file: Page;
  number: number;
  onOpen: () => void;
  onManage?: () => void;
  unsaved?: boolean;
}) {
  const [ref, visible] = useNearViewport<HTMLDivElement>();
  const progress = useQuery({
    queryKey: ["progress", file.project_id, file.id],
    queryFn: ({ signal }) => api<Progress>(`/projects/${file.project_id}/progress?scope_page_id=${file.id}`, { signal }),
    enabled: visible,
  });
  const value = progress.data,
    unread = progress.isError ? "未能读取" : "—";
  return <div ref={ref} className="file-table-row" role="row">
    <span className="file-page-number" role="cell">{String(number).padStart(2, "0")}</span>
    <span className="file-name-cell" role="cell"><button className="file-name" onClick={onOpen}><span>{file.display_name}</span></button></span>
    <span className="file-progress file-progress-translation" role="cell">
      {value ? value.required_count ? <CountPair label="译文条目数" value={value.translated_count} total={value.required_count}/> : "—" : unread}
    </span>
    <span className="file-progress file-progress-proofread" role="cell">{value ? value.required_count ? <CountPair label="校对条目数" value={value.proofread_count} total={value.required_count}/> : "—" : unread}</span>
    <span className="file-actions" role="cell">{unsaved && <DraftIndicator name={file.display_name} />}{onManage && <Button variant="ghost" size="icon" aria-label={`管理 ${file.display_name}`} onClick={onManage}><MoreHorizontal size={17} /></Button>}</span>
  </div>;
}

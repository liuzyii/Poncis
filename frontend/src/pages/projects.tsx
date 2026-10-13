import { useEffect, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowRight,
  Plus,
  Grid2X2,
  List,
  Upload,
  Download,
  ChevronRight,
  Settings2,
  ChartNoAxesCombined,
  MoreHorizontal,
  Check,
  Save,
  BookOpen,
} from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";

import { sortUploadFiles, uploadDisplayName, uploadVersion, uploadKind, validateUploadBatch } from "../lib/upload";
import { readTextLines } from "../lib/text";
import { FilePreview } from "../components/file-preview";
import { FileManagement } from "../components/file-management";
import { CharacterInput, CharacterTextarea } from "../components/character-input";
import { SearchField } from "../components/search-field";
import { Select } from "../components/select";
import { BackLink } from "../components/back";
import { ProjectAutomation } from "../components/project-automation";
import { visibleProjectFiles } from "../lib/page-order";
import { pendingPages, useWorkspace } from "../lib/store";
import { capturePageSave, captureProjectTermSave, savePageSnapshot, saveTermSnapshot, PageSaveError, type PageSaveSnapshot, type TermSaveSnapshot } from "../lib/page-drafts";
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
  ProjectFile,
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
import { TasksPanel } from "../components/tasks";
import { language } from "../lib/language";

export function ProjectsPage({projectSetId,embedded=false}:{projectSetId:string;embedded?:boolean}) {
  const query=useProjects(),projectSet=useProjectSet(projectSetId);
  const [search,setSearch]=useState(""),[filter,setFilter]=useState("all"),[create,setCreate]=useState(false);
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
      description={projectSet.data && `${language(projectSet.data.project_set.source_language)} → ${language(projectSet.data.project_set.target_language)}`}/>
    <div className="list-toolbar project-list-toolbar">
      <div className="project-actions" role="group" aria-label="项目集操作">
        {projectSet.data&&<Link to="/project-sets/$projectSetId/settings" params={{projectSetId}} className="button button-outline button-md"><Settings2 size={16}/>设置</Link>}
        {projectSet.data&&<Link to="/project-sets/$projectSetId/terms" params={{projectSetId}} className="button button-outline button-md"><BookOpen size={16}/>术语表</Link>}
        <Button variant="outline" size="md" disabled={!canCreate} onClick={()=>setCreate(true)}><Plus size={16}/>新建项目</Button>
      </div>
      <SearchField label="搜索项目" value={search} onValueChange={setSearch}/>
    </div>
    <div className="tabs project-list-tabs" role="tablist" aria-label="项目筛选">{[["all","全部"],["active","进行中"],["completed","已完成"],["archived","已归档"]].map(([id,label])=><button key={id} role="tab" aria-selected={filter===id} className={filter===id?"active":""} onClick={()=>setFilter(id)}>{label}</button>)}</div>
    <ErrorNotice error={query.error||projectSet.error}/>
    {query.isPending?<Loading/>:!projects.length?<Empty title={search?"没有找到项目":"暂无项目"}/>:<div className="chapter-list" aria-label="各话项目">{projects.map(p=><ProjectRow key={p.id} project={p}/>)}</div>}
    {projectSet.data&&<CreateProject key={projectSetId} open={create} onOpenChange={setCreate} projectSet={projectSet.data.project_set}/>}
  </div>;
}
function ProjectRow({project}:{project:Project}) {
  const detail=useProject(project.id),target=detail.data?.targets[0];
  const progress=useQuery({queryKey:["progress",project.id,target?.id],queryFn:()=>api<Progress>(`/projects/${project.id}/progress?target_id=${target?.id}`),enabled:!!target});
  const p=progress.data;
  return <Link to="/projects/$projectId" params={{projectId:project.id}} className="chapter-row">
    <BookOpen size={18}/>
    <span className="chapter-row-name">{project.name}</span>
    {p&&<span className="chapter-row-progress">翻译 {p.translated_count}/{p.required_count}<span>校对 {p.selected_count}/{p.required_count}</span></span>}
    <span className={`chapter-row-status ${project.status==="completed"?"complete":""}`}>{project.status==="archived"?"已归档":project.status==="completed"?"已完成":"进行中"}</span>
    <ChevronRight size={15}/>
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
            team_id: projectSet.team_id,
            project_set_id: projectSet.id,
            source_language: projectSet.source_language,
            description,
            tags: [],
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
              teamId = useWorkspace.getState().activeTeamId;
            create.mutate(undefined, { onSuccess: project => {
              const workspace = useWorkspace.getState();
              if (workspace.user?.id !== userId || workspace.activeTeamId !== teamId) return;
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
        <Field label="所属项目集">
          <Select value={projectSet.id} disabled onValueChange={() => {}}
            options={[{ value: projectSet.id, label: projectSet.name }]} />
        </Field>
        <div className="form-row">
          <Field label="原文语言">
            <Select value={projectSet.source_language} disabled onValueChange={() => {}}
              options={[{ value: projectSet.source_language, label: language(projectSet.source_language) }]} />
          </Field>
          <Field label="译文语言">
            <Select value={projectSet.target_language} disabled onValueChange={() => {}}
              options={[{ value: projectSet.target_language, label: language(projectSet.target_language) }]} />
          </Field>
        </div>
        <Field label="项目说明">
          <CharacterTextarea
            rows={3}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            maxCharacters={10000}
            characterLabel="项目说明"
            placeholder="选填"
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
            type="submit"
            size="md"
            busy={create.isPending}
            disabled={!projectSet.id || !name.trim()}
          >
            创建项目
            <ArrowRight size={16} />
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
  const [search, setSearch] = useState(""),
    [fileSelection, setFileSelection] = useState<{ file: ProjectFile; scope: string } | null>(null);
  const client = useQueryClient();
  const [view, setView] = useState("grid"),
    userId = useWorkspace((s) => s.user?.id || ""),
    teamId = useWorkspace((s) => s.activeTeamId);
  const uploadScope = [projectId, userId, teamId].join(":"),
    selectedFile = fileSelection?.scope === uploadScope ? fileSelection.file : null,
    [uploadProgress, setUploadProgress] = useState<{ scope: string; completed: number; total: number; name: string } | null>(null);
  const currentUploadScope = useRef(uploadScope);currentUploadScope.current = uploadScope;
  const uploadController = useRef<AbortController | null>(null);
  useEffect(() => () => { uploadController.current?.abort(); }, [uploadScope]);
  useEffect(() => { setFileSelection(null); }, [uploadScope]);
  const input = useRef<HTMLInputElement>(null),
    detail = query.data,
    target = detail?.targets[0],
    permissions = detail?.permissions || [],
    archived = detail?.project.status === "archived",
    can = (p: string) => permissions.includes(p);
  const workspace = useWorkspace();
  const dirtyPages = pendingPages(workspace, userId, teamId, projectId);
  const dirtyFileIds = new Set(dirtyPages.map(page => page.fileId));
  const pendingTerms = Object.values(workspace.termDrafts).filter(draft => draft.userId === userId && draft.teamId === teamId &&
    draft.projectId === projectId && !draft.fileId).reduce((count, draft) => count + draft.proposals.length, 0);
  const hasUnsaved = dirtyPages.length > 0 || pendingTerms > 0;
  useProjectAutomationDrafts(projectId, target?.id || "");
  const [saveAllReport, setSaveAllReport] = useState<{ scope: string; message: string; failures: { fileId?: string; name: string; message: string }[] } | null>(null);
  const saveAll = useMutation({
    mutationKey: ["save-project-pages", projectId, userId],
    mutationFn: async (sent: { scope: string; pages: PageSaveSnapshot[]; terms: TermSaveSnapshot }) => {
      let completed = 0, partial = 0, conflicts = 0, termsSaved = 0;
      const failures: { fileId?: string; name: string; message: string }[] = [];
      for (const page of sent.pages) {
        const name = files.data?.find(file => file.id === page.scope.fileId)?.display_name || "未命名页面";
        try {
          const result = await savePageSnapshot(client, page);
          completed++;
          conflicts += result.conflicts.length;
        } catch (error) {
          if (error instanceof PageSaveError && error.saved > 0) partial++;
          failures.push({ fileId: page.scope.fileId, name, message: errorMessage(error) });
        }
      }
      if (sent.terms.terms.length) {
        try {
          const result = await saveTermSnapshot(client, sent.terms);
          termsSaved = result.saved;
          conflicts += result.conflicts.length;
        } catch (error) {
          if (error instanceof PageSaveError) termsSaved = error.saved;
          failures.push({ name: "本话术语候选", message: errorMessage(error) });
        }
      }
      return { completed, partial, conflicts, termsSaved, failures };
    },
    onSuccess: (result, sent) => {
      if (sent.scope !== currentUploadScope.current || useWorkspace.getState().user?.id !== userId ||
        useWorkspace.getState().identityVersion !== sent.terms.identityVersion) return;
      const remaining = pendingPages(useWorkspace.getState(), userId, teamId, projectId).length;
      const pendingTermCount = Object.values(useWorkspace.getState().termDrafts).filter(draft => draft.userId === userId &&
        draft.teamId === teamId && draft.projectId === projectId && !draft.fileId).reduce((count, draft) => count + draft.proposals.length, 0);
      const termMessage = sent.terms.terms.length ? `已保存 ${result.termsSaved} 个本话术语候选。${pendingTermCount ? `仍有 ${pendingTermCount} 个候选待保存。` : ""}` : "";
      const message = result.failures.length
        ? `${sent.pages.length ? `已保存 ${result.completed} / ${sent.pages.length} 页${result.partial ? `，另有 ${result.partial} 页部分保存` : ""}。` : ""}${termMessage}未完成的修改仍保留，请查看下方原因。`
        : `${sent.pages.length ? `已保存 ${result.completed} 页。${remaining ? `仍有 ${remaining} 页包含待保存修改。` : ""}` : ""}${termMessage}${result.conflicts ? `${result.conflicts} 个术语候选存在冲突，请打开对应自动化候选核对。` : ""}`;
      setSaveAllReport({ scope: sent.scope, message, failures: result.failures });
    },
    onSettled: (_result, _error, sent) => {
      if (useWorkspace.getState().user?.id !== sent.terms.scope.userId || useWorkspace.getState().identityVersion !== sent.terms.identityVersion) return;
      void client.invalidateQueries({ queryKey: ["files", sent.terms.scope.projectId] });
      void client.invalidateQueries({ queryKey: ["progress", sent.terms.scope.projectId] });
    },
  });
  const progress = useQuery({
    queryKey: ["progress", projectId, target?.id],
    queryFn: () =>
      api<Progress>(
        `/projects/${projectId}/progress?target_id=${target?.id}`,
      ),
    enabled: !!target,
  });
  const orderedFiles = visibleProjectFiles(files.data || []);
  const pageNumbers = new Map(orderedFiles.map((file, index) => [file.id, index + 1])),
    visible = orderedFiles.filter((file) => file.display_name.toLowerCase().includes(search.toLowerCase()));
  const upload = useMutation({
    mutationFn: async (batch: { files: File[]; scope: string; projectId: string; userId: string; teamId: string }) => {
      const controller = new AbortController();
      uploadController.current = controller;
      const assertScope = () => {
        const workspace = useWorkspace.getState();
        if (batch.scope !== currentUploadScope.current || workspace.user?.id !== batch.userId || workspace.activeTeamId !== batch.teamId) controller.abort();
        controller.signal.throwIfAborted();
      };
      let completed = 0;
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
      let order = (files.data || []).reduce((max, file) => Math.max(max, file.order_key), -1) + 1;
      const failures: string[] = [];
      setUploadProgress({ scope: batch.scope, completed, total: batch.files.length, name: batch.files[0]?.name || "" });
      for (const file of batch.files) {
        assertScope();
        setUploadProgress({ scope: batch.scope, completed, total: batch.files.length, name: file.name });
        let record: ProjectFile | undefined, versionSaved = false;
        try {
          const kind = uploadKind(file);
          assertScope();
          record = await api<ProjectFile>(`/projects/${batch.projectId}/files`, {
            method: "POST", body: { name: file.name, kind, order_key: order }, signal: controller.signal,
          });
          order++;
          assertScope();
          await uploadVersion(batch.projectId, record, file, can("source.edit"), controller.signal);
          versionSaved = true;
          assertScope();
          completed++;
          setUploadProgress({ scope: batch.scope, completed, total: batch.files.length, name: file.name });
        } catch (error) {
          let message = errorMessage(error);
          if (record && !versionSaved && useWorkspace.getState().user?.id === batch.userId) {
            try {
              // A new version increments this revision, so a completed or partially imported page cannot be removed.
              // Cleanup survives cancellation of the upload itself.
              await api(`/files/${record.id}?expected_version=${record.version}`, { method: "DELETE" });
            } catch (cleanupError) {
              if (!(cleanupError instanceof ApiError && [404, 409].includes(cleanupError.status)))
                message += ` 空页面清理未完成，请在文件设置中删除该空页面后重试。${errorMessage(cleanupError)}`;
            }
          }
          if (controller.signal.aborted) throw error;
          failures.push(`${uploadDisplayName(file.name)}：${message}`);
        }
      }
      if (failures.length) throw new Error(`已上传 ${completed} / ${batch.files.length} 个文件。未完成：${failures.join("；")}`);
      return completed;
    },
    onSettled: (_out, _error, batch) => {
      if (batch.scope === currentUploadScope.current) uploadController.current = null;
      if (useWorkspace.getState().user?.id !== batch.userId) return;
      void client.invalidateQueries({ queryKey: ["files", batch.projectId] });
      void client.invalidateQueries({ queryKey: ["progress", batch.projectId] });
      void client.invalidateQueries({ queryKey: ["project-statistics", batch.projectId] });
      if (batch.scope === currentUploadScope.current && input.current) input.current.value = "";
    },
    onSuccess: (n, batch) => {
      if (batch.scope === currentUploadScope.current && useWorkspace.getState().user?.id === batch.userId && useWorkspace.getState().activeTeamId === batch.teamId)
        notice(`${n} 个文件已放进项目。`);
    },
  });
  const uploading = upload.isPending && upload.variables?.scope === uploadScope;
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
        description={detail.project.description}
      />
      <div className="project-detail-strip">
        <span>
          {language(detail.project_set?.source_language || detail.project.source_language)}
          <ArrowRight size={14} />
          <span>{language(detail.project_set?.target_language || target?.language_code || "")}</span>
        </span>
        <div>
          <span>
            已填写{" "}
            <strong>
              {p?.translated_count ?? "—"} / {p?.required_count ?? "—"}
            </strong>
          </span>
          <ProgressBar
            value={p?.translated_count || 0}
            total={p?.required_count || 0}
          />
          <span>
            <Check size={13} />
            {p?.selected_count ?? "—"} 已选定
          </span>
        </div>
      </div>
      {!target && (
        <div className="help-note">
          目标语言尚未就绪，请检查项目集设置。
        </div>
      )}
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
          <Link to="/projects/$projectId/settings" params={{projectId}}
            className="button button-outline button-md"><ChartNoAxesCombined size={16}/>概况</Link>
          {can("file.edit") && (
            <>
              <Tooltip text="可一次选择多个文件上传"><Button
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
                  if (!archived && !uploading && can("file.edit") && !files.isPending && !files.isError && e.target.files?.length) upload.mutate({ files: sortUploadFiles(e.target.files), scope: uploadScope, projectId, userId, teamId });
                }}
                aria-label="选择上传文件"
              />
            </>
          )}
          {can("file.read") || can("file.export") ? <Link to="/projects/$projectId/exports" params={{ projectId }} className="button button-outline button-md">
            <Download size={16}/>导出
          </Link> : <Button variant="outline" size="md" disabled><Download size={16}/>导出</Button>}
          {(can("source.edit") || can("translation.edit") || can("project.manage")) && <Button
            variant={hasUnsaved ? "default" : "outline"} size="md" busy={saveAll.isPending}
            disabled={archived || !hasUnsaved || !workspace.draftHydrationReady}
            onClick={() => {
              if (saveAll.isPending) return;
              setSaveAllReport(null);
              // Capture every page before starting the first request; later typing is for the next save.
              const pages = pendingPages(useWorkspace.getState(), userId, teamId, projectId)
                .map(page => capturePageSave(client, page));
              const terms = captureProjectTermSave(client, { userId, teamId, projectId });
              if (pages.length || terms.terms.length) saveAll.mutate({ scope: uploadScope, pages, terms });
            }}><Save size={16} />保存全部{hasUnsaved && <span className="save-all-count">
              {[dirtyPages.length ? `${dirtyPages.length} 页` : "", pendingTerms ? `${pendingTerms} 个术语` : ""].filter(Boolean).join(" + ")}
            </span>}</Button>}
          {!archived && <ProjectAutomation key={uploadScope} projectId={projectId} targetId={target?.id || ""} permissions={permissions}
            hasImages={orderedFiles.some(file => file.kind === "image" && !!file.active_version_id)} ready={!files.isPending && !files.isError}/>}
        </div>
        <SearchField label="搜索页面" value={search} onValueChange={setSearch}/>
      </div>
      {saveAllReport?.scope === uploadScope && <div className="save-all-report" role="status">
        <p>{saveAllReport.message}</p>
        {saveAllReport.failures.length > 0 && <ul>{saveAllReport.failures.map(failure => <li key={failure.fileId || "project-terms"}>
          {failure.fileId ? <Link to="/projects/$projectId/files/$fileId" params={{ projectId, fileId: failure.fileId }}>{failure.name}</Link> : failure.name}：{failure.message}
        </li>)}</ul>}
      </div>}
      {uploading && uploadProgress?.scope === uploadScope && <p className="muted small" role="status">
        正在上传 {uploadProgress.completed} / {uploadProgress.total} · {uploadDisplayName(uploadProgress.name)}
      </p>}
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
              unsaved={dirtyFileIds.has(f.id)}
              onOpen={() => {
                void navigate({
                  to: "/projects/$projectId/files/$fileId",
                  params: { projectId, fileId: f.id },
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
            <FileListRow key={f.id} file={f} number={pageNumbers.get(f.id)!} targetId={target?.id}
              unsaved={dirtyFileIds.has(f.id)}
              onOpen={() => void navigate({ to: "/projects/$projectId/files/$fileId", params: { projectId, fileId: f.id } })}
              onManage={can("file.edit") ? () => setFileSelection({ file: f, scope: uploadScope }) : undefined} />
          ))}
        </div>
      )}
      <TasksPanel projectId={projectId} />
      {selectedFile && <FileManagement key={`${uploadScope}:${selectedFile.id}`}
        file={files.data?.find(file => file.id === selectedFile.id) || selectedFile}
        projectFiles={files.data || []}
        editable={can("file.edit")}
        renamable={!archived}
        onClose={() => setFileSelection(null)} onRefresh={() => files.refetch()}
        onChanged={() => Promise.all([
          client.invalidateQueries({ queryKey: ["files", projectId] }),
          client.invalidateQueries({ queryKey: ["file", selectedFile.id] }),
          client.invalidateQueries({ queryKey: ["progress", projectId] }),
          client.invalidateQueries({ queryKey: ["project-terms", projectId] }),
        ])} />}
    </div>
  );
}

function FileListRow({ file, number, targetId, onOpen, onManage, unsaved }: {
  file: ProjectFile;
  number: number;
  targetId?: string;
  onOpen: () => void;
  onManage?: () => void;
  unsaved?: boolean;
}) {
  const progress = useQuery({
    queryKey: ["progress", file.project_id, targetId, file.id],
    queryFn: ({ signal }) => api<Progress>(`/projects/${file.project_id}/progress?target_id=${targetId}&scope_file_id=${file.id}`, { signal }),
    enabled: !!targetId && !!file.active_version_id && ["image", "text"].includes(file.kind),
  });
  const value = progress.data,
    unread = progress.isError ? "未能读取" : "—";
  return <div className="file-table-row" role="row">
    <span className="file-page-number" role="cell">{String(number).padStart(2, "0")}</span>
    <span className="file-name-cell" role="cell"><button className="file-name" onClick={onOpen} title={file.display_name}>{file.display_name}</button></span>
    <span className={`file-progress${value?.pending_recognition_count ? " file-progress-pending" : ""}`} role="cell">
      {value?.pending_recognition_count ? "待识别" : value ? `${value.translated_count} / ${value.required_count}` : unread}
    </span>
    <span className="file-progress" role="cell">{value ? `${value.selected_count} / ${value.required_count}` : unread}</span>
    <span className="file-actions" role="cell">{unsaved && <DraftIndicator name={file.display_name} />}{onManage && <Button variant="ghost" size="icon" aria-label={`管理 ${file.display_name}`} onClick={onManage}><MoreHorizontal size={17} /></Button>}</span>
  </div>;
}

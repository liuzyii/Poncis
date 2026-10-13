import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
} from "react";
import { useNavigate, useParams } from "@tanstack/react-router";
import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ChevronLeft,
  ChevronRight,
  Download,
  FileText,
  History,
  ImageOff,
  Maximize,
  Plus,
  Save,
  X,
  ZoomIn,
  ZoomOut,
} from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import { useCollaboration, useFiles, useProject } from "../lib/queries";
import { visibleProjectFiles } from "../lib/page-order";
import { sourceDraftKey, useWorkspace } from "../lib/store";
import { useAssetURL } from "../lib/asset-url";
import { capturePageSave, captureProjectTermSave, pageDraftCount, projectPageSources, savePageSnapshot, saveTermSnapshot,
  PageSaveError, type PageSaveSnapshot, type TermSaveSnapshot } from "../lib/page-drafts";
import { automationRows, editAutomationItem, usePageAutomation } from "../lib/automation-drafts";
import { AutomationDraftCard } from "../components/automation-draft-card";
import { shiftedSourceVersions } from "../lib/source-order";
import type {
  FileDetail,
  FileVersion,
  Progress,
  SignedURL,
  Source,
  Task,
} from "../lib/types";
import {
  Button,
  Empty,
  ErrorNotice,
  IconButton,
  Loading,
  useNotice,
} from "../components/ui";
import { PrefillButton, TasksPanel } from "../components/tasks";
import { ComicTools } from "../components/comic-tools";
import { Marker } from "../components/marker";
import { TranslationCard, type EditorStage } from "../components/translation-editor";
import { ClearPageSources } from "../components/clear-page-sources";
import { NewSourceDialog } from "../components/new-source-dialog";
import { TermsPanel } from "../components/term-tables";
import { TextCheckProvider, TextCheckActions } from "../components/text-check";
import { BackLink } from "../components/back";
import { Select } from "../components/select";

interface EditorSaveSnapshot extends PageSaveSnapshot { projectTerms: TermSaveSnapshot }

export function EditorPage() {
  const { projectId, fileId } = useParams({ strict: false }) as {
      projectId: string;
      fileId: string;
    },
    project = useProject(projectId),
    files = useFiles(projectId),
    client = useQueryClient(),
    navigate = useNavigate(),
    notice = useNotice();
  const connected = useCollaboration(projectId);
  const [viewVersion, setViewVersion] = useState(""),
    [addMode, setAddMode] = useState(false),
    [sourceInput, setSourceInput] = useState<Partial<Source> | null>(null),
    [visible, setVisible] = useState(50),
    [pendingLocation, setPendingLocation] = useState<string | null>(null),
    [stage, setStage] = useState<EditorStage>("translation"),
    [termWord, setTermWord] = useState("");
  const insertTerm = useRef<((text: string) => boolean) | null>(null);
  const drafts = useWorkspace((s) => s.drafts),
    userId = useWorkspace((s) => s.user?.id || ""),
    identityVersion = useWorkspace((s) => s.identityVersion),
    teamId = useWorkspace((s) => s.activeTeamId),
    selected = useWorkspace((s) => s.selectedSource),
    zoom = useWorkspace((s) => s.zoom),
    setZoom = useWorkspace((s) => s.setZoom);
  const workspaceElement = useRef<HTMLDivElement>(null),
    canvasElement = useRef<HTMLDivElement>(null);
  const [pageRatio, setPageRatio] = useState(2 / 3),
    [canvasSize, setCanvasSize] = useState({ width: 0, height: 0, paddingX: 0, wide: false });
  const file = useQuery({
    queryKey: ["file", fileId],
    queryFn: ({ signal }) => api<FileDetail>(`/files/${fileId}`, { signal }),
  });
  const fileMatchesProject = file.data?.file.project_id === projectId;
  const historical =
    !!viewVersion && viewVersion !== file.data?.file.active_version_id;
  const old = useQuery({
    queryKey: ["version", viewVersion],
    queryFn: ({ signal }) =>
      api<{ version: FileVersion; sources: Source[] }>(
        `/file-versions/${viewVersion}`,
        { signal },
      ),
    enabled: historical && fileMatchesProject,
  });
  const target =
      project.data?.targets[0],
    version = historical
      ? old.data?.version
      : file.data?.versions.find(
          (v) => v.id === file.data?.file.active_version_id,
        ),
    sources = ((historical ? old.data?.sources : file.data?.sources) || []).filter(s => !s.archived),
    permissions = project.data?.permissions || [],
    can = (p: string) => permissions.includes(p),
    archived = project.data?.project.status === "archived",
    editable = !historical && !archived;
  const editorScope = [identityVersion, userId, teamId, projectId, fileId, version?.id || ""].join(":"),
    currentEditorScope = useRef(editorScope);
  currentEditorScope.current = editorScope;
  useEffect(() => {
    currentEditorScope.current = editorScope;
    return () => {
      if (currentEditorScope.current === editorScope) currentEditorScope.current = "";
    };
  }, [editorScope]);
  const automation=usePageAutomation(projectId,fileId,version?.id||"",version?.source_set_version||0,target?.id||"",editable&&fileMatchesProject),
    automaticRows=automationRows(automation,sources,target?.id||"",userId,client),
    displayedSources=projectPageSources(sources,automaticRows,drafts,userId);
  const termDrafts = useWorkspace(state=>state.termDrafts);
  const pageScope = { userId, teamId, projectId, fileId, versionId: version?.id || "", targetId: target?.id || "", sourceIds: displayedSources.map(source => source.id) };
  useEffect(() => {
    if (userId && teamId && version && fileMatchesProject) useWorkspace.getState().registerPage(pageScope);
  }, [userId, teamId, projectId, fileId, version?.id, target?.id, pageScope.sourceIds.join(":"), fileMatchesProject]);
  const pendingProjectTerms = Object.values(termDrafts).filter(draft => draft.userId === userId && draft.teamId === teamId &&
    draft.projectId === projectId && !draft.fileId).reduce((count, draft) => count + draft.proposals.length, 0);
  const pendingDraftCount = pageDraftCount(pageScope) + pendingProjectTerms;
  const individualSaves = useIsMutating({ predicate: mutation => {
    const [kind, sourceId] = mutation.options.mutationKey || [];
    return ["save-source", "save-translation"].includes(String(kind)) && sources.some(source => source.id === sourceId);
  }});
  const pageCommands = useIsMutating({ predicate: mutation => {
    const [kind, versionId] = mutation.options.mutationKey || [];
    return ["add-source", "clear-sources"].includes(String(kind)) && versionId === version?.id;
  }});
  const pageWrites = useIsMutating({ predicate: mutation => {
    const [kind, versionId] = mutation.options.mutationKey || [];
    const matches = (snapshot?: PageSaveSnapshot) => snapshot?.identityVersion === identityVersion &&
      snapshot.scope.userId === userId && snapshot.scope.teamId === teamId && snapshot.scope.projectId === projectId &&
      snapshot.scope.fileId === fileId && snapshot.scope.versionId === version?.id;
    if (kind === "save-page") return matches(mutation.state.variables as PageSaveSnapshot | undefined);
    if (kind === "save-project-pages") return !!(mutation.state.variables as { pages?: PageSaveSnapshot[] } | undefined)?.pages?.some(matches);
    return ["add-source", "clear-sources"].includes(String(kind)) && versionId === version?.id;
  }});
  useEffect(() => { insertTerm.current = null; setTermWord(""); }, [fileId, target?.id, historical, stage]);
  const progress = useQuery({
    queryKey: ["progress", projectId, target?.id, fileId],
    queryFn: () =>
      api<Progress>(
        `/projects/${projectId}/progress?target_id=${target?.id}&scope_file_id=${fileId}`,
      ),
    enabled: !!target && fileMatchesProject,
  });
  const image = useAssetURL(version?.asset_id || undefined, "original", fileMatchesProject && file.data?.file.kind === "image");
  useLayoutEffect(() => {
    const workspace = workspaceElement.current, canvas = canvasElement.current;
    if (!workspace || !canvas) return;
    const measure = () => {
      const style = getComputedStyle(canvas);
      const toolsWidth = Math.max(0, (canvas.parentElement?.clientWidth || canvas.clientWidth) - canvas.clientWidth);
      const paddingX = (Number.parseFloat(style.paddingLeft) || 0) + (Number.parseFloat(style.paddingRight) || 0) + toolsWidth;
      const paddingY = (Number.parseFloat(style.paddingTop) || 0) + (Number.parseFloat(style.paddingBottom) || 0);
      const next = { width: workspace.clientWidth, height: Math.max(0, canvas.clientHeight - paddingY), paddingX, wide: window.matchMedia("(min-width: 1191px)").matches };
      setCanvasSize(old => old.width === next.width && old.height === next.height && old.paddingX === next.paddingX && old.wide === next.wide ? old : next);
    };
    const observer = new ResizeObserver(measure);
    observer.observe(workspace);
    observer.observe(canvas);
    measure();
    return () => observer.disconnect();
  }, [fileId, !!file.data, !!project.data]);
  useEffect(() => setPageRatio(2 / 3), [version?.asset_id]);
  const translationWidth = Math.min(520, Math.max(340, canvasSize.width * 0.31));
  const availablePageWidth = canvasSize.wide
    ? canvasSize.width - translationWidth - 300 - canvasSize.paddingX
    : canvasSize.width * (window.innerWidth <= 540 ? 1 : 0.52) - canvasSize.paddingX;
  const fittedPageWidth = canvasSize.width
    ? Math.max(160, Math.min(Math.max(160, canvasSize.height) * pageRatio, availablePageWidth))
    : 540;
  useEffect(() => {
    setViewVersion("");
    setVisible(50);
    setPendingLocation(null);
    setSourceInput(null);
    setAddMode(false);
    useWorkspace.getState().selectSource(null);
  }, [fileId]);
  useEffect(() => {
    const index = sources.findIndex((s) => s.id === selected);
    if (index >= visible) { setVisible(index + 1); return; }
    if (pendingLocation && pendingLocation === selected && index >= 0) {
      document.getElementById(`source-${pendingLocation}`)?.scrollIntoView({ behavior: "smooth", block: "nearest" });
      setPendingLocation(null);
    } else if (pendingLocation) setPendingLocation(null);
  }, [selected, sources, visible, pendingLocation]);
  const locateSource = (sourceId: string) => {
    useWorkspace.getState().selectSource(sourceId);
    setPendingLocation(sourceId);
  };
  const refreshPage = (pageId: string, ownerId: string) => Promise.all([
    client.invalidateQueries({ queryKey: ["file", pageId] }),
    client.invalidateQueries({ queryKey: ["files", ownerId] }),
    client.invalidateQueries({ queryKey: ["progress", ownerId] }),
  ]);
  const refresh = () => refreshPage(fileId, projectId);
  const sourceSaved = async (updated: Source, before = sources) => {
    const reordered = !before.some(source => source.id === updated.id) ||
      before.find(source => source.id === updated.id)?.order_key !== updated.order_key;
    client.setQueryData<FileDetail>(["file", fileId], detail => detail && ({
      ...detail,
      // Sibling positions and revisions come from the authoritative page refresh.
      sources: detail.sources.filter(s => s.id !== updated.id || !updated.archived)
        .map(s => s.id === updated.id && s.version <= updated.version ? updated : s),
    }));
    await Promise.all([
      refresh(),
      client.invalidateQueries({ queryKey: ["translations", updated.id] }),
      client.invalidateQueries({ queryKey: ["source-history", updated.id] }),
      client.invalidateQueries({ queryKey: ["project-terms", projectId] }),
    ]);
    if (!reordered || currentEditorScope.current !== editorScope) return;
    const after = client.getQueryData<FileDetail>(["file", fileId])?.sources || [];
    // A position shift caused by our own accepted write does not invalidate a peer text draft.
    // Extra revisions or any peer content/marker change still require conflict resolution.
    for (const [id, revision] of shiftedSourceVersions(before, after, updated)) {
      const state = useWorkspace.getState(), key = sourceDraftKey(id, userId), draft = state.drafts[key];
      if (draft && draft.baseVersion === before.find(source => source.id === id)?.version)
        state.setDraft(key, { ...draft, baseVersion: revision });
    }
  };
  const activate = useMutation({
    mutationFn: (sent: { scope: string; userId: string; fileId: string; projectId: string; versionId: string; expectedVersion: number }) =>
      api(`/files/${sent.fileId}/active-version`, {
        method: "PUT",
        body: {
          version_id: sent.versionId,
          expected_version: sent.expectedVersion,
        },
      }),
    onSuccess: (_out, sent) => {
      if (useWorkspace.getState().user?.id !== sent.userId) return;
      void refreshPage(sent.fileId, sent.projectId);
      if (currentEditorScope.current !== sent.scope) return;
      setViewVersion("");
      notice("已切换当前原稿。");
    },
  });
  const savePage = useMutation({
    mutationKey: ["save-page", editorScope],
    mutationFn: async (snapshot: EditorSaveSnapshot) => {
      const page = await savePageSnapshot(client, snapshot);
      try {
        const terms = await saveTermSnapshot(client, snapshot.projectTerms);
        return { saved: page.saved + terms.saved, remaining: page.remaining + terms.remaining, conflicts: [...page.conflicts, ...terms.conflicts] };
      } catch (error) {
        throw new PageSaveError(page.saved + (error instanceof PageSaveError ? error.saved : 0), error instanceof PageSaveError ? error.cause : error);
      }
    },
    onSuccess: (result, snapshot) => {
      if (currentEditorScope.current !== [snapshot.identityVersion, snapshot.scope.userId, snapshot.scope.teamId, snapshot.scope.projectId, snapshot.scope.fileId, snapshot.scope.versionId].join(":")) return;
      if (result.conflicts.length) notice(`已保存 ${result.saved} 项；${result.conflicts.length} 个术语候选与既有术语冲突，仍保留待处理。`);
      else if (result.remaining) notice("本次提交已保存，继续输入的修改仍待保存。");
      else notice("本次修改已保存。");
    },
  });
  const discardAutomation=useMutation({mutationFn:async(sent:{scope:string})=>{
    for(const [key,draft] of automation){
      const receipt=await api<Task>(`/${draft.kind}-tasks/${draft.task.id}/cancel`,{method:"POST",body:{}});
      if(currentEditorScope.current!==sent.scope)return;
      client.setQueryData(["task",draft.kind,draft.task.id],receipt);useWorkspace.getState().setAutomationDraft(key,null);
    }
  },onError:error=>notice(errorMessage(error))});
  useEffect(() => { savePage.reset(); }, [editorScope, savePage.reset]);
  useEffect(() => { activate.reset(); }, [editorScope, activate.reset]);
  const siblings =
      visibleProjectFiles(files.data || [])
        .filter(
          (f) =>
            !!f.active_version_id && ["image", "text"].includes(f.kind),
        ),
    index = siblings.findIndex((f) => f.id === fileId);
  const go = (delta: number) => {
    const next = siblings[index + delta];
    if (next)
      void navigate({
        to: "/projects/$projectId/files/$fileId",
        params: { projectId, fileId: next.id },
      });
  };
  if (project.isPending || file.isPending) return <Loading />;
  if (!project.data || !file.data || [project.error, file.error].some(error => error instanceof ApiError && [401, 403, 404].includes(error.status)))
    return (
      <div className="page">
        <ErrorNotice
          error={project.error || file.error}
          retry={() => {
            void file.refetch();
            void project.refetch();
          }}
        />
      </div>
    );
  if (!fileMatchesProject) return <div className="page"><ErrorNotice error={new ApiError(404, "not_found", "该文件不属于当前项目。")}/></div>;
  const p = progress.data,
    kind = file.data.file.kind;
  const discoveredEmptyImage = kind === "image" && !!version?.asset_id &&
    !historical && !sources.length && p?.pending_recognition_count === 0;
  if (kind === "attachment")
    return <AttachmentView projectId={projectId} detail={file.data} />;
  const hasSavedOriginal = sources.some(source => !source.archived && source.requirement === "required" && source.content.trim());
  const translationActions = ((editable && can("translation.prefill")) || can("translation.edit")) && (
    can("translation.edit") ? <TextCheckActions>
      {editable && can("translation.prefill") && <PrefillButton projectId={projectId} targetId={target?.id || ""}
        fileId={fileId} disabled={version?.no_text || !target || !hasSavedOriginal} label="自动翻译" size="md" existingSourcesOnly
        disabledReason={!hasSavedOriginal ? "当前页还没有已保存的原文，请先提取或填写原文并保存。" : undefined} />}
    </TextCheckActions> : <PrefillButton projectId={projectId} targetId={target?.id || ""} fileId={fileId}
      disabled={version?.no_text || !target || !hasSavedOriginal} label="自动翻译" size="md" existingSourcesOnly
      disabledReason={!hasSavedOriginal ? "当前页还没有已保存的原文，请先提取或填写原文并保存。" : undefined} />
  );
  return (
    <TextCheckProvider projectId={projectId}
      projectSetId={project.data.project.project_set_id || project.data.project_set?.id || ""}
      fileId={fileId} fileVersionId={version?.id || ""} targetId={target?.id || ""}
      sources={sources} editable={editable && !version?.no_text && can("translation.edit")} onLocate={locateSource}>
    <div className="editor-page">
      {historical && (
        <div className="historical-banner">
          <History size={16} />
          <span>正在查看历史原稿，内容只读。</span>
          {!archived && can("file.edit") && (
            <Button
              size="sm"
              variant="outline"
              busy={activate.isPending}
              onClick={() => activate.mutate({ scope: editorScope, userId, fileId, projectId, versionId: viewVersion, expectedVersion: file.data!.file.version })}
            >
              设为当前原稿
            </Button>
          )}
          <ErrorNotice error={activate.error} />
        </div>
      )}
      {!target && (
        <div className="help-note">请在所属项目集的设置中配置目标语言。</div>
      )}
      <div ref={workspaceElement} className={`editor-workspace ${kind === "image" ? "editor-comic" : "editor-text"}`} style={{ "--translation-width": `${translationWidth}px`, "--original-width": `${fittedPageWidth + canvasSize.paddingX}px` } as CSSProperties}>
        <section className="image-pane" aria-label="原稿">
          <header className="pane-heading original-heading">
            <BackLink to="/projects/$projectId" params={{ projectId }} size="sm" className="editor-project-link" aria-label="返回文件目录"
              title={project.data.project.name}>
              {project.data.project.name}
            </BackLink>
            <nav className="page-navigation" aria-label="原稿翻页">
              <IconButton size="icon-lg" tooltip="上一页" onClick={() => go(-1)} disabled={index <= 0}>
                <ChevronLeft size={18} />
              </IconButton>
              <span aria-live="polite"><strong>{index < 0 ? "—" : index + 1}</strong>/{siblings.length}</span>
              <IconButton size="icon-lg" tooltip="下一页" onClick={() => go(1)} disabled={index < 0 || index >= siblings.length - 1}>
                <ChevronRight size={18} />
              </IconButton>
            </nav>
          </header>
          <ErrorNotice error={savePage.error} />
          <div className="original-surface">
            <div ref={canvasElement} className={`canvas-scroll ${addMode ? "placing-marker" : ""}`}>
              {kind === "image" ? (
                image.isPending && version?.asset_id ? (
                  <Loading label="正在展开原稿…" />
                ) : image.data ? (
                  <div
                    className="image-sheet"
                    style={{
                      width: `${fittedPageWidth * zoom / 100}px`,
                      maxWidth: zoom <= 100 ? "100%" : undefined,
                    }}
                    onClick={(e) => {
                      if (!addMode || !editable || !can("source.edit") || pageWrites || savePage.isPending) return;
                      const r = e.currentTarget.getBoundingClientRect();
                      setSourceInput({
                        x: Math.min(
                          1,
                          Math.max(0, (e.clientX - r.left) / r.width),
                        ),
                        y: Math.min(
                          1,
                          Math.max(0, (e.clientY - r.top) / r.height),
                        ),
                        position_type: "inside",
                      });
                      setAddMode(false);
                    }}
                  >
                    <img
                      className="original-image"
                      src={image.data.url}
                      alt={`${file.data.file.display_name} 原稿`}
                      draggable={false}
                      onLoad={(e) => {
                        const img = e.currentTarget;
                        if (img.naturalWidth && img.naturalHeight) setPageRatio(img.naturalWidth / img.naturalHeight);
                      }}
                    />
                    {displayedSources
                      .filter((s) => !s.archived && s.x !== null && s.y !== null)
                      .map((s) => (
                        <Marker
                          key={s.id}
                          source={s}
                          number={
                            displayedSources.findIndex((item) => item.id === s.id) + 1
                          }
                          selected={selected === s.id}
                          editable={
                            editable && can("source.edit") && !pageCommands
                          }
                          onMove={async (x, y) => {
                            const row=automaticRows.find(row=>row.source.id===s.id);
                            if (row?.appliesMarker) editAutomationItem(row, { x, y });
                            else {
                              const state = useWorkspace.getState(), key = sourceDraftKey(s.id, userId), draft = state.drafts[key];
                              state.setDraft(key, { content: draft?.content ?? s.content, baseVersion: draft?.baseVersion ?? s.version,
                                sourceChanges: { ...draft?.sourceChanges, x, y }, sourceOrderInput: draft?.sourceOrderInput });
                            }
                          }}
                        />
                      ))}
                  </div>
                ) : (
                  <div className="image-unavailable">
                    <ImageOff size={40} strokeWidth={1} />
                    <h3>原稿暂时无法打开</h3>
                    <p>
                      {version?.asset_id
                        ? "文件可能尚未核验、已被封禁，或访问暂时失败。"
                        : "当前原稿没有关联图片，可在项目文件设置中更换图片。"}
                    </p>
                    <ErrorNotice error={image.error} />
                    {version?.asset_id && (
                      <Button
                        variant="outline"
                        onClick={() => void image.refetch()}
                      >
                        重试读取
                      </Button>
                    )}
                  </div>
                )
              ) : (
                <div className="text-original">
                  <FileText size={30} />
                  <h3>{file.data.file.display_name}</h3>
                  {displayedSources.map((s, i) => (
                    <p key={s.id}>
                      <span>{i + 1}</span>
                      {s.content || "（空白行）"}
                    </p>
                  ))}
                </div>
              )}
            </div>
            {(kind === "image" || editable && version && (can("source.edit") || can("translation.edit"))) && <div className="canvas-tool-rail">
              {editable && version && (can("source.edit") || can("translation.edit")) && <div className="canvas-controls canvas-edit-controls">
                <div className="original-tools" role="toolbar" aria-label="原稿编辑工具" aria-orientation={window.matchMedia("(max-width: 540px), (max-height: 640px)").matches ? "horizontal" : "vertical"}>
                  {can("source.edit") && <IconButton size="icon-lg" tooltip={addMode ? "取消添加" : "增加条目"}
                    active={addMode} aria-pressed={addMode} disabled={savePage.isPending || !!pageWrites || !!individualSaves}
                    onClick={() => { if (kind === "image") setAddMode(!addMode); else setSourceInput({}); }}>
                    {addMode ? <X size={18}/> : <Plus size={18}/>}
                  </IconButton>}
                  <IconButton size="icon-lg" tooltip="保存修改" busy={savePage.isPending || !!pageWrites}
                    className={pendingDraftCount ? "page-save-pending" : ""}
                    disabled={!pendingDraftCount || !!individualSaves || !!pageWrites || sourceInput !== null}
                    onClick={() => savePage.mutate({ ...capturePageSave(client, pageScope),
                      projectTerms: captureProjectTermSave(client, { userId, teamId, projectId }) })}>
                    <Save size={18}/>
                  </IconButton>
                  {can("source.edit") && <ClearPageSources projectId={projectId} fileId={fileId} version={version} sources={sources}
                    editable={editable && can("source.edit")} disabled={savePage.isPending || !!pageWrites || !!individualSaves || sourceInput !== null}
                    hasEntries={!!sources.length || !!automation.length} onRefresh={refresh} onCleared={() => setAddMode(false)}/>}
                </div>
              </div>}
              {kind === "image" && <div className="canvas-controls canvas-view-controls">
                <div className="original-tools" role="toolbar" aria-label="原稿查看工具" aria-orientation={window.matchMedia("(max-width: 540px), (max-height: 640px)").matches ? "horizontal" : "vertical"}>
                  <IconButton size="icon-lg" aria-label="缩小原稿" tooltip={`缩小原稿 · 当前 ${zoom}%`} disabled={zoom <= 100} onClick={() => setZoom(zoom - 20)}>
                    <ZoomOut size={18}/>
                  </IconButton>
                  <span className="sr-only" aria-label="原稿缩放比例" aria-live="polite">{zoom}%</span>
                  <IconButton size="icon-lg" aria-label="放大原稿" tooltip={`放大原稿 · 当前 ${zoom}%`} disabled={zoom >= 200} onClick={() => setZoom(zoom + 20)}>
                    <ZoomIn size={18}/>
                  </IconButton>
                  <IconButton size="icon-lg" tooltip="适应画布" onClick={() => setZoom(100)}><Maximize size={18}/></IconButton>
                </div>
              </div>}
            </div>}
          </div>
          {file.data.versions.length > 1 ? <Select size="sm" className="original-version" aria-label="查看原稿版本"
              value={viewVersion || file.data.file.active_version_id || ""} onValueChange={setViewVersion}
              options={file.data.versions.map(v => ({ value: v.id,
                label: `原稿 v${v.version_no}${v.id === file.data!.file.active_version_id ? " · 当前" : ""}` }))} /> : null}
        </section>
        <section className="translation-pane" aria-label="翻译与校对">
          <div className="pane-heading">
            <div className="editor-stages" role="tablist" aria-label="编辑环节">
              {([ ["translation", "翻译"], ["proofread", "校对"] ] as const).map(([value, label]) =>
                <button key={value} role="tab" id={`stage-${value}`} aria-selected={stage === value}
                  aria-controls="editor-stage-panel" onClick={() => setStage(value)}>{label}</button>)}
            </div>
            <div className="translation-heading-meta">
            <span className="translation-count">
              <span className="translation-count-label">{stage === "proofread" ? "已校对" : "已翻译"}</span>{" "}
              <strong className="translation-count-value">{(stage === "proofread" ? p?.selected_count : p?.translated_count) ?? "—"}</strong>{" "}
              <span className="translation-count-total">/ {p?.required_count ?? "—"}</span>
            </span>
            <span className={`status-dot ${connected ? "online" : ""}`} aria-label={connected ? "实时协作已连接" : "实时协作未连接"}/>
            </div>
          </div>
          <div id="editor-stage-panel" className="translation-scroll" role="tabpanel" aria-labelledby={`stage-${stage}`}>
            {!!automation.length&&<div className="automation-draft-heading"><p className="stale-note">自动化结果待保存，请检查后点击保存修改。</p>
              <Button size="sm" variant="ghost" busy={discardAutomation.isPending} disabled={savePage.isPending||!!pageWrites} onClick={()=>discardAutomation.mutate({scope:editorScope})}>丢弃本页自动化草稿</Button></div>}
            {kind !== "image" && translationActions && <div className="text-check-inline">{translationActions}</div>}
            {historical && old.isPending ? (
              <Loading />
            ) : !displayedSources.length ? (
              <Empty
                title={discoveredEmptyImage ? "本页未发现可读文字" : "暂无条目"}
                description={discoveredEmptyImage ? "如有遗漏，可重新识别或手动添加。" : kind === "image" ? "使用“标记并提取原文”建立条目，也可以点击原稿手动添加。" : "点击“增加条目”填写原文。"}
              />
            ) : (
              displayedSources
                .slice(0, visible)
                .map((s, i) => {
                  const row=automaticRows.find(row=>row.source.id===s.id);
                  return row?<AutomationDraftCard key={s.id} row={row} number={i+1} targetId={target?.id||""} editable={editable&&can(row.draft.kind==="analysis"?"source.edit":"translation.edit")} sourceEditable={editable&&can("source.edit")}
                    onEditorFocus={insert=>{insertTerm.current=insert;}}/>:(<TranslationCard
                    key={`${s.id}:${target?.id}`}
                    source={sources.find(source => source.id === s.id) || s}
                    number={i + 1}
                    targetId={target?.id || ""}
                    editable={editable}
                    permissions={permissions}
                    stage={stage}
                    fileKind={kind}
                    onSourceSaved={sourceSaved}
                    onRefresh={refresh}
                    onEditorFocus={insert => { insertTerm.current = insert; }}
                    onSourceWord={setTermWord}
                    pageSaving={savePage.isPending||!!pageWrites||!!automation.length}
                  />);
                })
            )}
            {displayedSources.length > visible && (
              <Button
                variant="outline"
                className="full-width"
                onClick={() => setVisible(visible + 50)}
              >
                继续显示 50 个条目
              </Button>
            )}
            {kind !== "image" && <><TermsPanel projectId={projectId} projectSetId={project.data.project.project_set_id} fileId={fileId} versionId={version?.id||""} targetId={target?.id || ""} targetLanguage={target?.language_code || ""} sources={sources} editable={editable} word={termWord} onWordClear={() => setTermWord("")} onInsert={text => { if (!insertTerm.current?.(text)) notice("先点击要填写的译文，再插入术语。"); }}/><TasksPanel projectId={projectId} /></>}
          </div>
        </section>
        {kind === "image" && (
          <aside className="agent-pane" aria-label="自动化操作">
            <h2 className="agent-heading">自动化</h2>
            <div className="agent-scroll">
              {editable && can("source.edit") && can("translation.prefill") && version && (
                <ComicTools projectId={projectId} fileId={fileId} version={version} hasSources={sources.some(s => s.requirement === "required" && !s.archived)} />
              )}
              {translationActions && (
                <div className="agent-section">
                  <h3>文本</h3>
                  {translationActions}
                </div>
              )}
              <TermsPanel projectId={projectId} projectSetId={project.data.project.project_set_id} fileId={fileId} versionId={version?.id||""} targetId={target?.id || ""} targetLanguage={target?.language_code || ""} sources={sources} editable={editable} word={termWord} onWordClear={() => setTermWord("")} onInsert={text => { if (!insertTerm.current?.(text)) notice("先点击要填写的译文，再插入术语。"); }}/>
              <TasksPanel projectId={projectId} />
            </div>
          </aside>
        )}
      </div>
      {version && editable && (
        <NewSourceDialog
          source={sourceInput}
          onClose={() => setSourceInput(null)}
          versionId={version.id}
          fileKind={kind}
          order={sources.length + 1}
          onSaved={sourceSaved}
        />
      )}
    </div>
    </TextCheckProvider>
  );
}
function AttachmentView({
  projectId,
  detail,
}: {
  projectId: string;
  detail: FileDetail;
}) {
  const active = detail.versions.find(
    (v) => v.id === detail.file.active_version_id,
  );
  const download = useMutation({
    mutationFn: async (actorId: string | undefined) => {
      const signed = await api<SignedURL>(
        `/assets/${active?.asset_id}/access?variant=download`,
      );
      if (useWorkspace.getState().user?.id !== actorId) return;
      const link = document.createElement("a");
      link.href = signed.url;
      link.rel = "noopener noreferrer";
      document.body.appendChild(link);
      try { link.click(); } finally { link.remove(); }
    },
  });
  return (
    <div className="page">
      <BackLink
        to="/projects/$projectId"
        params={{ projectId }}
      >
        返回文件目录
      </BackLink>
      <Empty title={detail.file.display_name} description="参考附件供伙伴阅读与下载。">
        <Button
          disabled={!active?.asset_id}
          busy={download.isPending}
          onClick={() => download.mutate(useWorkspace.getState().user?.id)}
        >
          <Download size={16} />
          下载附件
        </Button>
      </Empty>
      <ErrorNotice error={download.error} />
    </div>
  );
}

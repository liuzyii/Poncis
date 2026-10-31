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
  FileText,
  ImageOff,
  Maximize,
  Plus,
  RotateCcw,
  Save,
  X,
  ZoomIn,
  ZoomOut,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { CountPair } from "../components/count-pair";
import { useCollaboration, useFiles, useProject } from "../lib/queries";
import { visiblePages } from "../lib/page-order";
import { roundSourceCoordinate } from "../lib/source-position";
import { draftKey, proofDraftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import { useAssetURL } from "../lib/asset-url";
import { capturePageSave, pageDraftCount, pageDraftSources, projectPageSources, reconcilePageOrderDrafts, restoreSourceDraft, revertEntryDraft, revertPageDrafts, savePageSnapshot, type PageSaveSnapshot } from "../lib/page-drafts";
import { useProjectAutomationDrafts } from "../lib/automation-drafts";
import type {
  PageDetail,
  Progress,
  Source,
} from "../lib/types";
import {
  Button,
  Empty,
  ErrorNotice,
  IconButton,
  Loading,
  useNotice,
} from "../components/ui";
import { PrefillButton } from "../components/tasks";
import { TaskScopeLink } from "../components/task-navigation";
import { ComicTools } from "../components/comic-tools";
import { Marker } from "../components/marker";
import { TermHighlightedText, TranslationCard } from "../components/translation-editor";
import { ClearPageSources } from "../components/clear-page-sources";
import { NewSourceDialog } from "../components/new-source-dialog";
import { TermsPanel } from "../components/term-tables";
import { TextCheckProvider, TextCheckActions } from "../components/text-check";
import { BackLink } from "../components/back";
import { usePageTerms } from "../lib/term-matches";

export function EditorPage() {
  const { projectId, pageId } = useParams({ strict: false }) as {
      projectId: string;
      pageId: string;
    };
  const project = useProject(projectId),
    files = useFiles(projectId),
    client = useQueryClient(),
    navigate = useNavigate(),
    notice = useNotice();
  const connected = useCollaboration(projectId);
  const [addMode, setAddMode] = useState(false),
    [sourceInput, setSourceInput] = useState<Partial<Source> | null>(null),
    [visible, setVisible] = useState(50),
    [pendingLocation, setPendingLocation] = useState<string | null>(null);
  const [mobileView, setMobileView] = useState<"original" | "edit" | "tools">("edit");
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
    queryKey: ["page", pageId],
    queryFn: ({ signal }) => api<PageDetail>(`/pages/${pageId}`, { signal }),
  });
  useEffect(()=>{if(file.data?.page.kind!=="image")setMobileView("edit");},[file.data?.page.kind]);
  const fileMatchesProject = file.data?.page.project_id === projectId;
  const targetLanguage = project.data?.project_set?.target_language,
    sources = file.data?.sources || [],
    permissions = project.data?.permissions || [],
    can = (p: string) => permissions.includes(p),
    archived = project.data?.project.status === "archived",
    editable = !archived,
    canEditPage = editable && (can("source.edit") || can("translation.edit") || can("translation.select"));
  const editorScope = [identityVersion, userId, teamId, projectId, pageId].join(":"),
    currentEditorScope = useRef(editorScope);
  currentEditorScope.current = editorScope;
  useEffect(() => {
    currentEditorScope.current = editorScope;
    return () => {
      if (currentEditorScope.current === editorScope) currentEditorScope.current = "";
    };
  }, [editorScope]);
  useProjectAutomationDrafts(editable&&fileMatchesProject?projectId:"");
  const displayedSources=projectPageSources(sources,drafts,userId,pageId);
  const allSources = pageDraftSources(sources, drafts, userId, pageId),
    removedSources = allSources.filter(source => drafts[sourceDraftKey(source.id, userId)]?.deleted);
  const pageTerms = usePageTerms(projectId, displayedSources, fileMatchesProject && project.data?.project.team_id === teamId && !project.error && !file.error);
  const pageScope = { userId, teamId, projectId, pageId: pageId, sourceIds: allSources.map(source => source.id) };
  useEffect(() => {
    if (userId && teamId && file.data && fileMatchesProject) useWorkspace.getState().registerPage(pageScope);
  }, [userId, teamId, projectId, pageId, file.data?.page.id, pageScope.sourceIds.join(":"), fileMatchesProject]);
  const pendingDraftCount = pageDraftCount(pageScope);
  const matchesPageSave = (snapshot?: Pick<PageSaveSnapshot, "scope" | "identityVersion">) => snapshot?.identityVersion === identityVersion &&
    snapshot.scope.userId === userId && snapshot.scope.teamId === teamId && snapshot.scope.projectId === projectId &&
    snapshot.scope.pageId === pageId;
  const pageWrites = useIsMutating({ predicate: mutation => {
    const kind = mutation.options.mutationKey?.[0];
    if (["save-page", "revert-entry"].includes(String(kind))) return matchesPageSave(mutation.state.variables as PageSaveSnapshot | undefined);
    if (kind === "save-project-pages") return !!(mutation.state.variables as { pages?: PageSaveSnapshot[] } | undefined)?.pages?.some(matchesPageSave);
    return false;
  }});
  const progress = useQuery({
    queryKey: ["progress", projectId, pageId],
    queryFn: () =>
      api<Progress>(
        `/projects/${projectId}/progress?scope_page_id=${pageId}`,
      ),
    enabled: fileMatchesProject,
  });
  const image = useAssetURL(file.data?.page.asset_id || undefined, "original", fileMatchesProject && file.data?.page.kind === "image");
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
  }, [pageId, !!file.data, !!project.data]);
  useEffect(() => setPageRatio(2 / 3), [file.data?.page.asset_id]);
  const translationWidth = Math.min(520, Math.max(340, canvasSize.width * 0.31));
  const automationWidth = 320;
  const availablePageWidth = canvasSize.wide
    ? canvasSize.width - translationWidth - automationWidth - canvasSize.paddingX
    : canvasSize.width * (window.innerWidth <= 540 ? 1 : 0.52) - canvasSize.paddingX;
  const fittedPageWidth = canvasSize.width
    ? Math.max(160, Math.min(Math.max(160, canvasSize.height) * pageRatio, availablePageWidth))
    : 540;
  useEffect(() => {
    setVisible(50);
    setPendingLocation(null);
    setSourceInput(null);
    setAddMode(false);
    useWorkspace.getState().selectSource(null);
  }, [pageId]);
  useLayoutEffect(() => {
    const index = displayedSources.findIndex((s) => s.id === selected);
    if (index >= visible) { setVisible(index + 1); return; }
    if (!pendingLocation) return;
    if (pendingLocation !== selected || index < 0) { setPendingLocation(null); return; }
    // The first frame lets ResizeObserver fit textareas after their hidden pane opens.
    // Locate in the next frame, once the resulting document scroll range is available.
    let frame=requestAnimationFrame(()=>{
      frame=requestAnimationFrame(()=>{
        const original=mobileView==="original";
        document.getElementById(`${original?"marker":"source"}-${pendingLocation}`)?.scrollIntoView({ behavior: "instant", block: original?"nearest":"start", inline: "nearest" });
        setPendingLocation(null);
      });
    });
    return ()=>cancelAnimationFrame(frame);
  }, [selected, displayedSources, visible, pendingLocation, mobileView]);
  const locateSource = (sourceId: string) => {
    setMobileView("edit");
    useWorkspace.getState().selectSource(sourceId);
    setPendingLocation(sourceId);
  };
  const locateOriginal = (sourceId: string) => {
    useWorkspace.getState().selectSource(sourceId);
    setMobileView("original");
    setPendingLocation(sourceId);
  };
  const sourceAdded = (source: Source) => {
    const state = useWorkspace.getState();
    state.setDraft(sourceDraftKey(source.id, userId), {
      content: source.raw, newSource: source, sourceOrderInput: String(source.order),
    });
    useWorkspace.setState({ drafts: reconcilePageOrderDrafts(sources, useWorkspace.getState().drafts, userId, pageId) });
    state.selectSource(source.id);
  };
  const savePage = useMutation({
    mutationKey: ["save-page", editorScope],
    mutationFn: (snapshot: PageSaveSnapshot) => savePageSnapshot(client, snapshot),
    onSuccess: (result, snapshot) => {
      if (currentEditorScope.current !== [snapshot.identityVersion, snapshot.scope.userId, snapshot.scope.teamId, snapshot.scope.projectId, snapshot.scope.pageId].join(":")) return;
      if (result.remaining) notice("本次提交已保存，继续输入的修改仍待保存。");
      else notice("本次修改已保存。");
    },
  });
  useEffect(() => { savePage.reset(); }, [editorScope, savePage.reset]);
  const revertPageDisabled = !pendingDraftCount || savePage.isPending || !!pageWrites || sourceInput !== null;
  const revertPage = () => {
    if (revertPageDisabled) return;
    revertPageDrafts(pageScope);
    savePage.reset();
    setAddMode(false);
    notice("已撤销本页未保存的修改。");
  };
  const siblings = visiblePages(files.data || []),
    index = siblings.findIndex((f) => f.id === pageId);
  const go = (delta: number) => {
    const next = siblings[index + delta];
    if (next)
      void navigate({
        to: "/projects/$projectId/pages/$pageId",
        params: { projectId, pageId: next.id },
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
    currentFile = file.data.page,
    kind = currentFile.kind;
  const hasOriginal = displayedSources.some(source => !!source.raw.trim());
  const canCheckText = can("translation.edit") || can("translation.select");
  const translationActions = ((editable && can("translation.prefill")) || canCheckText) && (
    canCheckText ? <TextCheckActions>
      {editable && can("translation.prefill") && <PrefillButton projectId={projectId} pageId={pageId} disabled={!hasOriginal} label="自动翻译" size="md"
        disabledReason={!hasOriginal ? "请先填写或提取本页原文。" : undefined} />}
    </TextCheckActions> : <PrefillButton projectId={projectId} pageId={pageId}
      disabled={!hasOriginal} label="自动翻译" size="md"
      disabledReason={!hasOriginal ? "请先填写或提取本页原文。" : undefined} />
  );
  const pageContext=(label:string)=><>
    <BackLink to="/projects/$projectId" params={{projectId}} size="sm" className="editor-project-link" aria-label="返回文件目录">{project.data.project.name}</BackLink>
    <nav className="page-navigation" aria-label={label}>
      <IconButton size="icon-lg" tooltip="上一页" onClick={()=>go(-1)} disabled={index<=0}><ChevronLeft size={18}/></IconButton>
      <span aria-live="polite"><CountPair label="原稿页码" value={index < 0 ? undefined : index + 1} total={siblings.length}
        valueText={index < 0 ? "正在读取页码" : `第 ${index + 1} 页，共 ${siblings.length} 页`}/></span>
      <IconButton size="icon-lg" tooltip="下一页" onClick={()=>go(1)} disabled={index<0||index>=siblings.length-1}><ChevronRight size={18}/></IconButton>
    </nav>
  </>;
  return (
    <TextCheckProvider projectId={projectId}
      projectSetId={project.data.project.project_set_id || project.data.project_set?.id || ""}
      pageId={pageId} pageKind={kind}
      sources={sources} visibleSources={displayedSources} editable={editable && canCheckText} onLocate={locateSource}>
    <div className="editor-page" data-mobile-view={mobileView}>
      <div className="editor-mobile-toolbar">
        <div className="editor-mobile-context">{pageContext("移动原稿翻页")}</div>
        <div className="editor-mobile-actions">
        <nav aria-label="工作台视图">
          {([["original", "原稿"], ["edit", "编辑"], ["tools", "工具"]] as const).filter(([value])=>kind==="image"||value!=="tools").map(([value, label]) =>
            <button key={value} type="button" aria-pressed={mobileView === value} onClick={() => {setPendingLocation(null);setMobileView(value);}}>{label}</button>)}
        </nav>
        {canEditPage && <>
        <Button variant={pendingDraftCount ? "primary" : "outline"} size="sm" className="editor-mobile-save"
          busy={savePage.isPending || !!pageWrites} disabled={!pendingDraftCount || !!pageWrites || sourceInput !== null}
          onClick={() => savePage.mutate(capturePageSave(pageScope))}><Save size={16}/>保存本页</Button>
        <IconButton tooltip="撤销本页修改" disabled={revertPageDisabled} onClick={revertPage}><RotateCcw size={18}/></IconButton>
        </>}
        </div>
      </div>
      <ErrorNotice error={savePage.error}/>
      <div ref={workspaceElement} className={`editor-workspace ${kind === "image" ? "editor-comic" : "editor-text"}`} style={{ "--translation-width": `${translationWidth}px`, "--automation-width": `${automationWidth}px` } as CSSProperties}>
        <section className="image-pane" aria-label="原稿">
          <header className="pane-heading original-heading">
            {pageContext("原稿翻页")}
          </header>
          <div className="original-surface">
            <div ref={canvasElement} className={`canvas-scroll ${addMode ? "placing-marker" : ""}`}>
              {kind === "image" ? (
                image.isPending && currentFile.asset_id ? (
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
                        x: roundSourceCoordinate(Math.min(1, Math.max(0, (e.clientX - r.left) / r.width))),
                        y: roundSourceCoordinate(Math.min(1, Math.max(0, (e.clientY - r.top) / r.height))),
                        position_type: "inside",
                      });
                      setAddMode(false);
                    }}
                  >
                    <img
                      className="original-image"
                      src={image.data.url}
                      alt={`${file.data.page.display_name} 原稿`}
                      draggable={false}
                      onLoad={(e) => {
                        const img = e.currentTarget;
                        if (img.naturalWidth && img.naturalHeight) setPageRatio(img.naturalWidth / img.naturalHeight);
                      }}
                    />
                    {displayedSources
                      .filter((s) => s.x !== null && s.y !== null)
                      .map((s) => (
                        <Marker
                          key={s.id}
                          source={s}
                          number={
                            s.order
                          }
                          selected={selected === s.id}
                          onSelect={()=>locateSource(s.id)}
                          editable={
                            editable && can("source.edit") && !savePage.isPending && !pageWrites
                          }
                          onMove={async (x, y) => {
                            const state = useWorkspace.getState(), key = sourceDraftKey(s.id, userId), draft = state.drafts[key];
                            state.setDraft(key, { ...draft, content: draft?.content ?? s.raw,
                              sourceChanges: { ...draft?.sourceChanges, x, y }, sourceOrderInput: draft?.sourceOrderInput });
                          }}
                        />
                      ))}
                  </div>
                ) : (
                  <div className="image-unavailable">
                    <ImageOff size={40} strokeWidth={1} />
                    <h3>原稿暂时无法打开</h3>
                    <p>
                      {currentFile.asset_id
                        ? "文件可能尚未核验、已被封禁，或访问暂时失败。"
                        : "当前页面没有关联图片，可在页面设置中更换图片。"}
                    </p>
                    <ErrorNotice error={image.error} />
                    {currentFile.asset_id && (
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
                <div className="text-original" lang={project.data?.project.source_language}>
                  <FileText size={30} />
                  <h3>{file.data.page.display_name}</h3>
                  {displayedSources.map((s) => (
                    <p key={s.id}>
                      <span>{s.order}</span>
                      {s.raw ? <TermHighlightedText text={s.raw} terms={pageTerms.matches} targetLanguage={targetLanguage}/> : "（空白行）"}
                    </p>
                  ))}
                </div>
              )}
            </div>
            {(kind === "image" || canEditPage) && <div className="canvas-tool-rail">
              {canEditPage && <div className="canvas-controls canvas-edit-controls">
                <div className="original-tools" role="toolbar" aria-label="原稿编辑工具" aria-orientation={window.matchMedia("(max-width: 540px), (max-height: 640px)").matches ? "horizontal" : "vertical"}>
                  {can("source.edit") && <IconButton size="icon-lg" tooltip={addMode ? "取消添加" : "增加条目"}
                    active={addMode} aria-pressed={addMode} disabled={savePage.isPending || !!pageWrites}
                    onClick={() => { if (kind === "image") setAddMode(!addMode); else setSourceInput({}); }}>
                    {addMode ? <X size={18}/> : <Plus size={18}/>}
                  </IconButton>}
                  <IconButton size="icon-lg" aria-label="保存本页" tooltip="保存本页" active={pendingDraftCount>0} busy={savePage.isPending || !!pageWrites}
                    className={`page-save-control ${pendingDraftCount ? "page-save-pending" : ""}`}
                    disabled={!pendingDraftCount || !!pageWrites || sourceInput !== null}
                    onClick={() => savePage.mutate(capturePageSave(pageScope))}>
                    <Save size={18}/>
                  </IconButton>
                  <IconButton size="icon-lg" tooltip="撤销本页修改" disabled={revertPageDisabled} onClick={revertPage}>
                    <RotateCcw size={18}/>
                  </IconButton>
                  {can("source.edit") && <ClearPageSources key={editorScope} projectId={projectId} pageId={pageId} sources={displayedSources}
                    editable={editable && can("source.edit")} disabled={savePage.isPending || !!pageWrites || sourceInput !== null}
                    onCleared={() => setAddMode(false)}/>}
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
        </section>
        <section className="translation-pane" aria-label="翻译与校对">
          <div className="pane-heading">
            <div className="translation-heading-meta">
            {([["译文", p?.translated_count], ["校对", p?.proofread_count]] as const).map(([label, count]) =>
              <span className="translation-count" key={label}>
                <span className="translation-count-label">{label}</span>
                <CountPair label={`${label}条目数`} value={count} total={p?.required_count}
                  valueText={count === undefined || !p ? "正在读取计数" : `已${label === "译文" ? "翻译" : "校对"} ${count} 条，共 ${p.required_count} 条`}/>
              </span>)}
            <span className={`status-dot ${connected ? "online" : ""}`} aria-label={connected ? "实时协作已连接" : "实时协作未连接"}/>
            </div>
          </div>
          <div className="translation-scroll" role="region" aria-label="条目正文">
            {kind !== "image" && translationActions && <div className="text-check-inline">{translationActions}</div>}
            {!displayedSources.length ? (
              <Empty
                title="暂无条目"
                description={kind === "image" ? "可手动添加条目，或使用自动化填充。" : "点击“增加条目”填写原文。"}
              />
            ) : (
              displayedSources
                .slice(0, visible)
                .map((s) => {
                  return <TranslationCard
                    sourceLanguage={project.data?.project.source_language}
                    targetLanguage={targetLanguage}
                    matchedTerms={pageTerms.matches}
                    key={s.id}
                    source={sources.find(source => source.id === s.id) || drafts[sourceDraftKey(s.id,userId)]?.newSource || s}
                    persisted={sources.some(source => source.id === s.id)}
                    number={s.order}
                              scope={pageScope}
                    editable={editable}
                    permissions={permissions}
                    fileKind={kind}
                    onDiscard={() => revertEntryDraft(pageScope, s.id, sources)}
                    onSavePage={() => { if (canEditPage && !revertPageDisabled) savePage.mutate(capturePageSave(pageScope)); }}
                    onLocateOriginal={kind==="image"&&s.x!==null&&s.y!==null?()=>locateOriginal(s.id):undefined}
                    pageSaving={savePage.isPending||!!pageWrites}
                  />;
                })
            )}
            {removedSources.length > 0 && <details className="text-check-inline">
              <summary>已删除（{removedSources.length}）</summary>
              {removedSources.map(source => {
                const preview = [
                  { text: drafts[proofDraftKey(source.id, userId)]?.content ?? source.proof?.content, language: targetLanguage },
                  { text: drafts[draftKey(source.id, userId)]?.content ?? source.translation?.content, language: targetLanguage },
                  { text: drafts[sourceDraftKey(source.id, userId)]?.content ?? source.raw, language: project.data?.project.source_language },
                ].find(value => value.text?.trim());
                return <div key={source.id} className="translation-input-actions deleted-source-row">
                  <span className="reading-content" lang={preview?.language}>{preview?.text || "无文本"}</span>
                  <Button variant="ghost" size="dense" disabled={savePage.isPending || !!pageWrites}
                    aria-label={`恢复第 ${source.order} 条`} onClick={() => restoreSourceDraft(pageScope, source.id, sources)}>撤销删除</Button>
                </div>;
              })}
            </details>}
            {displayedSources.length > visible && (
              <Button
                variant="outline"
                className="full-width"
                onClick={() => setVisible(visible + 50)}
              >
                继续显示 50 个条目
              </Button>
            )}
            {kind !== "image" && <><div className="text-page-task-entry"><TaskScopeLink projectSetId={project.data.project.project_set_id||undefined} projectId={projectId} pageId={pageId} label="本页任务" compact/></div><TermsPanel pageTerms={pageTerms} projectId={projectId} projectSetId={project.data.project.project_set_id} sources={displayedSources}/></>}
          </div>
        </section>
        {kind === "image" && (
          <aside className="agent-pane" aria-label="自动化操作">
            <div className="agent-heading-with-task"><h2 className="agent-heading">自动化</h2><TaskScopeLink projectSetId={project.data.project.project_set_id||undefined} projectId={projectId} pageId={pageId} label="本页任务" compact/></div>
            <div className="agent-scroll">
              {editable && can("source.edit") && can("translation.prefill") && (
                <ComicTools projectId={projectId} pageId={pageId} file={currentFile} />
              )}
              {translationActions && (
                <div className="agent-section">
                  <h3>文本</h3>
                  {translationActions}
                </div>
              )}
              <TermsPanel pageTerms={pageTerms} projectId={projectId} projectSetId={project.data.project.project_set_id} sources={displayedSources}/>
            </div>
          </aside>
        )}
      </div>
      {editable && (
        <NewSourceDialog
          sourceLanguage={project.data?.project.source_language}
          source={sourceInput}
          onClose={() => setSourceInput(null)}
          pageId={pageId}
          fileKind={kind}
          order={displayedSources.length + 1}
          onAdded={sourceAdded}
        />
      )}
    </div>
    </TextCheckProvider>
  );
}

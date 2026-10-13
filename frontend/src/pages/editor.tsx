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
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import { useAssetURL } from "../lib/asset-url";
import { saveSourceDraft, saveTranslationDraft } from "../lib/editing-drafts";
import { automationRows, editAutomationItem, usePageAutomation } from "../lib/automation-drafts";
import { AutomationDraftCard } from "../components/automation-draft-card";
import { parseSourceOrder, shiftedSourceVersions } from "../lib/source-order";
import { validateContentLength } from "../lib/text";
import type {
  FileDetail,
  FileVersion,
  Progress,
  SignedURL,
  Source,
  Translation,
  Task,
  TermExtractionResult,
  Term,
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
    displayedSources=sources.map(source=>automaticRows.find(row=>row.source.id===source.id)?.source||source)
      .concat(automaticRows.filter(row=>!sources.some(source=>source.id===row.source.id)).map(row=>row.source));
  const termDrafts=useWorkspace(state=>state.termDrafts),
    pageTerms=Object.values(termDrafts).filter(draft=>draft.userId===userId&&draft.teamId===teamId&&draft.projectId===projectId&&
      (!draft.fileId||(draft.fileId===fileId&&draft.versionId===version?.id)));
  const pendingDraftCount = automation.length+pageTerms.length+(userId ? sources.reduce((count, source) => count +
    Number(!!drafts[sourceDraftKey(source.id, userId)]) +
    Number(!!target && !!drafts[draftKey(source.id, target.id, userId)]), 0) : 0);
  const individualSaves = useIsMutating({ predicate: mutation => {
    const [kind, sourceId] = mutation.options.mutationKey || [];
    return ["save-source", "save-translation"].includes(String(kind)) && sources.some(source => source.id === sourceId);
  }});
  const pageWrites = useIsMutating({ predicate: mutation => {
    const [kind, versionId] = mutation.options.mutationKey || [];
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
      useWorkspace.getState().drafts[sourceDraftKey(updated.id, userId)]?.sourceOrderInput !== undefined;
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
    mutationFn: async (sent: { scope: string; userId: string; targetId: string; fileId: string; projectId: string }) => {
      const pending = structuredClone(useWorkspace.getState().drafts);
      const originals = sources.filter(source => pending[sourceDraftKey(source.id, sent.userId)]);
      const translations = sources.filter(source => pending[draftKey(source.id, sent.targetId, sent.userId)]);
      const unauthorizedAutomation = automation.some(([, draft]) => draft.kind === "analysis" ? !can("source.edit") :
        !can("translation.edit") || (draft.result.items.some(item => !item.source_id) && !can("source.edit")));
      if (unauthorizedAutomation || (pageTerms.length > 0 && !can("project.manage")) || (originals.length && !can("source.edit")) || (translations.length && !can("translation.edit")))
        throw new Error("当前权限无法保存本页的部分修改，请联系团队管理员。");
      // Check the whole form before sending any known-invalid order.
      for (const source of originals) {
        validateContentLength(pending[sourceDraftKey(source.id, sent.userId)].content, "原文");
        const order = pending[sourceDraftKey(source.id, sent.userId)].sourceOrderInput;
        if (order !== undefined && parseSourceOrder(order) === null) throw new Error("条目顺序需为正整数，请先修正。");
      }
      for (const source of translations) validateContentLength(pending[draftKey(source.id, sent.targetId, sent.userId)].content, "译文");
      for (const row of automationRows(automation, sources, sent.targetId, sent.userId, client)) {
        if (row.appliesOriginal) validateContentLength(row.item.content || "", "原文");
        if (row.draft.kind === "prefill") validateContentLength(row.item.translation || "", "译文");
      }
      for(const term of pageTerms.flatMap(draft=>draft.proposals))if(!term.source.trim())throw new Error("术语原文不能为空，请先修正候选。");
      const current = () => currentEditorScope.current === sent.scope;
      const committedOriginals = new Map<string, { source: Source; content: boolean; marker: boolean }>();
      const committedTranslations = new Set<string>();
      for (const [key, generated] of automation) {
        if (!current()) return;
        const latest = useWorkspace.getState().automationDrafts[key];
        if (!latest) continue;
        const entries = Object.entries(useWorkspace.getState().automationDrafts).filter(([candidate]) => automation.some(([owned]) => owned === candidate));
        const beforeSources = client.getQueryData<FileDetail>(["file", sent.fileId])?.sources || sources;
        const rows = automationRows(entries, beforeSources, sent.targetId, sent.userId, client).filter(row => row.key === key);
        const result = { items: rows.map(row => row.item) };
        for (const row of rows) {
          if (row.appliesOriginal) validateContentLength(row.item.content || "", "原文");
          if (generated.kind === "prefill") validateContentLength(row.item.translation || "", "译文");
        }
        for (const row of rows) if (row.appliesOriginal && !row.item.content?.trim())
          throw new Error("自动化原文不能为空，请先修正或丢弃候选。");
        const receipt = await api<Task>(`/${generated.kind}-tasks/${generated.task.id}/apply`, { method: "POST", body: { result } });
        if (!current()) return;
        client.setQueryData(["task", generated.kind, generated.task.id], receipt);
        await refresh();
        if (!current()) return;
        const refreshed = client.getQueryState(["file", sent.fileId]);
        if (refreshed?.status === "error") throw refreshed.error;
        const acknowledged = client.getQueryData<FileDetail>(["file", sent.fileId])?.sources || [];
        const currentDraft = useWorkspace.getState().automationDrafts[key];
        for (const row of rows) {
          const item = row.item, id = receipt.applied_items?.[item.item_key];
          if (!id) continue;
          const source = acknowledged.find(source => source.id === id);
          if (!source) continue;
          const rawSent = latest.result.items.find(value => value.item_key === item.item_key)!;
          const remaining = currentDraft?.result.items.find(value => value.item_key === item.item_key);
          const state = useWorkspace.getState(), originalKey = sourceDraftKey(id, sent.userId), human = state.drafts[originalKey];
          const sourceApplied = row.appliesOriginal || row.appliesMarker;
          if (sourceApplied) {
            committedOriginals.set(id, { source, content: row.appliesOriginal, marker: row.appliesMarker });
            // Only a draft based on our submitted revision may follow our acknowledged revision.
            if (human && human.baseVersion === row.source.version) state.setDraft(originalKey, { ...human, baseVersion: source.version });
            if (remaining && row.appliesOriginal && remaining.content !== rawSent.content)
              state.setDraft(originalKey, { content: remaining.content ?? source.content, baseVersion: source.version,
                sourceChanges: human?.sourceChanges, sourceOrderInput: human?.sourceOrderInput });
            else if (human?.baseVersion === row.source.version && !human.sourceOrderInput && item.content === source.content &&
              Object.entries(human.sourceChanges || {}).every(([field, value]) => source[field as keyof Source] === value))
              state.clearDraft(originalKey, item.content);
            if (remaining && row.appliesMarker && (remaining.x !== rawSent.x || remaining.y !== rawSent.y || remaining.position_type !== rawSent.position_type)) {
              const live = state.drafts[originalKey];
              state.setDraft(originalKey, { content: live?.content ?? remaining.content ?? source.content, baseVersion: source.version,
                sourceChanges: { ...live?.sourceChanges, x: remaining.x ?? source.x, y: remaining.y ?? source.y,
                  position_type: remaining.position_type ?? source.position_type }, sourceOrderInput: live?.sourceOrderInput });
            }
          }
          if (generated.kind === "prefill") {
            committedTranslations.add(id);
            const translationKey = draftKey(id, sent.targetId, sent.userId);
            if (remaining && remaining.translation !== rawSent.translation)
              state.setDraft(translationKey, { content: remaining.translation, baseVersion: 0 });
            else state.clearDraft(translationKey, item.translation);
            await client.invalidateQueries({ queryKey: ["translations", id, sent.targetId] });
          }
        }
        useWorkspace.getState().setAutomationDraft(key, null);
      }
      for (const generated of pageTerms) {
        if (!current()) return;
        const latest = useWorkspace.getState().termDrafts[generated.key];
        if (!latest) continue;
        const terms = structuredClone(latest.proposals), accepted = [...latest.savedTerms || []];
        // Edits made during a preceding save follow that term's normal versioned edit command.
        for (const term of terms) {
          const saved = accepted.find(saved => saved.source === term.source);
          if (!saved) continue;
          const updated = await api<Term>(`/terms/${saved.id}`, { method: "PATCH", body: { ...term, expected_version: saved.version } });
          if (!current()) return;
          accepted.splice(accepted.indexOf(saved), 1, updated);
          const live = useWorkspace.getState().termDrafts[generated.key];
          if (live) useWorkspace.getState().setTermDraft(generated.key, { ...live, savedTerms: [...accepted] });
        }
        const proposals = terms.filter(term => !latest.savedTerms?.some(saved => saved.source === term.source));
        if (proposals.length) {
          const receipt = await api<TermExtractionResult>(`/projects/${sent.projectId}/extracted-terms/apply`, {
            method: "POST", body: { base_id: latest.baseId, terms: proposals },
          });
          if (!current()) return;
          accepted.push(...receipt.added?.terms || []);
          const live = useWorkspace.getState().termDrafts[generated.key];
          if (live) useWorkspace.getState().setTermDraft(generated.key, { ...live, savedTerms: [...accepted] });
        }
        const remaining = useWorkspace.getState().termDrafts[generated.key];
        if (remaining && JSON.stringify(remaining.proposals) === JSON.stringify(terms))
          useWorkspace.getState().setTermDraft(generated.key, null);
        else if (remaining) useWorkspace.getState().setTermDraft(generated.key, { ...remaining, savedTerms: accepted,
          proposals: remaining.proposals.filter(term => !accepted.some(saved => saved.source === term.source && saved.target === term.target && saved.tip === term.tip)),
        });
        await client.invalidateQueries({ queryKey: ["project-terms", sent.projectId] });
        await client.invalidateQueries({ queryKey: ["terms", latest.baseId] });
      }
      for (const original of originals) {
        if (!current()) return;
        const source=client.getQueryData<FileDetail>(["file",sent.fileId])?.sources.find(source=>source.id===original.id)||original;
        const before = client.getQueryData<FileDetail>(["file", sent.fileId])?.sources || sources;
        const snapshot = { ...pending[sourceDraftKey(source.id, sent.userId)] };
        const committed = committedOriginals.get(source.id);
        if (committed) {
          if (committed.content) snapshot.content = committed.source.content;
          if (committed.marker) {
            snapshot.sourceChanges = { ...snapshot.sourceChanges };
            delete snapshot.sourceChanges.x; delete snapshot.sourceChanges.y; delete snapshot.sourceChanges.position_type;
          }
          if (snapshot.content === committed.source.content && !snapshot.sourceOrderInput && !Object.keys(snapshot.sourceChanges || {}).length) continue;
        }
        await saveSourceDraft(client, source, sent.userId, undefined, updated => sourceSaved(updated, before), snapshot);
      }
      for (const original of translations) {
        if (!current()) return;
        const source=client.getQueryData<FileDetail>(["file",sent.fileId])?.sources.find(source=>source.id===original.id)||original;
        if (committedTranslations.has(source.id)) continue;
        if(!useWorkspace.getState().drafts[draftKey(source.id,sent.targetId,sent.userId)])continue;
        const record = client.getQueryData<Translation[]>(["translations", source.id, sent.targetId])?.[0];
        await saveTranslationDraft(client, source, sent.targetId, sent.userId, record, pending[draftKey(source.id, sent.targetId, sent.userId)]);
      }
    },
    onSuccess: (_out, sent) => {
      if (currentEditorScope.current === sent.scope) notice("本次修改已保存。");
    },
    onSettled: (_out, _error, sent) => {
      if (useWorkspace.getState().user?.id === sent.userId) void refreshPage(sent.fileId, sent.projectId);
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
  const position = useMutation({
    mutationFn: ({ source, x, y }: { source: Source; x: number; y: number; scope: string; userId: string; fileId: string; projectId: string }) =>
      api(`/sources/${source.id}`, {
        method: "PATCH",
        body: { expected_version: source.version, x, y },
      }),
    onSuccess: (_out, sent) => {
      if (useWorkspace.getState().user?.id === sent.userId) return refreshPage(sent.fileId, sent.projectId);
    },
    onError: (e, sent) => {
      if (useWorkspace.getState().user?.id !== sent.userId) return;
      if (currentEditorScope.current === sent.scope) notice(errorMessage(e));
      void refreshPage(sent.fileId, sent.projectId);
    },
  });
  useEffect(() => { activate.reset(); position.reset(); }, [editorScope, activate.reset, position.reset]);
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
                            editable && can("source.edit") && !pageWrites && !position.isPending && (!savePage.isPending || !!automation.length)
                          }
                          onMove={async (x, y) => {
                            const row=automaticRows.find(row=>row.source.id===s.id);
                            if (row?.appliesMarker) editAutomationItem(row, { x, y });
                            else if (automation.length) {
                              const state = useWorkspace.getState(), key = sourceDraftKey(s.id, userId), draft = state.drafts[key];
                              state.setDraft(key, { content: draft?.content ?? s.content, baseVersion: draft?.baseVersion ?? s.version,
                                sourceChanges: { ...draft?.sourceChanges, x, y }, sourceOrderInput: draft?.sourceOrderInput });
                            } else await position.mutateAsync({ source: s, x, y, scope: editorScope, userId, fileId, projectId });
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
                    active={addMode} aria-pressed={addMode} disabled={savePage.isPending || !!pageWrites || !!individualSaves || position.isPending}
                    onClick={() => { if (kind === "image") setAddMode(!addMode); else setSourceInput({}); }}>
                    {addMode ? <X size={18}/> : <Plus size={18}/>}
                  </IconButton>}
                  <IconButton size="icon-lg" tooltip="保存修改" busy={savePage.isPending}
                    className={pendingDraftCount ? "page-save-pending" : ""}
                    disabled={!pendingDraftCount || !!individualSaves || !!pageWrites || sourceInput !== null || position.isPending}
                    onClick={() => savePage.mutate({ scope: editorScope, userId, targetId: target?.id || "", fileId, projectId })}>
                    <Save size={18}/>
                  </IconButton>
                  {can("source.edit") && <ClearPageSources projectId={projectId} fileId={fileId} version={version} sources={sources}
                    editable={editable && can("source.edit")} disabled={savePage.isPending || !!individualSaves || sourceInput !== null || position.isPending}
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
                    source={s}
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

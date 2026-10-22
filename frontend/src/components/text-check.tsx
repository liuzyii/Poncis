import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Check, ChevronLeft, ChevronRight, SpellCheck, X } from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import { AutomationHelp } from "./automation-help";
import { useCommandContext } from "../lib/command-context";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { Page, PageDetail, ProjectDetail, Source, TermBase, TextCheckFinding, TextCheckReport } from "../lib/types";
import { sourceRequirement } from "../lib/text";
import { Button, ErrorNotice, IconButton, Tooltip, useNotice } from "./ui";
import "./text-check.css";

type DraftSnapshot = { content: string };
type CheckedDrafts = { source?: DraftSnapshot; target?: DraftSnapshot; sourceContent: string };
const sameDraft = (live: DraftSnapshot | undefined, checked: DraftSnapshot | undefined) =>
  live === undefined ? checked === undefined : checked !== undefined && live.content === checked.content;
const copyDraft = (draft: DraftSnapshot | undefined): DraftSnapshot | undefined =>
  draft && { content: draft.content };

type TextCheckProps = {
  projectId: string;
  projectSetId: string;
  pageId: string;
  pageKind: Page["kind"];
  sources: readonly Source[];
  visibleSources?: readonly Source[];
  editable: boolean;
  onLocate?: (sourceId: string) => void;
  children?: ReactNode;
};
type FindingStatus = "ready" | "manual" | "adopted" | "stale" | "dismissed";
type CheckContext = {
  report: TextCheckReport | null;
  available: boolean;
  checking: boolean;
  applying: number | null;
  error: unknown;
  statusOf: (finding: TextCheckFinding, index: number) => FindingStatus;
  check: () => Promise<void>;
  cancel: () => void;
  adopt: (finding: TextCheckFinding, index: number) => Promise<void>;
  dismiss: (index: number) => void;
  locate: (sourceId: string) => void;
};
const TextCheckContext = createContext<CheckContext | null>(null);

export function TextCheckProvider({ projectId, projectSetId, pageId, pageKind, sources, visibleSources = sources, editable, onLocate, children }: TextCheckProps) {
  const client = useQueryClient(), notice=useNotice(),
    { context } = useCommandContext([projectId, projectSetId, pageId]),
    userId = context.actorId || "",
    teamId = context.teamId,
    identityVersion = context.identity,
    drafts = useWorkspace(state => state.drafts);
  const scope = [context.scope, identityVersion].join(":"),
    available = editable && !!userId && !!teamId && !!pageId && !!projectSetId;
  const current = useRef({ scope, editable: available, sources, visibleSources });
  current.current = { scope, editable: available, sources, visibleSources };
  const request = useRef<AbortController | null>(null),
    adoption = useRef<AbortController | null>(null),
    sequence = useRef(0);
  const [completed, setCompleted] = useState<{ scope: string; report: TextCheckReport; drafts: Record<string, CheckedDrafts> } | null>(null),
    [checking, setChecking] = useState(false),
    [applying, setApplying] = useState<number | null>(null),
    [resolved, setResolved] = useState<Record<number, "adopted" | "stale" | "dismissed">>({}),
    [error, setError] = useState<unknown>(null);
  const report = completed?.scope === scope && available ? completed.report : null;
  useEffect(() => {
    sequence.current++;
    request.current?.abort();
    adoption.current?.abort();
    setCompleted(null);
    setChecking(false);
    setApplying(null);
    setResolved({});
    setError(null);
    return () => {
      sequence.current++;
      request.current?.abort();
      adoption.current?.abort();
    };
  }, [scope, available]);

  const isCurrent = (requestScope: string) => {
    const state = useWorkspace.getState();
    return current.current.scope === requestScope && current.current.editable && state.user?.id === userId &&
      state.activeTeamId === teamId && state.identityVersion === identityVersion;
  };
  const draftsMatch = (sourceId: string, checked: CheckedDrafts | undefined, live = useWorkspace.getState().drafts) =>
    !!checked && sameDraft(live[draftKey(sourceId, userId)], checked.target) &&
      sameDraft(live[sourceDraftKey(sourceId, userId)], checked.source) &&
      (live[sourceDraftKey(sourceId, userId)]?.content ?? current.current.visibleSources.find(source => source.id === sourceId)?.raw) === checked.sourceContent;
  const draftsUnchanged = (sourceId: string, live = useWorkspace.getState().drafts) => draftsMatch(sourceId, completed?.drafts[sourceId], live);
  const locate = (sourceId: string) => {
    if (onLocate) onLocate(sourceId);
    else useWorkspace.getState().selectSource(sourceId);
  };
  const validSource = (source: Source | undefined, line: TextCheckReport["lines"][number]): source is Source =>
    !!source && sourceRequirement(source.raw, pageKind) === "required" && source.page_id === pageId &&
    source.raw === line.source;
  const validTranslation = (translation: Source["translation"], line: TextCheckReport["lines"][number]) =>
    line.translation_id === "0" ? translation === undefined :
    !!translation && translation.id === line.translation_id && translation.source_id === line.source_id &&
    translation.content === line.target;
  const lineCurrent = (line: TextCheckReport["lines"][number]) => {
    const source = sources.find(source => source.id === line.source_id);
    return available && validSource(source, line) && draftsUnchanged(line.source_id, drafts) &&
      validTranslation(source?.translation, line);
  };
  const statusOf = (finding: TextCheckFinding, index: number): FindingStatus => {
    if (resolved[index]) return resolved[index];
    const lineIndex = report?.lines.findIndex(line => line.source_id === finding.source_id) ?? -1,
      line = report?.lines[lineIndex];
    if (!line || !lineCurrent(line)) return "stale";
    return finding.replacement ? "ready" : "manual";
  };

  const check = async () => {
    if (!available || !isCurrent(scope)) return;
    request.current?.abort();
    adoption.current?.abort();
    const controller = new AbortController(), ticket = ++sequence.current, requestScope = scope;
    request.current = controller;
    setChecking(true);
    setApplying(null);
    setCompleted(null);
    setResolved({});
    setError(null);
    const ownDrafts = useWorkspace.getState().drafts, captured: Record<string, CheckedDrafts> = {};
    const overrides = current.current.sources.filter(source => sourceRequirement(source.raw, pageKind) === "required").flatMap(source => {
      const original = copyDraft(ownDrafts[sourceDraftKey(source.id, userId)]),
        translation = copyDraft(ownDrafts[draftKey(source.id, userId)]),
        sourceContent = original?.content ?? current.current.visibleSources.find(visible => visible.id === source.id)?.raw ?? source.raw,
        sourceOverride = original !== undefined || sourceContent !== source.raw;
      captured[source.id] = { source: original, target: translation, sourceContent };
      return sourceOverride || translation ? [{ source_id: source.id,
        ...(sourceOverride ? { source: sourceContent } : {}), ...(translation ? { target: translation.content } : {}) }] : [];
    });
    try {
      const result = await api<TextCheckReport>(`/pages/${pageId}/check-text`, {
        method: "POST", body: { page_id: pageId, ...(overrides.length ? { drafts: overrides } : {}) }, signal: controller.signal,
      }).catch(failure=>{
        if(!controller.signal.aborted&&ticket===sequence.current&&isCurrent(requestScope))
          notice(failure instanceof ApiError&&failure.status===503?"文本检查未完成，请重试。":errorMessage(failure));
        return null;
      });
      if (!result || controller.signal.aborted || ticket !== sequence.current || !isCurrent(requestScope)) return;
      if (result.page_id !== pageId)
        throw new Error("页面已变化，请重新检查。");
      if (result.lines.some(line => (line.checked_source ?? line.source) !== captured[line.source_id]?.sourceContent ||
        (line.checked_target ?? line.target) !== (captured[line.source_id]?.target?.content ?? line.target)))
        throw new Error("检查内容与当前页面不一致，请重新检查。");
      if (!result.findings.length) {
        if (result.lines.some(line => {
          const source = current.current.sources.find(source => source.id === line.source_id);
          return !validSource(source, line) || !validTranslation(source?.translation, line) || !draftsMatch(line.source_id, captured[line.source_id]);
        })) {
          notice("内容已变化，请重新检查。");
          return;
        }
        notice(result.lines.length ? `已检查 ${result.lines.length} 条，未发现明确问题。` : "暂无可检查译文。");
        return;
      }
      setCompleted({ scope: requestScope, report: result, drafts: captured });
    } catch (failure) {
      if (!controller.signal.aborted && ticket === sequence.current && isCurrent(requestScope)) setError(failure);
    } finally {
      if (ticket === sequence.current && current.current.scope === requestScope) setChecking(false);
    }
  };
  const cancel = () => {
    sequence.current++;
    request.current?.abort();
    setChecking(false);
    setError(null);
  };
  const adopt = async (finding: TextCheckFinding, index: number) => {
    const line = report?.lines.find(line => line.source_id === finding.source_id);
    if (!report || !line || statusOf(finding, index) !== "ready" || applying !== null) return;
    const controller = new AbortController(), requestScope = scope, ticket = sequence.current;
    adoption.current = controller;
    setApplying(index);
    setError(null);
    try {
      const [file, bank, project] = await Promise.all([
        api<PageDetail>(`/pages/${pageId}`, { signal: controller.signal }),
        api<TermBase>(`/project-sets/${projectSetId}/term-base`, { signal: controller.signal }),
        api<ProjectDetail>(`/projects/${projectId}`, { signal: controller.signal }),
      ]);
      if (controller.signal.aborted || ticket !== sequence.current || !isCurrent(requestScope)) return;
      const source = file.sources.find(source => source.id === finding.source_id), record = source?.translation;
      const currentSource = current.current.sources.find(source => source.id === finding.source_id);
      if (!validSource(currentSource, line) || !validTranslation(currentSource?.translation, line)) {
        setResolved(previous => ({ ...previous, [index]: "stale" }));
        return;
      }
      // Only publish responses in the scope that requested them, never into a new account or page's cache.
      client.setQueryData(["page", pageId], file);
      client.setQueryData(["term-base", projectSetId], bank);
      client.setQueryData(["project", projectId], project);
      if (file.page.id !== pageId || file.page.project_id !== projectId ||
        !validSource(source, line) || !validTranslation(record, line) ||
        bank.id !== report.term_base_id || bank.version !== report.term_base_version ||
        project.project.team_id !== teamId || project.project.project_set_id !== projectSetId ||
        !project.permissions.includes("translation.edit") || !draftsUnchanged(line.source_id)) {
        setResolved(previous => ({ ...previous, [index]: "stale" }));
        return;
      }
      useWorkspace.getState().setDraft(draftKey(line.source_id, userId), {
        content: finding.replacement,
      });
      locate(line.source_id);
      setResolved(previous => ({ ...previous, [index]: "adopted" }));
    } catch (failure) {
      if (!controller.signal.aborted && ticket === sequence.current && isCurrent(requestScope)) setError(failure);
    } finally {
      if (ticket === sequence.current && current.current.scope === requestScope) setApplying(null);
    }
  };
  const dismiss = (index: number) => {
    const finding = report?.findings[index];
    if (!finding || applying !== null || !isCurrent(scope)) return;
    const status = statusOf(finding, index);
    if (status === "ready" || status === "manual") setResolved(previous => ({ ...previous, [index]: "dismissed" }));
  };
  return <TextCheckContext.Provider value={{ report, available, checking, applying, error, statusOf, check, cancel, adopt, dismiss, locate }}>
    {children}
  </TextCheckContext.Provider>;
}

function CheckRangeNote({ report }: { report: TextCheckReport }) {
  const skipped = report.skipped.missing + report.skipped.blank + report.skipped.stale,
    withoutSource = report.lines.filter(line => !(line.checked_source ?? line.source).trim()).length;
  return (skipped > 0 || report.glossary_truncated || withoutSource > 0) && <p className="text-check-meta">
    {[skipped > 0 && `${skipped} 条空白或待核对译文未检查`,
      report.glossary_truncated && "本次未涵盖全部术语",
      withoutSource > 0 && `${withoutSource} 条缺少原文，仅检查译文用字和上下文，无法核对原意`].filter(Boolean).join(" · ")}
  </p>;
}

function TextCheckControls({ children }: { children?: ReactNode }) {
  const context = useContext(TextCheckContext);
  const selected = useWorkspace(state=>state.selectedSource);
  if (!context) return <>{children}</>;
  const { report, available, checking, applying, error, check, cancel, statusOf, locate } = context;
  const statuses = (report?.findings || []).map(statusOf);
  const pending = (report?.findings || []).flatMap((finding, index) => {
    const status = statuses[index];
    return status === "ready" || status === "manual" ? [finding] : [];
  });
  const locations=[...new Set(pending.map(finding=>finding.source_id))],location=locations.indexOf(selected||"");
  const completedSummary = statuses.includes("stale") ? "建议已过期" : "建议已处理";
  return <>
    <div className="text-check-actions">
      <AutomationHelp label="文本检查" disabled={!available || applying !== null || checking}
        description="检查本页译文的错字和术语问题，包括未保存内容。建议可采纳或忽略，采纳后需保存。缺少原文时，无法核对原意。">
        {descriptionId => <Button type="button" variant="outline" size="md" aria-describedby={descriptionId} busy={checking} disabled={!available || applying !== null} onClick={() => void check()}>
          <SpellCheck size={16} />文本检查
        </Button>}
      </AutomationHelp>
      {children}
      {checking && <IconButton size="icon-lg" tooltip="取消文本检查" onClick={cancel}><X size={16} /></IconButton>}
    </div>
    <ErrorNotice error={error instanceof ApiError && error.status === 503
      ? new Error("文本检查未完成，你的草稿仍保留，请重试。") : error} />
    {report && <div aria-live="polite">
      <p className="text-check-summary">检查 {report.lines.length} 条{" · "}{pending.length > 0
        ? <button type="button" className="text-check-pending-link" aria-label="定位首处建议" onClick={() => locate(pending[0].source_id)}>{pending.length} 处待确认</button>
        : completedSummary}</p>
      {locations.length>1&&<nav className="text-check-navigation" aria-label="检查建议导航">
        <IconButton size="icon-sm" tooltip="上一条建议" disabled={location<=0} onClick={()=>locate(locations[location-1])}><ChevronLeft size={15}/></IconButton>
        <span>{Math.max(1,location+1)} / {locations.length} 条</span>
        <IconButton size="icon-sm" tooltip="下一条建议" disabled={location>=locations.length-1} onClick={()=>locate(locations[location+1])}><ChevronRight size={15}/></IconButton>
      </nav>}
      <CheckRangeNote report={report} />
    </div>}
  </>;
}

export function TextCheckActions({ children }: { children?: ReactNode }) {
  return <div className="text-check"><TextCheckControls>{children}</TextCheckControls></div>;
}

export function TextCheckInline({ sourceId, number, language }: { sourceId: string; number: number; language?: string }) {
  const context = useContext(TextCheckContext);
  if (!context?.report) return null;
  const { report, statusOf, applying, adopt, dismiss } = context;
  const suggestions = report.findings.flatMap((finding, index) => {
    const status = statusOf(finding, index);
    return finding.source_id === sourceId && (status === "ready" || status === "manual") ? [{ finding, index, status }] : [];
  });
  if (!suggestions.length) return null;
  return <div className="text-check-inline-suggestions" aria-label={`第 ${number} 条修改建议`}>
    {suggestions.map(({ finding, index, status }) => <div className="text-check-inline-suggestion" key={index}>
      <Tooltip text={finding.reason||"检查建议"}><span className="text-check-inline-change reading-content" lang={language} tabIndex={0}><del>{finding.before}</del><span aria-hidden="true">→</span><ins>{finding.after}</ins></span></Tooltip>
      <div className="text-check-inline-actions">
        <IconButton size="icon-sm" aria-label={`采纳第 ${number} 条建议`}
          tooltip={status === "manual" ? "这段文字重复出现，请手动修改。" : "采纳建议"}
          busy={applying === index} disabled={status !== "ready" || applying !== null} onClick={() => void adopt(finding, index)}><Check size={14} /></IconButton>
        <IconButton size="icon-sm" aria-label={`忽略第 ${number} 条建议`} tooltip="忽略建议"
          disabled={applying !== null} onClick={() => dismiss(index)}><X size={14} /></IconButton>
      </div>
    </div>)}
  </div>;
}

export function useTextCheckHighlights(sourceId: string, content: string): { start: number; end: number }[] {
  const context = useContext(TextCheckContext), ranges: { start: number; end: number }[] = [];
  context?.report?.findings.forEach((finding, index) => {
    if (finding.source_id !== sourceId || !finding.before) return;
    const status = context.statusOf(finding, index);
    if (status !== "ready" && status !== "manual") return;
    for (let start = content.indexOf(finding.before); start >= 0; start = content.indexOf(finding.before, start + 1)) {
      ranges.push({ start, end: start + finding.before.length });
    }
  });
  ranges.sort((a, b) => a.start - b.start || a.end - b.end);
  const merged: { start: number; end: number }[] = [];
  ranges.forEach(range => {
    const previous = merged[merged.length - 1];
    if (previous && range.start < previous.end) previous.end = Math.max(previous.end, range.end);
    else merged.push({ ...range });
  });
  return merged;
}

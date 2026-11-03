import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Check, ChevronLeft, ChevronRight, LocateFixed, SpellCheck, X } from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import { AutomationHelp } from "./automation-help";
import { useCommandContext } from "../lib/command-context";
import { draftKey, proofDraftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { Page, PageDetail, ProjectDetail, Source, TermBase, TextCheckField, TextCheckFinding, TextCheckLine, TextCheckReport } from "../lib/types";
import { sourceRequirement } from "../lib/text";
import { Button, ErrorNotice, IconButton, Tooltip, useNotice } from "./ui";
import { useSaveBeforeAutomation } from "./save-before-automation";
import "./text-check.css";

type DraftSnapshot = { content: string };
type CheckedDrafts = { source?: DraftSnapshot; target?: DraftSnapshot; sourceContent: string; targetContent: string; field: TextCheckField };
const sameDraft = (live: DraftSnapshot | undefined, checked: DraftSnapshot | undefined) =>
  live === undefined ? checked === undefined : checked !== undefined && live.content === checked.content;
const copyDraft = (draft: DraftSnapshot | undefined): DraftSnapshot | undefined =>
  draft && { content: draft.content };
const targetDraftKey = (sourceId: string, userId: string, field: TextCheckField) =>
  field === "proof" ? proofDraftKey(sourceId, userId) : draftKey(sourceId, userId);
const checkKey = (sourceId: string, field: TextCheckField) => `${sourceId}:${field}`;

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
  const before = useSaveBeforeAutomation([projectId, pageId]);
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
  const draftsMatch = (sourceId: string, checked: CheckedDrafts | undefined, live = useWorkspace.getState().drafts) => {
    const source = current.current.sources.find(value => value.id === sourceId);
    if (!source || !checked) return false;
    const adopted = (completed?.report.findings || []).filter((finding, index) => resolved[index] === "adopted" && finding.source_id === sourceId && finding.field === checked.field);
    const expected = adopted.reduce((text, finding) => text.replace(finding.before, finding.after), checked.targetContent);
    const target = live[targetDraftKey(sourceId, userId, checked.field)];
    return (adopted.length ? target?.content === expected : sameDraft(target, checked.target)) &&
      sameDraft(live[sourceDraftKey(sourceId, userId)], checked.source) &&
      (live[sourceDraftKey(sourceId, userId)]?.content ?? current.current.visibleSources.find(source => source.id === sourceId)?.raw) === checked.sourceContent;
  };
  const draftsUnchanged = (sourceId: string, field: TextCheckField, live = useWorkspace.getState().drafts) => draftsMatch(sourceId, completed?.drafts[checkKey(sourceId, field)], live);
  const locate = (sourceId: string) => {
    if (onLocate) onLocate(sourceId);
    else useWorkspace.getState().selectSource(sourceId);
  };
  const validSource = (source: Source | undefined, line: TextCheckLine): source is Source =>
    !!source && sourceRequirement(source.raw, pageKind) === "required" && source.page_id === pageId &&
    source.raw === line.source;
  const validRecord = (source: Source | undefined, line: TextCheckLine) => {
    const record = line.field === "proof" ? source?.proof : source?.translation;
    return line.record_id === "0" ? record == null :
      !!record && record.id === line.record_id && record.source_id === line.source_id && record.content === line.target;
  };
  const lineCurrent = (line: TextCheckLine) => {
    const source = sources.find(source => source.id === line.source_id);
    return available && validSource(source, line) && draftsUnchanged(line.source_id, line.field, drafts) &&
      validRecord(source, line);
  };
  const statusOf = (finding: TextCheckFinding, index: number): FindingStatus => {
    if (resolved[index]) return resolved[index];
    const lineIndex = report?.lines.findIndex(line => line.source_id === finding.source_id && line.field === finding.field) ?? -1,
      line = report?.lines[lineIndex];
    if (!line || !lineCurrent(line)) return "stale";
    const text = drafts[targetDraftKey(line.source_id, userId, line.field)]?.content ?? line.checked_target ?? line.target;
    if (!text.includes(finding.before)) return "stale";
    return finding.replacement && text.split(finding.before).length === 2 ? "ready" : "manual";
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
    const saved = client.getQueryData<PageDetail>(["page", pageId]);
    const checkedSources = saved?.sources || current.current.sources;
    const checkedVisibleSources = saved?.sources || current.current.visibleSources;
    const overrides = checkedSources.filter(source => sourceRequirement(source.raw, pageKind) === "required").flatMap(source => {
      const original = copyDraft(ownDrafts[sourceDraftKey(source.id, userId)]),
        translation = copyDraft(ownDrafts[draftKey(source.id, userId)]),
        proof = copyDraft(ownDrafts[proofDraftKey(source.id, userId)]),
        sourceContent = original?.content ?? checkedVisibleSources.find(visible => visible.id === source.id)?.raw ?? source.raw,
        sourceOverride = original !== undefined || sourceContent !== source.raw;
      for (const field of ["translation", "proof"] as const) {
        const target = field === "proof" ? proof : translation, record = field === "proof" ? source.proof : source.translation;
        captured[checkKey(source.id, field)] = { source: original, target, sourceContent, field, targetContent: target?.content ?? record?.content ?? "" };
      }
      return sourceOverride || translation || proof ? [{ source_id: source.id,
        ...(sourceOverride ? { source: sourceContent } : {}), ...(translation ? { target: translation.content } : {}),
        ...(proof ? { proof: proof.content } : {}) }] : [];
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
      if (result.lines.some(line => line.field !== captured[checkKey(line.source_id, line.field)]?.field ||
        (line.checked_source ?? line.source) !== captured[checkKey(line.source_id, line.field)]?.sourceContent ||
        (line.checked_target ?? line.target) !== captured[checkKey(line.source_id, line.field)]?.targetContent))
        throw new Error("检查内容与当前页面不一致，请重新检查。");
      if (!result.findings.length) {
        if (result.lines.some(line => {
          const source = current.current.sources.find(source => source.id === line.source_id);
          return !validSource(source, line) || !validRecord(source, line) || !draftsMatch(line.source_id, captured[checkKey(line.source_id, line.field)]);
        })) {
          notice("内容已变化，请重新检查。");
          return;
        }
        const checkedCount = new Set(result.lines.map(line => line.source_id)).size;
        notice(checkedCount ? `已检查 ${checkedCount} 条，未发现明确问题。` : "暂无可检查正文。");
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
    const line = report?.lines.find(line => line.source_id === finding.source_id && line.field === finding.field);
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
      const source = file.sources.find(source => source.id === finding.source_id);
      const currentSource = current.current.sources.find(source => source.id === finding.source_id);
      if (!validSource(currentSource, line) || !validRecord(currentSource, line)) {
        setResolved(previous => ({ ...previous, [index]: "stale" }));
        return;
      }
      // Only publish responses in the scope that requested them, never into a new account or page's cache.
      client.setQueryData(["page", pageId], file);
      client.setQueryData(["term-base", projectSetId], bank);
      client.setQueryData(["project", projectId], project);
      if (file.page.id !== pageId || file.page.project_id !== projectId ||
        !validSource(source, line) || !validRecord(source, line) ||
        bank.id !== report.term_base_id || bank.version !== report.term_base_version ||
        project.project.team_id !== teamId || project.project.project_set_id !== projectSetId ||
        !project.permissions.includes(line.field === "proof" ? "translation.select" : "translation.edit") || !draftsUnchanged(line.source_id, line.field)) {
        setResolved(previous => ({ ...previous, [index]: "stale" }));
        return;
      }
      const text = useWorkspace.getState().drafts[targetDraftKey(line.source_id, userId, line.field)]?.content ?? line.checked_target ?? line.target;
      useWorkspace.getState().setDraft(targetDraftKey(line.source_id, userId, line.field), {
        content: text.replace(finding.before, finding.after),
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
  return <TextCheckContext.Provider value={{ report, available, checking: checking || before.saving, applying, error, statusOf,
    check: () => before.run([projectId], check), cancel, adopt, dismiss, locate }}>
    {children}
    {before.dialog}
  </TextCheckContext.Provider>;
}

function CheckRangeNote({ report }: { report: TextCheckReport }) {
  const skipped = report.skipped.missing + report.skipped.blank + report.skipped.stale,
    withoutSource = new Set(report.lines.filter(line => !(line.checked_source ?? line.source).trim()).map(line => line.source_id)).size;
  return (skipped > 0 || report.glossary_truncated || withoutSource > 0) && <p className="text-check-meta">
    {[skipped > 0 && `${skipped} 条空白或待核对正文未检查`,
      report.glossary_truncated && "本次未涵盖全部术语",
      withoutSource > 0 && `${withoutSource} 条缺少原文，仅检查用字和上下文，无法核对原意`].filter(Boolean).join(" · ")}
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
  return <>
    <div className="text-check-actions">
      <AutomationHelp label="文本检查" disabled={!available || applying !== null || checking}
        description="分别检查本页译文和校对，逐处确认建议后保存。">
        {descriptionId => <Button type="button" variant="outline" size="md" aria-describedby={descriptionId} busy={checking} disabled={!available || applying !== null} onClick={() => void check()}>
          <SpellCheck size={16} />文本检查
        </Button>}
      </AutomationHelp>
      {children}
      {checking && <IconButton size="icon-lg" tooltip="取消文本检查" onClick={cancel}><X size={16} /></IconButton>}
    </div>
    <ErrorNotice error={error instanceof ApiError && error.status === 503
      ? new Error("文本检查未完成，你的草稿仍保留，请重试。") : error} />
    {report && pending.length > 0 && <div aria-live="polite">
      <div className="text-check-result">
        <p className="text-check-summary" role="status"><strong>{pending.length}</strong> 处待确认</p>
        <nav className="text-check-navigation" aria-label="检查建议导航">
          {locations.length === 1 ? <IconButton size="icon-sm" tooltip="定位建议" onClick={() => locate(locations[0])}><LocateFixed size={16}/></IconButton> : <>
          <IconButton size="icon-sm" tooltip="上一条建议" disabled={location <= 0} onClick={() => locate(locations[location - 1])}><ChevronLeft size={16}/></IconButton>
          <IconButton size="icon-sm" tooltip="下一条建议" disabled={location >= locations.length - 1} onClick={() => locate(locations[location + 1])}><ChevronRight size={16}/></IconButton>
          </>}
        </nav>
      </div>
      <CheckRangeNote report={report} />
    </div>}
  </>;
}

export function TextCheckActions({ children }: { children?: ReactNode }) {
  return <div className="text-check"><TextCheckControls>{children}</TextCheckControls></div>;
}

export function TextCheckInline({ sourceId, number, language, field }: { sourceId: string; number: number; language?: string; field: TextCheckField }) {
  const context = useContext(TextCheckContext);
  if (!context?.report) return null;
  const { report, statusOf, applying, adopt, dismiss } = context;
  const suggestions = report.findings.flatMap((finding, index) => {
    const status = statusOf(finding, index);
    return finding.source_id === sourceId && finding.field === field && (status === "ready" || status === "manual") ? [{ finding, index, status }] : [];
  });
  if (!suggestions.length) return null;
  const fieldName = field === "proof" ? "校对" : "译文";
  return <div className="text-check-inline-suggestions" role="group" aria-label={`第 ${number} 条${fieldName}修改建议`}>
    {suggestions.map(({ finding, index, status }) => <div className="text-check-inline-suggestion" key={index}>
      <Tooltip text={finding.reason||"检查建议"}><span className="text-check-inline-change reading-content" lang={language} tabIndex={0}><del>{finding.before}</del><span aria-hidden="true">→</span><ins>{finding.after}</ins></span></Tooltip>
      <div className="text-check-inline-actions">
        <IconButton size="icon-sm" aria-label={`采纳第 ${number} 条${fieldName}建议 ${index + 1}`}
          tooltip={status === "manual" ? "这段文字重复出现，请手动修改。" : "采纳建议"}
          busy={applying === index} disabled={status !== "ready" || applying !== null} onClick={() => void adopt(finding, index)}><Check size={14} /></IconButton>
        <IconButton size="icon-sm" aria-label={`忽略第 ${number} 条${fieldName}建议 ${index + 1}`} tooltip="忽略建议"
          disabled={applying !== null} onClick={() => dismiss(index)}><X size={14} /></IconButton>
      </div>
    </div>)}
  </div>;
}

export function useTextCheckHighlights(sourceId: string, content: string, field: TextCheckField): { start: number; end: number }[] {
  const context = useContext(TextCheckContext), ranges: { start: number; end: number }[] = [];
  context?.report?.findings.forEach((finding, index) => {
    if (finding.source_id !== sourceId || finding.field !== field || !finding.before) return;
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

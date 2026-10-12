import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useQueries, useQueryClient } from "@tanstack/react-query";
import { Check, SpellCheck, X } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { AutomationHelp } from "./automation-help";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { FileDetail, ProjectDetail, Source, TermBase, TextCheckFinding, TextCheckReport, Translation } from "../lib/types";
import { Button, ErrorNotice, IconButton } from "./ui";
import "./text-check.css";

type DraftSnapshot = { content: string; baseVersion: number };
type CheckedDrafts = { source?: DraftSnapshot; target?: DraftSnapshot };
const sameDraft = (live: DraftSnapshot | undefined, checked: DraftSnapshot | undefined) =>
  live === undefined ? checked === undefined : checked !== undefined && live.content === checked.content && live.baseVersion === checked.baseVersion;
const copyDraft = (draft: DraftSnapshot | undefined): DraftSnapshot | undefined =>
  draft && { content: draft.content, baseVersion: draft.baseVersion };

type TextCheckProps = {
  projectId: string;
  projectSetId: string;
  fileId: string;
  fileVersionId: string;
  targetId: string;
  sources: readonly Source[];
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

export function TextCheckProvider({ projectId, projectSetId, fileId, fileVersionId, targetId, sources, editable, onLocate, children }: TextCheckProps) {
  const client = useQueryClient(),
    userId = useWorkspace(state => state.user?.id || ""),
    teamId = useWorkspace(state => state.activeTeamId),
    drafts = useWorkspace(state => state.drafts);
  const scope = [projectId, projectSetId, fileId, fileVersionId, targetId, userId, teamId].join(":"),
    available = editable && !!userId && !!teamId && !!fileVersionId && !!targetId && !!projectSetId;
  const current = useRef({ scope, editable: available, sources });
  current.current = { scope, editable: available, sources };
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

  // Subscribe to the existing row caches without fetching another copy of every translation.
  const translations = useQueries({ queries: (report?.lines || []).map(line => ({
    queryKey: ["translations", line.source_id, targetId],
    queryFn: ({ signal }: { signal: AbortSignal }) => api<Translation[]>(`/sources/${line.source_id}/translations?target_id=${targetId}`, { signal }),
    enabled: false,
  })) });
  const isCurrent = (requestScope: string) => {
    const state = useWorkspace.getState();
    return current.current.scope === requestScope && current.current.editable && state.user?.id === userId && state.activeTeamId === teamId;
  };
  const draftsUnchanged = (sourceId: string, live = useWorkspace.getState().drafts) => {
    const checked = completed?.drafts[sourceId];
    return !!checked && sameDraft(live[draftKey(sourceId, targetId, userId)], checked.target) &&
      sameDraft(live[sourceDraftKey(sourceId, userId)], checked.source);
  };
  const locate = (sourceId: string) => {
    if (onLocate) onLocate(sourceId);
    else useWorkspace.getState().selectSource(sourceId);
  };
  const validSource = (source: Source | undefined, line: TextCheckReport["lines"][number]): source is Source =>
    !!source && !source.archived && source.requirement === "required" && source.file_version_id === fileVersionId &&
    source.text_version === line.source_text_version && source.content === line.source;
  const validTranslation = (translation: Translation | undefined, line: TextCheckReport["lines"][number]) =>
    line.translation_id === "0" ? translation === undefined :
    !!translation && translation.id === line.translation_id && translation.source_id === line.source_id &&
    translation.target_id === targetId && translation.version === line.translation_version &&
    translation.content === line.target && translation.source_text_version === line.translation_source_text_version &&
    (line.checked_target !== undefined || translation.source_text_version === line.source_text_version);
  const statusOf = (finding: TextCheckFinding, index: number): FindingStatus => {
    if (resolved[index]) return resolved[index];
    const lineIndex = report?.lines.findIndex(line => line.source_id === finding.source_id) ?? -1,
      line = report?.lines[lineIndex],
      source = sources.find(source => source.id === finding.source_id),
      cached = translations[lineIndex]?.data;
    if (!available || !line || !validSource(source, line) || !draftsUnchanged(finding.source_id, drafts) ||
      (cached !== undefined && !validTranslation(cached[0], line))) return "stale";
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
    const overrides = current.current.sources.filter(source => !source.archived && source.requirement === "required").flatMap(source => {
      const original = copyDraft(ownDrafts[sourceDraftKey(source.id, userId)]),
        translation = copyDraft(ownDrafts[draftKey(source.id, targetId, userId)]);
      captured[source.id] = { source: original, target: translation };
      return original || translation ? [{ source_id: source.id,
        ...(original ? { source: original.content } : {}), ...(translation ? { target: translation.content } : {}) }] : [];
    });
    try {
      const result = await api<TextCheckReport>(`/files/${fileId}/check-text`, {
        method: "POST", body: { file_version_id: fileVersionId, target_id: targetId, ...(overrides.length ? { drafts: overrides } : {}) }, signal: controller.signal,
      });
      if (controller.signal.aborted || ticket !== sequence.current || !isCurrent(requestScope)) return;
      if (result.file_id !== fileId || result.file_version_id !== fileVersionId || result.target_id !== targetId)
        throw new Error("页面已变化，请重新检查。");
      if (result.lines.some(line => (line.checked_source ?? line.source) !== (captured[line.source_id]?.source?.content ?? line.source) ||
        (line.checked_target ?? line.target) !== (captured[line.source_id]?.target?.content ?? line.target)))
        throw new Error("检查内容与当前页面不一致，请重新检查。");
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
      const [file, records, bank, project] = await Promise.all([
        api<FileDetail>(`/files/${fileId}`, { signal: controller.signal }),
        api<Translation[]>(`/sources/${line.source_id}/translations?target_id=${targetId}`, { signal: controller.signal }),
        api<TermBase>(`/project-sets/${projectSetId}/term-base`, { signal: controller.signal }),
        api<ProjectDetail>(`/projects/${projectId}`, { signal: controller.signal }),
      ]);
      if (controller.signal.aborted || ticket !== sequence.current || !isCurrent(requestScope)) return;
      const source = file.sources.find(source => source.id === finding.source_id), record = records[0];
      const currentSource = current.current.sources.find(source => source.id === finding.source_id),
        currentRecords = client.getQueryData<Translation[]>(["translations", line.source_id, targetId]);
      if (!validSource(currentSource, line) || (currentRecords !== undefined && !validTranslation(currentRecords[0], line))) {
        setResolved(previous => ({ ...previous, [index]: "stale" }));
        return;
      }
      // Only publish responses in the scope that requested them, never into a new account or page's cache.
      client.setQueryData(["file", fileId], file);
      client.setQueryData(["translations", line.source_id, targetId], records);
      client.setQueryData(["term-base", projectSetId], bank);
      client.setQueryData(["project", projectId], project);
      if (file.file.id !== fileId || file.file.project_id !== projectId || file.file.archived ||
        file.file.active_version_id !== fileVersionId || !validSource(source, line) || !validTranslation(record, line) ||
        bank.id !== report.term_base_id || bank.version !== report.term_base_version ||
        project.project.team_id !== teamId || project.project.project_set_id !== projectSetId ||
        !project.targets.some(target => target.id === targetId) || !project.permissions.includes("translation.edit") || !draftsUnchanged(line.source_id)) {
        setResolved(previous => ({ ...previous, [index]: "stale" }));
        return;
      }
      useWorkspace.getState().setDraft(draftKey(line.source_id, targetId, userId), {
        content: finding.replacement, baseVersion: completed?.drafts[line.source_id]?.target?.baseVersion ?? record?.version ?? 0,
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
  const skipped = report.skipped.missing + report.skipped.blank + report.skipped.stale;
  return (skipped > 0 || report.glossary_truncated) && <p className="text-check-meta">
    {[skipped > 0 && `${skipped} 条空白或待核对译文未检查`,
      report.glossary_truncated && "本次未涵盖全部术语"].filter(Boolean).join(" · ")}
  </p>;
}

function TextCheckControls({ children }: { children?: ReactNode }) {
  const context = useContext(TextCheckContext);
  if (!context) return <>{children}</>;
  const { report, available, checking, applying, error, check, cancel, statusOf, locate } = context;
  const statuses = (report?.findings || []).map(statusOf);
  const pending = (report?.findings || []).flatMap((finding, index) => {
    const status = statuses[index];
    return status === "ready" || status === "manual" ? [finding] : [];
  });
  const completedSummary = !report?.findings.length
    ? report?.lines.length ? "未发现术语或错字问题" : "暂无可检查译文"
    : statuses.includes("stale") ? "建议已过期" : "建议已处理";
  return <>
    <div className="text-check-actions">
      <AutomationHelp label="文本检查" disabled={!available || applying !== null || checking}
        description="检查当前页正在编辑的译文，包括你的未保存草稿，结合原文和项目集共享术语表查找错字或术语问题。修改建议显示在对应译文旁，可采纳或忽略；采纳只改你的本地草稿，不自动保存或完成校对。">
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
      <CheckRangeNote report={report} />
    </div>}
  </>;
}

export function TextCheckActions({ children }: { children?: ReactNode }) {
  return <div className="text-check"><TextCheckControls>{children}</TextCheckControls></div>;
}

export function TextCheckInline({ sourceId, number }: { sourceId: string; number: number }) {
  const context = useContext(TextCheckContext);
  if (!context?.report) return null;
  const { report, statusOf, applying, adopt, dismiss } = context;
  const suggestions = report.findings.flatMap((finding, index) => {
    const status = statusOf(finding, index);
    return finding.source_id === sourceId && (status === "ready" || status === "manual") ? [{ finding, index, status }] : [];
  });
  if (!suggestions.length) return null;
  return <div className="text-check-inline-suggestions" aria-label={`第 ${number} 条修改建议`}>
    {suggestions.map(({ finding, index, status }) => <div className="text-check-inline-suggestion" key={index} title={finding.reason || undefined}>
      <span className="text-check-inline-change"><del>{finding.before}</del><span aria-hidden="true">→</span><ins>{finding.after}</ins></span>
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

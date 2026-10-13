import { useRef } from "react";
import { Trash2 } from "lucide-react";
import { ErrorNotice, IconButton } from "./ui";
import { useWorkspace, draftKey, sourceDraftKey } from "../lib/store";
import { editAutomationItem, type AutomationRow } from "../lib/automation-drafts";
import { contentLengthError } from "../lib/text";

type Props = {
  row: AutomationRow; number: number; targetId: string; editable: boolean; sourceEditable?: boolean;
  onEditorFocus?: (insert: (text: string) => boolean) => void;
};
export function AutomationDraftCard({ row, number, targetId, editable, sourceEditable = editable, onEditorFocus }: Props) {
  const input = useRef<HTMLTextAreaElement>(null), userId = useWorkspace(s => s.user?.id || "");
  const originalError = contentLengthError(row.source.content, "原文"),
    translationError = row.draft.kind === "prefill" ? contentLengthError(row.item.translation || "", "译文") : undefined;
  const change = (field: "content" | "translation", value: string) => {
    const state = useWorkspace.getState(), key = field === "content" ? sourceDraftKey(row.source.id, userId) : draftKey(row.source.id, targetId, userId);
    const manual = state.drafts[key];
    if (manual || (field === "content" && row.item.source_id && !row.appliesOriginal))
      state.setDraft(key, { ...manual, content: value, baseVersion: manual?.baseVersion ?? row.source.version });
    else editAutomationItem(row, { [field]: value });
  };
  const discard = () => {
    const state = useWorkspace.getState(), draft = state.automationDrafts[row.key];
    if (draft) state.setAutomationDraft(row.key, { ...draft, result: { items: draft.result.items.filter(item => item.item_key !== row.item.item_key) } });
  };
  return <article id={`source-${row.source.id}`} className="translation-card translation-card-expanded"
    onFocus={() => useWorkspace.getState().selectSource(row.source.id)}>
    <div className="source-card-heading">
      <span className="source-number">{String(number).padStart(2, "0")}</span>
      <span className="stale-note">{row.draft.applied ? "已保存 · 等待同步" : "自动化草稿 · 待保存"}</span>
      <IconButton tooltip="丢弃候选" aria-label={`丢弃第 ${number} 条候选`} disabled={!editable} size="icon-sm" onClick={discard}>
        <Trash2 size={13}/>
      </IconButton>
    </div>
    <label className="field">
      <span>第 {number} 条原文草稿</span>
      <textarea aria-label={`第 ${number} 条原文草稿`} value={row.source.content} disabled={!sourceEditable}
        aria-invalid={originalError ? "true" : undefined}
        onChange={event => change("content", event.target.value)}/>
    </label>
    <ErrorNotice error={originalError ? new Error(originalError) : null}/>
    {row.draft.kind === "prefill" && <label className="field">
      <span>第 {number} 条译文草稿</span>
      <textarea ref={input} aria-label={`第 ${number} 条译文草稿`} value={row.item.translation} disabled={!editable}
        aria-invalid={translationError ? "true" : undefined}
        onChange={event => change("translation", event.target.value)} onFocus={() => onEditorFocus?.(text => {
          const field = input.current;
          if (!field || !editable) return false;
          change("translation", field.value.slice(0, field.selectionStart) + text + field.value.slice(field.selectionEnd));
          return true;
        })}/>
    </label>}
    <ErrorNotice error={translationError ? new Error(translationError) : null}/>
  </article>;
}

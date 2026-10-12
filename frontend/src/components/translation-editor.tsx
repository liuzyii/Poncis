import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, MessageSquare, Pencil, RotateCcw, Save } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import { withTranslationReceipt } from "../lib/translation-cache";
import type { Source, Translation } from "../lib/types";
import { Button, ErrorNotice, IconButton } from "./ui";
import { SourceInput } from "./source-input";
import { DeleteSource } from "./delete-source";
import { SourceNotes } from "./source-notes";
import { TextCheckInline, useTextCheckHighlights } from "./text-check";

export type EditorStage = "translation" | "proofread";

export function TranslationCard({
  source,
  number,
  targetId,
  editable,
  permissions,
  stage,
  fileKind,
  onSourceSaved,
  onRefresh,
  onEditorFocus,
  onSourceWord,
}: {
  source: Source;
  number: number;
  targetId: string;
  editable: boolean;
  permissions: string[];
  stage: EditorStage;
  fileKind: string;
  onSourceSaved: (source: Source) => void | Promise<unknown>;
  onRefresh: () => void | Promise<unknown>;
  onEditorFocus?: (insert: (text: string) => boolean) => void;
  onSourceWord?: (text: string) => void;
}) {
  const selected = useWorkspace((s) => s.selectedSource),
    user = useWorkspace((s) => s.user),
    [notes, setNotes] = useState(false),
    [editingSource, setEditingSource] = useState(false);
  const query = useQuery({
    queryKey: ["translations", source.id, targetId],
    queryFn: ({ signal }) =>
      api<Translation[]>(
        `/sources/${source.id}/translations?target_id=${targetId}`,
        { signal },
      ),
    enabled: !!targetId,
  });
  // One shared current translation per source and target; no member candidates exist.
  const record = query.data?.[0];
  const required = source.requirement === "required";
  const proofreading = stage === "proofread";
  const originalDraft = useWorkspace(s => s.drafts[sourceDraftKey(source.id, user?.id || "")]);
  return (
    <article
      id={`source-${source.id}`}
      className={`translation-card ${selected === source.id ? "translation-card-active" : ""} ${!required ? "translation-card-muted" : ""} ${notes || editingSource ? "translation-card-expanded" : ""}`}
      onFocus={() => useWorkspace.getState().selectSource(source.id)}
    >
      <div className="source-card-heading">
        <span className="source-number">{String(number).padStart(2, "0")}</span>
        {!required && <span className="source-position">
          {source.requirement === "separator" ? "空白行" : "无需翻译"}
        </span>}
        <div className="source-header-actions">
          <IconButton
            size="icon-sm"
            onClick={() => setNotes(!notes)}
            aria-label={`第 ${number} 条备注与原文记录`}
            aria-expanded={notes}
            active={notes}
            tooltip={notes ? "收起备注与修改记录" : "备注与修改记录"}
          >
            <MessageSquare size={13} />
          </IconButton>
          {editable && permissions.includes("source.edit") && (
            <IconButton
              size="icon-sm"
              aria-label={`编辑第 ${number} 条原文`}
              aria-expanded={editingSource}
              active={editingSource}
              tooltip={editingSource ? "收起原文编辑" : "编辑原文"}
              onClick={() => setEditingSource(!editingSource)}
            >
              <Pencil size={13} />
            </IconButton>
          )}
          {editable && permissions.includes("source.edit") && <DeleteSource source={source} number={number}
            onDeleted={onSourceSaved} onRefresh={onRefresh}/>}
        </div>
      </div>
      {editingSource ? <SourceInput source={source} number={number} fileKind={fileKind}
        editable={editable && permissions.includes("source.edit")} onSaved={onSourceSaved} onRefresh={onRefresh}/>
        : (originalDraft?.content || source.content) && <div className="source-content" onMouseUp={e => {
          if (!editable || originalDraft || !onSourceWord) return;
          const selection = window.getSelection(), text = selection?.toString().trim() || "";
          if (text && [...text].length <= 40 && source.content.includes(text) && e.currentTarget.contains(selection?.anchorNode || null) && e.currentTarget.contains(selection?.focusNode || null)) onSourceWord(text);
        }}>{originalDraft?.content ?? source.content}
          {originalDraft && <span className="stale-note">原文草稿未保存</span>}</div>}
      {required && (
        <TranslationInput
          source={source}
          targetId={targetId}
          record={record}
          editable={editable && permissions.includes("translation.edit")}
          canSelect={proofreading && !originalDraft && editable && permissions.includes("translation.select")}
          loading={query.isPending}
          number={number}
          onEditorFocus={onEditorFocus}
        />
      )}
      {!required && (
        <p className="muted small">
          {source.requirement === "separator"
            ? "保留原空白与换行，不计入翻译进度。"
            : "不计入翻译进度，不出现在导出译文里。"}
        </p>
      )}
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {notes && (
        <SourceNotes
          source={source}
          targetId={targetId}
          editable={editable && permissions.includes("comment.edit_own")}
          translation={record}
          translationEditable={editable && !originalDraft && permissions.includes("translation.edit")}
        />
      )}
    </article>
  );
}
export function TranslationInput({
  source,
  targetId,
  record,
  editable,
  canSelect,
  loading = false,
  number,
  onEditorFocus,
}: {
  source: Source;
  targetId: string;
  record?: Translation;
  editable: boolean;
  canSelect: boolean;
  loading?: boolean;
  number: number;
  onEditorFocus?: (insert: (text: string) => boolean) => void;
}) {
  const user = useWorkspace((s) => s.user),
    // The draft belongs to the signed-in account, but the record is shared by everyone.
    key = draftKey(source.id, targetId, user?.id || ""),
    draft = useWorkspace((s) => s.drafts[key]),
    setDraft = useWorkspace((s) => s.setDraft),
    clearDraft = useWorkspace((s) => s.clearDraft),
    client = useQueryClient();
  const content = draft?.content ?? record?.content ?? "",
    dirty = !!draft,
    stale = !!record && record.source_text_version !== source.text_version,
    // Human saves are last-write-wins: a newer server copy never blocks this draft.
    canSave = editable && !!targetId && !loading && (dirty || stale);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const highlights = useTextCheckHighlights(source.id, content),
    [inputScroll, setInputScroll] = useState(0);
  useLayoutEffect(() => {
    const input = inputRef.current;
    if (!input) return;
    const fit = () => {
      input.style.height = "auto";
      input.style.height = `${Math.min(120, Math.max(34, input.scrollHeight + 2))}px`;
      setInputScroll(input.scrollTop);
    };
    fit();
    const container = input.parentElement;
    if (!container || typeof ResizeObserver === "undefined") return;
    let width = container.clientWidth;
    const observer = new ResizeObserver(() => {
      if (container.clientWidth !== width) {
        width = container.clientWidth;
        fit();
      }
    });
    observer.observe(container);
    return () => observer.disconnect();
  }, [content]);
  const update = (tr: Translation) => {
    client.setQueryData<Translation[]>(
      ["translations", source.id, targetId],
      current => withTranslationReceipt(current, tr),
    );
    void client.invalidateQueries({ queryKey: ["progress"] });
  };
  const save = useMutation({
    mutationFn: async (actorId: string | undefined) => {
      // Snapshot what this request actually sends so a later receipt can only clear this content.
      const live = useWorkspace.getState().drafts[key];
      if (!canSave) throw new Error("当前无法保存这份译文。");
      const sent = live?.content ?? record?.content ?? "";
      // The last commit wins, so a human save sends only what it wants stored.
      const out = await api<Translation>(`/sources/${source.id}/translation`, {
        method: "PUT",
        body: {
          target_id: targetId,
          content: sent,
        },
      });
      return { out, sent, actorId };
    },
    onSuccess: ({ out, sent, actorId }) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      update(out);
      clearDraft(key, sent);
      const remaining = useWorkspace.getState().drafts[key];
      // Keep going after the receipt: the draft baseline simply tracks the stored version.
      if (remaining) setDraft(key, { ...remaining, baseVersion: out.version });
    },
    onError: async (e, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      // A human save has no conflict panel; a genuine 409 such as an archived object stays an error.
      if (e instanceof ApiError && e.status === 409) {
        await client.invalidateQueries({
          queryKey: ["translations", source.id, targetId],
        });
      }
    },
  });
  const select = useMutation({
    mutationFn: (_actorId: string | undefined) =>
      api<Translation>(`/translations/${record?.id}/selection`, {
        method: record?.selected ? "DELETE" : "PUT",
        body: { expected_version: record?.version },
      }),
    onSuccess: (_out, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      void client.invalidateQueries({
        queryKey: ["translations", source.id, targetId],
      });
      void client.invalidateQueries({ queryKey: ["progress"] });
    },
  });
  useEffect(() => { save.reset(); select.reset(); }, [user?.id, save.reset, select.reset]);
  return (
    <div className="translation-input-wrap">
      {stale && (
        <p className="stale-note">原文已变化。请核对译文并保存，再完成校对。</p>
      )}
      <div className="translation-input-shell">
      {!!highlights.length && <div className="translation-input-highlight" aria-hidden="true">
        <div className="translation-input-highlight-content" style={{ transform: `translateY(-${inputScroll}px)` }}>
          {highlights.map((range, index) => <span key={`${range.start}:${range.end}`}>
            {content.slice(index ? highlights[index - 1].end : 0, range.start)}<mark>{content.slice(range.start, range.end)}</mark>
          </span>)}{content.slice(highlights[highlights.length - 1].end)}
        </div>
      </div>}
      <textarea
        ref={inputRef}
        aria-label={`译文 · 第 ${number} 条`}
        className={`translation-input ${highlights.length ? "translation-input-is-highlighted" : ""}`}
        rows={1}
        placeholder={loading ? "正在读取译文…" : "输入译文…"}
        value={content}
        disabled={!editable || loading || !targetId}
        onScroll={event => setInputScroll(event.currentTarget.scrollTop)}
        onFocus={() => onEditorFocus?.(text => {
          const input = inputRef.current;
          if (!input?.isConnected || input.disabled || !editable) return false;
          const start = input.selectionStart, end = input.selectionEnd;
          const currentDraft = useWorkspace.getState().drafts[key];
          setDraft(key, { content: input.value.slice(0, start) + text + input.value.slice(end), baseVersion: currentDraft?.baseVersion ?? record?.version ?? 0 });
          requestAnimationFrame(() => { if (input.isConnected) { input.focus(); input.setSelectionRange(start + text.length, start + text.length); } });
          return true;
        })}
        onChange={(e) => {
          // While a request is in flight every keystroke stays a draft, even typed back to the stored text.
          if (!save.isPending && e.target.value === (record?.content || "")) clearDraft(key);
          else
            setDraft(key, {
              content: e.target.value,
              baseVersion: draft?.baseVersion ?? record?.version ?? 0,
            });
        }}
        onKeyDown={(e) => {
          if (
            (e.ctrlKey || e.metaKey) &&
            e.key === "Enter" &&
            canSave &&
            !save.isPending
          ) {
            e.preventDefault();
            save.mutate(useWorkspace.getState().user?.id);
          }
        }}
      />
      </div>
      <TextCheckInline sourceId={source.id} number={number} />
      {(dirty || canSave || save.isPending || (canSelect && record?.content)) && (
        <div className="translation-input-actions">
          {canSelect && record?.content ? (
            <button
              type="button"
              className="proofreading-toggle"
              role="checkbox"
              aria-label={`第 ${number} 条校对完成`}
              aria-checked={record.selected}
              aria-busy={select.isPending}
              disabled={dirty || stale || save.isPending || select.isPending}
              title={dirty || stale ? "保存译文后才能校对" : record.selected ? "取消校对" : "标记为已校对"}
              onClick={() => select.mutate(useWorkspace.getState().user?.id)}
            >
              <span className="proofreading-check"><Check size={12} /></span>
              {record.selected ? "已校对" : "完成校对"}
            </button>
          ) : <span className="draft-status">{dirty && !save.isPending ? "未保存" : ""}</span>}
          <div>
            {dirty && (
              <Button
                size="dense"
                variant="ghost"
                disabled={save.isPending}
                onClick={() => {
                  clearDraft(key);
                  save.reset();
                }}
                aria-label={`撤销第 ${number} 条草稿`}
              >
                <RotateCcw size={13} />
              </Button>
            )}
            {(canSave || save.isPending) && (
              <Button
                size="dense"
                variant={dirty ? "default" : "ghost"}
                disabled={!canSave}
                busy={save.isPending}
                onClick={() => save.mutate(useWorkspace.getState().user?.id)}
              >
                <Save size={13} />
                保存
              </Button>
            )}
          </div>
        </div>
      )}
      <ErrorNotice error={save.error || select.error} />
    </div>
  );
}

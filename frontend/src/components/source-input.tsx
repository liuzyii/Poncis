import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Check, RotateCcw, Save } from "lucide-react";
import { ApiError } from "../lib/api";
import { saveSourceDraft } from "../lib/editing-drafts";
import { parseSourceOrder } from "../lib/source-order";
import { contentLengthError } from "../lib/text";
import { sourceDraftKey, useWorkspace, type Draft } from "../lib/store";
import type { Source } from "../lib/types";
import { Button, ErrorNotice, useNotice } from "./ui";
import { Select } from "./select";

type Changes = NonNullable<Draft["sourceChanges"]>;

export function SourceInput({ source, number, fileKind, editable, onSaved, onRefresh, pageSaving = false }: {
  source: Source;
  number: number;
  fileKind: string;
  editable: boolean;
  onSaved: (source: Source) => void | Promise<unknown>;
  onRefresh: () => void | Promise<unknown>;
  pageSaving?: boolean;
}) {
  const user = useWorkspace(s => s.user),
    key = sourceDraftKey(source.id, user?.id || ""),
    draft = useWorkspace(s => s.drafts[key]),
    setDraft = useWorkspace(s => s.setDraft),
    clearDraft = useWorkspace(s => s.clearDraft),
    notice = useNotice(), client = useQueryClient();
  const [rejected, setRejected] = useState(false), orderErrorId = useId();
  const content = draft?.content ?? source.content,
    contentError = contentLengthError(content, "原文"),
    changes = draft?.sourceChanges || {},
    // An untouched control inherits the stored order, including legacy zero, and is never revalidated.
    rawOrder = draft?.sourceOrderInput,
    parsedOrder = rawOrder === undefined ? null : parseSourceOrder(rawOrder),
    orderInvalid = rawOrder !== undefined && parsedOrder === null,
    orderValue = rawOrder !== undefined ? rawOrder : String(number),
    dirty = !!draft;
  const input = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const field = input.current;
    if (!field) return;
    const fit = () => {
      field.style.height = "auto";
      field.style.height = `${Math.min(160, Math.max(34, field.scrollHeight + 2))}px`;
    };
    fit();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(fit);
    observer.observe(field);
    return () => observer.disconnect();
  }, [content]);
  const save = useMutation({
    mutationKey: ["save-source", source.id, user?.id],
    mutationFn: (actorId: string) => saveSourceDraft(client, source, actorId, key, onSaved),
    onSuccess: (_out, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      setRejected(false);
      notice("原文已保存。");
    },
    onError: async (error, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      if (error instanceof ApiError && error.status === 409) {
        setRejected(true);
        await onRefresh();
      }
    },
  });
  const saving = save.isPending || pageSaving,
    conflict = dirty && !saving && (rejected || draft.baseVersion !== source.version);
  useEffect(() => { setRejected(false); save.reset(); }, [user?.id, save.reset]);
  const edit = (nextContent: string, nextChanges: Changes = changes,
    nextOrderInput: string | undefined = draft?.sourceOrderInput) => {
    const fields = { ...nextChanges };
    // The order always travels as raw text; a numeric order_key here could only be a stale default.
    delete fields.order_key;
    for (const field of Object.keys(fields) as (keyof Changes)[]) {
      if (!saving && fields[field] === source[field]) delete fields[field];
    }
    // Typing back the stored order is not an edit; edits made while a save is in flight are always kept.
    const storedOrder = nextOrderInput !== undefined && parseSourceOrder(nextOrderInput) === number,
      nextOrder = !saving && storedOrder ? undefined : nextOrderInput;
    if (!saving && nextContent === source.content && !Object.keys(fields).length && nextOrder === undefined) {
      clearDraft(key);
      return;
    }
    setDraft(key, {
      content: nextContent,
      baseVersion: draft?.baseVersion ?? source.version,
      sourceChanges: fields,
      ...(nextOrder === undefined ? {} : { sourceOrderInput: nextOrder }),
    });
  };
  return <div className="source-input-wrap inline-editor-panel">
    <label className="inline-panel-label" htmlFor={`${orderErrorId}-content`}>原文</label>
    <textarea id={`${orderErrorId}-content`} ref={input} className="translation-input original-input" rows={1}
      aria-label={`原文 · 第 ${number} 条`} placeholder="填写原文…" value={content} disabled={!editable}
      aria-invalid={contentError ? "true" : undefined}
      onChange={e => edit(e.target.value)}
      onKeyDown={e => {
        if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && editable && dirty && !conflict && !orderInvalid && !contentError && !saving) {
          e.preventDefault(); save.mutate(useWorkspace.getState().user?.id || "");
        }
      }} />
    {editable && <div className="source-inline-controls">
      {fileKind === "image" && <label>标记<Select size="sm" aria-label={`标记类型 · 第 ${number} 条`}
        value={changes.position_type ?? source.position_type ?? ""}
        onValueChange={value => edit(content, { ...changes, position_type: value as Source["position_type"] })}
        placeholder="未分类" options={[{ value: "inside", label: "框内" }, { value: "outside", label: "框外" }]} /></label>}
      <label className="source-order">顺序<input type="number" step={1} min={1} aria-label={`条目顺序 · 第 ${number} 条`}
        aria-invalid={orderInvalid ? "true" : undefined} aria-describedby={orderInvalid ? orderErrorId : undefined}
        value={orderValue} onChange={e => edit(content, changes, e.target.value)}/></label>
      {orderInvalid && <small className="muted" id={orderErrorId}>顺序需为正整数</small>}
    </div>}
    <div className="translation-input-actions">
      <span className={dirty ? "draft-status" : "saved-status"}>{dirty ? "未保存" : <><Check size={12}/>已保存</>}</span>
      {editable && <div>
        {dirty && <Button size="sm" variant="ghost" disabled={saving} aria-label={`撤销第 ${number} 条原文草稿`}
          onClick={() => { clearDraft(key); setRejected(false); save.reset(); }}><RotateCcw size={13}/></Button>}
        <Button size="sm" variant={dirty ? "default" : "ghost"} busy={save.isPending} disabled={!dirty || conflict || orderInvalid || !!contentError || pageSaving}
          onClick={() => save.mutate(useWorkspace.getState().user?.id || "")}><Save size={13}/>保存原文</Button>
      </div>}
    </div>
    {conflict ? <div className="conflict-notice" role="alert">
      <strong>原文或标记已被修改</strong><p>草稿仍保留。最新保存的原文：</p><blockquote>{source.content || "（空白）"}</blockquote>
      <Button size="sm" variant="outline" disabled={saving} onClick={() => {
        setDraft(key, { ...draft, baseVersion: source.version }); setRejected(false); save.reset();
      }}>保留原文草稿，以最新版本继续编辑</Button>
    </div> : <ErrorNotice error={contentError ? new Error(contentError) : save.error}/>}
  </div>;
}

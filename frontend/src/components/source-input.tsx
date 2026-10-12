import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Check, RotateCcw, Save } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { parseSourceOrder } from "../lib/source-order";
import { sourceDraftKey, useWorkspace, type Draft } from "../lib/store";
import type { Source } from "../lib/types";
import { Button, ErrorNotice, useNotice } from "./ui";
import { Select } from "./select";

type Changes = NonNullable<Draft["sourceChanges"]>;

export function SourceInput({ source, number, fileKind, editable, onSaved, onRefresh }: {
  source: Source;
  number: number;
  fileKind: string;
  editable: boolean;
  onSaved: (source: Source) => void | Promise<unknown>;
  onRefresh: () => void | Promise<unknown>;
}) {
  const user = useWorkspace(s => s.user),
    key = sourceDraftKey(source.id, user?.id || ""),
    draft = useWorkspace(s => s.drafts[key]),
    setDraft = useWorkspace(s => s.setDraft),
    clearDraft = useWorkspace(s => s.clearDraft),
    notice = useNotice();
  const [rejected, setRejected] = useState(false), orderErrorId = useId();
  const content = draft?.content ?? source.content,
    changes = draft?.sourceChanges || {},
    // An untouched control inherits the stored order, including legacy zero, and is never revalidated.
    rawOrder = draft?.sourceOrderInput,
    parsedOrder = rawOrder === undefined ? null : parseSourceOrder(rawOrder),
    orderInvalid = rawOrder !== undefined && parsedOrder === null,
    orderValue = rawOrder !== undefined ? rawOrder : String(source.order_key),
    dirty = !!draft,
    conflict = dirty && (rejected || draft.baseVersion !== source.version);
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
    mutationFn: async (actorId: string | undefined) => {
      // Snapshot from the live draft: the render closure may predate edits made while a save was in flight.
      const live = useWorkspace.getState().drafts[key],
        sentOrder = live?.sourceOrderInput,
        sentParsedOrder = sentOrder === undefined ? null : parseSourceOrder(sentOrder);
      // The button and the shortcut are guarded too; this keeps an invalid value out of every request path.
      if (sentOrder !== undefined && sentParsedOrder === null) throw new Error("条目顺序需为正整数");
      // Only send edited fields; text correction must not replay old marker coordinates.
      const sentChanges: Changes = { ...(live?.sourceChanges || {}) };
      delete sentChanges.order_key;
      if (sentParsedOrder !== null && sentParsedOrder !== source.order_key) sentChanges.order_key = sentParsedOrder;
      const sent: Draft = {
        content: live?.content ?? source.content,
        baseVersion: live?.baseVersion ?? source.version,
        sourceChanges: sentChanges,
        ...(sentOrder === undefined ? {} : { sourceOrderInput: sentOrder }),
      };
      const out = await api<Source>(`/sources/${source.id}`, {
        method: "PATCH",
        body: { expected_version: sent.baseVersion, content: sent.content, ...sentChanges },
      });
      return { sent, out, actorId };
    },
    onSuccess: async ({ sent, out, actorId }) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      const remaining = useWorkspace.getState().drafts[key];
      if (remaining) {
        // Anything edited while the request was in flight is not acknowledged by this receipt.
        const keepContent = remaining.content !== sent.content,
          keepOrder = remaining.sourceOrderInput !== sent.sourceOrderInput,
          nextChanges: Changes = { ...remaining.sourceChanges };
        for (const field of Object.keys(nextChanges) as (keyof Changes)[]) {
          if (nextChanges[field] === out[field]) delete nextChanges[field];
        }
        if (!keepContent && !keepOrder && !Object.keys(nextChanges).length) clearDraft(key);
        else setDraft(key, {
          content: remaining.content,
          baseVersion: out.version,
          sourceChanges: nextChanges,
          ...(keepOrder ? { sourceOrderInput: remaining.sourceOrderInput } : {}),
        });
      }
      setRejected(false);
      await onSaved(out);
      if (useWorkspace.getState().user?.id !== actorId) return;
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
  useEffect(() => { setRejected(false); save.reset(); }, [user?.id, save.reset]);
  const edit = (nextContent: string, nextChanges: Changes = changes,
    nextOrderInput: string | undefined = draft?.sourceOrderInput) => {
    const fields = { ...nextChanges };
    // The order always travels as raw text; a numeric order_key here could only be a stale default.
    delete fields.order_key;
    for (const field of Object.keys(fields) as (keyof Changes)[]) {
      if (!save.isPending && fields[field] === source[field]) delete fields[field];
    }
    // Typing back the stored order is not an edit; edits made while a save is in flight are always kept.
    const storedOrder = nextOrderInput !== undefined && parseSourceOrder(nextOrderInput) === source.order_key,
      nextOrder = !save.isPending && storedOrder ? undefined : nextOrderInput;
    if (!save.isPending && nextContent === source.content && !Object.keys(fields).length && nextOrder === undefined) {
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
    <textarea id={`${orderErrorId}-content`} ref={input} className="translation-input original-input" rows={1} maxLength={100000}
      aria-label={`原文 · 第 ${number} 条`} placeholder="填写原文…" value={content} disabled={!editable}
      onChange={e => edit(e.target.value)}
      onKeyDown={e => {
        if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && editable && dirty && !conflict && !orderInvalid && !save.isPending) {
          e.preventDefault(); save.mutate(useWorkspace.getState().user?.id);
        }
      }} />
    {editable && <div className="source-inline-controls">
      {fileKind === "image" ? <label>标记<Select size="sm" aria-label={`标记类型 · 第 ${number} 条`}
        value={changes.position_type ?? source.position_type ?? ""}
        onValueChange={value => edit(content, { ...changes, position_type: value as Source["position_type"] })}
        placeholder="未分类" options={[{ value: "inside", label: "框内" }, { value: "outside", label: "框外" }]} /></label> : <label><input type="checkbox" checked={changes.line_break_after ?? source.line_break_after ?? false}
        onChange={e => edit(content, { ...changes, line_break_after: e.target.checked })}/>条后换行</label>}
      <label className="source-order">顺序<input type="number" step={1} min={1} aria-label={`条目顺序 · 第 ${number} 条`}
        aria-invalid={orderInvalid ? "true" : undefined} aria-describedby={orderInvalid ? orderErrorId : undefined}
        value={orderValue} onChange={e => edit(content, changes, e.target.value)}/></label>
      {orderInvalid && <small className="muted" id={orderErrorId}>顺序需为正整数</small>}
    </div>}
    <div className="translation-input-actions">
      <span className={dirty ? "draft-status" : "saved-status"}>{dirty ? "未保存" : <><Check size={12}/>已保存</>}</span>
      {editable && <div>
        {dirty && <Button size="sm" variant="ghost" disabled={save.isPending} aria-label={`撤销第 ${number} 条原文草稿`}
          onClick={() => { clearDraft(key); setRejected(false); save.reset(); }}><RotateCcw size={13}/></Button>}
        <Button size="sm" variant={dirty ? "default" : "ghost"} busy={save.isPending} disabled={!dirty || conflict || orderInvalid}
          onClick={() => save.mutate(useWorkspace.getState().user?.id)}><Save size={13}/>保存原文</Button>
      </div>}
    </div>
    {conflict ? <div className="conflict-notice" role="alert">
      <strong>原文或标记已被修改</strong><p>草稿仍保留。最新保存的原文：</p><blockquote>{source.content || "（空白）"}</blockquote>
      <Button size="sm" variant="outline" disabled={save.isPending} onClick={() => {
        setDraft(key, { ...draft, baseVersion: source.version }); setRejected(false); save.reset();
      }}>保留原文草稿，以最新版本继续编辑</Button>
    </div> : <ErrorNotice error={save.error}/>}
  </div>;
}

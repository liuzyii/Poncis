import { useId, useLayoutEffect, useRef, useState } from "react";
import { reconcilePageOrderDrafts } from "../lib/page-drafts";
import { parseSourceOrder } from "../lib/source-order";
import { contentLengthError } from "../lib/text";
import { sourceDraftKey, useWorkspace, type Draft } from "../lib/store";
import type { Source } from "../lib/types";
import { Button, ErrorNotice } from "./ui";
import { Select } from "./select";

type Changes = NonNullable<Draft["sourceChanges"]>;

export function SourceInput({ source, number, fileKind, editable, onSavePage, pageSaving = false, language, pageSources }: {
  source: Source;
  number: number;
  fileKind: string;
  editable: boolean;
  onSavePage?: () => void;
  pageSaving?: boolean;
  language?: string;
  pageSources?: Source[];
}) {
  const user = useWorkspace(o => o.user),
    key = sourceDraftKey(source.id, user?.id || ""),
    draft = useWorkspace(o => o.drafts[key]),
    setDraft = useWorkspace(o => o.setDraft),
    clearDraft = useWorkspace(o => o.clearDraft);
  const orderErrorId = useId();
  const content = draft?.content ?? source.raw,
    contentError = contentLengthError(content, "原文"),
    changes = draft?.sourceChanges || {},
    // An untouched control follows the current page layout.
    rawOrder = draft?.sourceOrderInput,
    parsedOrder = rawOrder === undefined ? null : parseSourceOrder(rawOrder),
    orderInvalid = rawOrder !== undefined && parsedOrder === null,
    orderValue = rawOrder !== undefined ? rawOrder : String(number);
  const input = useRef<HTMLTextAreaElement>(null);
  const [expanded,setExpanded]=useState(false);
  useLayoutEffect(() => {
    const field = input.current;
    if (!field) return;
    const fit = () => {
      field.style.height = "auto";
      field.style.height = `${expanded?Math.max(34,field.scrollHeight+2):Math.min(160, Math.max(34, field.scrollHeight + 2))}px`;
    };
    fit();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(fit);
    observer.observe(field);
    return () => observer.disconnect();
  }, [content,expanded]);
  const saving = pageSaving;
  const edit = (nextContent: string, nextChanges: Changes = changes,
    nextOrderInput: string | undefined = draft?.sourceOrderInput) => {
    const fields = { ...nextChanges };
    // Invalid manual input stays text; ordinary order changes remain source attributes.
    if (nextOrderInput !== undefined) delete fields.order;
    for (const field of Object.keys(fields) as (keyof Changes)[]) {
      if (!saving && fields[field] === source[field]) delete fields[field];
    }
    const nextOrder = nextOrderInput;
    if (!saving && !draft?.newSource && nextContent === source.raw && !Object.keys(fields).length && nextOrder === undefined) {
      clearDraft(key);
      return;
    }
    setDraft(key, {
      ...(draft?.newSource ? { newSource: draft.newSource } : {}),
      content: nextContent,
      sourceChanges: fields,
      ...(nextOrder === undefined ? {} : { sourceOrderInput: nextOrder }),
    });
    if (pageSources) useWorkspace.setState({ drafts: reconcilePageOrderDrafts(pageSources, useWorkspace.getState().drafts, user?.id || "", source.page_id) });
  };
  return <div className="source-input-wrap inline-editor-panel">
    <label className="inline-panel-label" htmlFor={`${orderErrorId}-content`}>原文</label>
    <textarea id={`${orderErrorId}-content`} ref={input} className="translation-input original-input" rows={1} lang={language}
      aria-label={`原文 · 第 ${number} 条`} value={content} disabled={!editable}
      aria-keyshortcuts={editable && onSavePage ? "Control+Enter Meta+Enter" : undefined}
      title={editable && onSavePage ? "Ctrl / ⌘ + Enter 保存本页" : undefined}
      aria-invalid={contentError ? "true" : undefined}
      onChange={e => edit(e.target.value)}
      onKeyDown={e => {
        if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && editable && onSavePage && !saving) {
          e.preventDefault(); onSavePage?.();
        }
      }} />
    {(content.length>180||content.split("\n").length>4)&&<Button variant="ghost" size="dense" className="translation-expand" aria-expanded={expanded} onClick={()=>setExpanded(!expanded)}>{expanded?"收起原文":"展开原文"}</Button>}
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
        <ErrorNotice error={contentError ? new Error(contentError) : null}/>
  </div>;
}

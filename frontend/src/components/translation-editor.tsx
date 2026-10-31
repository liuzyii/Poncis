import { Fragment, useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Languages, MessageSquare, Pencil, RotateCcw, SpellCheck } from "lucide-react";
import { draftKey, proofDraftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import { contentLengthError, sourceRequirement } from "../lib/text";
import type { PageDetail, Proof, Source, Term, Translation } from "../lib/types";
import { HoverTooltip } from "./hover-tooltip";
import { literalTermRanges } from "../lib/term-matches";
import type { PageDraftScope } from "../lib/store";
import { Button, ErrorNotice, IconButton } from "./ui";
import { SourceInput } from "./source-input";
import { DeleteSource } from "./delete-source";
import { SourceNotes } from "./source-notes";
import { TextCheckInline, useTextCheckHighlights } from "./text-check";

export function TermHighlightedText({ text, terms, targetLanguage }: {
  text: string; terms: readonly Pick<Term, "source" | "target">[]; targetLanguage?: string;
}) {
  const ranges = literalTermRanges(text, terms);
  return <>{ranges.map((range, index) => {
    const translation = terms.find(term => term.source === range.source)?.target;
    return <Fragment key={`${range.start}:${range.end}`}>
      {text.slice(index ? ranges[index - 1].end : 0, range.start)}
      <HoverTooltip className="source-term-tooltip" tooltipClassName="source-term-translation"
        content={translation?.trim() ? <span className="reading-content" lang={targetLanguage}>{translation}</span> : "未填写译文"}>
        {id => <mark className="source-term-highlight" tabIndex={0} aria-describedby={id}>{text.slice(range.start, range.end)}</mark>}
      </HoverTooltip>
    </Fragment>;
  })}{text.slice(ranges.length ? ranges[ranges.length - 1].end : 0)}</>;
}

export function TranslationCard({
  source,
  number,
  editable,
  permissions,
  fileKind,
  onSavePage,
  pageSaving = false,
  scope,
  onDiscard,
  persisted = true,
  onLocateOriginal,
  sourceLanguage,
  targetLanguage,
  matchedTerms = [],
}: {
  source: Source;
  number: number;
  editable: boolean;
  permissions: string[];
  fileKind: string;
  onSavePage?: () => void;
  pageSaving?: boolean;
  scope: PageDraftScope;
  onDiscard?: () => void | Promise<void>;
  persisted?: boolean;
  onLocateOriginal?: () => void;
  sourceLanguage?: string;
  targetLanguage?: string;
  matchedTerms?: readonly Pick<Term, "source" | "target">[];
}) {
  const selected = useWorkspace((s) => s.selectedSource),
    user = useWorkspace((s) => s.user),
    [notes, setNotes] = useState(false),
    [editingSource, setEditingSource] = useState(false);
  // The page detail embeds the shared current translation and the independent proof text.
  const record = source.translation;
  const required = sourceRequirement(source.raw, fileKind) === "required";
  const originalDraft = useWorkspace(s => s.drafts[sourceDraftKey(source.id, user?.id || "")]);
  const original = originalDraft?.content ?? source.raw;
  const translationDraft = useWorkspace(s => s.drafts[draftKey(source.id, user?.id || "")]);
  const proofDraft = useWorkspace(s => s.drafts[proofDraftKey(source.id, user?.id || "")]);
  const client = useQueryClient();
  const canEditProof = permissions.includes("translation.select");
  const dirty = !!originalDraft || !!translationDraft || !!proofDraft;
  const originalError = originalDraft ? contentLengthError(originalDraft.content, "原文") : undefined;
  const revert = useMutation({
    mutationKey: ["revert-entry", source.id, user?.id],
    mutationFn: async (_sent: { scope: PageDraftScope; identityVersion: number }) => {
      if (onDiscard) await onDiscard();
      else {
        const state = useWorkspace.getState();
        state.clearDraft(sourceDraftKey(source.id, user?.id || ""));
        state.clearDraft(draftKey(source.id, user?.id || ""));
        state.clearDraft(proofDraftKey(source.id, user?.id || ""));
      }
    },
  });
  useEffect(() => { revert.reset(); }, [user?.id, source.id, revert.reset]);
  const saving = pageSaving || revert.isPending;
  const canEditFields = permissions.includes("source.edit") || permissions.includes("translation.edit") || canEditProof;
  return (
    <article
      id={`source-${source.id}`}
      className={`translation-card ${selected === source.id ? "translation-card-active" : ""} ${!required ? "translation-card-muted" : ""}`}
      onFocus={() => useWorkspace.getState().selectSource(source.id)}
    >
      <div className="source-card-heading">
        {onLocateOriginal?<button type="button" className="source-number source-number-link" aria-label={`定位第 ${number} 条原稿`} onClick={onLocateOriginal}><span className="source-number-badge">{String(number).padStart(2,"0")}</span></button>
          :<span className="source-number"><span className="source-number-badge">{String(number).padStart(2, "0")}</span></span>}
        {!required && <span className="source-position">空白行</span>}
        <div className="source-header-actions">
          {persisted && <IconButton
            size="icon-sm"
            onClick={() => setNotes(!notes)}
            aria-label={`第 ${number} 条备注与修改记录`}
            aria-expanded={notes}
            active={notes}
            tooltip={notes ? "收起备注与修改记录" : "备注与修改记录"}
          >
            <MessageSquare size={13} />
          </IconButton>}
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
            disabled={saving}/>}
        </div>
      </div>
      {editingSource ? <SourceInput source={source} number={number} fileKind={fileKind}
        editable={editable && permissions.includes("source.edit")} onSavePage={onSavePage} pageSaving={saving} language={sourceLanguage} pageSources={client.getQueryData<PageDetail>(["page", source.page_id])?.sources}/>
        : original && <div className="source-content" lang={sourceLanguage}>
          <TermHighlightedText text={original} terms={matchedTerms} targetLanguage={targetLanguage}/>
        </div>}
      {!editingSource && <ErrorNotice error={originalError ? new Error(originalError) : null}/>}
      {required && (
        <div className="entry-fields">
        <TranslationInput
          language={targetLanguage}
          source={source}
          record={record}
          editable={editable && permissions.includes("translation.edit")}
          mode="translation"
          proof={source.proof}
          number={number}
          pageSaving={saving}
          onSavePage={onSavePage}
        />
        <TranslationInput
          language={targetLanguage}
          source={source}
          record={record}
          editable={editable && canEditProof}
          mode="proof"
          proof={source.proof}
          number={number}
          pageSaving={saving}
          onSavePage={onSavePage}
        />
        </div>
      )}
      {notes && persisted && (
        <SourceNotes
          targetLanguage={targetLanguage}
          source={source}
          editable={editable && permissions.includes("comment.edit_own")}
          translation={record}
          translationEditable={editable && !originalDraft && permissions.includes("translation.edit")}
          proofEditable={editable && !originalDraft && !proofDraft && canEditProof}
        />
      )}
      {editable && canEditFields && dirty && <div className="translation-input-actions entry-save-actions">
        <span className="draft-status">待保存</span>
        <div>
          {(originalDraft || translationDraft || proofDraft) && <IconButton size="icon-sm" tooltip="撤销本条修改" disabled={saving} aria-label={`撤销第 ${number} 条草稿`}
            onClick={() => revert.mutate({ scope, identityVersion: useWorkspace.getState().identityVersion })}><RotateCcw size={13}/></IconButton>}
        </div>
      </div>}
      <ErrorNotice error={revert.error}/>
    </article>
  );
}

function TranslationInput({
  source,
  record,
  editable,
  mode = "translation",
  proof = null,
  number,
  pageSaving = false,
  onSavePage,
  language,
}: {
  source: Source;
  record?: Translation;
  editable: boolean;
  mode?: "translation" | "proof";
  proof?: Proof | null;
  number: number;
  pageSaving?: boolean;
  onSavePage?: () => void;
  language?: string;
}) {
  const fieldId = useId();
  const user = useWorkspace((s) => s.user),
    // The draft belongs to the signed-in account, but the record is shared by everyone.
    key = (mode === "proof" ? proofDraftKey : draftKey)(source.id, user?.id || ""),
    draft = useWorkspace((s) => s.drafts[key]),
    setDraft = useWorkspace((s) => s.setDraft),
    clearDraft = useWorkspace((s) => s.clearDraft);
  const storedContent = mode === "proof" ? proof?.content ?? "" : record?.content ?? "",
    content = draft?.content ?? storedContent,
    contentError = contentLengthError(content, mode === "proof" ? "校对正文" : "译文");
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const [expanded,setExpanded]=useState(false);
  const highlights = useTextCheckHighlights(source.id, content, mode),
    [inputScroll, setInputScroll] = useState(0);
  useLayoutEffect(() => {
    const input = inputRef.current;
    if (!input) return;
    const fit = () => {
      input.style.height = "auto";
      input.style.height = `${expanded?Math.max(34,input.scrollHeight+2):Math.min(120, Math.max(34, input.scrollHeight + 2))}px`;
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
  }, [content,expanded]);
  return (
    <div className="entry-field">
      <label className="entry-field-label" htmlFor={fieldId} title={mode === "proof" ? "校对正文" : "译文"}>
        {mode === "proof" ? <SpellCheck size={16} strokeWidth={1.8} aria-hidden="true"/> : <Languages size={16} strokeWidth={1.8} aria-hidden="true"/>}
        <span className="sr-only">{mode === "proof" ? "校对正文" : "译文"}</span>
      </label>
      <div className="translation-input-wrap">
      <div className="translation-input-shell" lang={language}>
      {!!highlights.length && <div className="translation-input-highlight" aria-hidden="true">
        <div className="translation-input-highlight-content" style={{ transform: `translateY(-${inputScroll}px)` }}>
          {highlights.map((range, index) => <span key={`${range.start}:${range.end}`}>
            {content.slice(index ? highlights[index - 1].end : 0, range.start)}<mark>{content.slice(range.start, range.end)}</mark>
          </span>)}{content.slice(highlights[highlights.length - 1].end)}
        </div>
      </div>}
      <textarea
        id={fieldId}
        lang={language}
        ref={inputRef}
        aria-label={mode === "proof" ? `校对正文 · 第 ${number} 条` : `译文 · 第 ${number} 条`}
        aria-keyshortcuts={editable && onSavePage ? "Control+Enter Meta+Enter" : undefined}
        title={editable && onSavePage ? "Ctrl / ⌘ + Enter 保存本页" : undefined}
        className={`translation-input ${highlights.length ? "translation-input-is-highlighted" : ""}`}
        rows={1}
        placeholder={mode === "proof" ? "校对" : "译文"}
        value={content}
        aria-invalid={contentError ? "true" : undefined}
        disabled={!editable}
        onScroll={event => setInputScroll(event.currentTarget.scrollTop)}
        onChange={(e) => {
          // While a request is in flight every keystroke stays a draft, even typed back to the stored text.
          if (!pageSaving && e.target.value === storedContent) clearDraft(key);
          else
            setDraft(key, {
              content: e.target.value,
            });
        }}
        onKeyDown={(e) => {
          if (
            (e.ctrlKey || e.metaKey) &&
            e.key === "Enter" &&
            !!onSavePage && editable && !pageSaving
          ) {
            e.preventDefault();
            onSavePage?.();
          }
        }}
      />
      </div>
      {(content.length>180||content.split("\n").length>4)&&<Button variant="ghost" size="dense" className="translation-expand" aria-expanded={expanded} onClick={()=>setExpanded(!expanded)}>{expanded?"收起全文":"展开全文"}</Button>}
      <TextCheckInline sourceId={source.id} number={number} language={language} field={mode}/>
      <ErrorNotice error={contentError ? new Error(contentError) : null} />
      </div>
    </div>
  );
}

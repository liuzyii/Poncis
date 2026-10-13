import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { X } from "lucide-react";
import { api } from "../lib/api";
import { draftKey, useWorkspace } from "../lib/store";
import { withTranslationReceipt } from "../lib/translation-cache";
import type { Comment, Source, SourceHistory, Translation } from "../lib/types";
import { Button, ErrorNotice } from "./ui";
import { EditHistoryMeta } from "./edit-history-meta";
import { TranslationHistoryPanel } from "./translation-history";
import { CharacterInput } from "./character-input";
import { useFormDraft } from "../lib/form-drafts";

export function SourceNotes({
  source,
  targetId,
  editable,
  translation,
  translationEditable,
}: {
  source: Source;
  targetId: string;
  editable: boolean;
  translation?: Translation;
  translationEditable: boolean;
}) {
  const [translationHistory, setTranslationHistory] = useState(false),
    client = useQueryClient(),
    query = useQuery({
      queryKey: ["comments", source.id],
      queryFn: () => api<Comment[]>(`/sources/${source.id}/comments`),
    }),
    history = useQuery({
      queryKey: ["source-history", source.id, source.version],
      queryFn: () => api<SourceHistory[]>(`/sources/${source.id}/history`),
    }),
    user = useWorkspace((s) => s.user),
    translationDraft = useWorkspace(s => s.drafts[draftKey(source.id, targetId, s.user?.id || "")]);
  const scope = `${user?.id || ""}:${source.id}:${targetId}`,
    currentScope = useRef(scope);
  const {value:note,setValue:setNote,dirty,accept,reset,beginSave}=useFormDraft(`source-note:${scope}`,{content:""});
  const content=note.content;
  currentScope.current = scope;
  const add = useMutation({
    mutationFn: async (sent: { scope: string; actorId: string | undefined; sourceId: string; targetId: string; content: string;identity:number;acceptReceipt:typeof accept;endSave:()=>void }) => {
      await api(`/sources/${sent.sourceId}/comments`, {
        method: "POST",
        body: { content: sent.content, ...(sent.targetId ? { target_id: sent.targetId } : {}) },
      });
      return sent;
    },
    onSuccess: sent => {
      const workspace=useWorkspace.getState();
      if (workspace.user?.id !== sent.actorId || workspace.identityVersion!==sent.identity) return;
      sent.acceptReceipt({content:""},{content:sent.content});
      void client.invalidateQueries({queryKey:["comments",sent.sourceId]});
    },
    onSettled: (_out, _error, sent) => sent.endSave(),
  });
  const remove = useMutation({
    mutationFn: ({ comment }: { comment: Comment; scope: string; actorId: string | undefined }) =>
      api(`/comments/${comment.id}`, {
        method: "DELETE",
        body: { expected_version: comment.version },
      }),
    onSuccess: (_out, sent) => {
      if (currentScope.current === sent.scope && useWorkspace.getState().user?.id === sent.actorId) void query.refetch();
    },
  });
  useEffect(() => { add.reset(); remove.reset(); }, [scope, add.reset, remove.reset]);
  return (
    <div className="notes-panel inline-editor-panel">
      <span className="inline-panel-label">备注</span>
      {query.data
        ?.filter((c) => !c.target_id || c.target_id === targetId)
        .map((c) => (
          <div className="comment" key={c.id}>
            <p>{c.content}</p>
            <small>{formatTime(c.created_at)}</small>
            {editable && (user?.admin || c.user_id === user?.id) && (
              <button
                aria-label="删除这条备注"
                onClick={() => remove.mutate({ comment: c, scope, actorId: user?.id })}
              >
                <X size={13} />
              </button>
            )}
          </div>
        ))}
      {editable && (
        <form
          className="comment-form"
          onSubmit={(e) => {
            e.preventDefault();
            if (content.trim() && !add.isPending && e.currentTarget.reportValidity()) add.mutate({ scope, actorId: user?.id, sourceId: source.id, targetId, content,identity:useWorkspace.getState().identityVersion,acceptReceipt:accept,endSave:beginSave() });
          }}
        >
          <CharacterInput
            aria-label="添加条目备注"
            maxCharacters={10000}
            characterLabel="备注"
            value={content}
            onChange={(e) => setNote({content:e.target.value})}
            placeholder="添加备注…"
            required
          />
          <Button
            type="submit"
            size="sm"
            variant="outline"
            busy={add.isPending}
            disabled={!content.trim()}
          >
            添加
          </Button>
          {dirty && <Button type="button" size="sm" variant="ghost" disabled={add.isPending} onClick={()=>{reset();add.reset();}}>取消</Button>}
        </form>
      )}
      <ErrorNotice error={query.error || add.error || remove.error} />
      {translation && (
        <details className="source-history" onToggle={e => setTranslationHistory(e.currentTarget.open)}>
          <summary>译文修改记录</summary>
          {translationHistory && (
            <TranslationHistoryPanel
              record={translation}
              writable={translationEditable && !translationDraft}
              onRestored={tr => {
                client.setQueryData<Translation[]>(["translations", source.id, targetId], current =>
                  withTranslationReceipt(current, tr));
                void client.invalidateQueries({ queryKey: ["progress"] });
              }}
            />
          )}
        </details>
      )}
      <details className="source-history">
        <summary>原文修改记录</summary>
        <div className="history-panel" role="list" aria-label="原文修改记录">{history.data
          ?.slice()
          .reverse()
          .map((h) => (
            <div className="history-row" role="listitem" key={h.id}>
              <div>
                <EditHistoryMeta editorName={h.editor_name} recordedAt={h.recorded_at}
                  current={h.source_version === source.version}/>
                <p>{h.content || "（空白）"}</p>
              </div>
            </div>
          ))}</div>
        <ErrorNotice error={history.error} />
      </details>
    </div>
  );
}
function formatTime(value: string) {
  return new Date(value).toLocaleString("zh-CN", {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}
